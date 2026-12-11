package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
)

// Restarting fresh (R, #100): the selected session starts over with a new
// conversation in the same list entry. It's shift+enter in place: the same
// agent and folder, a new Claude session ID and no --resume (a custom agent
// runs its normal command, not its resume one), and the entry keeps its
// place, group, color, scratch pad, worktree and branch.
//
// The entry keeps its deckhand ID (Session.ID). That ID names its folder
// under sessions\ (hooks, status line, saved output) and its notes file
// (notes\<id>.md), so the pad stays with it. Only the Claude session ID
// (Session.ClaudeSessionID) changes. A new session starts with the two
// equal (newSession), which is why they can look like one ID, but they
// are separate fields and Claude only ever sees the second one. The old
// Claude ID goes on the end of PreviousSessionIDs, and the old
// conversation becomes a row in the archive (archive.go), with the saved
// output, so it can be brought back as an entry of its own; its transcript
// stays on disk.
//
// A running session's process is ended first, as K does. Its exit saves
// its output (waitLoop), so the reset waits for the exit and then removes
// what belongs to the old conversation: the saved output, the status files,
// the cost, the conversation view and the details read from its transcript.

// restartWait is how long R waits for a running session's process to end.
const restartWait = 10 * time.Second

// restartReadyMsg says a session R is restarting has stopped running (or
// that the wait gave up), so it can start fresh.
type restartReadyMsg struct{ s *Session }

// askRestartFresh (R) asks before restarting the selected session with a
// new conversation. On a group header it does nothing.
func (m *model) askRestartFresh() {
	if m.onHeader {
		return
	}
	s := m.current()
	if s == nil {
		return
	}
	if s.preparing.Load() {
		m.setFlash("Still creating its worktree; wait for it to finish")
		return
	}
	if s.closing.Load() {
		m.setFlash("Still removing it; wait for it to finish")
		return
	}
	if _, ok := s.agent(); !ok {
		m.setFlash(fmt.Sprintf("Couldn't restart: unknown agent %q (was it removed from the config?)", s.Agent))
		return
	}
	text := fmt.Sprintf("Restart %q with a new conversation? Y/n", s.Name)
	if s.Running() {
		text = fmt.Sprintf("End %q and restart it with a new conversation? Y/n", s.Name)
	}
	m.confirm = &confirmPrompt{text: text, defaultYes: true, action: func(m *model) tea.Cmd {
		return m.restartFresh(s) // by pointer: the list can change while it asks
	}}
}

// restartFresh ends s if it's running, then starts it fresh once it has
// stopped (restartReady).
func (m *model) restartFresh(s *Session) tea.Cmd {
	if m.indexOf(s) < 0 {
		return nil
	}
	if !s.Running() {
		return m.restartReady(s)
	}
	s.Kill()
	return waitForRestart(s, restartWait)
}

// waitForRestart waits up to d for s to stop running and for any
// background poll of it to finish, then reports restartReadyMsg.
func waitForRestart(s *Session, d time.Duration) tea.Cmd {
	return func() tea.Msg {
		deadline := time.Now().Add(d)
		for (s.Running() || s.polling.Load()) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		return restartReadyMsg{s}
	}
}

// restartReady resets s to a fresh conversation and starts it. It runs on
// the model's goroutine, which is the only one that starts polls
// (MaybePoll), so with no poll running none can write the old
// conversation's details back after the reset.
func (m *model) restartReady(s *Session) tea.Cmd {
	if m.indexOf(s) < 0 {
		return nil // removed while it was ending
	}
	if s.Running() {
		m.setFlash(fmt.Sprintf("Couldn't end %q, so it wasn't restarted", s.Name))
		return nil
	}
	if s.polling.Load() {
		return waitForRestart(s, restartWait)
	}
	m.archiveReplaced(s) // before the reset, which clears what it keeps
	s.resetConversation()
	w, h := m.sessionSize(s)
	err := startSession(s, w, h, false, m.dirty)
	_ = m.saveSessions() // the reset is saved even if the start failed
	if err != nil {
		m.setFlash("Couldn't start: " + err.Error())
		return nil
	}
	if m.current() == s {
		m.focus = focusTerminal
	}
	return nil
}

// freshNameLocked is the name a session's name goes back to: its worktree's
// branch, or its folder's name.
func (s *Session) freshNameLocked() string {
	if s.Worktree != "" && s.Branch != "" {
		return s.Branch
	}
	return sessionName(s.Dir)
}

// resetConversation clears what belongs to the session's conversation, so
// its next start is a fresh one. The session isn't running, and no poll of
// it is (restartReady). The entry's ID, place, group, color, pad, worktree
// and branch stay.
func (s *Session) resetConversation() {
	s.mu.Lock()
	a, _ := s.agent()
	if s.Started && s.ClaudeSessionID != "" {
		if n := len(s.PreviousSessionIDs); n == 0 || s.PreviousSessionIDs[n-1] != s.ClaudeSessionID {
			s.PreviousSessionIDs = append(s.PreviousSessionIDs, s.ClaudeSessionID)
		}
	}
	s.ClaudeSessionID = ""
	if a.Claude {
		s.ClaudeSessionID = uuid.NewString()
	}
	// Not started, so Start keeps the new ID and doesn't resume, and the
	// list says ⏎ restart rather than ⏎ resume if the start fails.
	s.Started = false
	s.TranscriptPath = ""
	s.ForkedFrom, s.forkOf, s.forkHint = "", "", ""
	s.Cost = nil
	s.costChanged.Store(false)
	// A name from Claude's title goes back to the folder's and follows the
	// new conversation's title; a name set with r is kept. The titles seen
	// are from no conversation yet, so the new one's first /rename counts.
	switch s.nameSourceLocked() {
	case nameAI, nameClaude, nameFolder:
		s.Name, s.NameSource = s.freshNameLocked(), nameFolder
	}
	s.Title = &titleSeen{}
	git := s.info.git
	s.info = sessionInfo{git: git}
	s.summary = ""
	s.trStamp = ""
	s.trCost = transcriptCost{}
	s.trTitle = titleScan{}
	s.statusSeq = 0
	s.lastPoll = time.Time{} // read the new conversation's details soon
	s.hist = nil
	s.wantConv = false
	s.scrollOff = 0
	s.unread = false
	s.notice = nil
	id := s.ID
	s.mu.Unlock()

	if validID(id) {
		dir := sessionDir(id)
		for _, f := range []string{screenFile, statusFileName, "status.json"} {
			_ = os.Remove(filepath.Join(dir, f))
		}
	}
}
