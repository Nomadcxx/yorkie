package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/cli"
)

// TestDownloadAgain drives a repeat send and the step output through the CLI.
func TestDownloadAgain(t *testing.T) {
	w := newWorld(t)
	svc := w.services(t)
	do := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := cli.Run(context.Background(), args, svc, &out, &errs)
		return code, out.String(), errs.String()
	}
	do("latest", "history")
	code, out, errs := do("download", "--yes", "--json", "abooklink:124760")
	var receipt map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &receipt) != nil || receipt["already_sent"] != nil {
		t.Fatalf("first send = %d, %q, %q", code, out, errs)
	}
	if want := "Unlocked on abook.link\nFound on NZBIndex\nSent to SABnzbd\n"; errs != want {
		t.Errorf("steps %q, want %q", errs, want)
	}
	for _, secret := range append([]string{searchCode}, secrets...) {
		if strings.Contains(out+errs, secret) {
			t.Errorf("output holds %q", secret)
		}
	}
	if code, out, _ = do("download", "--yes", "abooklink:124760"); code != 0 || out != "Already sent to sabnzbd (audio) as "+nzoID+". Add --again to send it again.\n" {
		t.Errorf("repeat = %d, %q", code, out)
	}
	if len(w.added) != 1 {
		t.Errorf("uploads %q", w.added)
	}
}
