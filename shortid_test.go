package main

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestShortID(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		{"", ""},
		{"a", "a"},
		{"abc-1", "abc-1"},
		{"abcdefg", "abcdefg"},
		{"abcdefgh", "abcdefgh"},
		{"abcdefghi", "abcdefgh"},
		{"0f8fad5b-d9cb-469f-a165-70867728950e", "0f8fad5b"},
		{"äöüßéèêëç", "äöüßéèêë"}, // cut at a character, not a byte
	} {
		if got := shortID(c.id); got != c.want {
			t.Errorf("shortID(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}

func TestNoWorktreeEmptyReason(t *testing.T) {
	s := &Session{ID: "w1", Dir: t.TempDir(), RepoRoot: t.TempDir(), Worktree: "x", Branch: "b"}
	if got := noWorktree(s, ""); !strings.HasPrefix(got, ", so it resumes in ") {
		t.Errorf("noWorktree with no reason = %q", got)
	}
	if got := noWorktree(s, "the branch b is gone"); !strings.HasPrefix(got, "The branch b is gone, so it resumes in ") {
		t.Errorf("noWorktree = %q", got)
	}
}

// TestShortIDHelperProcess is the agent TestShortSessionID starts: it hides
// and shows the cursor (mode changes, which deckhand logs), then waits.
func TestShortIDHelperProcess(t *testing.T) {
	if os.Getenv("DECKHAND_SHORTID_HELPER") != "1" {
		t.Skip("run by TestShortSessionID")
	}
	fmt.Print("\x1b[?25l\x1b[?25hready")
	time.Sleep(3 * time.Second)
	os.Exit(0)
}

// TestShortSessionID starts a session whose ID is shorter than 8 characters,
// pastes into it, sends it a notification, and checks nothing panics (#120).
func TestShortSessionID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DECKHAND_HOME", home)
	t.Setenv("DECKHAND_SHORTID_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{ID: "ab1", Name: "short", Agent: "helper", Dir: t.TempDir(), Created: time.Now()}
	s.override = &Agent{Name: "helper", Exe: exe, Args: []string{"-test.run=^TestShortIDHelperProcess$"}}
	var dirty atomic.Bool
	if err := s.Start(80, 24, false, &dirty); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		s.Kill()
		for end := time.Now().Add(5 * time.Second); s.Running() && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
	})
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		s.mu.Lock()
		out := !s.lastOutput.IsZero()
		s.mu.Unlock()
		if out {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Paste("x") // through copyInput, which logs the bytes with the ID

	t.Setenv("DECKHAND_NOTIFY_LOG", "")
	var tag string
	old := notifyToast
	notifyToast = func(title, body, tg string) error {
		tag = tg
		return fmt.Errorf("no toasts in tests")
	}
	t.Cleanup(func() { notifyToast = old })
	sendNotice(s, notice{kind: noticeWaiting, detail: "permission: Bash"})
	if tag != "ab1" {
		t.Errorf("toast tag = %q, want %q", tag, "ab1")
	}
}
