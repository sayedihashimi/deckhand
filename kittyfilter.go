package main

import (
	"os"
	"sync"
)

// Windows Terminal and the kitty keyboard protocol.
//
// Bubble Tea pushes kitty keyboard flags (CSI > 1 u) when it starts, and
// every Bubble Tea app does. Windows Terminal 1.25 supports the protocol and
// prefers it to win32-input-mode: once flags are pushed, it stops sending
// key records and sends a typed letter as plain text. Plain text has no
// modifier state, so a capital from Caps Lock can't be told from
// shift+letter, and in the session list caps+k read as K (end the process).
//
// deckhand reads its keys as win32-input-mode records wherever it turns
// that mode on (see wantKeyRecords), so there it drops the kitty stack
// sequences from Bubble Tea's output: push (CSI > flags u), pop (CSI < n u)
// and set (CSI = flags ; mode u). The terminal then keeps sending records,
// which carry CAPSLOCK_ON and shift (see keyCase and commandKey). Dropping
// the pop too keeps the terminal's stack as deckhand found it. The query
// (CSI ? u) still goes out; the terminal answers with flags 0, which
// deckhand doesn't use. WezTerm ignores the push unless its
// enable_kitty_keyboard option is on, so there nothing changes by default.
//
// The agents' own kitty requests are unaffected: they go to deckhand's
// emulator (keyProtocol), not to the terminal.

// kittyStackFilter drops the kitty stack sequences from a byte stream. Its
// state carries over between calls, because a sequence can be split across
// two writes.
type kittyStackFilter struct {
	pend []byte // a possible kitty stack sequence in progress
}

// Filter appends p, without kitty stack sequences, to dst and returns it.
func (f *kittyStackFilter) Filter(dst, p []byte) []byte {
	for _, b := range p {
		if len(f.pend) == 0 {
			if b == 0x1b {
				f.pend = append(f.pend, b)
			} else {
				dst = append(dst, b)
			}
			continue
		}
		f.pend = append(f.pend, b)
		switch kittyStackMatch(f.pend) {
		case matchFull:
			debugf("output: dropped kitty keyboard sequence %q", f.pend)
			f.pend = f.pend[:0]
		case matchNone:
			if b == 0x1b {
				// Not a kitty sequence, but this ESC may start one.
				dst = append(dst, f.pend[:len(f.pend)-1]...)
				f.pend = append(f.pend[:0], b)
			} else {
				dst = append(dst, f.pend...)
				f.pend = f.pend[:0]
			}
		}
	}
	return dst
}

const (
	matchPartial = iota
	matchFull
	matchNone
)

// kittyStackMatch reports whether s, which starts with ESC, is a whole
// kitty stack sequence, could still become one, or can't.
func kittyStackMatch(s []byte) int {
	if len(s) > 24 {
		return matchNone
	}
	if len(s) < 2 {
		return matchPartial
	}
	if s[1] != '[' {
		return matchNone
	}
	if len(s) < 3 {
		return matchPartial
	}
	intro := s[2]
	if intro != '>' && intro != '<' && intro != '=' {
		return matchNone
	}
	semis := 0
	for i, c := range s[3:] {
		switch {
		case c >= '0' && c <= '9':
		case c == ';' && intro == '=' && semis == 0:
			semis++
		case c == 'u' && i == len(s)-4:
			return matchFull
		default:
			return matchNone
		}
	}
	return matchPartial
}

// kittyFilteredFile is the console's output file with kitty stack
// sequences dropped from what's written to it. It's still a term.File
// (Fd, Read, Close come from the file), so Bubble Tea sets up the console
// and detects colors as it does for os.Stdout.
type kittyFilteredFile struct {
	*os.File
	mu  sync.Mutex
	f   kittyStackFilter
	buf []byte
}

func (o *kittyFilteredFile) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = o.f.Filter(o.buf[:0], p)
	if len(o.buf) > 0 {
		if _, err := o.File.Write(o.buf); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// WriteString keeps io.WriteString from going around Write to the file's
// own WriteString.
func (o *kittyFilteredFile) WriteString(s string) (int, error) {
	return o.Write([]byte(s))
}
