package artifact

import (
	"bytes"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/anacrolix/torrent/metainfo"
)

var errTorrent = errors.New("invalid or oversized BitTorrent v1 metadata")

var ErrUnsupportedTorrentVersion = errors.New("Yorkie supports BitTorrent v1 torrents only")

// ValidateTorrent returns the SHA-1 hash of the original info dictionary.
func ValidateTorrent(data []byte, maxBytes int64) (string, error) {
	if len(data) == 0 || int64(len(data)) > min(maxBytes, TorrentLimit) || data[0] != 'd' {
		return "", errTorrent
	}
	pos := 0
	if !scanBencode(data, &pos, 0) || pos != len(data) {
		return "", errTorrent
	}
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil || len(mi.InfoBytes) == 0 || mi.InfoBytes[0] != 'd' {
		return "", errTorrent
	}
	info, err := mi.UnmarshalInfo()
	if err == nil && info.MetaVersion != 0 {
		return "", ErrUnsupportedTorrentVersion
	}
	if err != nil || info.PieceLength <= 0 || !safeComponent(info.Name) ||
		(info.NameUtf8 != "" && !safeComponent(info.NameUtf8)) || strings.Contains(info.Attr, "l") || len(info.SymlinkPath) != 0 {
		return "", errTorrent
	}
	total := info.Length
	if len(info.Files) > 0 && total != 0 {
		return "", errTorrent
	}
	for _, file := range info.Files {
		if file.Length < 0 || file.Length > math.MaxInt64-total || len(file.Path) == 0 ||
			strings.Contains(file.Attr, "l") || len(file.SymlinkPath) != 0 {
			return "", errTorrent
		}
		for _, path := range [][]string{file.Path, file.PathUtf8} {
			for _, component := range path {
				if !safeComponent(component) {
					return "", errTorrent
				}
			}
		}
		total += file.Length
	}
	if total <= 0 || len(info.Pieces)%20 != 0 || int64(len(info.Pieces)/20) != (total-1)/info.PieceLength+1 {
		return "", errTorrent
	}
	return mi.HashInfoBytes().HexString(), nil
}

func safeComponent(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\:`) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Bound nesting and byte-string lengths before the metadata decoder allocates.
func scanBencode(data []byte, pos *int, depth int) bool {
	if *pos >= len(data) || depth > 64 {
		return false
	}
	switch data[*pos] {
	case 'd', 'l':
		dict := data[*pos] == 'd'
		*pos += 1
		var previous []byte
		for *pos < len(data) && data[*pos] != 'e' {
			if dict {
				key, ok := scanString(data, pos)
				if !ok || previous != nil && bytes.Compare(previous, key) >= 0 {
					return false
				}
				previous = key
			}
			if !scanBencode(data, pos, depth+1) {
				return false
			}
		}
		if *pos == len(data) {
			return false
		}
		*pos += 1
		return true
	case 'i':
		*pos += 1
		end := bytes.IndexByte(data[*pos:min(*pos+21, len(data))], 'e')
		if end < 1 {
			return false
		}
		raw := string(data[*pos : *pos+end])
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || strconv.FormatInt(value, 10) != raw {
			return false
		}
		*pos += end + 1
		return true
	default:
		_, ok := scanString(data, pos)
		return ok
	}
}

func scanString(data []byte, pos *int) ([]byte, bool) {
	start := *pos
	for *pos < len(data) && data[*pos] >= '0' && data[*pos] <= '9' && *pos-start <= 9 {
		*pos += 1
	}
	if *pos == start || *pos == len(data) || data[*pos] != ':' || *pos-start > 1 && data[start] == '0' {
		return nil, false
	}
	size, err := strconv.Atoi(string(data[start:*pos]))
	*pos += 1
	if err != nil || size > len(data)-*pos {
		return nil, false
	}
	value := data[*pos : *pos+size]
	*pos += size
	return value, true
}
