package main

import (
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// Caps Lock and win32-input-mode records (see enableKeyRecords).
//
// A record carries the character Windows typed (Uc) and the modifier state
// (Cs). Bubble Tea's decoder keeps the character as the key's Code but
// rebuilds the Text from the state: upper case with shift or CAPSLOCK_ON,
// lower case without. That's wrong both ways:
//
//   - WezTerm sends Caps Lock's capitals without CAPSLOCK_ON in the state
//     (Uc 'L', Cs 0), so the decoder made them lower case again.
//   - shift+letter with Caps Lock on types lower case (Uc 'l'), and the
//     decoder made it upper case, in WezTerm and in Windows Terminal (when it
//     sends records, Cs has both SHIFT_PRESSED and CAPSLOCK_ON).
//
// keyCase fixes the Text before deckhand uses the key: for a record, the
// letter is the character Windows typed, which already follows Caps Lock,
// shift and the keyboard layout. A key that isn't a record but says Caps
// Lock is on (the kitty protocol can) follows Caps Lock xor shift. Keys
// with ctrl, alt or the windows key are left alone; their Text is empty or
// AltGr's character.
func keyCase(k tea.Key) tea.Key {
	if k.Mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper|uv.ModMeta|uv.ModHyper) != 0 {
		return k
	}
	r, ok := oneLetter(k.Text)
	if !ok {
		return k
	}
	want := r
	switch {
	case k.BaseCode != 0:
		// Only a record sets BaseCode for a key without ctrl or alt (the
		// kitty protocol's base layout key needs flags deckhand doesn't
		// ask for), and its Code is the character Windows typed.
		if unicode.IsLetter(k.Code) && unicode.ToLower(k.Code) == unicode.ToLower(r) {
			want = k.Code
		}
	case k.Mod&uv.ModCapsLock != 0:
		if k.Mod&uv.ModShift == 0 {
			want = unicode.ToUpper(r)
		} else {
			want = unicode.ToLower(r)
		}
	}
	if want != r {
		k.Text = string(want)
	}
	return k
}

// commandKey is the key as a session-list (or help, menu, confirm) command:
// k.String(), except that when Caps Lock may be on, a letter's case follows
// shift alone. So with Caps Lock on, k still moves up and K (end the
// process) still needs shift. That's for a record, or a key that reports
// Caps Lock. Plain text can't tell Caps Lock from shift, so there a capital
// stays the shifted command. Windows Terminal would send plain text after
// Bubble Tea's kitty push, so deckhand keeps it on records
// (kittyStackFilter).
func commandKey(k tea.Key) string {
	if k.Mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper|uv.ModMeta|uv.ModHyper) == 0 &&
		(k.BaseCode != 0 || k.Mod&uv.ModCapsLock != 0) {
		if r, ok := oneLetter(k.Text); ok && unicode.SimpleFold(r) != r {
			if k.Mod&uv.ModShift != 0 {
				return string(unicode.ToUpper(r))
			}
			return string(unicode.ToLower(r))
		}
	}
	return k.String()
}

// oneLetter returns s's rune when s is a single letter.
func oneLetter(s string) (rune, bool) {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 || n != len(s) || !unicode.IsLetter(r) {
		return 0, false
	}
	return r, true
}
