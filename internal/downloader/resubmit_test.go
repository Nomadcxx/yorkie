package downloader_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/downloader/sabnzbd"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/queue"
	"github.com/Nomadcxx/yorkie/internal/store"
)

var nzbID = catalog.Identity{Source: "abooklink", SourceID: "1"}

func nzbStore(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.UpsertSummary(context.Background(), catalog.Entry{Identity: nzbID, Kind: catalog.KindNZB, Title: "Book"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return db
}

// jobs is a downloader whose one job can be put in any state.
type jobs struct {
	uploads int
	item    queue.Item
	found   bool
	err     error
	addErr  error
}

func (j *jobs) Add(context.Context, artifact.Artifact) (string, error) {
	if j.addErr != nil {
		return "", j.addErr
	}
	j.uploads++
	return fmt.Sprintf("job-%d", j.uploads), nil
}
func (j *jobs) Find(context.Context, string) (queue.Item, bool, error) { return j.item, j.found, j.err }

func nzbTarget(client interface {
	Add(context.Context, artifact.Artifact) (string, error)
}) downloader.Target {
	return downloader.Target{Name: "sabnzbd", Category: "audio", Scope: "local", Client: client}
}

func sab(t *testing.T, endpoint string) *sabnzbd.Client {
	t.Helper()
	c, err := sabnzbd.New(endpoint, "k", "", "", "audio")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestUnreachableDownloaderReleases(t *testing.T) {
	ctx := context.Background()
	dead := httptest.NewServer(nil)
	dead.Close()
	status := func(code int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	for endpoint, want := range map[string]string{
		dead.URL:    "SABnzbd could not be reached; nothing was sent",
		status(401): "SABnzbd refused the login; check it in Settings; nothing was sent",
		status(403): "SABnzbd refused the login; check it in Settings; nothing was sent",
	} {
		db := nzbStore(t)
		_, err := downloader.NewDispatcher(db, downloader.Target{}, nzbTarget(sab(t, endpoint)), &nzbResolver{}).Submit(ctx, nzbID)
		if !errors.Is(err, downloader.ErrRejected) || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
		working := &jobs{}
		if r, err := downloader.NewDispatcher(db, downloader.Target{}, nzbTarget(working), &nzbResolver{}).Submit(ctx, nzbID); err != nil || r.Already || working.uploads != 1 {
			t.Errorf("after recovery: %+v, %v, %d uploads", r, err, working.uploads)
		}
	}
}

func TestLostReplyStaysHeld(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"dropped": func(w http.ResponseWriter, _ *http.Request) {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				conn.Close()
			}
		},
		"500": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
	} {
		s := httptest.NewServer(handler)
		d := downloader.NewDispatcher(nzbStore(t), downloader.Target{}, nzbTarget(sab(t, s.URL)), &nzbResolver{})
		if _, err := d.Submit(context.Background(), nzbID); !errors.Is(err, downloader.ErrPending) {
			t.Errorf("%s: %v", name, err)
		}
		if got, err := d.Status(context.Background(), nzbID); err != nil || got.State != downloader.Held || got.Backend != "sabnzbd" {
			t.Errorf("%s: status %+v, %v", name, got, err)
		}
		s.Close()
	}
}

func TestStatusAndResubmit(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		job    jobs
		state  downloader.SentState
		resend bool
	}{
		"downloading": {jobs{found: true, item: queue.Item{State: queue.Downloading}}, downloader.Active, false},
		"paused":      {jobs{found: true, item: queue.Item{State: queue.Paused}}, downloader.Active, false},
		"failed":      {jobs{found: true, item: queue.Item{State: queue.Failed}}, downloader.FailedJob, true},
		"completed":   {jobs{found: true, item: queue.Item{State: queue.Completed, Complete: true}}, downloader.Finished, true},
		"gone":        {jobs{}, downloader.Gone, true},
	} {
		job := c.job
		d := downloader.NewDispatcher(nzbStore(t), downloader.Target{}, nzbTarget(&job), &nzbResolver{})
		if got, err := d.Status(ctx, nzbID); err != nil || got.State != downloader.NotSent {
			t.Fatalf("%s: before sending %+v, %v", name, got, err)
		}
		if _, err := d.Submit(ctx, nzbID); err != nil {
			t.Fatal(err)
		}
		if r, err := d.Submit(ctx, nzbID); err != nil || !r.Already || job.uploads != 1 {
			t.Errorf("%s: plain repeat %+v, %v", name, r, err)
		}
		if got, err := d.Status(ctx, nzbID); err != nil || got.State != c.state {
			t.Errorf("%s: status %+v, %v", name, got, err)
		}
		r, err := d.Resubmit(ctx, nzbID)
		if c.resend && (err != nil || r.RemoteID != "job-2" || r.Already) {
			t.Errorf("%s: resubmit %+v, %v", name, r, err)
		}
		if !c.resend && (!errors.Is(err, downloader.ErrStillActive) || job.uploads != 1) {
			t.Errorf("%s: resubmit %v, %d uploads", name, err, job.uploads)
		}
	}
}

func TestResubmitWhenDownloaderCannotBeChecked(t *testing.T) {
	ctx, db, job := context.Background(), nzbStore(t), &jobs{}
	d := downloader.NewDispatcher(db, downloader.Target{}, nzbTarget(job), &nzbResolver{})
	if _, err := d.Submit(ctx, nzbID); err != nil {
		t.Fatal(err)
	}
	job.err = errors.New("offline")
	if _, err := d.Status(ctx, nzbID); err == nil {
		t.Error("status hid the failure")
	}
	if _, err := d.Resubmit(ctx, nzbID); err == nil || err.Error() != "could not check SABnzbd; nothing was sent" || job.uploads != 1 {
		t.Errorf("resubmit %v, %d uploads", err, job.uploads)
	}
	// Without a downloader for the entry, its record stays.
	if _, err := downloader.NewDispatcher(db, downloader.Target{}, downloader.Target{}, &nzbResolver{}).Resubmit(ctx, nzbID); err == nil {
		t.Error("resubmitted without a downloader")
	}
	if s, err := db.Submission(ctx, nzbID); err != nil || s.RemoteID != "job-1" {
		t.Errorf("record %+v, %v", s, err)
	}
	// Another SABnzbd cannot answer for the job, so the user decides.
	other := nzbTarget(&jobs{})
	other.Scope = "other"
	if got, err := downloader.NewDispatcher(db, downloader.Target{}, other, &nzbResolver{}).Status(ctx, nzbID); err != nil || got.State != downloader.Elsewhere {
		t.Errorf("elsewhere: %+v, %v", got, err)
	}
}

func TestResubmitHeldWaitsForSendInFlight(t *testing.T) {
	ctx, db, job := context.Background(), nzbStore(t), &jobs{addErr: errors.New("lost reply")}
	d := downloader.NewDispatcher(db, downloader.Target{}, nzbTarget(job), &nzbResolver{})
	if _, err := d.Submit(ctx, nzbID); !errors.Is(err, downloader.ErrPending) {
		t.Fatal(err)
	}
	job.addErr = nil
	sending, err := db.LockSubmissions(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resubmit(ctx, nzbID); err == nil || !strings.Contains(err.Error(), "another download is being sent") || job.uploads != 0 {
		t.Errorf("during a send: %v, %d uploads", err, job.uploads)
	}
	if _, err := db.Submission(ctx, nzbID); err != nil {
		t.Errorf("the held record was cleared: %v", err)
	}
	sending.Close()
	if r, err := d.Resubmit(ctx, nzbID); err != nil || r.RemoteID != "job-1" {
		t.Errorf("after the send: %+v, %v", r, err)
	}
}

func TestSubmitReportsSteps(t *testing.T) {
	for want, c := range map[string]jobs{
		"Sending to SABnzbd…|Sent to SABnzbd":           {},
		"Sending to SABnzbd…|SABnzbd did not accept it": {addErr: downloader.ErrRejected},
		"Sending to SABnzbd…|Unconfirmed by SABnzbd":    {addErr: errors.New("lost")},
	} {
		var steps []string
		ctx := grab.With(context.Background(), func(s grab.Step) { steps = append(steps, s.Text) })
		_, _ = downloader.NewDispatcher(nzbStore(t), downloader.Target{}, nzbTarget(&c), &nzbResolver{}).Submit(ctx, nzbID)
		if !slices.Equal(steps, strings.Split(want, "|")) {
			t.Errorf("steps %q, want %q", steps, want)
		}
	}
}

func TestSABFindSearchesQueueThenHistory(t *testing.T) {
	const id = "SABnzbd_nzo_abc"
	var modes []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		modes = append(modes, q.Get("mode"))
		if q.Get("nzo_ids") != id || q.Get("cat") != "" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		if q.Get("mode") == "queue" {
			fmt.Fprint(w, `{"queue":{"slots":[{"nzo_id":"SABnzbd_nzo_other","status":"Downloading"}]}}`)
			return
		}
		fmt.Fprintf(w, `{"history":{"slots":[{"nzo_id":%q,"category":"moved","status":"Failed"}]}}`, id)
	}))
	defer s.Close()
	item, found, err := sab(t, s.URL).Find(context.Background(), id)
	if err != nil || !found || item.State != queue.Failed || !slices.Equal(modes, []string{"queue", "history"}) {
		t.Fatalf("%+v, %t, %v, %q", item, found, err, modes)
	}
}
