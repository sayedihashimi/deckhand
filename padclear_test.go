package main

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// Clearing the pad: sending the whole pad clears it, and ctrl+l clears the
// selection or the whole pad. Each is one undo step, with a placeholder
// saying ctrl+z brings the text back.

var (
	keyCtrlL     = tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl}
	keyCtrlZ     = tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}
	keyCtrlY     = tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl}
	keyCtrlEnter = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl}
)

// runningPad is a model whose one session, api, is running with an
// emulator that records what it's sent, with its pad open and focused.
func runningPad(t *testing.T) (*model, *Session, *scratchPad, *emuInput) {
	t.Helper()
	old := padEnterDelay
	padEnterDelay = 0
	t.Cleanup(func() { padEnterDelay = old })
	m := padModel(t, "api")
	s := m.sessions[0]
	emu := vt.NewSafeEmulator(80, 24)
	s.emu, s.running = emu, true
	in := readEmu(emu)
	m.openPad()
	_, p := m.padFocused()
	return m, s, p, in
}

func padScreen(m *model) string { return ansi.Strip(m.View().Content) }

func TestPadSendClearsAll(t *testing.T) {
	m, _, p, in := runningPad(t)
	padType(m, "one")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	padType(m, "two")
	p.ed.moveTo(2, false) // the cursor comes back here
	before := p.ed.snapshot()
	undos := len(p.ed.undo)

	m.handleKey(keyCtrlEnter)
	in.waitFor(t, "one\rtwo\r")
	if p.ed.Value() != "" || p.note != "sent 2 lines" {
		t.Fatalf("after sending all: text %q, note %q", p.ed.Value(), p.note)
	}
	if len(p.ed.undo) != undos+1 {
		t.Errorf("the clear is %d undo steps, want 1", len(p.ed.undo)-undos)
	}
	scr := padScreen(m)
	if !strings.Contains(scr, padSentPlaceholder) || strings.Contains(scr, "Notes for this session") {
		t.Errorf("no placeholder after the send:\n%s", scr)
	}

	// One ctrl+z brings back exactly what was sent, with the cursor where
	// it was; the placeholder goes. ctrl+y clears it again.
	m.handleKey(keyCtrlZ)
	if p.ed.Value() != "one\ntwo" || p.ed.cur != before.cur || p.ed.anchor != before.anchor {
		t.Fatalf("ctrl+z: %q, cursor %d, anchor %d; want %q, %d, %d", p.ed.Value(), p.ed.cur, p.ed.anchor, "one\ntwo", before.cur, before.anchor)
	}
	if strings.Contains(padScreen(m), "ctrl+z restores") {
		t.Errorf("placeholder after ctrl+z:\n%s", padScreen(m))
	}
	m.handleKey(keyCtrlY)
	if p.ed.Value() != "" {
		t.Errorf("ctrl+y: %q, want it cleared again", p.ed.Value())
	}
	m.handleKey(keyCtrlZ)
	if p.ed.Value() != "one\ntwo" {
		t.Errorf("ctrl+z after ctrl+y: %q", p.ed.Value())
	}

	// Typing after a send ends the placeholder.
	m.handleKey(keyCtrlEnter)
	if p.placeholder() != padSentPlaceholder {
		t.Fatalf("second send: placeholder %q", p.placeholder())
	}
	padType(m, "x")
	if p.placeholder() != "" || strings.Contains(padScreen(m), "ctrl+z restores") {
		t.Errorf("placeholder after typing: %q", p.placeholder())
	}
}

func TestPadSendSelectionKeepsText(t *testing.T) {
	m, _, p, in := runningPad(t)
	padType(m, "one two")
	p.ed.selectRange(0, 3)
	m.handleKey(keyCtrlEnter)
	in.waitFor(t, "one\r")
	if p.ed.Value() != "one two" || p.placeholder() != "" {
		t.Errorf("after sending a selection: %q, placeholder %q", p.ed.Value(), p.placeholder())
	}
}

// Nothing is cleared when nothing is sent: the session has exited, there's
// nothing to send, or SendInput fails.
func TestPadFailedSendKeepsText(t *testing.T) {
	for _, c := range []struct {
		name, text, note string
		setup            func(s *Session)
	}{
		{"exited", "hello", "session has exited · ⏎ resume first", func(s *Session) { s.running = false }},
		{"nothing to send", "  \n\n", "nothing to send", func(*Session) {}},
		{"SendInput fails", "hello", "session has exited · ⏎ resume first", func(s *Session) { s.emu = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, s, p, _ := runningPad(t)
			padType(m, c.text)
			c.setup(s)
			undos, version := len(p.ed.undo), p.ed.version
			m.handleKey(keyCtrlEnter)
			if p.ed.Value() != c.text || p.note != c.note || len(p.ed.undo) != undos || p.ed.version != version {
				t.Errorf("text %q, note %q, %d undo steps, version %d; want %q, %q, %d, %d",
					p.ed.Value(), p.note, len(p.ed.undo), p.ed.version, c.text, c.note, undos, version)
			}
		})
	}
}

func TestPadCtrlL(t *testing.T) {
	m := padModel(t, "api")
	m.openPad()
	_, p := m.padFocused()
	padType(m, "alpha beta")

	// With a selection, only the selection; ctrl+z brings it back selected.
	p.ed.selectRange(0, 6)
	m.handleKey(keyCtrlL)
	if p.ed.Value() != "beta" || p.placeholder() != "" {
		t.Fatalf("ctrl+l on a selection: %q, placeholder %q", p.ed.Value(), p.placeholder())
	}
	m.handleKey(keyCtrlZ)
	if a, b, ok := p.ed.selection(); p.ed.Value() != "alpha beta" || !ok || a != 0 || b != 6 {
		t.Fatalf("ctrl+z: %q, selection %d-%d %v", p.ed.Value(), a, b, ok)
	}
	m.handleKey(keyCtrlY)
	if p.ed.Value() != "beta" {
		t.Errorf("ctrl+y: %q", p.ed.Value())
	}
	m.handleKey(keyCtrlZ)

	// Without one, everything, as one step, with the placeholder.
	p.ed.moveTo(len(p.ed.text), false)
	undos := len(p.ed.undo)
	m.handleKey(keyCtrlL)
	if p.ed.Value() != "" || len(p.ed.undo) != undos+1 {
		t.Fatalf("ctrl+l: %q, %d undo steps", p.ed.Value(), len(p.ed.undo)-undos)
	}
	if scr := padScreen(m); !strings.Contains(scr, padClearedPlaceholder) || strings.Contains(scr, "Notes for this session") {
		t.Errorf("no placeholder after ctrl+l:\n%s", scr)
	}
	m.handleKey(keyCtrlZ)
	if p.ed.Value() != "alpha beta" || p.placeholder() != "" {
		t.Fatalf("ctrl+z: %q, placeholder %q", p.ed.Value(), p.placeholder())
	}
	m.handleKey(keyCtrlY)
	if p.ed.Value() != "" {
		t.Errorf("ctrl+y: %q", p.ed.Value())
	}

	// On an empty pad it does nothing, and adds no undo step.
	undos, version := len(p.ed.undo), p.ed.version
	m.handleKey(keyCtrlL)
	if len(p.ed.undo) != undos || p.ed.version != version {
		t.Errorf("ctrl+l on an empty pad: %d undo steps, version %d → %d", len(p.ed.undo)-undos, version, p.ed.version)
	}

	// A paste ends the placeholder.
	m.handleKey(keyCtrlZ)
	m.handleKey(keyCtrlL)
	if p.placeholder() == "" {
		t.Fatal("no placeholder after ctrl+l")
	}
	m.padPaste("pasted")
	if p.placeholder() != "" || strings.Contains(padScreen(m), "ctrl+z restores") {
		t.Errorf("placeholder after a paste: %q", p.placeholder())
	}

	// Emptied any other way, the pad shows its usual hint.
	m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if scr := padScreen(m); strings.Contains(scr, "ctrl+z restores") || !strings.Contains(scr, "Notes for this session") {
		t.Errorf("deleting the text should show the usual hint:\n%s", scr)
	}
}

// A clear is saved like any other edit: the empty pad's file is removed and
// ✎ leaves the row; ctrl+z saves the text again. After a restart the pad
// is empty with its usual hint, as ctrl+z can't restore anything.
func TestPadClearSaves(t *testing.T) {
	for _, viaSend := range []bool{false, true} {
		m, s, _, _ := runningPad(t)
		path := padPath(s.ID)
		tick := func() { m.padTick(time.Now().Add(padSaveDelay)) }
		padType(m, "draft")
		tick()
		if data, err := os.ReadFile(path); err != nil || string(data) != "draft" {
			t.Fatalf("saved: %q, %v", data, err)
		}
		if viaSend {
			m.handleKey(keyCtrlEnter)
		} else {
			m.handleKey(keyCtrlL)
		}
		tick()
		if _, err := os.Stat(path); err == nil || m.padMark(s, "1m") != "" {
			t.Errorf("send %v: the cleared pad's file is still there, or ✎ shows (%q)", viaSend, m.padMark(s, "1m"))
		}
		m.handleKey(keyCtrlZ)
		tick()
		if data, err := os.ReadFile(path); err != nil || string(data) != "draft" || m.padMark(s, "1m") == "" {
			t.Errorf("send %v: after ctrl+z: %q, %v", viaSend, data, err)
		}

		// Cleared again, then a restart.
		m.handleKey(keyCtrlL)
		m.quit()
		m2 := testModel("api")
		m2.width, m2.height = 120, 32
		m2.openPad()
		_, p2 := m2.padFocused()
		if p2.ed.Value() != "" || p2.placeholder() != "" {
			t.Errorf("send %v: after a restart: %q, placeholder %q", viaSend, p2.ed.Value(), p2.placeholder())
		}
		if scr := padScreen(m2); strings.Contains(scr, "ctrl+z restores") || !strings.Contains(scr, "Notes for this session") {
			t.Errorf("send %v: placeholder after a restart:\n%s", viaSend, scr)
		}
	}
}

// ctrl+l is the pad's only while it has focus: in the terminal it goes to
// the agent, and the pad keeps its text.
func TestPadCtrlLInTerminalReachesAgent(t *testing.T) {
	m, s, p, in := runningPad(t)
	padType(m, "keep me")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.focus != focusTerminal || !s.PadOpen {
		t.Fatalf("esc: focus %v, open %v", m.focus, s.PadOpen)
	}
	m.handleKey(keyCtrlL)
	in.waitFor(t, "\x0c")
	if p.ed.Value() != "keep me" {
		t.Errorf("ctrl+l in the terminal changed the pad: %q", p.ed.Value())
	}
}
