package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// wheelModel is ten sessions in a 120×20 window: the list has 17 lines,
// so five sessions fit and the list can scroll to row 5.
func wheelModel() *model {
	m := testModel("s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9")
	m.width, m.height = 120, 20
	return m
}

func (m *model) render() { m.renderSidebar(m.sidebarWidth(), m.height-1) }

func wheel(m *model, b tea.MouseButton, n int) {
	for range n {
		m.handleMouse(tea.MouseWheelMsg{X: 5, Y: 5, Button: b})
		m.render()
	}
}

// The wheel over the list scrolls it a row per notch and leaves the
// selection alone, even once the selection is out of view (#104).
func TestWheelScrollsListNotSelection(t *testing.T) {
	m := wheelModel()
	m.render()
	wheel(m, tea.MouseWheelDown, 3)
	if m.sel != 0 || m.scroll != 3 {
		t.Fatalf("wheel down ×3: sel %d, scroll %d; want 0, 3", m.sel, m.scroll)
	}
	// It stops with the last row at the bottom.
	wheel(m, tea.MouseWheelDown, 10)
	if want := m.maxRowScroll(m.rows()); m.sel != 0 || m.scroll != want || want != 5 {
		t.Fatalf("wheel past the end: sel %d, scroll %d; want 0, 5 (max %d)", m.sel, m.scroll, want)
	}
	wheel(m, tea.MouseWheelUp, 2)
	if m.sel != 0 || m.scroll != 3 {
		t.Fatalf("wheel up ×2: sel %d, scroll %d; want 0, 3", m.sel, m.scroll)
	}
	// A click selects the row under the pointer at the scrolled position.
	m.handleMouse(tea.MouseClickMsg{X: 5, Y: listTop, Button: tea.MouseLeft})
	m.handleMouse(tea.MouseReleaseMsg{X: 5, Y: listTop, Button: tea.MouseLeft})
	m.render()
	if m.sel != 3 || m.scroll != 3 {
		t.Errorf("click at the top: sel %d, scroll %d; want 3, 3", m.sel, m.scroll)
	}
}

// After the wheel scrolled the selection away, ↓ moves from the selection
// and brings it back into view; so does a key that doesn't move it.
func TestWheelThenKeyShowsSelection(t *testing.T) {
	m := wheelModel()
	m.render()
	wheel(m, tea.MouseWheelDown, 5)
	press(m, key("down"))
	m.render()
	if m.sel != 1 || m.scroll != 1 {
		t.Errorf("down after the wheel: sel %d, scroll %d; want 1, 1", m.sel, m.scroll)
	}

	wheel(m, tea.MouseWheelDown, 5)
	press(m, key("up")) // to s0
	press(m, key("up")) // already at the top
	wheel(m, tea.MouseWheelDown, 5)
	press(m, key("up")) // the selection doesn't move, but comes back
	m.render()
	if m.sel != 0 || m.scroll != 0 {
		t.Errorf("up at the top after the wheel: sel %d, scroll %d; want 0, 0", m.sel, m.scroll)
	}
}

// A selection change from elsewhere (a new session, a fork) shows it again.
func TestWheelThenSelectionChange(t *testing.T) {
	m := wheelModel()
	m.render()
	wheel(m, tea.MouseWheelDown, 5)
	m.selectSession(2)
	m.render()
	if m.scroll != 2 {
		t.Errorf("selection changed after the wheel: scroll %d, want 2", m.scroll)
	}
}
