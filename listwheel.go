package main

// The wheel over the session list scrolls the list and leaves the
// selection alone (#104), like a file list. The selection can scroll out
// of view; the next key in the list, or any change of selection, brings it
// back, because renderSidebar keeps the selection in view again once
// wheelFrom is cleared.

// listSel identifies the selection: a session, or a group header.
type listSel struct {
	onHeader bool
	header   string
	s        *Session
}

// curSel is the current selection.
func (m *model) curSel() listSel {
	if m.onHeader {
		return listSel{onHeader: true, header: m.selHeader}
	}
	if m.sel >= 0 && m.sel < len(m.sessions) {
		return listSel{s: m.sessions[m.sel]}
	}
	return listSel{}
}

// wheelList scrolls the list by delta rows without changing the selection.
func (m *model) wheelList(delta int) {
	rows := m.rows()
	m.scroll = min(max(m.scroll+delta, 0), m.maxRowScroll(rows))
	sel := m.curSel()
	m.wheelFrom = &sel
}

// wheelScrolled reports whether the list keeps the wheel's position
// rather than the selection's: the wheel scrolled it, and the selection
// hasn't changed since.
func (m *model) wheelScrolled() bool {
	if m.wheelFrom != nil && *m.wheelFrom != m.curSel() {
		m.wheelFrom = nil
	}
	return m.wheelFrom != nil
}
