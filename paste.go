package main

import (
	"strings"
	"unicode"
)

// Terminal pastes (tea.PasteMsg).
//
// deckhand turns on win32-input-mode in Windows Terminal and WezTerm, and
// in that mode Bubble Tea's reader turns the CR and the LF of a line break
// into a line break each. So a paste with CRLF line ends (WezTerm's, on
// Windows) arrives with a blank line after every line, and a real blank
// line can't be told from one of those. A terminal pastes the clipboard,
// so when the clipboard has the same text but for that, its text is used.

// clipboardPasteText is the clipboard's text when a terminal paste is the
// clipboard but for its line breaks (pasteSameLines), with ok true. A paste
// without line breaks can't have been changed, so the clipboard isn't read
// for it.
func clipboardPasteText(text string) (clip string, ok bool) {
	if !strings.ContainsAny(text, "\r\n") {
		return "", false
	}
	clip, err := padClipboardRead()
	if err != nil || clip == "" || !pasteSameLines(clip, text) {
		return "", false
	}
	return clip, true
}

// pasteSameLines reports whether two texts are the same but for their line
// breaks being counted the way Bubble Tea's reader counts them in
// win32-input-mode: each CR and each LF a line break of its own. Control
// characters other than tabs don't count.
func pasteSameLines(a, b string) bool {
	norm := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r == '\r':
				return '\n'
			case r == '\n' || r == '\t' || !unicode.IsControl(r):
				return r
			}
			return -1
		}, s)
	}
	return norm(a) == norm(b)
}
