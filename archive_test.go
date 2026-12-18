package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func archived(id, name string, at time.Time) *archiveEntry {
	return &archiveEntry{Archived: at, Session: &Session{ID: id, Name: name, Agent: "pwsh", Dir: `C:\src\` + name}}
}

func archiveIDs(rows []*archiveEntry) string {
	var ids []string
	for _, e := range rows {
		ids = append(ids, e.ID())
	}
	return strings.Join(ids, ",")
}

// The store: add (replacing a row with the same ID), newest first,
// un-archive (take), delete one, delete old with a fixed clock, remove all.
func TestArchiveStore(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	f := &archiveFile{}
	f.add(archived("a", "api", now.Add(-40*day)))
	f.add(archived("b", "docs", now.Add(-2*day)))
	f.add(archived("c", "web", now.Add(-31*day)))
	f.add(archived("d", "cli", now.Add(-time.Hour)))
	f.add(archived("b", "docs", now.Add(-29*day))) // replaces b
	if got := archiveIDs(f.newest()); got != "d,b,c,a" {
		t.Fatalf("newest first: %s", got)
	}
	if e := f.take("d"); e == nil || e.Session.Name != "cli" || f.find("d") != nil {
		t.Fatalf("take: %+v", e)
	}
	if f.take("d") != nil || f.remove("nope") != nil {
		t.Fatal("take and remove of a missing row should be nil")
	}
	if n := f.countOld(now, archiveOldAge, nil); n != 2 {
		t.Fatalf("countOld = %d, want 2", n)
	}
	if gone := f.removeOld(now, archiveOldAge, nil); archiveIDs(gone) != "a,c" || archiveIDs(f.Entries) != "b" {
		t.Fatalf("removeOld: gone %s, left %s", archiveIDs(gone), archiveIDs(f.Entries))
	}
	// 29 days isn't old; a day later it is.
	if gone := f.removeOld(now.Add(2*day), archiveOldAge, nil); archiveIDs(gone) != "b" {
		t.Fatalf("removeOld later: %s", archiveIDs(gone))
	}
	f.add(archived("e", "x", now))
	f.add(archived("f", "y", now))
	if e := f.remove("e"); e == nil || archiveIDs(f.Entries) != "f" {
		t.Fatalf("remove: %s", archiveIDs(f.Entries))
	}
	f.add(archived("g", "z", now))
	if gone := f.removeAll(nil); len(gone) != 2 || len(f.Entries) != 0 {
		t.Fatalf("removeAll: %d gone, %d left", len(gone), len(f.Entries))
	}
}

// archive.json keeps fields this build doesn't know, in the file, its rows
// and their sessions, and drops rows without a usable session.
func TestArchiveFileRoundTrip(t *testing.T) {
	home := tempHome(t)
	data := `{"entries":[{"archived":"2026-12-01T00:00:00Z","notes":"a api.md","session":{"id":"a","name":"api","agent":"claude","dir":"C:\\src\\api","created":"2026-01-01T00:00:00Z","future_s":1},"future_e":2},
{"archived":"2026-12-01T00:00:00Z"},{"archived":"2026-12-01T00:00:00Z","session":{"id":"bad id!"}}],"imported_previous":true,"future_f":3}`
	if err := os.WriteFile(filepath.Join(home, "archive.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f, found, err := readArchiveFile()
	if err != nil || !found || len(f.Entries) != 1 || !f.ImportedPrevious || f.Entries[0].Notes != "a api.md" {
		t.Fatalf("read: %+v %v %v", f, found, err)
	}
	if err := writeArchiveFile(f); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(filepath.Join(home, "archive.json"))
	for _, k := range []string{`"future_s": 1`, `"future_e": 2`, `"future_f": 3`} {
		if !strings.Contains(string(out), k) {
			t.Errorf("lost %s:\n%s", k, out)
		}
	}
	if _, found, _ := func() (*archiveFile, bool, error) { os.Remove(archivePath()); return readArchiveFile() }(); found {
		t.Error("no file should be not found")
	}
}

// The conversations R replaced before the archive existed become rows
// once, archived when their transcript last changed.
func TestArchiveImportPrevious(t *testing.T) {
	home := tempHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	s := &Session{ID: "e1", Name: "My title", NameSource: nameAI, Agent: "claude", Dir: `C:\src\api`, Started: true, ClaudeSessionID: "new",
		PreviousSessionIDs: []string{"old1", "old2"}, Group: "app", Color: "teal", Cost: &sessionCost{Convs: map[string]*convCost{"new": {USD: 1}}}}
	tr := guessTranscriptPath(s.Dir, "old1")
	_ = os.MkdirAll(filepath.Dir(tr), 0o700)
	_ = os.WriteFile(tr, []byte("{}\n"), 0o600)
	when := now.Add(-5 * 24 * time.Hour)
	_ = os.Chtimes(tr, when, when)

	f := &archiveFile{}
	if !f.importPrevious([]*Session{s}, now) || len(f.Entries) != 2 {
		t.Fatalf("import: %+v", f.Entries)
	}
	for i, id := range []string{"old1", "old2"} {
		e := f.Entries[i]
		if !e.Replaced || e.OriginalID != "e1" || e.ID() == "e1" || e.Session.ClaudeSessionID != id || !e.Session.Started ||
			e.Session.Cost != nil || e.Session.Group != "app" || e.Session.Color != "teal" || e.Session.Name != "api" || len(e.Session.PreviousSessionIDs) != 0 {
			t.Errorf("row %d: %+v %+v", i, e, e.Session)
		}
	}
	if !f.Entries[0].Archived.Equal(when) || !f.Entries[1].Archived.Equal(now) {
		t.Errorf("archived at %v and %v", f.Entries[0].Archived, f.Entries[1].Archived)
	}
	if f.Entries[0].transcriptGone() || !f.Entries[1].transcriptGone() {
		t.Error("old1's transcript is there, old2's is gone")
	}
	f.removeAll(nil)
	if f.importPrevious([]*Session{s}, now) || len(f.Entries) != 0 {
		t.Error("a second import should add nothing")
	}
}

// archiveModel is a main-instance model with an empty archive, in a
// temporary data folder.
func archiveModel(t *testing.T, names ...string) (*model, string) {
	t.Helper()
	home := tempHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	m := testModel(names...)
	m.width, m.height = 120, 32
	m.arch = &archiveFile{ImportedPrevious: true}
	return m, home
}

func archKey(m *model, k string) tea.Cmd {
	var msg tea.KeyPressMsg
	switch k {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	default:
		msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
	}
	_, cmd := m.handleKey(msg)
	return cmd
}

// x archives a session: its saved output and notes are kept, the row is in
// archive.json, and the flash says how to get it back. A then shows it,
// and un-archiving puts it back at the end of its group with the marker,
// which a start clears.
func TestArchiveRemoveAndRestore(t *testing.T) {
	m, home := archiveModel(t, "api", "docs", "web")
	m.setGroups(groupsFile{Groups: []group{{Name: "app"}}})
	for _, i := range []int{0, 1} {
		m.sessions[i].Group = "app"
	}
	m.sessions[0].Color = "teal"
	m.normalize()
	api := m.sessions[0]
	if err := writeScreenFile(screenPath("api"), savedScreen{width: 80, height: 24, lines: []string{"saved line"}}); err != nil {
		t.Fatal(err)
	}
	if err := writePadFile("api", "remember this", false); err != nil {
		t.Fatal(err)
	}
	m.sel = 0
	archKey(m, "x")
	if m.confirm == nil || !strings.HasPrefix(m.confirm.text, `Archive "api"? It leaves the list; A brings it back.`) {
		t.Fatalf("x asks: %+v", m.confirm)
	}
	archKey(m, "y")
	if len(m.sessions) != 2 || !strings.Contains(m.flash, "A shows the archive") {
		t.Fatalf("after x: %d sessions, flash %q", len(m.sessions), m.flash)
	}
	if _, err := os.Stat(screenPath("api")); err != nil {
		t.Errorf("the saved output should be kept: %v", err)
	}
	if _, err := os.Stat(padPath("api")); err == nil {
		t.Error("the notes should be in the archive folder")
	}
	f, found, err := readArchiveFile()
	if err != nil || !found || len(f.Entries) != 1 || f.Entries[0].ID() != "api" || f.Entries[0].Notes != archiveName("api", "api") {
		t.Fatalf("archive.json: %+v %v", f, err)
	}

	// A: the archive in the list's place.
	archKey(m, "A")
	if m.archView == nil {
		t.Fatal("A should open the archive")
	}
	m.renderArchivePreview(88, 31) // starts loading the preview
	side := ansi.Strip(strings.Join(m.renderArchiveList(32, 31), "\n"))
	if !strings.Contains(side, "Archive · 1") || !strings.Contains(side, "api") || !strings.Contains(side, "archived just now") || !strings.Contains(side, `C:\x\api`) {
		t.Fatalf("archive list:\n%s", side)
	}
	foot := ansi.Strip(m.renderFooter(120))
	for _, want := range []string{"⏎ Un-archive", "D Delete old", "X Remove all"} {
		if !strings.Contains(foot, want) {
			t.Errorf("footer %q lacks %q", foot, want)
		}
	}

	// Another session joins the group meanwhile; api goes after it.
	m.sessions[1].Group = "app"
	m.normalize()
	archKey(m, "u")
	if m.archView == nil {
		t.Fatal("the archive should stay open after un-archiving")
	}
	if len(m.sessions) != 3 || m.sessions[2].ID != "api" || m.sessions[2].Group != "app" || m.sessions[2].Color != "teal" {
		t.Fatalf("restored to %v", sessionNames(m))
	}
	s := m.sessions[2]
	if s == api {
		t.Error("the restored session is the archive's copy, not the removed one")
	}
	if !s.Restored || !strings.HasPrefix(s.Snapshot().detail, restoredDetail) {
		t.Errorf("marker: restored %v, detail %q", s.Restored, s.Snapshot().detail)
	}
	if data, err := os.ReadFile(padPath("api")); err != nil || string(data) != "remember this" {
		t.Errorf("notes back: %q %v", data, err)
	}
	if f, _, _ := readArchiveFile(); len(f.Entries) != 0 {
		t.Errorf("the row should leave the archive: %d", len(f.Entries))
	}
	if list := loadSessions(); len(list) != 3 || !list[2].Restored {
		t.Errorf("sessions.json: %+v", list)
	}
	archKey(m, "esc")
	if m.archView != nil {
		t.Fatal("esc should close the archive")
	}
	m.sel = 2
	side = ansi.Strip(strings.Join(m.renderSidebar(32, 31), "\n"))
	if !strings.Contains(side, restoredMark+" api") || !strings.Contains(side, restoredDetail) {
		t.Errorf("list:\n%s", side)
	}
	_ = home
}

func sessionNames(m *model) []string {
	var out []string
	for _, s := range m.sessions {
		out = append(out, s.ID+"/"+s.Group)
	}
	return out
}

// A row whose group is gone goes to the end of the list, in no group.
func TestArchiveRestoreGroupGone(t *testing.T) {
	m, _ := archiveModel(t, "api", "docs")
	m.setGroups(groupsFile{Groups: []group{{Name: "app"}}})
	m.sessions[0].Group = "app"
	m.normalize()
	e := archived("old", "old", time.Now())
	e.Session.Group = "gone"
	m.arch.add(e)
	m.openArchive()
	archKey(m, "enter")
	if n := len(m.sessions); n != 3 || m.sessions[2].ID != "old" || m.sessions[2].Group != "" {
		t.Fatalf("restored to %v", sessionNames(m))
	}
}

// R archives the replaced conversation with the saved output, under a new
// ID; un-archiving it adds an entry right below the original, with its
// group and color, resuming the old conversation. The original keeps its
// current conversation.
func TestArchiveReplacedConversation(t *testing.T) {
	m, home := archiveModel(t, "api", "docs")
	orig := m.sessions[0]
	orig.Agent, orig.ClaudeSessionID, orig.Started, orig.Color, orig.Group = "claude", "conv-old", true, "red", ""
	tr := filepath.Join(home, "conv-old.jsonl")
	_ = os.WriteFile(tr, []byte(`{"type":"user","message":{"content":"the old question"}}`+"\n"), 0o600)
	orig.TranscriptPath = tr
	if err := writeScreenFile(screenPath("api"), savedScreen{width: 80, height: 24, lines: []string{"old output"}}); err != nil {
		t.Fatal(err)
	}
	m.archiveReplaced(orig)
	orig.resetConversation()
	if len(m.arch.Entries) != 1 {
		t.Fatalf("rows: %d", len(m.arch.Entries))
	}
	e := m.arch.Entries[0]
	if !e.Replaced || e.OriginalID != "api" || e.ID() == "api" || e.Session.ClaudeSessionID != "conv-old" {
		t.Fatalf("row: %+v %+v", e, e.Session)
	}
	if _, err := os.Stat(screenPath(e.ID())); err != nil {
		t.Errorf("the saved output should move to the row: %v", err)
	}
	newConv := orig.ClaudeSessionID
	orig.Color = "blue" // changed since: the restored entry takes the original's current color

	m.openArchive()
	hist := m.archivePreviewOf(e)
	for end := time.Now().Add(3 * time.Second); hist == nil && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		hist = m.archivePreviewOf(e)
	}
	if hist == nil || len(hist.conv) != 1 || hist.conv[0].prompt != "the old question" {
		t.Fatalf("preview: %+v", hist)
	}
	main := ansi.Strip(strings.Join(m.renderArchivePreview(88, 20), "\n"))
	if !strings.Contains(main, "the old question") || !strings.Contains(main, "earlier") && !strings.Contains(main, "un-archive") {
		t.Errorf("preview:\n%s", main)
	}
	archKey(m, "enter")
	if len(m.sessions) != 3 || m.sessions[0] != orig || m.sessions[1].ID != e.ID() {
		t.Fatalf("restored to %v", sessionNames(m))
	}
	r := m.sessions[1]
	if r.ClaudeSessionID != "conv-old" || !r.Started || r.Color != "blue" || orig.ClaudeSessionID != newConv {
		t.Errorf("restored %+v; original's conversation %s", r, orig.ClaudeSessionID)
	}
}

// A row whose transcript is gone says so; un-archiving it starts a fresh
// conversation.
func TestArchiveTranscriptGone(t *testing.T) {
	m, _ := archiveModel(t, "api")
	e := archived("gone1", "lost", time.Now().Add(-time.Hour))
	e.Session.Agent, e.Session.Started, e.Session.ClaudeSessionID = "claude", true, "conv-gone"
	m.arch.add(e)
	m.openArchive()
	side := ansi.Strip(strings.Join(m.renderArchiveList(40, 20), "\n"))
	main := ansi.Strip(strings.Join(m.renderArchivePreview(100, 20), "\n"))
	if !strings.Contains(side, "transcript gone") || !strings.Contains(main, "Transcript gone") {
		t.Fatalf("list:\n%s\npreview:\n%s", side, main)
	}
	archKey(m, "u")
	s := m.sessions[1]
	if s.ClaudeSessionID == "conv-gone" || s.Started || !strings.Contains(m.flash, "starts a fresh conversation") {
		t.Fatalf("restored %+v, flash %q", s, m.flash)
	}
}

// x, D and X in the archive each ask first, defaulting to no (y/N: enter,
// esc and n cancel), and delete only deckhand's
// copy: the row, its saved output and its archived notes, never the
// transcript.
func TestArchiveDeletes(t *testing.T) {
	m, home := archiveModel(t, "live")
	now := time.Now()
	tr := filepath.Join(home, "keep.jsonl")
	_ = os.WriteFile(tr, []byte("{}\n"), 0o600)
	add := func(id string, age time.Duration) {
		e := archived(id, id, now.Add(-age))
		e.Session.TranscriptPath = tr
		e.Notes = archiveName(id, id)
		_ = os.MkdirAll(filepath.Join(notesDir(), "archive"), 0o700)
		_ = os.WriteFile(filepath.Join(notesDir(), "archive", e.Notes), []byte("n"), 0o600)
		_ = writeScreenFile(screenPath(id), savedScreen{lines: []string{"x"}})
		m.arch.add(e)
	}
	add("new1", time.Hour)
	add("old1", 40*24*time.Hour)
	add("old2", 31*24*time.Hour)
	add("mid1", 3*24*time.Hour)
	m.openArchive()

	// x on the newest: n, enter and esc keep it, y deletes it.
	for _, k := range []string{"n", "enter", "esc"} {
		archKey(m, "x")
		if m.confirm == nil || m.confirm.text != `Delete "new1" from the archive for good? y/N` {
			t.Fatalf("x asks: %+v", m.confirm)
		}
		archKey(m, k)
		if len(m.arch.Entries) != 4 || m.archView == nil {
			t.Fatalf("%s should keep it (and the archive open)", k)
		}
	}
	archKey(m, "x")
	archKey(m, "y")
	if m.arch.find("new1") != nil || isDir(sessionDir("new1")) {
		t.Fatal("x should delete the row and its folder")
	}
	if _, err := os.Stat(filepath.Join(notesDir(), "archive", archiveName("new1", "new1"))); err == nil {
		t.Error("its archived notes should go")
	}

	archKey(m, "D")
	if m.confirm == nil || m.confirm.text != "Delete 2 sessions archived more than 30 days ago? y/N" {
		t.Fatalf("D asks: %+v", m.confirm)
	}
	archKey(m, "enter")
	if len(m.arch.Entries) != 3 {
		t.Fatal("enter should cancel D")
	}
	archKey(m, "D")
	archKey(m, "y")
	if archiveIDs(m.arch.Entries) != "mid1" || isDir(sessionDir("old1")) {
		t.Fatalf("after D: %s", archiveIDs(m.arch.Entries))
	}
	archKey(m, "D")
	if m.confirm != nil || !strings.Contains(m.flash, "older than 30 days") {
		t.Errorf("D with nothing old: %+v %q", m.confirm, m.flash)
	}

	archKey(m, "X")
	if m.confirm == nil || m.confirm.text != "Delete all 1 session in the archive for good? y/N" {
		t.Fatalf("X asks: %+v", m.confirm)
	}
	archKey(m, "enter")
	if len(m.arch.Entries) != 1 {
		t.Fatal("enter should cancel X")
	}
	archKey(m, "X")
	archKey(m, "y")
	if len(m.arch.Entries) != 0 || isDir(sessionDir("mid1")) {
		t.Fatal("X should delete everything")
	}
	if _, err := os.Stat(tr); err != nil {
		t.Errorf("the transcript must be left alone: %v", err)
	}
	if f, _, _ := readArchiveFile(); len(f.Entries) != 0 {
		t.Error("archive.json should be empty")
	}
}

// / filters the rows by name or folder; esc clears it, and esc again (or
// A) goes back to the list.
func TestArchiveFilter(t *testing.T) {
	m, _ := archiveModel(t)
	now := time.Now()
	m.arch.add(archived("a", "api", now.Add(-time.Hour)))
	m.arch.add(archived("b", "docs", now))
	m.openArchive()
	archKey(m, "/")
	for _, r := range "api" {
		m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if rows := m.archiveRows(); archiveIDs(rows) != "a" {
		t.Fatalf("filtered: %s", archiveIDs(rows))
	}
	archKey(m, "enter")
	archKey(m, "esc")
	if m.archView == nil || archiveIDs(m.archiveRows()) != "b,a" {
		t.Fatal("esc should clear the filter first")
	}
	archKey(m, "A")
	if m.archView != nil {
		t.Fatal("A should close the archive")
	}
}

// The footer's buttons can be clicked.
func TestArchiveFooterButtons(t *testing.T) {
	m, _ := archiveModel(t)
	m.arch.add(archived("a", "api", time.Now().Add(-40*24*time.Hour)))
	m.openArchive()
	m.renderFooter(120)
	click := func(key string) {
		for _, b := range m.archView.buttons {
			if b.key == key {
				m.handleMouse(tea.MouseClickMsg{X: b.x0 + 1, Y: m.height - 1, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("no %s button", key)
	}
	click("D")
	if m.confirm == nil || !strings.Contains(m.confirm.text, "archived more than 30 days ago") {
		t.Fatalf("Delete old: %+v", m.confirm)
	}
	archKey(m, "n")
	click("X")
	if m.confirm == nil || !strings.Contains(m.confirm.text, "Delete all") {
		t.Fatalf("Remove all: %+v", m.confirm)
	}
	archKey(m, "n")
	click("u")
	if len(m.sessions) != 1 || m.archView == nil {
		t.Fatalf("Un-archive: %d sessions", len(m.sessions))
	}
}

// A temporary window has no archive: x removes for good, and A says so.
func TestArchiveTemporaryWindow(t *testing.T) {
	m, _ := archiveModel(t, "api")
	m.temp = true
	_ = writeScreenFile(screenPath("api"), savedScreen{lines: []string{"x"}})
	m.sel = 0
	archKey(m, "x")
	if m.confirm == nil || m.confirm.text != `Remove "api" from the list? Y/n` {
		t.Fatalf("x asks: %+v", m.confirm)
	}
	archKey(m, "y")
	if isDir(sessionDir("api")) || len(m.arch.Entries) != 0 {
		t.Error("a temporary window removes for good")
	}
	if _, err := os.Stat(archivePath()); err == nil {
		t.Error("a temporary window doesn't write archive.json")
	}
	archKey(m, "A")
	if m.archView != nil || !strings.Contains(m.flash, "no archive") {
		t.Errorf("A in a temporary window: %q", m.flash)
	}
}

// A worktree session whose branch is gone comes back in the repo it was
// made from, with a note.
func TestArchiveWorktreeBranchGone(t *testing.T) {
	repo := t.TempDir()
	s := &Session{ID: "w", Name: "quiet-otter", Agent: "pwsh", Dir: filepath.Join(repo, "..", "gone-wt", "sub"),
		CodeRepo: repo, RepoRoot: repo, Worktree: filepath.Join(repo, "..", "gone-wt"), Branch: "quiet-otter", BaseBranch: "main"}
	old := gitRun
	gitRun = func(dir string, args ...string) (string, error) { return "", os.ErrNotExist }
	defer func() { gitRun = old }()
	note := restoreWorktree(s)
	if s.Worktree != "" || s.Branch != "" || s.Dir != repo || s.CodeRepo != "" || !strings.Contains(note, "The branch quiet-otter is gone, so it resumes in") {
		t.Fatalf("after: %+v, note %q", s, note)
	}
}

// While a row is being un-archived (its worktree made again in the
// background), the work is on a copy: the row in the archive is unchanged,
// x refuses to delete it, and D and X leave it alone. When the restore
// lands, the copy goes into the list.
func TestArchiveDeleteWhileRestoring(t *testing.T) {
	m, _ := archiveModel(t)
	repo := t.TempDir()
	wt := filepath.Join(t.TempDir(), "gone-wt")
	old := time.Now().Add(-40 * 24 * time.Hour)
	e := archived("wt1", "quiet-otter", old)
	e.Session.Dir, e.Session.CodeRepo, e.Session.RepoRoot = wt, repo, repo
	e.Session.Worktree, e.Session.Branch = wt, "quiet-otter"
	m.arch.add(e)
	m.arch.add(archived("other", "other", old))
	m.openArchive()
	m.archView.selID = "wt1"
	cmd := m.unarchive("wt1")
	if cmd == nil || !m.archView.pending["wt1"] {
		t.Fatal("a missing worktree should be made in the background")
	}
	gitCalls := 0
	oldGit := gitRun
	gitRun = func(dir string, args ...string) (string, error) { gitCalls++; return "", os.ErrNotExist }
	defer func() { gitRun = oldGit }()
	msg := cmd().(archiveRestoredMsg)
	if gitCalls == 0 || msg.s == e.Session || e.Session.Worktree != wt || e.Session.Dir != wt {
		t.Fatalf("the background work should change a copy: row %+v", e.Session)
	}

	archKey(m, "x")
	if m.confirm != nil || !strings.Contains(m.flash, "Still bringing back") {
		t.Fatalf("x on a pending row: %+v %q", m.confirm, m.flash)
	}
	archKey(m, "D")
	if m.confirm == nil || m.confirm.text != "Delete 1 session archived more than 30 days ago? y/N" {
		t.Fatalf("D should count the pending row out: %+v", m.confirm)
	}
	archKey(m, "y")
	if archiveIDs(m.arch.Entries) != "wt1" {
		t.Fatalf("after D: %s", archiveIDs(m.arch.Entries))
	}
	archKey(m, "X")
	if m.confirm != nil || len(m.arch.Entries) != 1 {
		t.Fatalf("X with only a pending row: %+v", m.confirm)
	}

	m.Update(msg)
	if len(m.sessions) != 1 || m.sessions[0] != msg.s || m.sessions[0].Worktree != "" || m.sessions[0].Dir != repo || len(m.arch.Entries) != 0 {
		t.Fatalf("restored %+v, %d rows left", m.sessions, len(m.arch.Entries))
	}
}

// Today's total in the header doesn't drop when a session leaves the list
// (#131): x archives it, R replaces its conversation, an archive row is
// deleted, a temporary window removes one for good. Un-archiving doesn't
// count it twice, and a row archived before today adds nothing.
func TestHeaderTodayKeepsClosedSessions(t *testing.T) {
	m, _ := archiveModel(t, "api", "docs", "web", "cli")
	now := time.Now()
	spent := func(usd float64) *sessionCost {
		return &sessionCost{Day: localDay(now), Convs: map[string]*convCost{"c": {USD: usd}}}
	}
	for i, usd := range []float64{1, 2, 4, 8} {
		m.sessions[i].Cost = spent(usd)
	}
	docs := m.sessions[1]
	docs.Agent, docs.ClaudeSessionID, docs.Started = "claude", "conv-docs", true
	label := func() string {
		return todayLabel(m.sessions, m.archivedRows(), m.gone, costDollars, now)
	}
	want := label()
	if !strings.HasPrefix(want, "$15") {
		t.Fatalf("before: %q", want)
	}
	check := func(step string) {
		t.Helper()
		if got := label(); got != want {
			t.Errorf("after %s: %q, want %q", step, got, want)
		}
	}

	m.removeSession(m.sessions[0], true) // x
	check("x")
	m.archiveReplaced(docs) // R
	docs.resetConversation()
	check("R")
	m.openArchive()
	archKey(m, "enter") // un-archive the newest row, R's
	m.archView = nil
	if len(m.sessions) != 4 || len(m.arch.Entries) != 1 {
		t.Fatalf("un-archive: %d sessions, %d rows", len(m.sessions), len(m.arch.Entries))
	}
	check("un-archive")
	m.deleteArchived(m.arch.removeAll(nil)) // delete every row
	check("deleting archive rows")
	m.temp = true
	m.removeSession(m.sessions[len(m.sessions)-1], true) // a temporary window has no archive
	check("x in a temporary window")

	// A row archived yesterday, whose cost is from yesterday, adds nothing.
	old := archived("old", "old", now.Add(-48*time.Hour))
	old.Session.Cost = &sessionCost{Day: "2001-01-01", Convs: map[string]*convCost{"o": {USD: 50}}}
	m.arch.add(old)
	check("an old row")

	// What's gone is counted for its own day only.
	if u, _, _ := m.gone.today(now.Add(48 * time.Hour)); u != 0 {
		t.Errorf("gone spend two days later: %v", u)
	}
}
