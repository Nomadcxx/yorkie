package artifact

import (
	"strings"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/catalog"
)

const (
	TorrentLimit int64 = 16 << 20
	NZBLimit     int64 = 32 << 20
)

type Artifact struct {
	Kind     catalog.Kind
	Filename string
	Bytes    []byte
	InfoHash string
	// Password unlocks an NZB's archives. It is passed to the downloader only.
	Password string
}

// JobName makes a downloader job name from title, or fallback when nothing
// usable remains. SABnzbd names the final folder after it.
func JobName(title, fallback string) string {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, title)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	if name == "" {
		return fallback
	}
	return name
}
