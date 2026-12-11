package config

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

// templateTOML is the commented config.toml layout from the specification,
// kept verbatim so the file stays the documentation of every key.
//
//go:embed template.toml
var templateTOML string

// saveTemplate renders a Config over templateTOML. Strings go through quote,
// so secrets carrying TOML metacharacters survive the round trip.
var saveTemplate = template.Must(template.New("config.toml").Funcs(template.FuncMap{
	"quote":   quote,
	"colour":  renderColour,
	"colours": renderColours,
	"ints":    renderInts,
	"key":     renderKey,
	"sorted":  sortedSourceNames,
}).Parse(templateTOML))

// Save writes c to c.Path in the commented schema, creating the directory at
// mode 700. Fields the process environment overrides are written with the
// value the file itself held, so an environment value is never stored. The
// render is staged in a temporary file and renamed over the target, so a
// failure leaves the current file untouched; the file it replaces survives as
// <path>.bak, the one fileError promises. An empty Path uses DefaultPath, as
// Load does. Errors name the path, never a value.
func Save(c *Config) error {
	return save(c, true)
}

func save(c *Config, validateCredentials bool) error {
	p := c.Path
	if p == "" {
		var err error
		if p, err = DefaultPath(); err != nil {
			return err
		}
	}
	// The render is TOML. A config discovered through --env-file names a
	// shell environment, and overwriting it would destroy the variables it
	// holds, so only *.toml targets are accepted.
	if !strings.HasSuffix(filepath.Base(p), ".toml") {
		return fmt.Errorf("%s: not a TOML file: yorkie only writes config files named *.toml", p)
	}
	// The effective configuration is what Load validates, so it is what Save
	// validates too: a file that holds a URL while the environment supplies
	// its key is valid, though the file alone is not.
	c.normalise()
	validate := c.Validate
	if validateCredentials {
		validate = c.ValidateForSave
	}
	if err := validate(); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	// Fields the process environment overrides go to the file with the
	// value the file itself held: an environment secret is for the running
	// session only and must never be written into config.toml. The file
	// copy is normalised on its own, so an override whose file value is
	// empty (an exported YORKIE_COVER_PROTOCOL that an --env-file lacks)
	// is written as its default.
	file := c.forFile()
	file.normalise()
	var out strings.Builder
	if err := saveTemplate.Execute(&out, file); err != nil {
		return fmt.Errorf("%s: render configuration: %w", p, err)
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("%s: create configuration directory: %w", p, err)
	}
	staged, err := writePrivate(dir, filepath.Base(p), []byte(out.String()))
	if err != nil {
		return fmt.Errorf("%s: stage configuration: %w", p, err)
	}
	defer os.Remove(staged)
	switch _, err := os.Lstat(p); {
	case err == nil:
		if err := keepBackup(p); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	case errors.Is(err, os.ErrNotExist): // the first save has nothing to keep
	default:
		return fmt.Errorf("%s: inspect configuration: %w", p, err)
	}
	folder, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("%s: open configuration directory: %w", p, err)
	}
	defer folder.Close()
	if err := os.Rename(staged, p); err != nil {
		return fmt.Errorf("%s: replace configuration: %w", p, err)
	}
	// Windows cannot flush a directory handle; NTFS journals the rename itself.
	if runtime.GOOS != "windows" {
		if err := folder.Sync(); err != nil {
			return fmt.Errorf("%s: sync configuration directory: %w", p, err)
		}
	}
	return nil
}

// keepBackup leaves the file currently at p in p+".bak". The link hands the
// old content to the backup inode before the rename, so the data can never be
// between names; a backup that already exists is replaced by rename, so the
// stored version only changes once the new one is on disk.
func keepBackup(p string) error {
	bak := p + ".bak"
	err := os.Link(p, bak)
	if err == nil {
		return os.Chmod(bak, 0600)
	}
	if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create configuration backup: %w", err)
	}
	previous, err := os.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read previous configuration: %w", err)
	}
	staged, err := writePrivate(filepath.Dir(p), filepath.Base(bak), previous)
	if err != nil {
		return fmt.Errorf("stage configuration backup: %w", err)
	}
	defer os.Remove(staged)
	if err := os.Rename(staged, bak); err != nil {
		return fmt.Errorf("replace configuration backup: %w", err)
	}
	return nil
}

// quote renders s as a TOML basic string: only the backslash, the double
// quote and the control characters need escapes, and \uXXXX covers those the
// language has no short spelling for.
func quote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// renderColour writes a decimal index as an integer and a hex value, or a
// decimal that is not in canonical form, as a quoted string; Load normalises
// an integer to its decimal spelling, so anything else must keep the original.
func renderColour(c Colour) string {
	s := string(c)
	if n, err := strconv.ParseUint(s, 10, 8); err == nil && s == strconv.FormatUint(n, 10) {
		return s
	}
	return quote(s)
}

// renderColours is the [focused, unfocused] pair of a panel border.
func renderColours(cs [2]Colour) string {
	return "[" + renderColour(cs[0]) + ", " + renderColour(cs[1]) + "]"
}

// renderInts is a categories array.
func renderInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// renderKey is a theme.sources table key: bare when every character allows
// it, quoted otherwise, so any name round trips.
func renderKey(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) < 0 {
		return s
	}
	return quote(s)
}

// sortedSourceNames lists the theme's source colours in a stable order.
func sortedSourceNames(m map[string]Colour) []string {
	return slices.Sorted(maps.Keys(m))
}
