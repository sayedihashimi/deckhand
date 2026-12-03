//go:build e2e

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type savedRestart struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	NameSource      string          `json:"name_source"`
	ClaudeSessionID string          `json:"claude_session_id"`
	PreviousIDs     []string        `json:"previous_session_ids"`
	ForkedFrom      string          `json:"forked_from"`
	Color           string          `json:"color"`
	Cost            json.RawMessage `json:"cost"`
}

func readSavedRestart(t *testing.T, home string) []savedRestart {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []savedRestart
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// waitHookIDNot waits until a session's latest hook event carries a Claude
// session ID other than not, and returns it.
func waitHookIDNot(t *testing.T, home, id, not string, timeout time.Duration) string {
	t.Helper()
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		data, err := os.ReadFile(filepath.Join(home, "sessions", id, "status.json"))
		if err != nil {
			continue
		}
		var ev struct {
			ClaudeSessionID string `json:"claude_session_id"`
		}
		if json.Unmarshal(data, &ev) == nil && ev.ClaudeSessionID != "" && ev.ClaudeSessionID != not {
			return ev.ClaudeSessionID
		}
	}
	t.Fatalf("no hook event for session %s with an ID other than %s", id, not)
	return ""
}

// R restarts the selected session with a new conversation in the same
// entry: first an exited one, then the same one while it runs. n and esc
// cancel. The entry keeps its deckhand ID, place, color and notes; the
// fake Claude (testdata/hookapp) gets a new --session-id each time and no
// --resume, and the old IDs go to previous_session_ids.
func TestE2ERestartFresh(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "claude.exe"), "./testdata/hookapp").CombinedOutput(); err != nil {
		t.Fatalf("build hookapp: %v\n%s", err, out)
	}
	proj := filepath.Join(t.TempDir(), "proj-r")
	other := filepath.Join(t.TempDir(), "proj-other")
	for _, d := range []string{proj, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(proj, "hookapp.txt"), []byte("event SessionStart\nsay hookapp ready\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	const id = "rst-0001"
	const oldID = "11111111-2222-3333-4444-555555555555"
	saved := fmt.Sprintf(`[{"id":%q,"name":"Old title","name_source":"ai","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z","claude_session_id":%q,"started":true,"color":"teal","forked_from":"some-0001","cost":{"convs":{%q:{"usd":7.25}}}},
{"id":"other-0001","name":"proj-other","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z","claude_session_id":"other-0001"}]`, id, proj, oldID, oldID, other)
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(home, "notes", id+".md")
	if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("remember the retries"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := bin + ";" + os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, envWith(home, path), t.TempDir())

	h.waitFor("⏎ resume · ⇧⏎ new", 10*time.Second)
	h.waitFor("$7.25", 5*time.Second)

	// n and esc cancel.
	const exitedAsk = `Restart "Old title" with a new conversation? Y/n`
	for _, k := range []string{"n", "\x1b"} {
		h.send("R")
		h.waitFor(exitedAsk, 5*time.Second)
		h.send(k)
		h.waitGone(exitedAsk, 5*time.Second)
	}
	time.Sleep(300 * time.Millisecond)
	if list := readSavedRestart(t, home); list[0].ClaudeSessionID != oldID || len(list[0].PreviousIDs) != 0 || list[0].Name != "Old title" {
		t.Fatalf("cancel changed it: %+v", list[0])
	}
	if strings.Contains(h.screen(), "hookapp ready") {
		t.Fatalf("cancel started it; screen:\n%s", h.screen())
	}

	// Exited: enter restarts it fresh.
	h.send("R")
	h.waitFor(exitedAsk, 5*time.Second)
	h.send("\r")
	h.waitFor("hookapp ready", 15*time.Second)
	first := waitHookIDNot(t, home, id, oldID, 10*time.Second)
	list := readSavedRestart(t, home)
	if len(list) != 2 || list[0].ID != id || list[1].ID != "other-0001" {
		t.Fatalf("the entry should stay first: %+v", list)
	}
	s := list[0]
	if s.ClaudeSessionID != first || !slices.Equal(s.PreviousIDs, []string{oldID}) {
		t.Fatalf("after R on an exited session: %+v (hooks report %s)", s, first)
	}
	if s.Name != "proj-r" || s.NameSource != "folder" || s.ForkedFrom != "" || s.Color != "teal" || strings.Contains(string(s.Cost), oldID) {
		t.Fatalf("after R: %+v", s)
	}
	if data, err := os.ReadFile(notes); err != nil || string(data) != "remember the retries" {
		t.Fatalf("notes: %q, %v", data, err)
	}

	// Running: the prompt says it ends it, and enter restarts it fresh.
	h.send(keyF5)
	h.waitGone("$7.25", 5*time.Second)
	const runningAsk = `End "proj-r" and restart it with a new conversation? Y/n`
	h.send("R")
	h.waitFor(runningAsk, 5*time.Second)
	h.send("\x1b")
	h.waitGone(runningAsk, 5*time.Second)
	h.send("R")
	h.waitFor(runningAsk, 5*time.Second)
	h.send("\r")
	second := waitHookIDNot(t, home, id, first, 15*time.Second)
	h.waitFor("hookapp ready", 10*time.Second)
	time.Sleep(300 * time.Millisecond)
	list = readSavedRestart(t, home)
	if len(list) != 2 || list[0].ID != id || list[0].ClaudeSessionID != second || second == oldID ||
		!slices.Equal(list[0].PreviousIDs, []string{oldID, first}) {
		t.Fatalf("after R on a running session: %+v (hooks report %s)", list, second)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatalf("notes: %v", err)
	}
	t.Logf("after the restarts:\n%s", h.screen())

	h.send(keyF5 + "q")
	h.waitFor("Quit and end 1 running", 5*time.Second)
	h.send("y")
	h.waitExit(15 * time.Second)
}
