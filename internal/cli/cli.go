// Package cli runs Yorkie's non-interactive commands over the same services as the TUI.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/store"
)

const usage = `Usage: yorkie [--config PATH] [--env-file PATH] [COMMAND]

  search [--json] QUERY             search every source
  latest [--json] CATEGORY          browse history, lecture, scifi, post-apocalyptic, political, science,
                                    philosophy, general-fiction or action-adventure
  details [--json] SOURCE:ID        show a listed entry (run search or latest first)
  download --yes [--again] [--json] SOURCE:ID
                                    submit an entry; abook.link entries are thanked first.
                                    --again replaces an earlier send that failed or finished
  release --yes SOURCE:ID           clear an unresolved submission after checking the downloader
  queue [--json] [--watch]          show the download queue
  pause [--json] BACKEND:ID         pause one download
  resume [--json] BACKEND:ID        resume one download
  doctor [--json]                   check configuration and services without changing them
  setup                             edit the configuration in a guided screen
  migrate-env                       write config.toml from a .env (requires --env-file)

Exit status: 0 success, 1 failure, 2 usage error.`

// Check is one read-only doctor probe.
type Check struct {
	Name string
	Run  func(context.Context) error
}

type Services struct {
	DB         *store.DB
	Catalog    *catalog.Service
	Dispatcher *downloader.Dispatcher
	Queue      *queue.Service
	Controls   map[string]queue.Controller
	Checks     []Check
	// Config is the redacted configuration shown by doctor.
	Config string
}

type command struct {
	flags  *flag.FlagSet
	json   *bool
	stdout io.Writer
}

func (c command) emit(value any, text func(io.Writer)) error {
	if *c.json {
		return json.NewEncoder(c.stdout).Encode(value)
	}
	text(c.stdout)
	return nil
}

// Run executes one command and returns its exit status.
func Run(ctx context.Context, args []string, svc Services, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	name, rest := args[0], args[1:]
	cmd := command{flags: flag.NewFlagSet(name, flag.ContinueOnError), stdout: stdout}
	cmd.flags.SetOutput(stderr)
	cmd.json = cmd.flags.Bool("json", false, "print JSON")
	yes := cmd.flags.Bool("yes", false, "confirm the action")
	again := cmd.flags.Bool("again", false, "send an entry that was already sent")
	watch := cmd.flags.Bool("watch", false, "keep refreshing")
	if err := cmd.flags.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	argument := strings.TrimSpace(strings.Join(cmd.flags.Args(), " "))
	needs := func(want bool) bool { return (argument != "") == want }

	var err error
	switch {
	case name == "search" && needs(true):
		err = discover(ctx, cmd, svc, argument, nil, stderr)
	case name == "latest" && needs(true):
		category, ok := catalog.ParseCategory(argument)
		if !ok {
			fmt.Fprintln(stderr, "unknown category")
			return 2
		}
		err = discover(ctx, cmd, svc, "", []catalog.Category{category}, stderr)
	case name == "details" && needs(true):
		err = details(ctx, cmd, svc, argument)
	case name == "download" && needs(true):
		if !*yes {
			fmt.Fprintln(stderr, "download submits to your downloader and may thank the topic on abook.link. Re-run with --yes to confirm.")
			return 2
		}
		err = download(ctx, cmd, svc, argument, *again, stderr)
	case name == "release" && needs(true):
		if !*yes {
			fmt.Fprintln(stderr, "Check that the downloader does not have this job, then re-run with --yes.")
			return 2
		}
		err = release(ctx, svc, argument, stdout)
	case name == "queue" && needs(false):
		err = watchQueue(ctx, cmd, svc, *watch)
	case (name == "pause" || name == "resume") && needs(true):
		err = control(ctx, cmd, svc, name, argument)
	case name == "doctor" && needs(false):
		if !doctor(ctx, cmd, svc) {
			return 1
		}
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func discover(ctx context.Context, cmd command, svc Services, text string, categories []catalog.Category, stderr io.Writer) error {
	result, err := svc.Catalog.Discover(ctx, text, categories, nil)
	for name, status := range result.Sources {
		if status.Error != "" {
			fmt.Fprintf(stderr, "%s unavailable: %s\n", name, status.Error)
		}
	}
	if err != nil && len(result.Entries) == 0 {
		return err
	}
	return cmd.emit(result, func(w io.Writer) {
		if len(result.Entries) == 0 {
			fmt.Fprintln(w, "No entries")
		}
		for _, entry := range result.Entries {
			fmt.Fprintf(w, "%-10s %s  %s%s\n", marker(entry), entry.Key(), entry.Title, facts(entry))
		}
	})
}

func details(ctx context.Context, cmd command, svc Services, key string) error {
	id, ok := catalog.ParseIdentity(key)
	if !ok {
		return errors.New("entry must be SOURCE:ID")
	}
	entry, err := svc.Catalog.Open(ctx, id)
	if err != nil {
		return err
	}
	return cmd.emit(entry, func(w io.Writer) {
		fmt.Fprintf(w, "%s\n%s%s\n", entry.Title, entry.Key(), facts(entry))
		for _, field := range [][2]string{{"Author", entry.Author}, {"Narrator", entry.Narrator}, {"Source", entry.SourceURL}, {"Cover", entry.CoverURL}} {
			if field[1] != "" {
				fmt.Fprintf(w, "%s: %s\n", field[0], field[1])
			}
		}
		if entry.Description != "" {
			fmt.Fprintf(w, "\n%s\n", entry.Description)
		}
	})
}

func download(ctx context.Context, cmd command, svc Services, key string, again bool, stderr io.Writer) error {
	id, ok := catalog.ParseIdentity(key)
	if !ok {
		return errors.New("entry must be SOURCE:ID")
	}
	if svc.Dispatcher == nil {
		return errors.New("no downloader is configured")
	}
	submit := svc.Dispatcher.Submit
	if again {
		submit = svc.Dispatcher.Resubmit
	}
	receipt, err := submit(grab.With(ctx, func(s grab.Step) {
		if s.State != grab.Running {
			fmt.Fprintln(stderr, s.Text)
		}
	}), id)
	if err != nil {
		return err
	}
	return cmd.emit(receipt, func(w io.Writer) {
		if receipt.Already {
			fmt.Fprintf(w, "Already sent to %s (%s) as %s. Add --again to send it again.\n", receipt.Backend, receipt.Category, receipt.RemoteID)
			return
		}
		fmt.Fprintf(w, "Submitted to %s (%s) as %s\n", receipt.Backend, receipt.Category, receipt.RemoteID)
	})
}

func release(ctx context.Context, svc Services, key string, stdout io.Writer) error {
	id, ok := catalog.ParseIdentity(key)
	if !ok {
		return errors.New("entry must be SOURCE:ID")
	}
	lock, err := svc.DB.LockSubmissions(true)
	if errors.Is(err, store.ErrSubmissionInProgress) {
		return errors.New("submission in progress; try release after it finishes")
	}
	if err != nil {
		return errors.New("could not lock submission state")
	}
	defer lock.Close()

	submission, err := svc.DB.Submission(ctx, id)
	if err != nil {
		return errors.New("entry has no submission")
	}
	if submission.RemoteID != "" {
		return errors.New("submission was acknowledged by the downloader and cannot be released")
	}
	if err := svc.DB.Release(ctx, id); err != nil {
		return errors.New("could not release the submission")
	}
	fmt.Fprintln(stdout, "Released. The entry can be downloaded again.")
	return nil
}

func watchQueue(ctx context.Context, cmd command, svc Services, watch bool) error {
	for {
		snapshot := svc.Queue.Refresh(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err := cmd.emit(snapshot, func(w io.Writer) { fmt.Fprintln(w, snapshot.Text()) }); err != nil {
			return errors.New("could not write queue output")
		}
		if !watch {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(queue.PollInterval):
		}
	}
}

func control(ctx context.Context, cmd command, svc Services, action, key string) error {
	backend, remoteID, ok := strings.Cut(key, ":")
	controller := svc.Controls[backend]
	if !ok || remoteID == "" || controller == nil {
		return errors.New("download must be BACKEND:ID with a configured backend")
	}
	run := controller.Pause
	if action == "resume" {
		run = controller.Resume
	}
	if err := run(ctx, remoteID); err != nil {
		return err
	}
	result := map[string]string{"backend": backend, "id": remoteID, "action": action}
	return cmd.emit(result, func(w io.Writer) { fmt.Fprintf(w, "%s: %s %s\n", action, backend, remoteID) })
}

type checkResult struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func doctor(ctx context.Context, cmd command, svc Services) bool {
	results := []checkResult{}
	healthy := true
	for _, check := range svc.Checks {
		result := checkResult{Name: check.Name, OK: true}
		// Clients return fixed diagnostics, so errors carry no URLs or secrets.
		if err := check.Run(ctx); err != nil {
			result.OK, result.Error, healthy = false, err.Error(), false
		}
		results = append(results, result)
	}
	var pending []store.PendingDownload
	if svc.DB != nil {
		pending, _ = svc.DB.PendingDownloads(ctx)
	}
	report := struct {
		Checks  []checkResult           `json:"checks"`
		Pending []store.PendingDownload `json:"unresolved_submissions"`
	}{results, pending}
	err := cmd.emit(report, func(w io.Writer) {
		fmt.Fprintln(w, svc.Config)
		for _, result := range results {
			status := "ok"
			if !result.OK {
				status = "FAILED: " + result.Error
			}
			fmt.Fprintf(w, "%-16s %s\n", result.Name, status)
		}
		for _, p := range pending {
			fmt.Fprintf(w, "Unresolved submission %s on %s since %s. Check the downloader, then run: yorkie release --yes %s\n", p.Key(), p.Backend, p.ReservedAt.Format(time.DateTime), p.Key())
		}
	})
	return healthy && err == nil
}

func marker(e catalog.Entry) string {
	switch {
	case e.DownloadedAt != nil:
		return "downloaded"
	case e.IsNew():
		return "new"
	default:
		return "seen"
	}
}

func facts(e catalog.Entry) string {
	var parts []string
	if e.Format != "" {
		parts = append(parts, e.Format)
	}
	if e.SizeBytes > 0 {
		parts = append(parts, fmt.Sprintf("%.0f MiB", float64(e.SizeBytes)/(1<<20)))
	}
	if e.PublishedAt != nil {
		parts = append(parts, e.PublishedAt.Format(time.DateOnly))
	}
	if len(parts) == 0 {
		return ""
	}
	return "  (" + strings.Join(parts, ", ") + ")"
}
