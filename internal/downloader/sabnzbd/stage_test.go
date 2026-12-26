package sabnzbd

import (
	"testing"

	"github.com/Nomadcxx/yorkie/internal/queue"
)

func TestStages(t *testing.T) {
	c := &Client{}
	for status, want := range map[string]string{
		"Verifying": "verifying", "Repairing": "repairing", "Extracting": "unpacking", "Moving": "moving",
		"QuickCheck": "checking", "Running": "running script", "Downloading": "", "Completed": "", "Failed": "",
	} {
		item := c.item(slot{Status: status})
		if item.Stage != want {
			t.Errorf("%s: stage %q, want %q", status, item.Stage, want)
		}
		if want != "" && (item.Complete || item.State == queue.Failed) {
			t.Errorf("%s: state %s, complete %t", status, item.State, item.Complete)
		}
	}
}
