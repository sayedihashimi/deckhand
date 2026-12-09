package main

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// copyClipboard replaces the clipboard with a recorder: what was last
// written, and how many writes there were. Writes fail with err.
type copyClipboard struct {
	text   string
	writes int
	err    error
}

func fakeCopyClipboard(t *testing.T) *copyClipboard {
	t.Helper()
	c := &copyClipboard{}
	oldW, oldR, oldCRLF := padClipboardWrite, padClipboardRead, padCopyCRLF
	padClipboardWrite = func(s string) error {
		c.writes++
		if c.err != nil {
			return c.err
		}
		c.text = s
		return nil
	}
	padClipboardRead = func() (string, error) { return c.text, nil }
	padCopyCRLF = false
	t.Cleanup(func() { padClipboardWrite, padClipboardRead, padCopyCRLF = oldW, oldR, oldCRLF })
	return c
}

// setCopyOnSelect sets [pad] copy_on_select for one test.
func setCopyOnSelect(t *testing.T, on bool) {
	t.Helper()
	old := padOpts
	padOpts.copyOnSelect = on
	t.Cleanup(func() { padOpts = old })
}

// copyPad is a model with the first session's pad open and focused,
// holding text, and the screen cell of the pad's first text column.
func copyPad(t *testing.T, text string) (m *model, p *scratchPad, x0, y int) {
	t.Helper()
	m = padModel(t, "api")
	s := m.sessions[0]
	m.setPadOpen(s, true)
	m.focus = focusSidebar
	p = m.pad(s)
	p.ed = newPadEditor(text)
	x0, y = padAt(m, 0, 0)
	return m, p, x0, y
}

func padDrag(m *model, x0, y, from, to int) {
	m.handleMouse(tea.MouseClickMsg{X: x0 + from, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseMotionMsg{X: x0 + to, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: x0 + to, Y: y, Button: tea.MouseLeft})
}

func padDoubleClickAt(m *model, x0, y, at int) {
	m.handleMouse(tea.MouseClickMsg{X: x0 + at, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: x0 + at, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseClickMsg{X: x0 + at, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: x0 + at, Y: y, Button: tea.MouseLeft})
}

// A mouse selection is copied when it ends: the release after a drag, and
// a double click on a word. A plain click copies nothing. The footer says
// how much was copied.
func TestPadCopyOnSelect(t *testing.T) {
	clip := fakeCopyClipboard(t)
	setCopyOnSelect(t, true)
	m, p, x0, y := copyPad(t, "ask about retries")

	// A plain click: no selection, nothing written.
	m.handleMouse(tea.MouseClickMsg{X: x0 + 2, Y: y, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: x0 + 2, Y: y, Button: tea.MouseLeft})
	if clip.writes != 0 || p.note != "" {
		t.Fatalf("a click wrote the clipboard %d times, note %q", clip.writes, p.note)
	}

	// Mid-drag, nothing is copied yet; the release copies.
	m.handleMouse(tea.MouseClickMsg{X: x0 + 4, Y: y + 0, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseMotionMsg{X: x0 + 9, Y: y, Button: tea.MouseLeft})
	if clip.writes != 0 {
		t.Fatalf("copied before the release: %q", clip.text)
	}
	m.handleMouse(tea.MouseReleaseMsg{X: x0 + 9, Y: y, Button: tea.MouseLeft})
	if clip.text != "about" || clip.writes != 1 {
		t.Fatalf("drag: clipboard %q after %d writes", clip.text, clip.writes)
	}
	if p.note != "Copied 5 chars" || p.noteErr {
		t.Errorf("drag note: %q (error %v)", p.note, p.noteErr)
	}
	if f := m.padFooter(120); !strings.Contains(f, "Copied 5 chars") {
		t.Errorf("the footer doesn't say it copied: %q", f)
	}

	// A double click copies the word, once.
	padDoubleClickAt(m, x0, y, 12)
	if clip.text != "retries" || clip.writes != 2 {
		t.Fatalf("double click: clipboard %q after %d writes", clip.text, clip.writes)
	}
	if p.note != "Copied 7 chars" {
		t.Errorf("double click note: %q", p.note)
	}

	// A one-character drag says char, not chars.
	padDrag(m, x0, y, 0, 1)
	if clip.text != "a" || p.note != "Copied 1 char" {
		t.Errorf("one character: clipboard %q, note %q", clip.text, p.note)
	}
}

// With copy_on_select = false, a mouse selection waits for ctrl+c.
func TestPadCopyOnSelectOff(t *testing.T) {
	clip := fakeCopyClipboard(t)
	setCopyOnSelect(t, false)
	m, p, x0, y := copyPad(t, "ask about retries")

	padDrag(m, x0, y, 4, 9)
	padDoubleClickAt(m, x0, y, 12)
	if clip.writes != 0 || p.note != "" {
		t.Fatalf("copied with copy_on_select off: %q, note %q", clip.text, p.note)
	}
	if got := p.ed.selectedText(); got != "retries" {
		t.Fatalf("the double click still selects: %q", got)
	}
	m.handleKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if clip.text != "retries" || p.note != "Copied 7 chars" {
		t.Errorf("ctrl+c: clipboard %q, note %q", clip.text, p.note)
	}
}

// The copy and cut keys copy the selection and say so; a keyboard
// selection isn't copied until one of them is pressed. Without a selection
// they leave the clipboard alone.
func TestPadCopyKeys(t *testing.T) {
	setCopyOnSelect(t, true)
	for _, c := range []struct {
		key  tea.KeyPressMsg
		cut  bool
		name string
	}{
		{tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, false, "ctrl+c"},
		{tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModCtrl}, false, "ctrl+insert"},
		{tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}, true, "ctrl+x"},
		{tea.KeyPressMsg{Code: tea.KeyDelete, Mod: tea.ModShift}, true, "shift+delete"},
	} {
		t.Run(c.name, func(t *testing.T) {
			clip := fakeCopyClipboard(t)
			m := padModel(t, "api")
			m.openPad()
			padType(m, "one two")
			_, p := m.padFocused()

			m.handleKey(c.key) // nothing selected
			if clip.writes != 0 || p.ed.Value() != "one two" {
				t.Fatalf("without a selection: %d writes, text %q", clip.writes, p.ed.Value())
			}
			for range 3 {
				m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
			}
			if clip.writes != 0 {
				t.Fatalf("a keyboard selection was copied: %q", clip.text)
			}
			m.handleKey(c.key)
			if clip.text != "two" || p.note != "Copied 3 chars" || p.noteErr {
				t.Fatalf("clipboard %q, note %q", clip.text, p.note)
			}
			want := "one two"
			if c.cut {
				want = "one "
			}
			if got := p.ed.Value(); got != want {
				t.Errorf("text after %s: %q, want %q", c.name, got, want)
			}
		})
	}
	// ctrl+a then ctrl+c copies everything.
	clip := fakeCopyClipboard(t)
	m := padModel(t, "api")
	m.openPad()
	padType(m, "all of it")
	m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if clip.writes != 0 {
		t.Fatalf("ctrl+a copied: %q", clip.text)
	}
	m.handleKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if clip.text != "all of it" {
		t.Errorf("ctrl+a, ctrl+c: %q", clip.text)
	}
}

// When the clipboard can't be written, the footer says so, and a cut keeps
// the text.
func TestPadCopyError(t *testing.T) {
	clip := fakeCopyClipboard(t)
	clip.err = errors.New("Access is denied.")
	setCopyOnSelect(t, true)
	m, p, x0, y := copyPad(t, "ask about retries")

	padDrag(m, x0, y, 4, 9)
	want := "Couldn't copy to the clipboard: Access is denied."
	if p.note != want || !p.noteErr {
		t.Fatalf("drag with a failing clipboard: note %q (error %v)", p.note, p.noteErr)
	}
	if f := m.padFooter(120); !strings.Contains(f, want) {
		t.Errorf("the footer doesn't say the copy failed: %q", f)
	}
	p.note = ""
	m.handleKey(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if p.note != want || p.ed.Value() != "ask about retries" || !p.ed.hasSelection() {
		t.Errorf("ctrl+x with a failing clipboard: note %q, text %q", p.note, p.ed.Value())
	}
}

// On Windows the clipboard gets CRLF line ends, and pasting them back, into
// the pad or into the agent's pane, gives one line break for each, however
// the terminal pastes them.
func TestPadCopyCRLF(t *testing.T) {
	clip := fakeCopyClipboard(t)
	padCopyCRLF = true
	setCopyOnSelect(t, true)
	text := "first\n\nsecond\nthird"
	m := padModel(t, "api")
	m.openPad()
	_, p := m.padFocused()
	p.paste(text)
	m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if want := "first\r\n\r\nsecond\r\nthird"; clip.text != want {
		t.Fatalf("clipboard %q, want %q", clip.text, want)
	}
	if p.note != "Copied 19 chars" {
		t.Errorf("note %q: the count is the pad's characters, one per line break", p.note)
	}

	// ctrl+v when the terminal passes it on.
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	m.handleKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if got := p.ed.Value(); got != text+text {
		t.Errorf("ctrl+v: %q", got)
	}
	// The terminal's own paste, with each CR and LF made a line break of
	// its own by the reader (win32-input-mode).
	p.ed = newPadEditor("")
	m.padPaste(strings.ReplaceAll(clip.text, "\r", "\n"))
	if got := p.ed.Value(); got != text {
		t.Errorf("a terminal paste with doubled line breaks: %q", got)
	}
	// Into the agent's pane: one CR per line end.
	if got, want := terminalPasteText(strings.ReplaceAll(clip.text, "\r", "\n")), "first\r\rsecond\rthird"; got != want {
		t.Errorf("into the agent: %q, want %q", got, want)
	}
	if got := clipboardCopyText("a\nb"); got != "a\r\nb" {
		t.Errorf("clipboardCopyText: %q", got)
	}
	padCopyCRLF = false
	if got := clipboardCopyText("a\nb"); got != "a\nb" {
		t.Errorf("clipboardCopyText without CRLF: %q", got)
	}
}
