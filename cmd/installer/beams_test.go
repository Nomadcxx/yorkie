package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	terminal "github.com/charmbracelet/x/ansi"
)

func TestBeamsSkipsOnKey(t *testing.T) {
	r := &recorder{}
	d, home := testDirs(t)
	m := newInstaller(happySteps(r, home), options{
		source: ".", dirs: d, version: "dev", noColor: false, seed: 1,
	})
	startModel(t, m)
	if m.beams == nil {
		t.Fatal("a colour welcome at width 80 must start the beams reveal")
	}
	if m.beams.done() {
		t.Fatal("the reveal should start running")
	}
	m.beams.tick()
	mid := m.beams.frame()
	if !strings.Contains(strings.Join(plain(m), "\n"), "Install") {
		t.Fatal("the menu must be visible while the header animates")
	}
	send(t, m, press("j")) // any key skips to the final frame
	if !m.beams.done() {
		t.Error("a key press must finish the reveal")
	}
	if m.beams.frame() == mid {
		t.Error("skipping should reveal the whole header, not freeze a mid frame")
	}
	// The final frame holds every art row and stays put on further ticks.
	if len(strings.Split(m.beams.frame(), "\n")) != len(artRows()) {
		t.Error("the final frame must hold every header row")
	}
	if cmd := send(t, m, tickMsg{}); cmd != nil {
		t.Error("a finished reveal must not reschedule ticks")
	}
}

func TestBeamsStillUnderNoColor(t *testing.T) {
	r := &recorder{}
	d, home := testDirs(t)
	m := newInstaller(happySteps(r, home), options{
		source: ".", dirs: d, version: "dev", noColor: true,
	})
	startModel(t, m)
	if m.beams != nil {
		t.Error("NO_COLOR must not start the beams reveal")
	}
	view := m.View().Content
	if strings.Contains(view, "\x1b[") {
		t.Errorf("a NO_COLOR view emits escape sequences: %q", view)
	}
	if !strings.Contains(view, "Install") {
		t.Errorf("the menu is missing under NO_COLOR:\n%s", strings.Join(plain(m), "\n"))
	}

	// A window narrower than the art shows the wordmark, and the header
	// stays out of the beams colours even when the menu is not.
	narrow := newInstaller(happySteps(&recorder{}, home), options{
		source: ".", dirs: d, version: "dev", noColor: false, seed: 1,
	})
	cmd := narrow.Init()
	msg := cmd()
	send(t, narrow, tea.WindowSizeMsg{Width: 40, Height: 24})
	send(t, narrow, msg)
	if narrow.beams != nil {
		t.Error("a narrow window must not start the beams reveal")
	}
	raw := strings.Split(narrow.View().Content, "\n")
	if strings.Contains(raw[0], "\x1b[") {
		t.Errorf("the narrow header emits escape sequences: %q", raw[0])
	}
	if raw[0] != "yorkie" {
		t.Errorf("below the art width the header is %q, want the wordmark", raw[0])
	}
}

func TestBeamsFinishRevealsTheArt(t *testing.T) {
	b := newBeams(artRows(), 80, 7)
	if b.done() {
		t.Fatal("a fresh reveal starts running")
	}
	// Ticks change the frame until the reveal completes on its own.
	frames := 0
	for !b.done() && frames < 100 {
		b.tick()
		frames++
	}
	if frames >= 100 {
		t.Fatal("the reveal never completes")
	}
	if frames > beamMaxTicks {
		t.Errorf("the reveal took %d ticks, want at most %d", frames, beamMaxTicks)
	}
	want := artRows()
	got := strings.Split(b.frame(), "\n")
	if len(got) != len(want) {
		t.Fatalf("final frame has %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		line := terminal.Strip(got[i])
		if !strings.Contains(line, strings.Trim(want[i], " ")) {
			t.Errorf("row %d of the final frame lost the art: %q", i, line)
		}
	}
	// A skipped reveal lands on the same frame.
	b2 := newBeams(artRows(), 80, 9)
	b2.tick()
	b2.finish()
	if b2.frame() != b.frame() {
		t.Error("finish must land on the final frame")
	}
	if !strings.Contains(b.frame(), "\x1b[38;2;") {
		t.Error("the final frame is not coloured")
	}
}
