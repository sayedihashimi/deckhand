package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
)

func restartKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'R', Text: "R"} }

// restartModel is three sessions with the middle one a Claude session that
// has had a conversation: named by Claude's title, in a group, colored,
// with notes, a cost, saved output and a fork's origin.
func restartModel(t *testing.T) (*model, *Session) {
	t.Helper()
	m := testModel("api", "docs", "web")
	m.width, m.height = 120, 32
	s := m.sessions[1]
	id := uuid.NewString()
	s.ID, s.ClaudeSessionID = id, id // as newSession makes them
	s.Agent, s.Dir = "claude", `C:\src\docs-repo`
	s.Name, s.NameSource = "Fix the login bug", nameAI
	s.Title = &titleSeen{Conv: id}
	s.Started = true
	s.Group, s.Color = "work", "teal"
	s.TranscriptPath = `C:\x\` + id + ".jsonl"
	s.ForkedFrom = "some-original"
	s.PreviousSessionIDs = []string{"older-conversation"}
	s.Cost = &sessionCost{}
	s.wantConv = true
	m.sel = 1
	if err := writePadFile(id, "ask about retries", false); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sessionDir(id), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{screenFile, statusFileName} {
		if err := os.WriteFile(filepath.Join(sessionDir(id), f), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return m, s
}

// R then enter keeps the entry (its deckhand ID, place, group, color and
// notes) and gives it a new Claude conversation, started without resuming,
// with the old one remembered. A running session is ended first.
func TestRestartFreshKeepsEntry(t *testing.T) {
	for _, running := range []bool{false, true} {
		started := fakeStart(t)
		m, s := restartModel(t)
		id, oldConv := s.ID, s.ClaudeSessionID
		s.running = running

		m.handleKey(restartKey())
		if m.confirm == nil || !m.confirm.defaultYes || !strings.Contains(m.confirm.text, `"Fix the login bug"`) || !strings.HasSuffix(m.confirm.text, "with a new conversation? Y/n") {
			t.Fatalf("running=%v: confirm %+v", running, m.confirm)
		}
		if running != strings.HasPrefix(m.confirm.text, "End ") {
			t.Errorf("running=%v: the prompt should say it ends a running session: %q", running, m.confirm.text)
		}
		_, cmd := m.handleKey(key("enter"))
		if running {
			// It waits for the process to end (here, by hand) before the start.
			if len(*started) != 0 || cmd == nil {
				t.Fatalf("started %d before the old process ended", len(*started))
			}
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}
		runCmd(m, cmd)

		if len(*started) != 1 || (*started)[0] != s {
			t.Fatalf("running=%v: started %d", running, len(*started))
		}
		if len(m.sessions) != 3 || m.sessions[1] != s || m.sel != 1 || m.sessions[0].Name != "api" || m.sessions[2].Name != "web" {
			t.Fatalf("running=%v: the entry should stay in its place (sel %d)", running, m.sel)
		}
		if s.ID != id || s.Group != "work" || s.Color != "teal" || s.Dir != `C:\src\docs-repo` || s.Agent != "claude" {
			t.Errorf("running=%v: entry changed: %+v", running, s)
		}
		if !m.padHasNotes(s) {
			t.Errorf("running=%v: the notes should stay", running)
		}
		if s.ClaudeSessionID == "" || s.ClaudeSessionID == oldConv || s.ClaudeSessionID == id {
			t.Errorf("running=%v: want a new Claude session ID, got %q", running, s.ClaudeSessionID)
		}
		if want := []string{"older-conversation", oldConv}; !slices.Equal(s.PreviousSessionIDs, want) {
			t.Errorf("running=%v: previous_session_ids %v, want %v", running, s.PreviousSessionIDs, want)
		}
		if s.Name != "docs-repo" || s.NameSource != nameFolder {
			t.Errorf("running=%v: name %q (%s), want the folder's", running, s.Name, s.NameSource)
		}
		if s.Cost != nil || s.ForkedFrom != "" || s.TranscriptPath != "" || s.wantConv || s.hist != nil {
			t.Errorf("running=%v: the old conversation's details are left: cost %v, forked_from %q, transcript %q", running, s.Cost, s.ForkedFrom, s.TranscriptPath)
		}
		for _, f := range []string{screenFile, statusFileName} {
			if _, err := os.Stat(filepath.Join(sessionDir(id), f)); err == nil {
				t.Errorf("running=%v: %s is still there", running, f)
			}
		}
		if m.focus != focusTerminal {
			t.Errorf("running=%v: focus %v", running, m.focus)
		}
		// It's saved, with the old conversation in previous_session_ids.
		data, err := os.ReadFile(storePath())
		if err != nil || !strings.Contains(string(data), `"previous_session_ids"`) || !strings.Contains(string(data), oldConv) {
			t.Errorf("running=%v: sessions.json: %v\n%s", running, err, data)
		}
	}
}

// The new Claude session ID is the one the start uses, and nothing tells
// it to resume or fork.
func TestRestartFreshLaunchIsFresh(t *testing.T) {
	_ = fakeStart(t)
	m, s := restartModel(t)
	s.forkOf = "a-fork-source"
	m.handleKey(restartKey())
	_, cmd := m.handleKey(key("enter"))
	runCmd(m, cmd)
	a, _ := s.agent()
	a.Exe = "git" // on PATH, unlike claude on CI
	spec, err := buildLaunch(a, s.ID, s.ClaudeSessionID, false, launchExtras{})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(spec.args, " ")
	if strings.Contains(args, "--resume") || strings.Contains(args, "--fork-session") || !strings.Contains(args, "--session-id "+s.ClaudeSessionID) {
		t.Errorf("args: %s", args)
	}
	if s.forkOf != "" {
		t.Errorf("forkOf %q: the start would copy a conversation", s.forkOf)
	}
}

// A name set with r is kept; a worktree session's name from Claude's
// title goes back to its branch.
func TestRestartFreshNames(t *testing.T) {
	_ = fakeStart(t)
	m, s := restartModel(t)
	s.Name, s.NameSource = "my api work", nameUser
	m.handleKey(restartKey())
	_, cmd := m.handleKey(key("enter"))
	runCmd(m, cmd)
	if s.Name != "my api work" || s.NameSource != nameUser {
		t.Errorf("user name: %q (%s)", s.Name, s.NameSource)
	}

	m, s = restartModel(t)
	s.Name, s.NameSource = "Renamed in Claude", nameClaude
	s.Worktree, s.Branch = `C:\src\docs-repo.worktrees\quiet-otter`, "quiet-otter"
	m.handleKey(restartKey())
	_, cmd = m.handleKey(key("enter"))
	runCmd(m, cmd)
	if s.Name != "quiet-otter" || s.NameSource != nameFolder || s.Branch != "quiet-otter" || s.Worktree == "" {
		t.Errorf("worktree: %q (%s), branch %q", s.Name, s.NameSource, s.Branch)
	}
}

// A custom agent has no Claude session ID: it just starts again, with its
// normal command.
func TestRestartFreshCustomAgent(t *testing.T) {
	started := fakeStart(t)
	m := testModel("shell")
	s := m.sessions[0]
	s.Started = true
	m.handleKey(restartKey())
	_, cmd := m.handleKey(key("enter"))
	runCmd(m, cmd)
	if len(*started) != 1 || s.ClaudeSessionID != "" || len(s.PreviousSessionIDs) != 0 || s.Name != "shell" {
		t.Errorf("started %d, claude id %q, previous %v, name %q", len(*started), s.ClaudeSessionID, s.PreviousSessionIDs, s.Name)
	}
}

// n and esc cancel; a running session isn't ended.
func TestRestartFreshCancel(t *testing.T) {
	for _, k := range []string{"n", "esc"} {
		started := fakeStart(t)
		m, s := restartModel(t)
		s.running = true
		conv := s.ClaudeSessionID
		m.handleKey(restartKey())
		kp := key(k)
		if k == "n" {
			kp = tea.KeyPressMsg{Code: 'n', Text: "n"}
		}
		_, cmd := m.handleKey(kp)
		runCmd(m, cmd)
		if m.confirm != nil || len(*started) != 0 || !s.Running() || s.ClaudeSessionID != conv ||
			s.Name != "Fix the login bug" || len(s.PreviousSessionIDs) != 1 || s.Cost == nil {
			t.Errorf("%s: should cancel, got started %d, %+v", k, len(*started), s)
		}
	}
}

// R on a group header does nothing.
func TestRestartFreshOnHeader(t *testing.T) {
	started := fakeStart(t)
	m, _ := restartModel(t)
	m.onHeader, m.selHeader = true, "work"
	m.handleKey(restartKey())
	if m.confirm != nil || len(*started) != 0 {
		t.Errorf("header: confirm %+v, started %d", m.confirm, len(*started))
	}
}

// A temporary instance saves nothing: not sessions.json, and not the
// notes it never loaded.
func TestRestartFreshTemporarySavesNothing(t *testing.T) {
	started := fakeStart(t)
	m := testModel("api")
	m.temp = true
	s := m.sessions[0]
	s.ID, s.Agent, s.Started = uuid.NewString(), "claude", true
	s.ClaudeSessionID = s.ID
	m.handleKey(restartKey())
	_, cmd := m.handleKey(key("enter"))
	runCmd(m, cmd)
	if len(*started) != 1 {
		t.Fatalf("started %d", len(*started))
	}
	if _, err := os.Stat(storePath()); err == nil {
		t.Error("a temporary instance wrote sessions.json")
	}
	if _, err := os.Stat(notesDir()); err == nil {
		t.Error("a temporary instance wrote notes")
	}
}
