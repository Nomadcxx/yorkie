package artifact

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var (
	errNZB = errors.New("invalid or oversized NZB document")
	// Accept externally declared NZB DTDs without resolving them. Internal
	// subsets and entity declarations are never accepted.
	nzbDTD = regexp.MustCompile(`^DOCTYPE\s+nzb\s+(?:SYSTEM\s+|PUBLIC\s+(?:"[^"]*"|'[^']*')\s+)(?:"[^"<>\[\]]+"|'[^'<>\[\]]+')\s*$`)
)

// xmlEncoding finds the encoding an XML declaration names.
var xmlEncoding = regexp.MustCompile(`^<\?xml[^>]*\sencoding\s*=\s*["']([A-Za-z0-9._-]+)["']`)

// UTF8NZB rewrites an NZB declared as Latin-1 to UTF-8, because some
// downloaders read nothing else. Any other document is returned unchanged.
func UTF8NZB(data []byte) []byte {
	at := xmlEncoding.FindSubmatchIndex(data)
	if at == nil {
		return data
	}
	text, err := latin1(string(data[at[2]:at[3]]), bytes.NewReader(data[at[3]:]))
	if err != nil {
		return data
	}
	rest, err := io.ReadAll(text)
	if err != nil {
		return data
	}
	return slices.Concat(data[:at[2]], []byte("UTF-8"), rest)
}

func ValidateNZB(data []byte, maxBytes int64) error {
	if len(data) == 0 || int64(len(data)) > min(maxBytes, NZBLimit) {
		return errNZB
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = latin1
	var stack []string
	var root, dtd, declaration bool
	var files, segments int
	var messageID bool
	for {
		token, err := decoder.Token()
		if err == io.EOF && len(stack) == 0 && files > 0 {
			return nil
		}
		if err != nil {
			return errNZB
		}
		switch token := token.(type) {
		case xml.Directive:
			if root || dtd || bytes.ContainsAny(token, "[]") || !nzbDTD.Match(token) {
				return errNZB
			}
			dtd = true
		case xml.ProcInst:
			if root || dtd || declaration || token.Target != "xml" {
				return errNZB
			}
			declaration = true
		case xml.StartElement:
			name := token.Name.Local
			if len(stack) >= 32 || len(stack) == 4 && stack[3] == "segment" {
				return errNZB
			}
			if len(stack) == 0 {
				space := token.Name.Space
				if root || name != "nzb" || (space != "" && space != "http://www.newzbin.com/DTD/2003/nzb" && space != "https://www.newzbin.com/DTD/2003/nzb") {
					return errNZB
				}
				root = true
			} else if name == "file" && len(stack) == 1 {
				segments = 0
			} else if name == "segment" && len(stack) == 3 && stack[1] == "file" && stack[2] == "segments" {
				if !positiveAttrs(token, "bytes", "number") {
					return errNZB
				}
				messageID = false
			}
			stack = append(stack, name)
		case xml.CharData:
			value := strings.TrimSpace(string(token))
			if len(stack) == 0 && value != "" {
				return errNZB
			}
			if len(stack) == 4 && stack[1] == "file" && stack[2] == "segments" && stack[3] == "segment" && value != "" {
				if strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
					return errNZB
				}
				messageID = true
			}
		case xml.EndElement:
			if len(stack) == 2 && stack[1] == "file" {
				if segments == 0 {
					return errNZB
				}
				files++
			} else if len(stack) == 4 && stack[1] == "file" && stack[2] == "segments" && stack[3] == "segment" {
				if !messageID {
					return errNZB
				}
				segments++
			}
			stack = stack[:len(stack)-1]
		}
	}
}

// NZBSubjects lists the file subjects of a validated NZB.
func NZBSubjects(data []byte) []string {
	var doc struct {
		Files []struct {
			Subject string `xml:"subject,attr"`
		} `xml:"file"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = latin1
	if decoder.Decode(&doc) != nil {
		return nil
	}
	subjects := make([]string, len(doc.Files))
	for i, file := range doc.Files {
		subjects[i] = file.Subject
	}
	return subjects
}

// latin1 decodes the ISO-8859-1 declarations some indexers emit. Each byte
// is the Unicode code point of the same value.
func latin1(label string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "iso-8859-1", "latin1", "us-ascii":
	default:
		return nil, errNZB
	}
	raw, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	runes := make([]rune, len(raw))
	for i, b := range raw {
		runes[i] = rune(b)
	}
	return strings.NewReader(string(runes)), nil
}

func positiveAttrs(element xml.StartElement, names ...string) bool {
	for _, name := range names {
		found := false
		for _, attr := range element.Attr {
			if attr.Name.Space == "" && attr.Name.Local == name {
				v, err := strconv.ParseUint(attr.Value, 10, 63)
				if found || err != nil || v == 0 {
					return false
				}
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
