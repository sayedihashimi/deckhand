//go:build e2e

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// archiveE2EClaude builds the fake Claude (testdata/hookapp) and returns
// the PATH to run deckhand with.
func archiveE2EClaude(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "claude.exe"), "./testdata/hookapp").CombinedOutput(); err != nil {
		t.Fatalf("build hookapp: %v\n%s", err, out)
	}
	return bin + ";" + os.Getenv("SystemRoot") + `\System32`
}

// waitHookIDIs waits until a session's latest hook event carries the Claude
// session ID want.
func waitHookIDIs(t *testing.T, home, id, want string, timeout time.Duration) {
	t.Helper()
	got := ""
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		data, err := os.ReadFile(filepath.Join(home, "sessions", id, "status.json"))
		if err != nil {
			continue
		}
		var ev struct {
			ClaudeSessionID string `json:"claude_session_id"`
		}
		if json.Unmarshal(data, &ev) == nil {
			if got = ev.ClaudeSessionID; got == want {
				return
			}
		}
	}
	t.Fatalf("session %s: hook events carry %q, want %q", id, got, want)
}

// savedArchive reads archive.json's rows.
func savedArchive(t *testing.T, home string) []archiveEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "archive.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Entries []archiveEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f.Entries
}

type archSession struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Group    string `json:"group"`
	Claude   string `json:"claude_session_id"`
	Restored bool   `json:"restored"`
}

func archSessions(t *testing.T, home string) []archSession {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []archSession
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// x archives a session, keeping its saved output and notes; A shows it with
// its conversation on the right; enter brings it back to the end of its
// group with ↺ and "restored from archive", while the archive stays open;
// starting it resumes its conversation and clears the marker.
func TestE2EArchive(t *testing.T) {
	exe := buildDeckhand(t)
	path := archiveE2EClaude(t)
	src := t.TempDir()
	home := t.TempDir()
	dirs := map[string]string{}
	for _, n := range []string{"api", "docs", "web"} {
		dirs[n] = filepath.Join(src, n)
		_ = os.MkdirAll(dirs[n], 0o755)
		_ = os.WriteFile(filepath.Join(dirs[n], "hookapp.txt"), []byte("event SessionStart\nsay hookapp ready in "+n+"\n"), 0o644)
	}
	const apiConv = "aaaaaaaa-1111-2222-3333-444444444444"
	tr := filepath.Join(home, "api-conv.jsonl")
	writeShotTranscript(t, tr, []map[string]any{
		{"type": "user", "message": map[string]any{"content": "fix the login redirect loop"}},
		{"type": "assistant", "message": map[string]any{"content": []map[string]any{{"type": "text", "text": "Fixed it: the **session check** runs after the refresh now."}}}},
	})
	list := []map[string]any{
		{"id": "arcapi01", "name": "api", "agent": "claude", "dir": dirs["api"], "created": "2026-01-01T00:00:00Z", "claude_session_id": apiConv, "started": true,
			"transcript_path": tr, "group": "app", "color": "teal", "cost": map[string]any{"convs": map[string]any{apiConv: map[string]any{"usd": 4.5}}}},
		{"id": "arcdoc01", "name": "docs", "agent": "claude", "dir": dirs["docs"], "created": "2026-01-01T00:00:00Z", "claude_session_id": "arcdoc01", "group": "app"},
		{"id": "arcweb01", "name": "web", "agent": "claude", "dir": dirs["web"], "created": "2026-01-01T00:00:00Z", "claude_session_id": "arcweb01"},
	}
	data, _ := json.Marshal(list)
	_ = os.WriteFile(filepath.Join(home, "sessions.json"), data, 0o600)
	_ = os.WriteFile(filepath.Join(home, "groups.json"), []byte(`{"groups":[{"name":"app"}]}`), 0o600)
	_ = os.MkdirAll(filepath.Join(home, "notes"), 0o700)
	_ = os.WriteFile(filepath.Join(home, "notes", "arcapi01.md"), []byte("ask about retries"), 0o600)
	if err := writeScreenFile(filepath.Join(home, "sessions", "arcapi01", screenFile), savedScreen{width: 100, height: 30, saved: time.Now(), lines: []string{"api's last output"}}); err != nil {
		t.Fatal(err)
	}

	h := startHarness(t, exe, envWith(home, path), src)
	h.waitFor("$4.50", 10*time.Second)

	// x on api (selected first): archived.
	h.send("x")
	h.waitFor(`Archive "api"? It leaves the list; A brings it back. Y/n · notes are kept (D deletes them)`, 5*time.Second)
	h.send("y")
	h.waitFor(`Archived "api" · A shows the archive`, 5*time.Second)
	h.waitGone("$4.50", 5*time.Second)
	if _, err := os.Stat(filepath.Join(home, "sessions", "arcapi01", screenFile)); err != nil {
		t.Fatalf("x should keep the saved output: %v", err)
	}
	if rows := savedArchive(t, home); len(rows) != 1 || rows[0].Session.ID != "arcapi01" || rows[0].Notes == "" {
		t.Fatalf("archive.json: %+v", rows)
	}

	// A: the archive, with api's conversation on the right.
	h.send("A")
	h.waitFor("Archive · 1", 5*time.Second)
	h.waitFor("archived just now", 3*time.Second)
	h.waitFor("> fix the login redirect loop", 5*time.Second)
	h.waitFor("session check", 3*time.Second)
	h.waitFor("⏎ Un-archive", 3*time.Second)
	t.Logf("the archive:\n%s", h.screen())

	// enter: back into the list, at the end of app; the archive stays open.
	h.send("\r")
	h.waitFor(`Restored "api" to app`, 5*time.Second)
	h.waitFor("Archive · 0", 3*time.Second)
	h.waitFor("The archive is empty.", 3*time.Second)
	got := archSessions(t, home)
	if len(got) != 3 || got[0].ID != "arcdoc01" || got[1].ID != "arcapi01" || got[1].Group != "app" || !got[1].Restored || got[2].ID != "arcweb01" {
		t.Fatalf("after un-archiving: %+v", got)
	}
	if data, err := os.ReadFile(filepath.Join(home, "notes", "arcapi01.md")); err != nil || string(data) != "ask about retries" {
		t.Fatalf("notes: %q %v", data, err)
	}

	// esc: the list, with the marker and the saved output.
	h.send("\x1b")
	h.waitFor(restoredMark+" api", 5*time.Second)
	h.waitFor(restoredDetail, 3*time.Second)
	h.waitFor("$4.50", 3*time.Second)
	t.Logf("restored:\n%s", h.screen())

	// Starting it resumes the conversation and clears the marker.
	h.send("2")
	h.waitFor("hookapp ready in api", 15*time.Second)
	waitHookIDIs(t, home, "arcapi01", apiConv, 10*time.Second)
	h.send(keyF5)
	h.waitGone(restoredMark+" api", 5*time.Second)
	time.Sleep(300 * time.Millisecond)
	if got := archSessions(t, home); got[1].Restored {
		t.Fatalf("the marker should be cleared: %+v", got[1])
	}

	h.send("q")
	h.waitFor("Quit and end 1 running", 5*time.Second)
	h.send("y")
	h.waitExit(15 * time.Second)
}

// R archives the conversation it replaces; un-archiving it adds an entry
// right below the original, resuming the old conversation, and leaves the
// original's new conversation alone.
func TestE2EArchiveReplaced(t *testing.T) {
	exe := buildDeckhand(t)
	path := archiveE2EClaude(t)
	proj := filepath.Join(t.TempDir(), "proj-r")
	other := filepath.Join(t.TempDir(), "proj-other")
	for _, d := range []string{proj, other} {
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "hookapp.txt"), []byte("event SessionStart\nsay hookapp ready\n"), 0o644)
	}
	home := t.TempDir()
	const oldID = "11111111-2222-3333-4444-555555555555"
	// A deckhand ID under 8 characters, which used to crash deckhand when the
	// session started (#120).
	const id = "rst1"
	// The old conversation's transcript, which the preview shows.
	tr := filepath.Join(home, "old.jsonl")
	writeShotTranscript(t, tr, []map[string]any{{"type": "user", "message": map[string]any{"content": "the question before R"}}})
	saved := fmt.Sprintf(`[{"id":%q,"name":"Old title","name_source":"ai","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z","claude_session_id":%q,"started":true,"color":"teal","transcript_path":%q},
{"id":"other-0001","name":"proj-other","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z","claude_session_id":"other-0001"}]`, id, proj, oldID, filepath.ToSlash(tr), other)
	_ = os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600)
	h := startHarness(t, exe, envWith(home, path), t.TempDir())
	h.waitFor("Old title", 10*time.Second)

	h.send("R")
	h.waitFor(`Restart "Old title" with a new conversation? Y/n`, 5*time.Second)
	h.send("\r")
	h.waitFor("hookapp ready", 15*time.Second)
	fresh := waitHookIDNot(t, home, id, oldID, 10*time.Second)
	h.send(keyF5)
	rows := savedArchive(t, home)
	if len(rows) != 1 || !rows[0].Replaced || rows[0].OriginalID != id || rows[0].Session.ClaudeSessionID != oldID || rows[0].Session.Name != "Old title" {
		t.Fatalf("archive.json after R: %+v", rows)
	}

	h.send("A")
	h.waitFor("Archive · 1", 5*time.Second)
	h.waitFor("archived just now · earlier", 3*time.Second)
	h.waitFor("earlier conversation, replaced by R", 3*time.Second)
	h.waitFor("> the question before R", 5*time.Second)
	h.send("u")
	h.waitFor(`Restored "Old title"`, 5*time.Second)
	h.send("\x1b")
	h.waitFor(restoredMark+" Old title", 5*time.Second)
	got := archSessions(t, home)
	if len(got) != 3 || got[0].ID != id || got[0].Claude != fresh || got[1].ID != rows[0].Session.ID || got[1].Claude != oldID || got[2].ID != "other-0001" {
		t.Fatalf("after un-archiving: %+v", got)
	}
	t.Logf("restored below its original:\n%s", h.screen())

	// Starting it resumes the old conversation.
	h.send("2")
	waitHookIDIs(t, home, rows[0].Session.ID, oldID, 15*time.Second)
	h.send(keyF5 + "q")
	h.waitFor("Quit and end 2 running", 5*time.Second)
	h.send("y")
	h.waitExit(15 * time.Second)
}

// In the archive, x deletes one row and D (here the footer's button,
// clicked) the old ones, each after asking y/N; enter and n keep them. X removes the
// rest. Claude's transcript stays.
func TestE2EArchiveDelete(t *testing.T) {
	exe := buildDeckhand(t)
	path := archiveE2EClaude(t)
	home := t.TempDir()
	dir := t.TempDir()
	tr := filepath.Join(home, "keep.jsonl")
	writeShotTranscript(t, tr, []map[string]any{{"type": "user", "message": map[string]any{"content": "an old question"}}})
	now := time.Now()
	row := func(id, name string, age time.Duration) map[string]any {
		_ = writeScreenFile(filepath.Join(home, "sessions", id, screenFile), savedScreen{lines: []string{"x"}})
		return map[string]any{"archived": now.Add(-age), "session": map[string]any{"id": id, "name": name, "agent": "claude", "dir": dir,
			"created": now.Add(-age), "claude_session_id": id, "started": true, "transcript_path": tr}}
	}
	data, _ := json.Marshal(map[string]any{"imported_previous": true, "entries": []any{
		row("old-0001", "ancient", 45*24*time.Hour),
		row("new-0001", "recent", 2*time.Hour),
		row("mid-0001", "middling", 3*24*time.Hour),
	}})
	_ = os.WriteFile(filepath.Join(home, "archive.json"), data, 0o600)
	_ = os.WriteFile(filepath.Join(home, "sessions.json"), []byte("[]"), 0o600)
	h := startHarness(t, exe, envWith(home, path), dir)
	h.waitFor("Press n to start one", 10*time.Second)

	h.send("A")
	h.waitFor("Archive · 3", 5*time.Second)
	h.waitFor("archived 45d ago", 3*time.Second)
	h.waitFor("an old question", 5*time.Second)

	// x on the newest (selected): enter keeps it (deletes default to no),
	// y deletes it.
	const askOne = `Delete "recent" from the archive for good? y/N`
	h.send("x")
	h.waitFor(askOne, 5*time.Second)
	h.send("\r")
	h.waitGone(askOne, 3*time.Second)
	if !strings.Contains(h.screen(), "Archive · 3") {
		t.Fatalf("enter should keep it:\n%s", h.screen())
	}
	h.send("x")
	h.waitFor(askOne, 5*time.Second)
	h.send("y")
	h.waitFor("Archive · 2", 5*time.Second)
	if _, err := os.Stat(filepath.Join(home, "sessions", "new-0001")); err == nil {
		t.Fatal("its saved output should be deleted")
	}

	// Delete old, clicked in the footer: " ⏎ Un-archive " is columns 2-15,
	// " D Delete old " starts at 17 (1-based).
	const askOld = "Delete 1 session archived more than 30 days ago? y/N"
	h.send("\x1b[<0;20;40M\x1b[<0;20;40m")
	h.waitFor(askOld, 5*time.Second)
	h.send("n")
	h.waitGone(askOld, 3*time.Second)
	h.send("D")
	h.waitFor(askOld, 5*time.Second)
	h.send("y")
	h.waitFor("Archive · 1", 5*time.Second)
	h.waitGone("ancient", 3*time.Second)

	const askAll = "Delete all 1 session in the archive for good? y/N"
	h.send("X")
	h.waitFor(askAll, 5*time.Second)
	h.send("y")
	h.waitFor("The archive is empty.", 5*time.Second)
	if rows := savedArchive(t, home); len(rows) != 0 {
		t.Fatalf("archive.json: %+v", rows)
	}
	if _, err := os.Stat(tr); err != nil {
		t.Fatalf("the transcript must stay: %v", err)
	}
	for _, id := range []string{"old-0001", "mid-0001"} {
		if _, err := os.Stat(filepath.Join(home, "sessions", id)); err == nil {
			t.Errorf("%s's saved output should be deleted", id)
		}
	}

	// esc goes back to the list.
	h.send("\x1b")
	h.waitFor("Press n to start one", 5*time.Second)
	if strings.Contains(h.screen(), "Archive ·") {
		t.Fatalf("esc should close the archive:\n%s", h.screen())
	}
	h.send("q")
	h.waitExit(10 * time.Second)
}

// writeArchiveScene writes an archive.json for the screenshots, with
// folders under src (which needn't exist) and transcripts in home: search,
// with notes and a conversation; an earlier conversation of web that R
// replaced; a worktree session whose transcript is gone; and an old shell.
func writeArchiveScene(t *testing.T, home, src string, now time.Time) {
	t.Helper()
	searchConv := filepath.Join(home, "search.jsonl")
	user := func(text string) map[string]any {
		return map[string]any{"type": "user", "message": map[string]any{"content": text}}
	}
	assistant := func(blocks ...map[string]any) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"model": "claude-opus-5-5", "content": blocks}}
	}
	text := func(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
	tool := func(name, key, input string) map[string]any {
		return map[string]any{"type": "tool_use", "name": name, "input": map[string]any{key: input}}
	}
	writeShotTranscript(t, searchConv, []map[string]any{
		user("why is search slow for long queries?"),
		assistant(tool("Read", "file_path", "search/index.go")),
		assistant(tool("Bash", "command", "go test -bench . ./search/...")),
		assistant(text("## Found it\n\nEach query term rebuilt the **whole token index** before matching, so the cost grew with every word.\n\n" +
			"- build the index once per query\n- reuse it for every term\n\nThe benchmark for a 12-word query went from `840 ms` to `31 ms`.")),
		user("keep it as a draft, I'll come back to it"),
		assistant(text("Left the change uncommitted in `search/index.go`.")),
	})
	webConv := filepath.Join(home, "web-earlier.jsonl")
	writeShotTranscript(t, webConv, []map[string]any{
		user("try the tests with the old runner first"),
		assistant(text("The old runner passes on Windows; the failures start with the new one.")),
	})
	// Each transcript last changed when its row was archived.
	for p, age := range map[string]time.Duration{searchConv: 2 * time.Hour, webConv: 26 * time.Hour} {
		_ = os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	_ = os.MkdirAll(filepath.Join(home, "notes", "archive"), 0o700)
	_ = os.WriteFile(filepath.Join(home, "notes", "archive", "arch-search search.md"), []byte("benchmark before merging\n"), 0o600)
	if err := writeScreenFile(filepath.Join(home, "sessions", "arch-old", screenFile), savedScreen{width: 100, height: 30, saved: now.Add(-41 * 24 * time.Hour),
		lines: []string{"PS> ./try-cache.ps1", "cache hit rate: 41%"}}); err != nil {
		t.Fatal(err)
	}
	type sess = map[string]any
	row := func(age time.Duration, extra map[string]any, s sess) map[string]any {
		s["created"] = now.Add(-age - time.Hour)
		r := map[string]any{"archived": now.Add(-age), "session": s}
		for k, v := range extra {
			r[k] = v
		}
		return r
	}
	data, _ := json.Marshal(map[string]any{"imported_previous": true, "entries": []any{
		row(2*time.Hour, map[string]any{"notes": "arch-search search.md"}, sess{"id": "arch-search", "name": "search", "agent": "claude",
			"dir": filepath.Join(src, "search"), "claude_session_id": "77777777-7777-7777-7777-777777777777", "started": true,
			"transcript_path": searchConv, "group": "app", "color": "purple", "cost": map[string]any{"convs": map[string]any{"x": map[string]any{"usd": 1.92}}}}),
		row(26*time.Hour, map[string]any{"replaced": true, "original_id": "shot-web"}, sess{"id": "arch-web", "name": "Windows tests", "agent": "claude",
			"dir": filepath.Join(src, "web"), "claude_session_id": "88888888-8888-8888-8888-888888888888", "started": true,
			"transcript_path": webConv, "group": "app"}),
		row(12*24*time.Hour, nil, sess{"id": "arch-heron", "name": "brave-heron", "agent": "claude",
			"dir": filepath.Join(src, "cli-wt", "brave-heron"), "claude_session_id": "99999999-9999-9999-9999-999999999999", "started": true,
			"transcript_path": filepath.Join(home, "gone.jsonl"), "code_repo": filepath.Join(src, "cli"), "repo_root": filepath.Join(src, "cli"),
			"worktree": filepath.Join(src, "cli-wt", "brave-heron"), "branch": "brave-heron", "base_branch": "main", "group": "cli"}),
		row(41*24*time.Hour, nil, sess{"id": "arch-old", "name": "cache-spike", "agent": "pwsh", "dir": filepath.Join(src, "scratch"), "started": true}),
	}})
	if err := os.WriteFile(filepath.Join(home, "archive.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
