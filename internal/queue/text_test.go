package queue

import "testing"

func TestTextShowsProgressAndStage(t *testing.T) {
	half, eta := 0.42, int64(240)
	for want, item := range map[string]Item{
		"downloading 42%, 4m00s left [sabnzbd] Book": {State: Downloading, Progress: &half, ETASeconds: &eta},
		"paused 42% [sabnzbd] Book":                  {State: Paused, Progress: &half, ETASeconds: &eta},
		"unpacking [sabnzbd] Book":                   {State: Downloading, Stage: "unpacking"},
		"failed [sabnzbd] Book":                      {State: Failed, Progress: &half},
	} {
		item.Backend, item.Title = "sabnzbd", "Book"
		if got := (Snapshot{Items: []Item{item}}).Text(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
