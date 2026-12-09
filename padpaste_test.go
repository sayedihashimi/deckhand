package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// fakeClipboard replaces the clipboard with a string, and reads with err.
func fakeClipboard(t *testing.T, text string, err error) {
	t.Helper()
	clip := text
	oldW, oldR := padClipboardWrite, padClipboardRead
	padClipboardWrite = func(s string) error { clip = s; return nil }
	padClipboardRead = func() (string, error) { return clip, err }
	t.Cleanup(func() { padClipboardWrite, padClipboardRead = oldW, oldR })
}

// padAt is the screen cell of the pad's text at (x, y).
func padAt(m *model, x, y int) (int, int) {
	m.View() // lays the pad out
	_, rows := m.padShown()
	return m.mainLeft() + 1 + x, m.height - 1 - rows + 1 + y
}

// The paste keys paste the clipboard at the cursor, in place of the
// selection, as one undo step, with Windows line ends made \n.
func TestPadPasteKeys(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{
		{Code: 'v', Mod: tea.ModCtrl},
		{Code: tea.KeyInsert, Mod: tea.ModShift},
		{Code: 'v', Mod: tea.ModCtrl | tea.ModShift},
	} {
		t.Run(k.String(), func(t *testing.T) {
			fakeClipboard(t, "one\r\ntwo\r\n", nil)
			m := padModel(t, "api")
			m.openPad()
			padType(m, "ask about retries")
			_, p := m.padFocused()
			p.ed.selectRange(4, 9) // "about"
			m.handleKey(k)
			if got := p.ed.Value(); got != "ask one\ntwo\n retries" {
				t.Fatalf("pasted: %q", got)
			}
			if p.ed.cur != 12 || p.ed.hasSelection() || p.editedAt.IsZero() {
				t.Errorf("after the paste: cursor %d, selection %v, edited %v", p.ed.cur, p.ed.hasSelection(), p.editedAt)
			}
			padType(m, "x")
			m.handleKey(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
			if got := p.ed.Value(); got != "ask one\ntwo\n retries" {
				t.Fatalf("undo the typing after the paste: %q", got)
			}
			m.handleKey(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
			if got := p.ed.Value(); got != "ask about retries" {
				t.Fatalf("one undo should take the paste back: %q", got)
			}
		})
	}
}

// A right-click in the pad pastes at the cursor (not where it's clicked),
// in place of the selection, and focuses the pad. A right-click on the
// terminal still goes to the agent.
func TestPadRightClickPastes(t *testing.T) {
	fakeClipboard(t, "about", nil)
	m := padModel(t, "api")
	s := m.sessions[0]
	emu := vt.NewSafeEmulator(80, 24)
	_, _ = emu.Write([]byte("\x1b[?1000h\x1b[?1006h")) // the agent reports the mouse
	s.emu, s.running = emu, true
	s.mouseModes = map[ansi.Mode]bool{ansi.ModeMouseNormal: true}
	in := readEmu(emu)
	m.setPadOpen(s, true)
	m.focus = focusTerminal
	p := m.pad(s)
	p.ed = newPadEditor("ask retries")
	p.ed.moveTo(4, false)

	x, y := padAt(m, 9, 0)
	m.handleMouse(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	m.handleMouse(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseRight})
	if got := p.ed.Value(); got != "ask aboutretries" || m.focus != focusPad {
		t.Fatalf("right-click: %q, focus %v", got, m.focus)
	}
	p.ed.selectRange(9, 16)
	m.handleMouse(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	if got := p.ed.Value(); got != "ask aboutabout" {
		t.Fatalf("right-click over a selection: %q", got)
	}
	p.ed.Undo()
	if got := p.ed.Value(); got != "ask aboutretries" {
		t.Fatalf("undo: %q", got)
	}

	// On the terminal: the agent's, and the pad is left alone.
	m.handleMouse(tea.MouseClickMsg{X: m.mainLeft() + 3, Y: 4, Button: tea.MouseRight})
	in.waitFor(t, "\x1b[<2;4;4M")
	if got := p.ed.Value(); got != "ask aboutretries" || m.focus != focusTerminal {
		t.Errorf("right-click on the terminal: pad %q, focus %v", got, m.focus)
	}
}

// When the clipboard can't be read, or has no text, the footer says so.
func TestPadPasteClipboardProblems(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"error", errors.New("access denied"), "Couldn't read the clipboard: access denied"},
		{"no text", syscall.Errno(0), "nothing to paste: the clipboard has no text"},
		{"empty", nil, "nothing to paste: the clipboard is empty"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeClipboard(t, "", c.err)
			m := padModel(t, "api")
			m.openPad()
			padType(m, "kept")
			m.handleKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
			_, p := m.padFocused()
			if p.ed.Value() != "kept" || p.note != c.want || !p.noteErr {
				t.Fatalf("text %q, note %q (error %v)", p.ed.Value(), p.note, p.noteErr)
			}
			if f := ansi.Strip(m.padFooter(120)); !strings.Contains(f, c.want) {
				t.Errorf("footer: %q", f)
			}
			// A right-click says the same.
			p.note = ""
			x, y := padAt(m, 0, 0)
			m.handleMouse(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
			if p.note != c.want {
				t.Errorf("right-click: note %q", p.note)
			}
		})
	}
}

// A terminal's paste (tea.PasteMsg) goes into the focused pad as one undo
// step. In win32-input-mode a CRLF line end arrives as two line breaks;
// when the clipboard is that text, its line ends are used.
func TestPadTerminalPaste(t *testing.T) {
	for _, c := range []struct {
		name, clip, paste, want string
	}{
		{"CRLF from the clipboard", "one\r\n\r\ntwo\r\n", "one\n\n\n\ntwo\n\n", "one\n\ntwo\n"},
		{"CR, as Windows Terminal sends", "one\r\n\r\ntwo", "one\n\ntwo", "one\n\ntwo"},
		{"not the clipboard", "other", "one\n\ntwo", "one\n\ntwo"},
		{"CRLF without key records", "", "one\r\ntwo", "one\ntwo"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeClipboard(t, c.clip, nil)
			m := padModel(t, "api")
			m.openPad()
			padType(m, "x")
			m.Update(tea.PasteMsg{Content: c.paste})
			_, p := m.padFocused()
			if got := p.ed.Value(); got != "x"+c.want {
				t.Fatalf("pasted %q, want %q", got, "x"+c.want)
			}
			p.ed.Undo()
			if got := p.ed.Value(); got != "x" {
				t.Errorf("one undo should take the paste back: %q", got)
			}
		})
	}
}

// A paste of thousands of lines, then drawing the pad and typing, is quick.
func TestPadLargePaste(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&b, "line %d of the pasted log, with some words to wrap\r\n", i)
	}
	fakeClipboard(t, b.String(), nil)
	m := padModel(t, "api")
	m.openPad()
	start := time.Now()
	m.handleKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	m.View()
	padType(m, "done")
	m.View()
	m.Update(tea.PasteMsg{Content: strings.ReplaceAll(b.String(), "\r\n", "\n\n")})
	m.View()
	took := time.Since(start)
	_, p := m.padFocused()
	if n := strings.Count(p.ed.Value(), "\n"); n != 10000 {
		t.Fatalf("%d lines", n)
	}
	t.Logf("two 5000-line pastes, typing and drawing took %v", took)
	if took > 500*time.Millisecond {
		t.Errorf("two 5000-line pastes took %v", took)
	}
}

// The footer keeps each key's label as the window narrows: it shortens
// them, then drops hints from the end, never leaving a bare key.
func TestPadFooterLabels(t *testing.T) {
	m := padModel(t, "api")
	m.openPad()
	for _, c := range []struct {
		w    int
		want string
	}{
		{120, " ctrl+enter send · ctrl+l clear · ctrl+z undo · ctrl+o editor · esc terminal · F6 close · F5 list"},
		{73, " ^⏎ send · ^l clear · esc terminal · F6 close · F5 list"},
		{40, " ^⏎ send · ^l clear · esc terminal"},
		{5, " ^⏎ send"},
	} {
		if got := ansi.Strip(m.padFooter(c.w)); got != c.want {
			t.Errorf("width %d: %q, want %q", c.w, got, c.want)
		}
	}
}
