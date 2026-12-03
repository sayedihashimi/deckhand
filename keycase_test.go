package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
)

// Control key states in win32-input-mode records.
const (
	recShift    = 0x10 // SHIFT_PRESSED
	recCtrl     = 0x08 // LEFT_CTRL_PRESSED
	recNumLock  = 0x20 // NUMLOCK_ON
	recCapsLock = 0x80 // CAPSLOCK_ON
)

// capsRecords is how a terminal sends text typed with Caps Lock on, as
// win32-input-mode records (CSI Vk;Sc;Uc;Kd;Cs;Rc _), with shift held for
// the letters in shifted. Captured from the real terminals:
//
//   - WezTerm puts the character Windows typed in Uc and leaves Caps Lock
//     out of Cs: caps+l is Uc 'L' with Cs 0, caps+shift+n is Uc 'n' with
//     SHIFT_PRESSED.
//   - Windows Terminal (when it sends records) has CAPSLOCK_ON (and here
//     NUMLOCK_ON) in Cs. The press has the typed character; the release has
//     the character without Caps Lock (Uc 'l' for caps+l).
//
// Shift's own press and release come around a shifted letter.
func capsRecords(wt bool, text, shifted string) string {
	var b strings.Builder
	rec := func(vk int, uc rune, down bool, cs int) {
		kd := 0
		if down {
			kd = 1
		}
		fmt.Fprintf(&b, "\x1b[%d;0;%d;%d;%d;1_", vk, uc, kd, cs)
	}
	lock := 0
	if wt {
		lock = recCapsLock | recNumLock
	}
	for _, r := range text {
		lower := unicode.ToLower(r)
		vk := int(unicode.ToUpper(r))
		shift := strings.ContainsRune(shifted, r)
		typed, released := unicode.ToUpper(r), lower
		cs := lock
		if shift {
			typed, released = lower, unicode.ToUpper(r)
			cs |= recShift
			rec(0x10, 0, true, cs)
		}
		if !wt {
			released = typed
		}
		rec(vk, typed, true, cs)
		rec(vk, released, false, cs)
		if shift {
			rec(0x10, 0, false, lock)
		}
	}
	return b.String()
}

// decodeInput runs terminal input through Bubble Tea's decoder, as the
// program does, and returns the key messages it makes.
func decodeInput(t *testing.T, s string) []tea.Msg {
	t.Helper()
	var d uv.EventDecoder
	var msgs []tea.Msg
	buf := []byte(s)
	for len(buf) > 0 {
		n, ev := d.Decode(buf)
		if n == 0 {
			t.Fatalf("decoder stuck at %q", buf)
		}
		buf = buf[n:]
		switch e := ev.(type) {
		case uv.KeyPressEvent:
			msgs = append(msgs, tea.KeyPressMsg(e))
		case uv.KeyReleaseEvent:
			msgs = append(msgs, tea.KeyReleaseMsg(e))
		default:
			t.Fatalf("unexpected event %T %v", ev, ev)
		}
	}
	return msgs
}

func feedInput(t *testing.T, m *model, input string) {
	t.Helper()
	for _, msg := range decodeInput(t, input) {
		m.Update(msg)
	}
}

func decodeOne(t *testing.T, s string) tea.Key {
	t.Helper()
	msgs := decodeInput(t, s)
	if len(msgs) != 1 {
		t.Fatalf("%q: %d events", s, len(msgs))
	}
	k, ok := msgs[0].(tea.KeyPressMsg)
	if !ok {
		t.Fatalf("%q: %T", s, msgs[0])
	}
	return tea.Key(k)
}

// The key's text and its command name for real terminal input.
func TestKeyCase(t *testing.T) {
	cases := []struct {
		name, in    string
		text, cmd   string
		decodedText string // what Bubble Tea's decoder makes of it
	}{
		{"WezTerm caps+l", "\x1b[76;38;76;1;0;1_", "L", "l", "l"},
		{"WezTerm caps+shift+n", "\x1b[78;49;110;1;16;1_", "n", "N", "N"},
		{"WezTerm shift+l", "\x1b[76;38;76;1;16;1_", "L", "L", "L"},
		{"WezTerm l", "\x1b[76;38;108;1;0;1_", "l", "l", "l"},
		{"WezTerm caps+ä (German layout)", "\x1b[222;40;196;1;0;1_", "Ä", "ä", "ä"},
		{"WT caps+l", "\x1b[76;38;76;1;160;1_", "L", "l", "L"},
		{"WT caps+shift+n", "\x1b[78;49;110;1;176;1_", "n", "N", "N"},
		{"WT caps+1", "\x1b[49;2;49;1;160;1_", "1", "1", "1"},
		{"WT ctrl+l with caps", "\x1b[76;38;12;1;136;1_", "", "ctrl+l", ""},
		// Plain text (no records): Caps Lock can't be told from shift.
		{"plain L", "L", "L", "L", "L"},
		{"plain l", "l", "l", "l", "l"},
		// kitty with Caps Lock reported (CSI 108;65u is caps+l).
		{"kitty caps+l", "\x1b[108;65u", "L", "l", "L"},
		{"kitty caps+shift+l", "\x1b[108;66u", "l", "L", "L"},
		{"kitty shift+l", "\x1b[108;2u", "L", "L", "L"},
	}
	for _, c := range cases {
		k := decodeOne(t, c.in)
		if k.Text != c.decodedText {
			t.Errorf("%s: the decoder now gives %q (was %q); recheck keyCase", c.name, k.Text, c.decodedText)
		}
		fixed := keyCase(k)
		if fixed.Text != c.text {
			t.Errorf("%s: text %q, want %q", c.name, fixed.Text, c.text)
		}
		if got := commandKey(fixed); got != c.cmd {
			t.Errorf("%s: command %q, want %q", c.name, got, c.cmd)
		}
	}
}

// Typing with Caps Lock on reaches the scratch pad in the right case, from
// WezTerm and Windows Terminal records.
func TestCapsLockPad(t *testing.T) {
	for _, wt := range []bool{false, true} {
		m, _, p, _ := runningPad(t)
		feedInput(t, m, capsRecords(wt, "lowerCase", "C"))
		if got := p.ed.Value(); got != "LOWERcASE" {
			t.Errorf("wt=%v: pad has %q, want %q", wt, got, "LOWERcASE")
		}
	}
}

// ... and the agent gets the same characters.
func TestCapsLockAgent(t *testing.T) {
	for _, app := range []string{legacyApp, claudeApp} {
		for _, wt := range []bool{false, true} {
			m := testModel("api")
			s := m.sessions[0]
			emu := vt.NewSafeEmulator(80, 24)
			keys := &keyProtocol{}
			keys.register(emu.Emulator)
			_, _ = emu.Write([]byte(app))
			s.emu, s.keys, s.running = emu, keys, true
			m.focus = focusTerminal
			in := readEmu(emu)
			go feedInput(t, m, capsRecords(wt, "lowerCase", "C"))
			in.waitFor(t, "LOWERcASE")
		}
	}
}

// With Caps Lock on, list keys still go by shift: k moves up and K (end
// the process) needs shift.
func TestCapsLockListKeys(t *testing.T) {
	for _, wt := range []bool{false, true} {
		m := testModel("api", "docs")
		s := m.sessions[1]
		s.running = true
		m.sel = 1
		feedInput(t, m, capsRecords(wt, "k", ""))
		if m.sel != 0 || m.confirm != nil {
			t.Fatalf("wt=%v: caps+k: sel %d, confirm %v; want a move up", wt, m.sel, m.confirm)
		}
		m.sel = 1
		feedInput(t, m, capsRecords(wt, "k", "k"))
		if m.sel != 1 || m.confirm == nil || !strings.Contains(m.confirm.text, "End") {
			t.Fatalf("wt=%v: caps+shift+k: sel %d, confirm %v; want the end prompt", wt, m.sel, m.confirm)
		}
	}
}
