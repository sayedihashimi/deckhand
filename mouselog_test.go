package main

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// The debug line for a click in the list says which row it hit, and the
// click does select that row.
func TestMouseLogListClick(t *testing.T) {
	m := dragModel(t, 32, "A", "B", "C")
	click := tea.MouseClickMsg{X: 5, Y: rowY(2, 0), Button: tea.MouseLeft}
	got, ok := m.mouseLog(click)
	if !ok {
		t.Fatal("a click should be logged")
	}
	for _, want := range []string{"mouse click left", "x=5 y=8", "sidebar=30", "list row=2 line=0 of 3 rows scroll=0", `session "C"`} {
		if !strings.Contains(got, want) {
			t.Errorf("log %q lacks %q", got, want)
		}
	}
	m.handleMouse(click)
	if m.sel != 2 {
		t.Errorf("the click should select C; sel = %d", m.sel)
	}
}

// When something takes the mouse first, the line names it, and the click
// leaves the selection alone.
func TestMouseLogTakenByRename(t *testing.T) {
	m := dragModel(t, 32, "A", "B", "C")
	ti := textinput.New()
	m.rename = &ti
	click := tea.MouseClickMsg{X: 5, Y: rowY(2, 0), Button: tea.MouseLeft}
	got, _ := m.mouseLog(click)
	if !strings.Contains(got, "taken by rename") {
		t.Errorf("log %q should say rename takes it", got)
	}
	m.handleMouse(click)
	if m.sel != 0 {
		t.Errorf("the click shouldn't select; sel = %d", m.sel)
	}
}

// Clicks past the sidebar, releases and the wheel are logged; motion isn't.
func TestMouseLogKinds(t *testing.T) {
	m := dragModel(t, 32, "A")
	if got, _ := m.mouseLog(tea.MouseClickMsg{X: 80, Y: 10, Button: tea.MouseLeft}); !strings.Contains(got, "in main area") {
		t.Errorf("click in the terminal: %q", got)
	}
	if got, _ := m.mouseLog(tea.MouseReleaseMsg{X: 5, Y: 3, Button: tea.MouseLeft}); !strings.HasPrefix(got, "mouse release left") {
		t.Errorf("release: %q", got)
	}
	if got, _ := m.mouseLog(tea.MouseWheelMsg{X: 5, Y: 3, Button: tea.MouseWheelDown}); !strings.HasPrefix(got, "mouse wheel wheeldown") {
		t.Errorf("wheel: %q", got)
	}
	if _, ok := m.mouseLog(tea.MouseMotionMsg{X: 5, Y: 3, Button: tea.MouseLeft}); ok {
		t.Error("motion shouldn't be logged")
	}
	m.listHidden = true
	if got, _ := m.mouseLog(tea.MouseClickMsg{X: 5, Y: 3, Button: tea.MouseLeft}); !strings.Contains(got, "sidebar=0 in main area") {
		t.Errorf("hidden list: %q", got)
	}
}
