package install

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// unixModes reports whether file modes mean anything here: Windows keeps only
// a read-only bit.
var unixModes = runtime.GOOS != "windows"

func TestInstallBinaryIsAtomic(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	if err := os.WriteFile(src, []byte("binary contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "prefix", "bin", "yorkie")
	if err := InstallBinary(src, dest); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if unixModes && info.Mode().Perm() != 0o755 {
		t.Errorf("dest mode = %v, want 0755", info.Mode().Perm())
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "binary contents" {
		t.Fatalf("dest contents = %q, err %v", got, err)
	}
	if dirInfo, err := os.Stat(filepath.Dir(dest)); err != nil || (unixModes && dirInfo.Mode().Perm() != 0o755) {
		t.Errorf("created dest dir mode = %v, err %v; want 0755", dirInfo.Mode().Perm(), err)
	}

	// Reinstalling replaces the file in place.
	if err := os.WriteFile(src, []byte("new contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinary(src, dest); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "new contents" {
		t.Fatalf("dest after reinstall = %q, err %v", got, err)
	}

	// A copy that fails after the temporary file exists (the source is a
	// directory, so the open succeeds and the read fails) leaves the dest
	// untouched and removes its temporary file.
	bad := filepath.Join(dir, "not-a-file")
	if err := os.Mkdir(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinary(bad, dest); err == nil {
		t.Fatal("installing a directory succeeded")
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "new contents" {
		t.Fatalf("a failed install changed the dest to %q, err %v", got, err)
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "yorkie" {
			t.Errorf("failed install left %s behind", entry.Name())
		}
	}

	// A missing source fails before anything is written.
	if err := InstallBinary(filepath.Join(dir, "missing"), dest); err == nil {
		t.Fatal("installing a missing source succeeded")
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("dest after a missing source: %v", err)
	}
}

func TestBuildFromSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake go command is a shell script")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "invocations")
	script := filepath.Join(dir, "fake-go")
	body := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" >\"$FAKE_GO_LOG\"\n" +
		"echo \"pwd=$(pwd -P)\" >>\"$FAKE_GO_LOG\"\n" +
		"echo \"cgo=$CGO_ENABLED\" >>\"$FAKE_GO_LOG\"\n" +
		"printf 'compile failed\\n' >&2\n" +
		"exit \"${FAKE_GO_EXIT:-1}\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_GO_LOG", log)
	original := command
	t.Cleanup(func() { command = original })
	command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if name != "go" {
			t.Errorf("build ran %q, want go", name)
		}
		return exec.CommandContext(ctx, script, args...)
	}

	out := filepath.Join(dir, "yorkie")
	err := BuildFromSource(context.Background(), repo, out, "1.2.3")
	if err == nil {
		t.Fatal("a failing build reported success")
	}
	if !strings.Contains(err.Error(), "compile failed") {
		t.Errorf("error lacks the compiler output: %v", err)
	}
	record, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"build", "-buildvcs=false", "-trimpath",
		"-ldflags", "-X main.version=1.2.3", "-o", out, "./cmd/yorkie",
	}
	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(record), "\n"), "\n")
	if len(lines) < len(want)+2 || !slices.Equal(lines[:len(want)], want) {
		t.Errorf("build ran as:\n%s", strings.Join(lines, "\n"))
	} else if lines[len(want)] != "pwd="+realRepo || lines[len(want)+1] != "cgo=0" {
		t.Errorf("build ran in the wrong environment:\n%s", strings.Join(lines, "\n"))
	}

	// The same call succeeds when go does.
	t.Setenv("FAKE_GO_EXIT", "0")
	if err := BuildFromSource(context.Background(), repo, out, "1.2.3"); err != nil {
		t.Errorf("a passing build failed: %v", err)
	}
}

func TestCreateDirs(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config", "yorkie")
	if err := os.MkdirAll(config, 0o755); err != nil { // an existing, loose config dir
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data", "yorkie")
	cache := filepath.Join(dir, "cache", "yorkie")
	if err := CreateDirs(config, data, cache); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		path string
		mode os.FileMode
	}{
		{config, 0o700},
		{data, 0o700},
		{cache, 0o755},
	} {
		info, err := os.Stat(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if unixModes && info.Mode().Perm() != tt.mode {
			t.Errorf("%s mode = %v, want %v", tt.path, info.Mode().Perm(), tt.mode)
		}
	}
}

func TestCreateDirsKeepsTightenedFolders(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config", "yorkie")
	data := filepath.Join(dir, "data", "yorkie")
	cache := filepath.Join(dir, "cache", "yorkie")
	if err := os.MkdirAll(data, 0o700); err != nil { // a folder the user tightened
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := CreateDirs(config, data, cache); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		path string
		mode os.FileMode
	}{
		{config, 0o700}, // created private
		{data, 0o700},   // left as tight as it was
		{cache, 0o750},
	} {
		info, err := os.Stat(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if unixModes && info.Mode().Perm() != tt.mode {
			t.Errorf("%s mode = %v, want %v", tt.path, info.Mode().Perm(), tt.mode)
		}
	}
}

func TestUninstallKeepsWhatIsNotAsked(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "bin", "yorkie")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	folders := map[string]string{}
	for _, name := range []string{"config", "data", "cache"} {
		folder := filepath.Join(dir, name, "yorkie")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(folder, name)
		if err := os.WriteFile(marker, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		folders[name] = folder
	}

	if err := Uninstall(binary, false, false, false, folders["config"], folders["data"], folders["cache"]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(binary); !os.IsNotExist(err) {
		t.Errorf("the binary survived, err %v", err)
	}
	for _, name := range []string{"config", "data", "cache"} {
		if _, err := os.Stat(folders[name]); err != nil {
			t.Errorf("the %s folder did not survive: %v", name, err)
		}
	}

	// A missing binary is fine; the folders asked for go, the rest stays.
	if err := Uninstall(binary, true, false, true, folders["config"], folders["data"], folders["cache"]); err != nil {
		t.Fatalf("removing an absent binary failed: %v", err)
	}
	if _, err := os.Stat(folders["config"]); !os.IsNotExist(err) {
		t.Errorf("the config folder survived, err %v", err)
	}
	if _, err := os.Stat(folders["cache"]); !os.IsNotExist(err) {
		t.Errorf("the cache folder survived, err %v", err)
	}
	if _, err := os.Stat(folders["data"]); err != nil {
		t.Errorf("the data folder did not survive: %v", err)
	}
}

func TestUninstallRefusesUnsafeFolders(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home", "u")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home directory on Windows
	victim := filepath.Join(dir, "home", "keep.txt")
	binary := filepath.Join(dir, "bin", "yorkie")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name                      string
		config, data, cache       string
		rmConfig, rmData, rmCache bool
	}{
		{"empty config path", "", "/d/yorkie", "/c/yorkie", true, false, false},
		{"root as data", "/c/yorkie", "/", "", false, true, false},
		{"home as cache", "/c/yorkie", "/d/yorkie", home, false, false, true},
		{"home with a trailing slash", "", "", home + string(filepath.Separator), false, false, true},
		{"parent through ..", "", "", home + "/..", false, false, true},
		{"parent through .. with a slash", "", "", home + "/../", false, false, true},
		{"relative folder", "yorkie", "", "", true, false, false},
		{"ancestor of home", "", "", filepath.Join(dir, "home"), false, false, true},
		{"absolute but not named yorkie", "", filepath.Join(dir, "bin"), "", false, true, false},
	}
	for _, tt := range tests {
		if err := Uninstall(binary, tt.rmConfig, tt.rmData, tt.rmCache, tt.config, tt.data, tt.cache); err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
		if _, err := os.Stat(home); err != nil {
			t.Fatalf("%s: the home directory is gone: %v", tt.name, err)
		}
		if _, err := os.Stat(victim); err != nil {
			t.Fatalf("%s: a neighbour of the target was deleted: %v", tt.name, err)
		}
		if _, err := os.Stat(binary); err != nil {
			t.Fatalf("%s: the binary was removed by a refused call: %v", tt.name, err)
		}
	}
}

// A refused folder stops the uninstall before anything is touched: the
// binary and the other, valid folder must survive the failed call.
func TestUninstallValidatesBeforeDeletingAnything(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "bin", "yorkie")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(dir, "config", "yorkie")
	if err := os.MkdirAll(good, 0o700); err != nil {
		t.Fatal(err)
	}
	unsafe := filepath.Join(dir, "data")
	if err := os.MkdirAll(unsafe, 0o755); err != nil {
		t.Fatal(err)
	}
	err := Uninstall(binary, true, true, false, good, unsafe, filepath.Join(dir, "cache", "yorkie"))
	if err == nil {
		t.Fatal("the unsafe data folder was accepted")
	}
	if _, statErr := os.Stat(binary); statErr != nil {
		t.Errorf("the binary was removed despite the refusal: %v", statErr)
	}
	if _, statErr := os.Stat(good); statErr != nil {
		t.Errorf("the valid config folder was removed despite the refusal: %v", statErr)
	}
	if _, statErr := os.Stat(unsafe); statErr != nil {
		t.Errorf("the refused folder was removed: %v", statErr)
	}
}
