package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
)

// The archive in the UI (#103; the store is archive.go).
//
//   - x archives the session (removeSession), and R archives the
//     conversation it replaces (archiveReplaced).
//   - A, or Archive… in the right-click menu, opens the archive in place of
//     the session list: its rows, newest first, under "Archive · N", and the
//     selected row's conversation on the right, drawn as v draws it. esc or
//     A goes back.
//   - enter or u un-archives a row: it goes back into the list, at the end
//     of its old group (or of the list), and the archive stays open. A
//     conversation R replaced comes back right below the entry it came
//     from. The entry shows ↺ and "restored from archive" until it's
//     started.
//   - x deletes a row, D the rows archived more than 30 days ago, X all of
//     them; each asks first. The footer's buttons do the same.

// restoredMark goes before an un-archived entry's name until it's started,
// and restoredDetail is its status line.
const (
	restoredMark   = "↺"
	restoredDetail = "restored from archive"
)

// archiveView is the open archive (A).
type archiveView struct {
	selID       string           // the selected row's ID
	scroll      int              // the first row shown
	filter      string           // "/": by name or folder
	filterInput *textinput.Model // open while typing the filter
	off         int              // how far the preview is scrolled back

	previews map[string]*archivePreview
	gone     map[string]bool     // rows whose transcript is gone, checked when shown
	pending  map[string]bool     // rows being un-archived (a worktree being made)
	buttons  []archiveButtonSpan // where the footer's buttons were drawn
}

// archivePreview is a row's saved output and conversation, loaded in the
// background the first time it's shown.
type archivePreview struct {
	mu   sync.Mutex
	hist *history
}

func (p *archivePreview) get() *history {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hist
}

// archiveStore is the archive, loaded at startup; empty in a test model.
func (m *model) archiveStore() *archiveFile {
	if m.arch == nil {
		m.arch = &archiveFile{ImportedPrevious: true}
	}
	return m.arch
}

// loadArchive reads archive.json for the main instance, and adds the
// conversations R replaced before the archive existed. A file it can't read
// is kept as archive.json.broken, so it isn't lost when the archive is next
// saved.
func (m *model) loadArchive() {
	f, found, err := readArchiveFile()
	if err != nil && found {
		_ = os.Rename(archivePath(), archivePath()+".broken")
		m.setFlash("Couldn't read the archive, so it starts empty; the old file is archive.json.broken: " + err.Error())
	}
	m.arch = f
	if f.importPrevious(m.sessions, time.Now()) {
		_ = m.saveArchive()
	}
}

// saveArchive writes archive.json. A temporary instance has no archive.
func (m *model) saveArchive() error {
	if m.temp {
		return nil
	}
	return writeArchiveFile(m.archiveStore())
}

// Archiving ---------------------------------------------------------------------

// archiveRemoved adds a session x is removing to the archive. Its notes
// have been archived already (padRemoved), under archiveName.
func (m *model) archiveRemoved(s *Session) error {
	notes := archiveName(s.ID, s.Name)
	if _, err := os.Stat(filepath.Join(notesDir(), "archive", notes)); err != nil {
		notes = ""
	}
	e, err := removedEntry(s, notes, time.Now())
	if err != nil {
		return err
	}
	m.archiveStore().add(e)
	return m.saveArchive()
}

// archiveReplaced adds the conversation R is about to replace in s to the
// archive, with s's saved output. s isn't running.
func (m *model) archiveReplaced(s *Session) {
	if m.temp {
		m.spentGone(s) // R clears its cost, and there's no row to keep it
		return
	}
	s.mu.Lock()
	started, claudeID, tr := s.Started, s.ClaudeSessionID, s.TranscriptPath
	s.mu.Unlock()
	if !started || claudeID == "" {
		return // no conversation to keep
	}
	e, err := replacedEntry(s, claudeID, tr, time.Now())
	if err != nil {
		return
	}
	if validID(s.ID) {
		if err := os.MkdirAll(sessionDir(e.ID()), 0o700); err == nil {
			_ = os.Rename(screenPath(s.ID), screenPath(e.ID()))
		}
	}
	m.archiveStore().add(e)
	if err := m.saveArchive(); err != nil {
		m.setFlash("Couldn't save the archive: " + err.Error())
	}
}

// restoreNote is what changed when the session came back from the archive,
// until it's started.
func (s *Session) restoreNote() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Restored {
		return ""
	}
	return s.RestoreNote
}

// Opening and closing -------------------------------------------------------------

// openArchive (A) shows the archive in place of the session list.
func (m *model) openArchive() {
	if m.temp {
		m.setFlash("A temporary window has no archive: x removes for good here")
		return
	}
	m.archView = &archiveView{previews: map[string]*archivePreview{}, gone: map[string]bool{}, pending: map[string]bool{}}
	m.setListHidden(false)
	m.focus = focusSidebar
	m.menu = nil
	if rows := m.archiveRows(); len(rows) > 0 {
		m.archView.selID = rows[0].ID()
	}
	m.checkTranscripts()
}

func (m *model) closeArchive() {
	m.archView = nil
	m.keepSelectionVisible()
}

// checkTranscripts notes which rows' transcripts are gone.
func (m *model) checkTranscripts() {
	v := m.archView
	v.gone = map[string]bool{}
	for _, e := range m.archiveStore().Entries {
		if e.transcriptGone() {
			v.gone[e.ID()] = true
		}
	}
}

// archiveRows is the rows shown: newest first, through the filter.
func (m *model) archiveRows() []*archiveEntry {
	rows := m.archiveStore().newest()
	if v := m.archView; v != nil && v.filter != "" {
		rows = slices.DeleteFunc(rows, func(e *archiveEntry) bool {
			s := e.Session
			return !matchesFilter(v.filter, s.Name, s.Agent, filepath.Base(s.Dir), s.Dir, displayPath(s.Dir), s.Branch, s.RepoRoot, displayPath(s.RepoRoot))
		})
	}
	return rows
}

// archiveSel is the selected row's place in rows, or -1. When the selected
// row is gone it's the first row.
func (m *model) archiveSel(rows []*archiveEntry) int {
	if len(rows) == 0 {
		return -1
	}
	for i, e := range rows {
		if e.ID() == m.archView.selID {
			return i
		}
	}
	m.archView.selID = rows[0].ID()
	return 0
}

func (m *model) archiveSelected() *archiveEntry {
	rows := m.archiveRows()
	if i := m.archiveSel(rows); i >= 0 {
		return rows[i]
	}
	return nil
}

// moveArchiveSel moves the selection by delta rows, or to the first
// (delta = -1<<20) or last (1<<20).
func (m *model) moveArchiveSel(delta int) {
	rows := m.archiveRows()
	i := m.archiveSel(rows)
	if i < 0 {
		return
	}
	i = min(max(i+delta, 0), len(rows)-1)
	if rows[i].ID() != m.archView.selID {
		m.archView.selID = rows[i].ID()
		m.archView.off = 0
	}
}

// Keys ------------------------------------------------------------------------------

// archiveKey handles a key while the archive is open.
func (m *model) archiveKey(k tea.KeyPressMsg) tea.Cmd {
	v := m.archView
	key := commandKey(tea.Key(k))
	if v.filterInput != nil {
		switch key {
		case "esc":
			v.filter, v.filterInput = "", nil
		case "enter", "down", "up", "tab":
			v.filterInput = nil
			if key == "down" || key == "up" {
				m.moveArchiveSel(map[string]int{"down": 1, "up": -1}[key])
			}
		default:
			var cmd tea.Cmd
			*v.filterInput, cmd = v.filterInput.Update(k)
			v.filter = strings.TrimSpace(v.filterInput.Value())
			return cmd
		}
		return nil
	}
	switch key {
	case "esc":
		if v.filter != "" {
			v.filter = ""
			return nil
		}
		m.closeArchive()
	case "A":
		m.closeArchive()
	case "up", "k":
		m.moveArchiveSel(-1)
	case "down", "j":
		m.moveArchiveSel(1)
	case "home", "g":
		m.moveArchiveSel(-1 << 20)
	case "end", "G":
		m.moveArchiveSel(1 << 20)
	case "shift+pgup", "pgup":
		v.off += max(m.height-4, 1)
	case "shift+pgdown", "pgdown":
		v.off = max(v.off-max(m.height-4, 1), 0)
	case "enter", "u":
		return m.askUnarchive()
	case "x", "delete":
		m.askDeleteArchived()
	case "D":
		m.askDeleteOld()
	case "X":
		m.askRemoveAll()
	case "/":
		ti := textinput.New()
		ti.Prompt = "/"
		ti.Placeholder = "filter"
		ti.SetValue(v.filter)
		ti.CursorEnd()
		ti.SetWidth(m.sidebarWidth() - 3)
		v.filterInput = &ti
		return v.filterInput.Focus()
	case "?":
		m.openHelp()
	}
	return nil
}

// askUnarchive un-archives the selected row. It doesn't ask: nothing is
// lost, and x takes it back out.
func (m *model) askUnarchive() tea.Cmd {
	e := m.archiveSelected()
	if e == nil {
		return nil
	}
	return m.unarchive(e.ID())
}

func (m *model) askDeleteArchived() {
	e := m.archiveSelected()
	if e == nil {
		return
	}
	id, name := e.ID(), e.Session.Name
	if m.archView.pending[id] {
		m.setFlash(fmt.Sprintf("Still bringing back %q; wait for it to finish", name))
		return
	}
	// Deletes can't be undone, so they default to no: only y deletes.
	m.confirm = &confirmPrompt{text: fmt.Sprintf("Delete %q from the archive for good? y/N", name), action: func(m *model) tea.Cmd {
		if m.archivePending(id) {
			m.setFlash(fmt.Sprintf("Still bringing back %q; wait for it to finish", name))
			return nil
		}
		if e := m.archiveStore().remove(id); e != nil {
			m.deleteArchived([]*archiveEntry{e})
			m.setFlash(fmt.Sprintf("Deleted %q from the archive", name))
		}
		return nil
	}}
}

func (m *model) askDeleteOld() {
	n := m.archiveStore().countOld(time.Now(), archiveOldAge, m.archivePendingRow)
	if n == 0 {
		m.setFlash("Nothing in the archive is older than 30 days")
		return
	}
	m.confirm = &confirmPrompt{text: fmt.Sprintf("Delete %s archived more than 30 days ago? y/N", plural(n, "session")), action: func(m *model) tea.Cmd {
		gone := m.archiveStore().removeOld(time.Now(), archiveOldAge, m.archivePendingRow)
		m.deleteArchived(gone)
		m.setFlash(fmt.Sprintf("Deleted %s from the archive", plural(len(gone), "old session")))
		return nil
	}}
}

func (m *model) askRemoveAll() {
	n := 0
	for _, e := range m.archiveStore().Entries {
		if !m.archivePendingRow(e) {
			n++
		}
	}
	if n == 0 {
		if len(m.archiveStore().Entries) > 0 {
			m.setFlash("Still bringing it back; wait for it to finish")
		} else {
			m.setFlash("The archive is empty")
		}
		return
	}
	m.confirm = &confirmPrompt{text: fmt.Sprintf("Delete all %s in the archive for good? y/N", plural(n, "session")), action: func(m *model) tea.Cmd {
		gone := m.archiveStore().removeAll(m.archivePendingRow)
		m.deleteArchived(gone)
		m.setFlash(fmt.Sprintf("Deleted %s from the archive", plural(len(gone), "session")))
		return nil
	}}
}

// archivePending reports whether the row with the ID is being un-archived
// (its worktree being made in the background); deletes leave it alone.
func (m *model) archivePending(id string) bool {
	return m.archView != nil && m.archView.pending[id]
}

func (m *model) archivePendingRow(e *archiveEntry) bool { return m.archivePending(e.ID()) }

// plural is "1 session" or "3 sessions".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// deleteArchived removes deckhand's copy of rows already taken out of the
// archive, and saves it.
func (m *model) deleteArchived(gone []*archiveEntry) {
	inUse := func(id string) bool {
		return slices.ContainsFunc(m.sessions, func(s *Session) bool { return s.ID == id })
	}
	for _, e := range gone {
		if e.Session != nil {
			m.spentGone(e.Session)
		}
		deleteArchiveFiles(e, inUse)
		if m.archView != nil {
			delete(m.archView.previews, e.ID())
		}
	}
	if err := m.saveArchive(); err != nil {
		m.setFlash("Couldn't save the archive: " + err.Error())
	}
}

// Un-archiving ----------------------------------------------------------------------

// archiveRestoredMsg says a row's worktree has been checked (and made
// again, or not), so it can go back into the list.
type archiveRestoredMsg struct {
	id   string
	s    *Session
	note string
}

// unarchive brings a row back into the list. A worktree session whose
// worktree is gone gets it back first, in the background, when its branch
// still exists.
func (m *model) unarchive(id string) tea.Cmd {
	v := m.archView
	e := m.archiveStore().find(id)
	if e == nil || (v != nil && v.pending[id]) {
		return nil
	}
	// The work happens on a copy: the row stays in the archive, and drawn,
	// until archiveRestored takes it.
	s, err := cloneSession(e.Session)
	if err != nil {
		m.setFlash("Couldn't bring it back: " + err.Error())
		return nil
	}
	if e.Replaced && s.Worktree != "" {
		// The entry it came from owns the worktree; this one only works in
		// it, as a fork does, so x on it doesn't offer to remove it.
		s.CodeRepo = s.Worktree
		s.Worktree, s.Branch, s.BaseBranch, s.BaseCommit = "", "", "", ""
	}
	if s.Worktree != "" && !isDir(s.Worktree) {
		if v != nil {
			v.pending[id] = true
		}
		m.setFlash("Making the worktree for " + s.Name + " again…")
		return func() tea.Msg {
			return archiveRestoredMsg{id: id, s: s, note: restoreWorktree(s)}
		}
	}
	note := ""
	if !isDir(s.Dir) {
		note = restoreFolder(s)
	}
	m.archiveRestored(archiveRestoredMsg{id: id, s: s, note: note})
	return nil
}

// restoreWorktree makes a worktree session's worktree again, on its branch,
// when the branch still exists. When it doesn't, the session goes back to
// the repo it was made from, without a worktree. It returns a note about
// what changed.
func restoreWorktree(s *Session) string {
	repo, wt, branch := s.RepoRoot, s.Worktree, s.Branch
	if repo == "" || branch == "" || !refExists(repo, "refs/heads/"+branch) {
		return noWorktree(s, "the branch "+branch+" is gone")
	}
	_, _ = gitRun(repo, "worktree", "prune")
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		return noWorktree(s, "couldn't make its worktree again ("+firstLine(err.Error())+")")
	}
	if _, err := gitRun(repo, "worktree", "add", wt, branch); err != nil {
		return noWorktree(s, "couldn't make its worktree again ("+firstLine(err.Error())+")")
	}
	return "Made its worktree again, on " + branch
}

// noWorktree moves a worktree session back to the repo it was made from,
// and says so. why is the reason.
func noWorktree(s *Session, why string) string {
	repo := s.CodeRepo
	if repo == "" || !isDir(repo) {
		repo = s.RepoRoot
	}
	// A start folder outside the repo (a notes folder) stays, with the
	// repo as its code repo; one in the worktree moves to the repo.
	separate := s.separateRepoLocked() && isDir(s.Dir)
	s.Worktree, s.Branch, s.BaseBranch, s.BaseCommit = "", "", "", ""
	if separate {
		s.CodeRepo = repo
	} else {
		s.Dir, s.CodeRepo = repo, ""
	}
	return fmt.Sprintf("%s, so it resumes in %s", upperFirst(why), displayPath(repo))
}

// restoreFolder handles a session whose folder is gone: it goes to its
// code repo, if it has one that's still there.
func restoreFolder(s *Session) string {
	for _, d := range []string{s.CodeRepo, s.RepoRoot} {
		if d != "" && isDir(d) {
			old := s.Dir
			s.Dir = d
			if s.CodeRepo == d {
				s.CodeRepo = ""
			}
			return fmt.Sprintf("%s is gone, so it resumes in %s", displayPath(old), displayPath(d))
		}
	}
	return ""
}

// archiveRestored puts an un-archived row's session back into the list:
// at the end of its group (or of the list when the group is gone), or for
// a conversation R replaced, right below the entry it came from. Its notes
// come back from notes\archive\.
func (m *model) archiveRestored(msg archiveRestoredMsg) {
	if m.archView != nil {
		delete(m.archView.pending, msg.id)
	}
	e := m.archiveStore().take(msg.id)
	if e == nil {
		return
	}
	s := msg.s
	note := msg.note
	if slices.ContainsFunc(m.sessions, func(o *Session) bool { return o.ID == s.ID }) {
		s.ID = uuid.NewString() // can't happen; never two entries with one ID
	}
	if e.transcriptGone() {
		// Claude has deleted the conversation: start a fresh one.
		s.ClaudeSessionID = uuid.NewString()
		s.Started = false
		s.TranscriptPath = ""
		m.spentGone(s)
		s.Cost = nil
		note = joinNotes("Its transcript is gone, so it starts a fresh conversation", note)
	}
	if e.Notes != "" && validID(s.ID) {
		from := filepath.Join(notesDir(), "archive", e.Notes)
		if _, err := os.Stat(padPath(s.ID)); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(from, padPath(s.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
				note = joinNotes("Couldn't bring back its notes: "+err.Error(), note)
			}
		}
	}

	var cur *Session
	if !m.onHeader && m.sel >= 0 && m.sel < len(m.sessions) {
		cur = m.sessions[m.sel]
	}
	at := len(m.sessions)
	var orig *Session
	if e.Replaced {
		if i := slices.IndexFunc(m.sessions, func(o *Session) bool { return o.ID == e.OriginalID }); i >= 0 {
			orig = m.sessions[i]
		}
	}
	switch {
	case orig != nil:
		s.Group, s.Color = orig.group(), orig.color()
		at = m.indexOf(orig) + 1
	case s.Group != "" && m.groupByName(s.Group) != nil:
		at = m.groupEnd(s.Group)
	default:
		s.Group = ""
	}
	s.Restored, s.RestoreNote = true, note
	s.status = StatusExited
	s.detail = s.restingDetailLocked()
	s.dirty = m.dirty
	m.sessions = slices.Insert(m.sessions, at, s)
	m.normalize()
	if i := m.indexOf(cur); i >= 0 {
		m.sel = i
	} else if m.sel >= len(m.sessions) {
		m.sel = max(len(m.sessions)-1, 0)
	}
	if m.archView != nil {
		delete(m.archView.previews, e.ID())
	}
	_ = m.saveSessions()
	if err := m.saveArchive(); err != nil {
		note = joinNotes("Couldn't save the archive: "+err.Error(), note)
	}
	where := "the list"
	if g := s.group(); g != "" {
		where = g
	}
	text := fmt.Sprintf("Restored %q to %s", s.Name, where)
	if note != "" {
		text += ". " + note
	}
	m.setFlash(text)
}

func joinNotes(a, b string) string {
	if b == "" {
		return a
	}
	return a + ". " + b
}

// Mouse -------------------------------------------------------------------------------

// archiveButtonSpan is where a footer button was drawn, and its key.
type archiveButtonSpan struct {
	x0, x1 int
	key    string
}

// archiveMouse handles the mouse while the archive is open: the wheel moves
// through the rows or scrolls the preview, a click picks a row or a footer
// button.
func (m *model) archiveMouse(msg tea.MouseMsg) tea.Cmd {
	ms := msg.Mouse()
	v := m.archView
	sw := m.sidebarWidth()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		delta := 0
		switch ms.Button {
		case tea.MouseWheelUp:
			delta = -1
		case tea.MouseWheelDown:
			delta = 1
		}
		if ms.X < sw {
			m.moveArchiveSel(delta)
		} else {
			v.off = max(v.off-delta*wheelLines, 0)
		}
	case tea.MouseClickMsg:
		if ms.Button != tea.MouseLeft {
			return nil
		}
		if ms.Y == m.height-1 {
			for _, b := range v.buttons {
				if ms.X >= b.x0 && ms.X < b.x1 {
					return m.archiveKey(tea.KeyPressMsg{Code: []rune(b.key)[0], Text: b.key})
				}
			}
			return nil
		}
		if ms.X < sw && ms.Y >= 2 {
			rows := m.archiveRows()
			if r := v.scroll + (ms.Y-2)/rowsPerSession; r >= 0 && r < len(rows) {
				if rows[r].ID() != v.selID {
					v.selID, v.off = rows[r].ID(), 0
				}
			}
		}
	}
	return nil
}

// Drawing -----------------------------------------------------------------------------

// archivedAge is "archived 3d ago", or "archived just now".
func archivedAge(at, now time.Time) string {
	d := now.Sub(at)
	if d < time.Minute {
		return "archived just now"
	}
	return "archived " + shortAge(d) + " ago"
}

// archiveColor is the color a row is drawn in: its own, else its group's.
func (m *model) archiveColor(s *Session) string {
	if h := colorHex(s.Color); h != "" {
		return h
	}
	return m.groupColor(s.Group)
}

// renderArchiveList is the archive in the list's place.
func (m *model) renderArchiveList(w, h int) []string {
	v := m.archView
	rows := m.archiveRows()
	head := stTitle.Render(" Archive") + stMuted.Render(fmt.Sprintf(" · %d", len(m.archiveStore().Entries)))
	switch {
	case v.filterInput != nil:
		head = " " + v.filterInput.View()
	case v.filter != "":
		head += " " + lipgloss.NewStyle().Foreground(colAccent).Render("/"+v.filter) + stMuted.Render(" · esc clears")
	}
	lines := []string{fit(head, w), stBorder.Render(strings.Repeat("─", w))}
	if len(rows) == 0 {
		blank := strings.Repeat(" ", w)
		if v.filter != "" {
			lines = append(lines, blank, fit(stMuted.Render(" Nothing matches."), w), fit(stMuted.Render(" esc clears the filter."), w))
		} else {
			lines = append(lines, blank, fit(stMuted.Render(" The archive is empty."), w), fit(stMuted.Render(" x in the list archives a"), w), fit(stMuted.Render(" session; A goes back."), w))
		}
	}
	avail := max((h-len(lines))/rowsPerSession, 1)
	sel := m.archiveSel(rows)
	if sel >= 0 {
		if sel < v.scroll {
			v.scroll = sel
		}
		if sel >= v.scroll+avail {
			v.scroll = sel - avail + 1
		}
	}
	v.scroll = min(max(v.scroll, 0), max(len(rows)-avail, 0))
	bw := 0
	for _, e := range rows {
		if m.archiveColor(e.Session) != "" {
			bw = 1
			break
		}
	}
	cw := w - bw
	now := time.Now()
	for r := v.scroll; r < len(rows) && r < v.scroll+avail; r++ {
		e := rows[r]
		s := e.Session
		selected := r == sel
		pending := ""
		if v.pending[e.ID()] {
			pending = stMuted.Render("  restoring…")
		}
		notes := ""
		if e.Notes != "" {
			notes = stMuted.Render("✎") + " "
		}
		row1 := " " + lipgloss.NewStyle().Bold(true).Render(s.Name) + pending
		row1 = fit(row1, cw-ansi.StringWidth(notes)) + notes
		row2 := fit("   "+archiveRowDetail(e, v.gone[e.ID()], now, cw-4), cw)
		row3 := fit("   "+archivePlace(s, cw-3), cw)
		if selected {
			marker := lipgloss.NewStyle().Foreground(colAccent).Render("▌")
			row1 = marker + onBackground(fit(ansi.Cut(row1, 1, cw), cw-1), selBgSeq)
			row2 = marker + onBackground(fit(ansi.Cut(row2, 1, cw), cw-1), selBgSeq)
			row3 = marker + onBackground(fit(ansi.Cut(row3, 1, cw), cw-1), selBgSeq)
		}
		if bw > 0 {
			bar := colorBar(m.archiveColor(s), selected, false)
			row1, row2, row3 = bar+row1, bar+row2, bar+row3
		}
		lines = append(lines, row1, row2, row3)
	}
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:h]
}

// archiveRowDetail is a row's second line, in w cells: when it was
// archived, whether it's a conversation R replaced, and whether its
// transcript is gone. Short of room, "archived" goes first, then
// "earlier conversation" shortens and then goes.
func archiveRowDetail(e *archiveEntry, gone bool, now time.Time, w int) string {
	age := archivedAge(e.Archived, now)
	tags := []string{"", ""}
	if e.Replaced {
		tags[0] = "earlier conversation"
	}
	if gone {
		tags[1] = "transcript gone"
	}
	render := func(age string, tags []string) (string, int) {
		out, n := stMuted.Render(age), ansi.StringWidth(age)
		for i, t := range tags {
			if t == "" {
				continue
			}
			st := stMuted
			if i == 1 {
				st = lipgloss.NewStyle().Foreground(colError)
			}
			out += stMuted.Render(" · ") + st.Render(t)
			n += 3 + ansi.StringWidth(t)
		}
		return out, n
	}
	short := strings.TrimPrefix(age, "archived ")
	for _, try := range []struct {
		age  string
		tags []string
	}{
		{age, tags},
		{age, []string{strings.Replace(tags[0], " conversation", "", 1), tags[1]}},
		{short, []string{strings.Replace(tags[0], " conversation", "", 1), tags[1]}},
		{short, []string{"", tags[1]}},
	} {
		if out, n := render(try.age, try.tags); n <= w {
			return out
		}
	}
	out, _ := render(short, []string{"", tags[1]})
	return out
}

// archivePlace is a row's third line: the branch and repo of a worktree
// session ("⎇ quiet-otter · S:\src\cli"), else its folder, with aliases.
func archivePlace(s *Session, w int) string {
	if s.Worktree != "" && s.Branch != "" {
		repo := s.RepoRoot
		if repo == "" {
			repo = s.CodeRepo
		}
		b := worktreeMark + s.Branch
		rest := max(w-ansi.StringWidth(b)-3, 4)
		return stBranch.Render(b) + stMuted.Render(" · "+shortDir(repo, rest))
	}
	return stMuted.Render(shortDir(s.Dir, w))
}

// renderArchivePreview is the main pane while the archive is open: the
// selected row's conversation, drawn as v draws it, else its saved output.
func (m *model) renderArchivePreview(w, h int) []string {
	v := m.archView
	e := m.archiveSelected()
	var lines []string
	pad := func() []string {
		for len(lines) < h {
			lines = append(lines, strings.Repeat(" ", w))
		}
		return lines[:h]
	}
	if e == nil {
		lines = append(lines, fit(stTitle.Render(" Archive"), w), "", fit(stMuted.Render("  Sessions you remove with x come here, and so do the conversations R replaces."), w),
			fit(stMuted.Render("  Select one to see its conversation; enter brings it back. esc or A goes back to the list."), w))
		return pad()
	}
	s := e.Session
	now := time.Now()
	nameStyle := lipgloss.NewStyle().Bold(true)
	if c := m.archiveColor(s); c != "" {
		nameStyle = nameStyle.Foreground(lipgloss.Color(c))
	}
	what := archivedAge(e.Archived, now)
	if e.Replaced {
		what = "earlier conversation, replaced by R · " + what
	}
	header := " " + nameStyle.Render(s.Name) + stMuted.Render("  "+s.Agent) +
		lipgloss.NewStyle().Foreground(colWorking).Render("  "+what+" · ⏎ un-archive · x delete")
	if s.Group != "" {
		header += stMuted.Render("  group " + s.Group)
	}
	if s.Branch != "" {
		header += "  " + stBranch.Render(worktreeMark+s.Branch)
	}
	if c := costLabel(s.Cost, costConfigNow().show); c != "" {
		header += stMuted.Render("  " + c)
	}
	header += stMuted.Render("  " + displayPath(s.Dir))
	lines = append(lines, fit(header, w))
	rows := h - 1

	if v.gone[e.ID()] {
		warn := lipgloss.NewStyle().Foreground(colError)
		lines = append(lines, "", fit(warn.Render("  Transcript gone: Claude has already deleted this conversation (its cleanup period)."), w),
			fit(stMuted.Render("  Un-archiving brings back the entry and its notes, and starts a fresh conversation."), w))
		if hist := m.archivePreviewOf(e); hist != nil && hist.screen != nil && len(hist.screen.lines) > 0 {
			lines = append(lines, "")
			lines = append(lines, savedView(hist.screen.lines, w, max(h-len(lines), 0), v.off)...)
		}
		return pad()
	}
	hist := m.archivePreviewOf(e)
	switch {
	case hist == nil:
		lines = append(lines, "", fit(stMuted.Render("  Loading…"), w))
	case len(hist.conv) > 0:
		v.off = min(v.off, hist.convScroll(w, rows))
		lines = append(lines, conversationView(hist.convBody(w), hist.convAt, w, rows, v.off, now)...)
	case hist.screen != nil && len(hist.screen.lines) > 0:
		v.off = min(v.off, max(len(hist.screen.lines)-rows, 0))
		lines = append(lines, savedView(hist.screen.lines, w, rows, v.off)...)
	default:
		lines = append(lines, "", fit(stMuted.Render("  Nothing was saved from this session. enter brings it back."), w))
	}
	return pad()
}

// archivePreviewOf is a row's saved output and conversation, loading them
// in the background the first time (nil until then).
func (m *model) archivePreviewOf(e *archiveEntry) *history {
	v := m.archView
	if p := v.previews[e.ID()]; p != nil {
		return p.get()
	}
	p := &archivePreview{}
	v.previews[e.ID()] = p
	id, tr := e.ID(), e.Session.transcriptPathLocked()
	dirty := m.dirty
	go func() {
		h := &history{}
		if validID(id) {
			h.screen, _ = loadScreenFile(screenPath(id))
		}
		if tr != "" {
			h.conv, h.convCut, h.convAt, _ = readConversation(tr)
		}
		p.mu.Lock()
		p.hist = h
		p.mu.Unlock()
		if dirty != nil {
			dirty.Store(true)
		}
	}()
	return nil
}

// archiveFooter is the footer while the archive is open: its buttons,
// which can be clicked, then the hints or the latest message.
func (m *model) archiveFooter(w int) string {
	v := m.archView
	if v.filterInput != nil {
		v.buttons = nil
		return fit(stMuted.Render(" type to filter · enter keep · esc clear"), w)
	}
	btn := lipgloss.NewStyle().Foreground(colAccent).Reverse(true)
	off := stMuted.Reverse(true)
	empty := len(m.archiveStore().Entries) == 0
	out := " "
	x := 1
	v.buttons = v.buttons[:0]
	for _, b := range []struct{ label, key string }{{"⏎ Un-archive", "u"}, {"D Delete old", "D"}, {"X Remove all", "X"}} {
		text := " " + b.label + " "
		st := btn
		if empty || (b.key == "u" && m.archiveSelected() == nil) {
			st = off
		}
		out += st.Render(text) + " "
		n := ansi.StringWidth(text)
		v.buttons = append(v.buttons, archiveButtonSpan{x0: x, x1: x + n, key: b.key})
		x += n + 1
	}
	if m.flash != "" && time.Since(m.flashAt) < 4*time.Second {
		return fit(out+" "+lipgloss.NewStyle().Foreground(colError).Render(displayPathsIn(m.flash)), w)
	}
	return fit(out+stMuted.Render(footerHints(helpArchive, false)), w)
}
