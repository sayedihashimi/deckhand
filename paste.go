package main

import (
	"strings"
	"unicode"
)

// Terminal pastes (tea.PasteMsg), for the scratch pad and the agent's
// terminal pane.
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

// terminalPasteText is the text a terminal paste sends to the agent: the
// paste with one CR for each line end, as a terminal's paste sends it
// without deckhand in between, and as the pad's send does. When the paste is
// the clipboard with its line breaks doubled, the clipboard's text is used
// instead, with its line ends (CRLF, CR or LF) made one CR each and without
// other control characters, so a real blank line survives. Other pastes
// keep their other characters as they came.
//
// A lone LF in a paste is a line break: in win32-input-mode the reader has
// already turned each CR into LF, so Windows Terminal's paste, which sends
// CR alone, arrives with LF.
//
// CR, not LF: through ConPTY a program in VT input mode (Claude) gets either
// as it was sent, but one reading key events (pwsh's PSReadLine) gets CR as
// Enter and LF as ctrl+enter, which inserts a line above, so a pasted
// script would run out of order.
func terminalPasteText(text string) string {
	if clip, ok := clipboardPasteText(text); ok {
		text = cleanPadText(clip)
	}
	return pasteCR(text)
}

// pasteCR makes each line end in text (CRLF, CR or LF) one CR.
func pasteCR(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\r")
	return strings.ReplaceAll(text, "\n", "\r")
}
