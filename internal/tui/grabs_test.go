package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/grab"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

func job(state string, progress float64) queue.Item {
	eta := int64(240)
	return queue.Item{Backend: "sabnzbd", ID: "job", Title: "Book", State: state, Progress: &progress, ETASeconds: &eta}
}

// grabbing puts one grab in a harness without running a dispatcher.
func grabbing(t *testing.T, width int, g grabJob) *harness {
	h := newHarness(t, width, entry("a", "The Long History of Everything"))
	a := h.app()
	a.grabs = []grabJob{g}
	h.model = a
	return h
}

func TestRetryPromptsByState(t *testing.T) {
	for _, c := range []struct {
		previous downloader.Previous
		err      error
		want     string
		prompt   bool
	}{
		{downloader.Previous{}, nil, `Download "First"`, true},
		{downloader.Previous{State: downloader.Held, Backend: "sabnzbd"}, nil, "could not confirm the last send. Check SABnzbd first", true},
		{downloader.Previous{State: downloader.FailedJob, Backend: "sabnzbd"}, nil, "This failed in SABnzbd", true},
		{downloader.Previous{State: downloader.Finished, Backend: "sabnzbd"}, nil, "SABnzbd already finished this", true},
		{downloader.Previous{State: downloader.Gone, Backend: "sabnzbd"}, nil, "SABnzbd no longer lists this", true},
		{downloader.Previous{State: downloader.Elsewhere, Backend: "sabnzbd"}, nil, "different downloader setup", true},
		{downloader.Previous{State: downloader.Active, Backend: "sabnzbd"}, nil, "Already downloading in SABnzbd", false},
		{downloader.Previous{State: downloader.Held, Backend: "sabnzbd"}, errors.New("offline"), "Could not check SABnzbd; nothing was sent", false},
	} {
		h := newHarness(t, 120, entry("a", "First"))
		h.dispatch.previous, h.dispatch.checkErr = c.previous, c.err
		h.browse(catalog.History, "d")
		if !strings.Contains(h.view(), c.want) || (h.app().results.confirm != nil) != c.prompt {
			t.Errorf("%+v: want %q, prompt %t:\n%s", c.previous, c.want, c.prompt, h.view())
		}
		h.press("y")
		first, again := 0, 0
		if c.prompt && c.previous.State == downloader.NotSent {
			first = 1
		} else if c.prompt {
			again = 1
		}
		if len(h.dispatch.calls) != first || len(h.dispatch.resent) != again {
			t.Errorf("%+v: %d sends, %d resends", c.previous, len(h.dispatch.calls), len(h.dispatch.resent))
		}
	}
}

func TestLateStatusOpensNoPrompt(t *testing.T) {
	h := newHarness(t, 120, entry("a", "First"), entry("b", "Second"))
	h.browse(catalog.History, "down")
	h.send(statusMsg{key: entry("a", "").Key()})
	if h.app().results.confirm != nil {
		t.Fatal("a prompt opened for a row the user had left")
	}
}

func TestGrabLineOnEveryTab(t *testing.T) {
	for _, width := range []int{60, 120} {
		h := grabbing(t, width, grabJob{key: "audiobookbay:a", title: "The Long History of Everything", backend: "sabnzbd", remoteID: "job"})
		h.send(queueMsg{snapshot: queue.Snapshot{Items: []queue.Item{job(queue.Downloading, 0.42)}}})
		for _, key := range []string{"f1", "f2", "f3", "f4", "f5"} {
			h.press(key)
			view := h.view()
			lines := strings.Split(view, "\n")
			if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "↓ The Long") && strings.Contains(l, "42%") }) {
				t.Errorf("%s at %d: no grab line:\n%s", key, width, view)
			}
			if len(lines) != 30 {
				t.Errorf("%s at %d: %d lines", key, width, len(lines))
			}
			for _, l := range lines {
				if cells(l) > width {
					t.Errorf("%s: %d cells in %q", key, cells(l), l)
				}
			}
		}
	}
}

func TestGrabStepsReachDetails(t *testing.T) {
	h := grabbing(t, 120, grabJob{key: "audiobookbay:a", title: "First"})
	for _, s := range []grab.Step{
		{Key: "easynews", Text: "Searching EasyNews…", State: grab.Running},
		{Key: "easynews", Text: "EasyNews: no match", State: grab.Missed},
		{Key: "nzbindex", Text: "Searching NZBIndex…", State: grab.Running},
	} {
		h.model, _ = h.model.Update(grabStepMsg{key: "audiobookbay:a", step: s})
	}
	h.browse(catalog.History)
	view := h.view()
	if !strings.Contains(view, "· EasyNews: no match") || strings.Contains(view, "Searching EasyNews") || strings.Count(view, "Searching NZBIndex…") != 2 {
		t.Fatalf("steps in details and grab line:\n%s", view)
	}
}

func TestGrabFollowsJob(t *testing.T) {
	sent := grabJob{key: "audiobookbay:a", title: "First", backend: "sabnzbd", remoteID: "job"}
	poll := func(h *harness, s queue.Snapshot) { h.model, _ = h.model.Update(queueMsg{snapshot: s}) }

	h := grabbing(t, 120, sent)
	unpacking := job(queue.Downloading, 1)
	unpacking.Stage = "unpacking"
	poll(h, queue.Snapshot{Items: []queue.Item{unpacking}})
	if line := h.app().grabLine(120); !strings.Contains(line, "First  unpacking") {
		t.Errorf("stage: %q", line)
	}
	// An offline downloader is no news, however long it lasts.
	for range maxMisses + 1 {
		poll(h, queue.Snapshot{BackendError: map[string]string{"sabnzbd": "unavailable"}})
	}
	if len(h.app().grabs) != 1 {
		t.Error("lost the grab while SABnzbd was offline")
	}
	done := job(queue.Completed, 1)
	done.Complete = true
	poll(h, queue.Snapshot{Items: []queue.Item{done}})
	if len(h.app().grabs) != 0 || !strings.Contains(h.view(), "Downloaded First") {
		t.Errorf("completion:\n%s", h.view())
	}

	h = grabbing(t, 120, sent)
	failed := job(queue.Failed, 1)
	failed.Error = "Aborted, cannot be completed"
	poll(h, queue.Snapshot{Items: []queue.Item{failed}})
	if line := h.app().grabLine(120); !strings.Contains(line, "✗ First  Aborted, cannot be completed") {
		t.Errorf("failure: %q", line)
	}

	h = grabbing(t, 120, sent)
	for range maxMisses {
		poll(h, queue.Snapshot{})
	}
	if len(h.app().grabs) != 0 {
		t.Error("kept a job its downloader dropped")
	}
}

func TestFailedSendStaysUntilNextGrab(t *testing.T) {
	h := grabbing(t, 120, grabJob{key: "audiobookbay:a", title: "First"})
	h.send(submittedMsg{key: "audiobookbay:a", err: errors.New("SABnzbd could not be reached; nothing was sent")})
	h.press("f4")
	if !strings.Contains(h.view(), "✗ First  SABnzbd could not be reached; nothing was sent") {
		t.Fatalf("failure not kept:\n%s", h.view())
	}
	h.browse(catalog.History, "d", "y")
	if g := h.app().grabs; len(g) != 1 || g[0].err != "" || g[0].remoteID != "hash" {
		t.Fatalf("grabs after resend: %+v", g)
	}
}

func TestQueueRowBarAtEveryWidth(t *testing.T) {
	for _, width := range []int{40, 59, 60, 80, 99, 100, 120} {
		h := newHarness(t, width)
		row := h.app().queueRow(job(queue.Downloading, 0.42), width, false)
		if !strings.Contains(row, "42%") || !strings.Contains(row, "[■") || !strings.Contains(row, "Book") {
			t.Errorf("width %d: %q", width, row)
		}
		if cells(row) > width {
			t.Errorf("width %d: %d cells", width, cells(row))
		}
	}
}
