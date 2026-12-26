package artifact

import (
	"strings"
	"testing"
)

func TestUTF8NZB(t *testing.T) {
	const body = `<nzb><file subject="Caf` + "\xe9" + `"><segments><segment bytes="1" number="1">a@b</segment></segments></file></nzb>`
	for _, name := range []string{"iso-8859-1", "ISO-8859-1", "us-ascii"} {
		got := UTF8NZB([]byte(`<?xml version="1.0" encoding="` + name + `"?>` + "\n" + body))
		if !strings.HasPrefix(string(got), `<?xml version="1.0" encoding="UTF-8"?>`) || ValidateNZB(got, NZBLimit) != nil || NZBSubjects(got)[0] != "Café" {
			t.Errorf("%s: %q", name, got)
		}
	}
	for _, same := range []string{
		`<?xml version="1.0" encoding="UTF-8"?><nzb>Café</nzb>`, `<?xml version="1.0"?><nzb/>`, `<nzb/>`,
		`<?xml version="1.0" encoding="windows-1252"?><nzb/>`, "",
	} {
		if got := string(UTF8NZB([]byte(same))); got != same {
			t.Errorf("changed %q to %q", same, got)
		}
	}
}
