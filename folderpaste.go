package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Pasting a path into the new-session dialog's folder and repo fields.
//
// Explorer's Copy as path (ctrl+shift+c) copies a path in double quotes,
// and a terminal's paste can end with a line break, so a pasted path is
// cleaned up first (cleanPath). A paste that's a whole path on its own
// (pastedWholePath) replaces what the field holds, such as the start folder
// a temporary window fills in; anything else is inserted at the cursor.

// cleanPath trims spaces and line breaks around a path and strips one pair
// of surrounding double or single quotes.
func cleanPath(s string) string {
	s = strings.TrimSpace(s)
	if n := len(s); n >= 2 && (s[0] == '"' && s[n-1] == '"' || s[0] == '\'' && s[n-1] == '\'') {
		s = strings.TrimSpace(s[1 : n-1])
	}
	return s
}

// pastedWholePath reports whether a cleaned paste is a path that doesn't
// depend on what's already typed: a drive path (C:\...), a UNC path
// (\\server\...), the home folder (~ or ~\...) or a path alias (notes\...).
func pastedWholePath(s string) bool {
	switch {
	case len(s) >= 3 && isDriveLetter(s[0]) && s[1] == ':' && isSep(s[2]):
		return true
	case len(s) >= 3 && isSep(s[0]) && isSep(s[1]):
		return true
	case s == "~" || len(s) >= 2 && s[0] == '~' && isSep(s[1]):
		return true
	}
	return expandAlias(s) != s
}

func isDriveLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// paste puts a terminal paste into the folder field, or the repo field when
// that's the one selected. On the other rows it goes to the folder field,
// as typing does: a text box drops input while it isn't focused.
func (d *newDialog) paste(text string) tea.Cmd {
	var focus tea.Cmd
	if d.field != fieldFolder && d.field != fieldRepo {
		focus = d.setField(fieldFolder)
	}
	p := cleanPath(text)
	if p == "" {
		return focus
	}
	if pastedWholePath(p) {
		d.setInput(p)
		return focus
	}
	in := d.input()
	before := in.Value()
	var cmd tea.Cmd
	*in, cmd = in.Update(tea.PasteMsg{Content: p})
	if in.Value() != before {
		if d.field == fieldRepo {
			d.repoSet = true
		}
		d.hi = -1
		d.err = ""
		d.refresh()
		d.pickBest()
	}
	return tea.Batch(focus, cmd)
}
