package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// mouseLog describes a mouse message for the DECKHAND_DEBUG log: what
// arrived, where, and what in deckhand's state decides where it goes. It's
// for reports like #133 (a click in the list that does nothing), to tell a
// click that never arrived from one that arrived and was set aside. Motion
// isn't logged, as a drag sends a lot of it.
func (m *model) mouseLog(msg tea.MouseMsg) (string, bool) {
	var kind string
	switch msg.(type) {
	case tea.MouseClickMsg:
		kind = "click"
	case tea.MouseReleaseMsg:
		kind = "release"
	case tea.MouseWheelMsg:
		kind = "wheel"
	default:
		return "", false
	}
	ms := msg.Mouse()
	sw := m.sidebarWidth()
	if m.listHidden {
		sw = 0
	}
	var b strings.Builder
	fmt.Fprintf(&b, "mouse %s %s x=%d y=%d mod=%d sidebar=%d", kind, ms.Button, ms.X, ms.Y, ms.Mod, sw)
	if blocked := m.mouseTaker(); blocked != "" {
		fmt.Fprintf(&b, " taken by %s", blocked)
		return b.String(), true
	}
	if ms.X >= sw {
		b.WriteString(" in main area")
		return b.String(), true
	}
	rows := m.rows()
	r, line := m.rowAt(rows, ms.Y)
	fmt.Fprintf(&b, " list row=%d line=%d of %d rows scroll=%d", r, line, len(rows), m.scroll)
	if r >= 0 && r < len(rows) {
		row := rows[r]
		switch {
		case row.temp:
			b.WriteString(" (drop target)")
		case row.kind == rowSession:
			fmt.Fprintf(&b, " session %q", m.sessions[row.idx].Name)
		case row.kind == rowHeader:
			fmt.Fprintf(&b, " group %q", row.group)
		}
	}
	return b.String(), true
}

// mouseTaker names what takes a mouse event before the list and the
// terminal get it, in the order handleMouse checks, or "" when nothing does.
func (m *model) mouseTaker() string {
	switch {
	case m.help != nil:
		return "help"
	case m.diff != nil:
		return "diff"
	case m.colorPick != nil:
		return "color picker"
	case m.menu != nil:
		return "menu"
	case m.focus == focusDialog:
		return "dialog"
	case m.focus == focusConfig:
		return "config"
	case m.rename != nil:
		return "rename"
	case m.confirm != nil:
		return "confirm"
	case m.closing != nil:
		return "close prompt"
	case m.filterInput != nil:
		return "filter input"
	case m.assign != nil:
		return "group box"
	case m.folderPick != nil:
		return "folder picker"
	case m.archView != nil:
		return "archive"
	case m.drag != nil:
		return "drag"
	}
	return ""
}
