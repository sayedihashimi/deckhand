package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Tests for a pad whose notes can't be written. A save is made to fail by
// putting a file or folder where the notes need to go, which works the same
// on Windows and Linux (no permission changes).

// blockNotesDir puts a file where the notes folder goes, so no notes can be
// written; the returned func removes it.
func blockNotesDir(t *testing.T) func() {
	t.Helper()
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notesDir(), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(notesDir()); err != nil {
			t.Fatal(err)
		}
	}
}

// blockPadTmp puts a folder at a pad's temporary file, so writing it fails
// while the notes folder and the notes file are fine.
func blockPadTmp(t *testing.T, id string) func() {
	t.Helper()
	tmp := padPath(id) + ".tmp"
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(tmp); err != nil {
			t.Fatal(err)
		}
	}
}

func runeKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func readNote(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// A failed autosave leaves the pad unsaved with an error note. It isn't
// retried within padSaveDelay, and once the path is free a later tick saves
// it without more typing, and the note clears.
func TestPadAutosaveRecovers(t *testing.T) {
	m := padModel(t, "s1")
	unblock := blockNotesDir(t)
	m.openPad()
	padType(m, "draft")
	_, p := m.padFocused()
	m.padTick(p.editedAt.Add(padSaveDelay))
	if p.ed.version == p.saved || p.saveErr == nil {
		t.Fatal("a failed save counts as saved")
	}
	if !p.noteErr || !strings.Contains(p.note, "Couldn't save the notes") {
		t.Fatalf("note: %q (error %v)", p.note, p.noteErr)
	}
	unblock()
	failed := p.failedAt
	m.padTick(failed.Add(padSaveDelay / 2))
	if _, err := os.Stat(padPath("s1")); err == nil {
		t.Fatal("retried within padSaveDelay of the failure")
	}
	m.padTick(failed.Add(padSaveDelay))
	if got := readNote(t, padPath("s1")); got != "draft" {
		t.Fatalf("after the retry: %q", got)
	}
	if p.ed.version != p.saved || p.saveErr != nil {
		t.Error("still unsaved after the retry")
	}
	if p.note != "" {
		t.Errorf("the error note is still there: %q", p.note)
	}
}

// While the failure persists, ticks within padSaveDelay don't try again;
// leaving the pad (an explicit save) does.
func TestPadAutosaveThrottle(t *testing.T) {
	m := padModel(t, "s1")
	blockNotesDir(t)
	m.openPad()
	padType(m, "draft")
	_, p := m.padFocused()
	m.padTick(p.editedAt.Add(padSaveDelay))
	if p.saveErr == nil {
		t.Fatal("the save didn't fail")
	}
	// Each try sets failedAt to the time.Now() of the failure; move the
	// failure an hour back, so a new try shows as a changed failedAt.
	first := time.Now().Add(-time.Hour)
	p.failedAt = first
	m.focus = focusSidebar // so the ticks don't wait for typing to stop
	for d := 50 * time.Millisecond; d < padSaveDelay; d += 50 * time.Millisecond {
		m.padTick(first.Add(d))
		if !p.failedAt.Equal(first) {
			t.Fatalf("retried %v after the failure", d)
		}
	}
	m.padTick(first.Add(padSaveDelay))
	if p.failedAt.Equal(first) {
		t.Error("no retry after padSaveDelay")
	}
	p.failedAt = first
	m.focus = focusPad
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5}) // back to the list: saves now
	if p.failedAt.Equal(first) {
		t.Error("leaving the pad waited for the throttle")
	}
}

// A failed write leaves the old notes as they were, and a failed rename
// leaves no temporary file.
func TestPadFailedReplacement(t *testing.T) {
	m := padModel(t, "s1")
	m.openPad()
	padType(m, "old")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	if got := readNote(t, padPath("s1")); got != "old" {
		t.Fatalf("first save: %q", got)
	}
	blockPadTmp(t, "s1")
	m.handleKey(runeKey('e'))
	padType(m, " new")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	if got := readNote(t, padPath("s1")); got != "old" {
		t.Errorf("a failed write changed the notes: %q", got)
	}

	// The rename fails: a folder is where the notes file goes.
	if err := writePadFile("s2", "x", false); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(padPath("s2"))
	if err := os.MkdirAll(filepath.Join(padPath("s2"), "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePadFile("s2", "text", false); err == nil {
		t.Fatal("the rename should fail")
	}
	if _, err := os.Stat(padPath("s2") + ".tmp"); err == nil {
		t.Error("the temporary file is left behind")
	}
}

// ctrl+o after a failed save shows the error and doesn't start the editor
// or watch the file. Once the save works, it saves and opens.
func TestPadOpenEditorNeedsSave(t *testing.T) {
	m := padModel(t, "s1")
	var ran []string
	oldStart := openStart
	openStart = func(prog string, args []string, dir string) error {
		ran = append([]string{prog}, args...)
		return nil
	}
	t.Cleanup(func() { openStart = oldStart })
	oldOpen := openSettings
	openSettings = openConfig{Editor: `myedit.exe "{dir}"`}
	t.Cleanup(func() { openSettings = oldOpen })

	unblock := blockNotesDir(t)
	m.openPad()
	padType(m, "draft")
	_, p := m.padFocused()
	m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if ran != nil || p.watch {
		t.Fatalf("started %q, watch %v after a failed save", ran, p.watch)
	}
	if !p.noteErr || !strings.Contains(p.note, "Couldn't save the notes") {
		t.Errorf("note: %q (error %v)", p.note, p.noteErr)
	}
	unblock()
	m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if strings.Join(ran, " ") != "myedit.exe "+padPath("s1") || !p.watch {
		t.Fatalf("after recovery: ran %q, watch %v", ran, p.watch)
	}
	if got := readNote(t, padPath("s1")); got != "draft" {
		t.Errorf("not saved before opening: %q", got)
	}
}

// removeX presses x and answers with answer (enter, or D).
func removeX(m *model, answer tea.KeyPressMsg) {
	m.handleKey(runeKey('x'))
	m.handleKey(answer)
}

var pressEnter = tea.KeyPressMsg{Code: tea.KeyEnter}

func archiveEntries(t *testing.T) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(notesDir(), "archive"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// x when the notes can't be saved keeps the session, its pad and the text,
// and archives nothing. Once they can be, x archives the new text.
func TestPadRemoveSaveFails(t *testing.T) {
	m := padModel(t, "s1", "s2")
	s := m.sessions[0]
	m.openPad()
	padType(m, "original")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	unblock := blockPadTmp(t, "s1")
	m.handleKey(runeKey('e'))
	padType(m, " updated")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	removeX(m, pressEnter)
	if len(m.sessions) != 2 || m.sessions[0] != s {
		t.Fatalf("the session was removed: %d left", len(m.sessions))
	}
	if !strings.Contains(m.flash, "Couldn't save the notes, so the session wasn't removed") {
		t.Errorf("flash: %q", m.flash)
	}
	if got := m.pad(s).ed.Value(); got != "original updated" {
		t.Errorf("the pad: %q", got)
	}
	if got := archiveEntries(t); len(got) > 0 {
		t.Errorf("archived %v", got)
	}
	unblock()
	removeX(m, pressEnter)
	if len(m.sessions) != 1 {
		t.Fatalf("after recovery: %d sessions", len(m.sessions))
	}
	if got := readNote(t, filepath.Join(notesDir(), "archive", "s1 s1.md")); got != "original updated" {
		t.Errorf("archived %q", got)
	}
	if _, ok := m.padStore().pads["s1"]; ok {
		t.Error("the pad wasn't forgotten")
	}
}

// Notes that were never saved: x with a failed save keeps the session too.
func TestPadRemoveUnsavedNotesSaveFails(t *testing.T) {
	m := padModel(t, "s1", "s2")
	blockNotesDir(t)
	m.openPad()
	padType(m, "never saved")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	removeX(m, pressEnter)
	if len(m.sessions) != 2 || !strings.Contains(m.flash, "Couldn't save the notes") {
		t.Errorf("%d sessions, flash %q", len(m.sessions), m.flash)
	}
}

// When the archive folder can't be made, or the notes can't be moved into
// it, x keeps the session and its notes file, and says why.
func TestPadRemoveArchiveFails(t *testing.T) {
	for _, c := range []struct {
		name  string
		block func(t *testing.T)
	}{
		{"archive folder", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(notesDir(), "archive"), []byte("in the way"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"rename", func(t *testing.T) {
			if err := os.MkdirAll(filepath.Join(notesDir(), "archive", "s1 s1.md", "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := padModel(t, "s1", "s2")
			m.openPad()
			padType(m, "keep me")
			m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
			c.block(t)
			removeX(m, pressEnter)
			if len(m.sessions) != 2 {
				t.Fatalf("the session was removed")
			}
			if !strings.Contains(m.flash, "Couldn't archive the notes, so the session wasn't removed") {
				t.Errorf("flash: %q", m.flash)
			}
			if got := readNote(t, padPath("s1")); got != "keep me" {
				t.Errorf("the notes file: %q", got)
			}
			if _, ok := m.padStore().pads["s1"]; !ok {
				t.Error("the pad was forgotten")
			}
		})
	}
}

// When D can't delete the notes, x keeps the session and says why.
func TestPadRemoveDeleteFails(t *testing.T) {
	m := padModel(t, "s1", "s2")
	m.openPad()
	padType(m, "delete me")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	// A folder that isn't empty, in place of the notes file.
	if err := os.Remove(padPath("s1")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(padPath("s1"), "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	removeX(m, runeKey('D'))
	if len(m.sessions) != 2 {
		t.Fatal("the session was removed")
	}
	if !strings.Contains(m.flash, "Couldn't delete the notes, so the session wasn't removed") {
		t.Errorf("flash: %q", m.flash)
	}
}

// With a pad that can't be saved, the first q warns and doesn't quit, and a
// second q quits. The other pads are still saved.
func TestPadQuitWarnsOnFailedSave(t *testing.T) {
	m := padModel(t, "s1", "s2")
	m.openPad()
	padType(m, "one")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	blockPadTmp(t, "s1")
	m.handleKey(runeKey('e'))
	padType(m, " more")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	m.sel = 1
	m.openPad()
	padType(m, "two")
	m.focus = focusSidebar // without saving: q saves it

	m.handleKey(runeKey('q'))
	if m.quitting {
		t.Fatal("the first q quit with notes that couldn't be saved")
	}
	if !strings.Contains(m.flash, `Couldn't save the notes for "s1"; press q again to quit anyway`) {
		t.Errorf("flash: %q", m.flash)
	}
	if got := readNote(t, padPath("s2")); got != "two" {
		t.Errorf("the other pad: %q", got)
	}
	m.handleKey(runeKey('q'))
	if !m.quitting {
		t.Error("the second q didn't quit")
	}
}

// With every pad saved, one q quits.
func TestPadQuitSaves(t *testing.T) {
	m := padModel(t, "s1")
	m.openPad()
	padType(m, "kept")
	m.focus = focusSidebar
	m.handleKey(runeKey('q'))
	if !m.quitting {
		t.Fatal("q didn't quit")
	}
	if got := readNote(t, padPath("s1")); got != "kept" {
		t.Errorf("notes: %q", got)
	}
}

// saveAllPads tries every pad and reports each failure.
func TestSaveAllPadsJoinsErrors(t *testing.T) {
	m := padModel(t, "s1", "s2", "s3")
	if err := os.MkdirAll(notesDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	blockPadTmp(t, "s1")
	blockPadTmp(t, "s3")
	for _, s := range m.sessions {
		m.pad(s).ed.insert("notes "+s.ID, false)
	}
	err := m.saveAllPads()
	if err == nil || !strings.Contains(err.Error(), "s1: ") || !strings.Contains(err.Error(), "s3: ") {
		t.Errorf("error: %v", err)
	}
	if got := readNote(t, padPath("s2")); got != "notes s2" {
		t.Errorf("s2: %q", got)
	}
}

// A temporary window writes nothing: not on autosave, ctrl+o, x or q.
func TestPadTemporaryWindowWritesNothing(t *testing.T) {
	m := padModel(t, "s1", "s2")
	m.temp = true
	ran := false
	oldStart := openStart
	openStart = func(string, []string, string) error { ran = true; return nil }
	t.Cleanup(func() { openStart = oldStart })
	m.openPad()
	padType(m, "draft")
	m.padTick(time.Now().Add(time.Hour))
	m.handleKey(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if ran {
		t.Error("ctrl+o started an editor")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyF5})
	removeX(m, pressEnter)
	if len(m.sessions) != 1 {
		t.Errorf("x: %d sessions left", len(m.sessions))
	}
	m.openPad()
	padType(m, "more")
	m.focus = focusSidebar
	m.handleKey(runeKey('q'))
	if !m.quitting {
		t.Error("q didn't quit")
	}
	if _, err := os.Stat(notesDir()); err == nil {
		t.Error("a temporary window wrote the notes folder")
	}
}
