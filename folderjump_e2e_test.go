//go:build e2e

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// jumpTree makes a folder tree with a deep folder in it, under root.
func jumpTree(t *testing.T, root string) {
	t.Helper()
	for _, d := range []string{`src\tools\deckhand`, `src\work\deckhand-wt\folder-picker\docs`, `src\work\deckhand-wt\other`, `src\work\node_modules\folder-picker`, `elsewhere`} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// Keys as a terminal sends them without key records.
const (
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyRight = "\x1b[C"
	keyLeft  = "\x1b[D"
	keyCtrlB = "\x02"
)

// savedSessions is each saved session's folder and code repo.
func savedSessions(t *testing.T, home string) [][2]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Dir      string `json:"dir"`
		CodeRepo string `json:"code_repo"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, s := range list {
		out = append(out, [2]string{s.Dir, s.CodeRepo})
	}
	return out
}

// waitSaved waits for sessions.json to list n sessions and returns them.
func waitSaved(t *testing.T, h *harness, home string, n int) [][2]string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(savedDirs(home)) >= n {
			return savedSessions(t, home)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("sessions.json doesn't list %d sessions; screen:\n%s", n, h.screen())
	return nil
}

// TestE2EFolderJump types two words in the new-session dialog and starts a
// session in a deep folder under [paths] roots, found in the background
// scan: "deck pick", enter (takes the best match, then Repo), shift+enter.
func TestE2EFolderJump(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	root := substDrive(t, t.TempDir()) // short paths, so CI's long temp path isn't cut off
	jumpTree(t, root)
	home := t.TempDir()
	cfg := filepath.Join(home, "config.toml")
	src := filepath.Join(root, "src")
	// Depth 3 reaches src\work\deckhand-wt\folder-picker.
	_ = os.WriteFile(cfg, []byte("[paths]\nroots = ['"+src+"']\nroots_depth = 3\nzoxide = false\n"), 0o644)
	h := startHarness(t, exe, append(envWith(home, path), "DECKHAND_CONFIG="+cfg), filepath.Join(root, "elsewhere"))

	h.waitFor("No sessions yet", 10*time.Second)
	h.send("n")
	h.waitFor("start now", 5*time.Second)
	h.send("deck pick")
	picker := filepath.Join(src, "work", "deckhand-wt", "folder-picker")
	h.waitFor("pwsh in "+displayPath(picker), 5*time.Second)
	if strings.Contains(h.screen(), "node_modules") {
		t.Fatalf("node_modules isn't scanned:\n%s", h.screen())
	}
	t.Logf("dialog:\n%s", h.screen())
	h.send("\r") // takes the best match; a new folder, so on to Repo
	h.waitFor("› Repo", 3*time.Second)
	h.waitFor("Folder    "+displayPath(picker)+"  ✓", 3*time.Second)
	h.send(shiftEnter)
	h.waitFor("PS ", 15*time.Second)
	h.waitFor("folder-picker  pwsh", 3*time.Second)
	h.send(keyF5 + "q")
	h.send("y")
	h.waitExit(10 * time.Second)
}

// TestE2EDialogEnterNext fills in the dialog with enter (#116): a folder,
// enter, a code repo, enter, then shift+enter starts. Then the same with
// enter all the way down to Start. A folder used before with its repo
// jumps from Folder straight to Start.
func TestE2EDialogEnterNext(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	src := filepath.Join(substDrive(t, t.TempDir()), "src") // such as S:\src
	plans, notes, cli := filepath.Join(src, "plans"), filepath.Join(src, "notes"), filepath.Join(src, "cli")
	for _, d := range []string{plans, notes, cli} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(gitExe, "init", "-q", cli).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	home := t.TempDir()
	h := startHarness(t, exe, envWith(home, path), src)
	h.waitFor("No sessions yet", 10*time.Second)

	newSession := func() {
		t.Helper()
		h.send("n")
		h.waitFor("start now", 5*time.Second)
	}
	back := func() {
		t.Helper()
		h.waitFor("PS ", 15*time.Second)
		h.send(keyF5)
		h.waitFor("n new", 5*time.Second)
	}

	// plans, enter, cli, enter, shift+enter.
	newSession()
	h.send("plans\r")
	h.waitFor("› Repo", 3*time.Second)
	h.send("cli\r")
	h.waitFor("› Worktree", 3*time.Second)
	h.waitFor("pwsh in "+displayPath(plans)+", code repo cli", 3*time.Second)
	h.send(shiftEnter)
	if got := waitSaved(t, h, home, 1); got[0] != [2]string{plans, cli} {
		t.Fatalf("started %q, want plans with cli", got)
	}
	back()

	// notes, then enter on every row down to Start, and enter there.
	newSession()
	h.send("notes\r")
	h.waitFor("› Repo", 3*time.Second)
	h.send("cli\r")
	h.waitFor("› Worktree", 3*time.Second)
	h.send("\r")
	h.waitFor("› [Start]", 3*time.Second)
	h.waitFor("enter start · shift+tab back", 3*time.Second)
	h.send("\r")
	if got := waitSaved(t, h, home, 2); got[1] != [2]string{notes, cli} {
		t.Fatalf("started %q, want notes with cli", got)
	}
	back()

	// plans again: its repo from last time is filled in, so enter on
	// Folder goes straight to Start, and enter starts.
	newSession()
	h.send("plans\r")
	h.waitFor("› [Start]", 3*time.Second)
	h.waitFor("Repo      "+displayPath(cli)+"  ✓  used with plans last time", 3*time.Second)
	h.send("\r")
	if got := waitSaved(t, h, home, 3); got[2] != [2]string{plans, cli} {
		t.Fatalf("started %q, want plans with cli", got)
	}
	back()

	h.send("q")
	h.waitFor("Quit and end 3 running", 5*time.Second)
	h.send("y")
	h.waitExit(10 * time.Second)
}

// TestE2EFolderBrowseInList browses inside the folder list (#116): an
// empty box lists the places (a path alias and ~), → goes into one and its
// subfolders, ← goes back up and out to the list, ↓ stays in the list, and
// enter on "this folder" takes the alias's real folder. ctrl+b does what →
// does.
func TestE2EFolderBrowseInList(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	root := substDrive(t, t.TempDir()) // short paths, so CI's long temp path isn't cut off
	jumpTree(t, root)
	wt := filepath.Join(root, "src", "work", "deckhand-wt")
	home := t.TempDir()
	cfg := filepath.Join(home, "config.toml")
	_ = os.WriteFile(cfg, []byte("[[paths.alias]]\nprefix = '"+wt+"'\nname = 'wt'\n"), 0o644)
	h := startHarness(t, exe, append(envWith(home, path), "DECKHAND_CONFIG="+cfg), filepath.Join(root, "elsewhere"))

	h.waitFor("No sessions yet", 10*time.Second)
	h.send("n")
	h.waitFor("start now", 5*time.Second)
	h.waitFor("places", 3*time.Second)
	h.waitFor(`wt\`, 3*time.Second)
	h.waitFor(`~\`, 3*time.Second)
	if strings.Contains(strings.ToLower(h.screen()), strings.ToLower(wt)) {
		t.Fatalf("the places show the alias's prefix:\n%s", h.screen())
	}
	h.send(keyDown + keyRight) // wt, into it
	h.waitFor("▸ this folder", 3*time.Second)
	h.waitFor(`folder-picker\`, 3*time.Second)
	h.send(keyDown + keyCtrlB) // folder-picker, into it (ctrl+b is →)
	h.waitFor(`docs\`, 3*time.Second)
	h.waitFor(`pwsh in wt\folder-picker`, 3*time.Second)
	h.send(keyLeft) // up to wt, with folder-picker highlighted
	h.waitGone(`docs\`, 3*time.Second)
	h.waitFor(`▸ folder-picker\`, 3*time.Second)
	h.send(keyLeft) // at a place: back to the list
	h.waitFor("places", 3*time.Second)
	h.waitFor(`▸ wt\`, 3*time.Second)
	h.send(keyRight)
	h.waitFor("▸ this folder", 3*time.Second)
	// ↓ off the end of the list stays in it and doesn't change the box.
	for range 6 {
		h.send(keyDown)
	}
	h.waitFor(`▸ other\`, 3*time.Second)
	time.Sleep(300 * time.Millisecond)
	if s := h.screen(); !strings.Contains(s, `› Folder    wt\`) || !strings.Contains(s, `▸ other\`) {
		t.Fatalf("↓ past the end:\n%s", s)
	}
	h.send(keyUp + keyUp) // back up to this folder
	h.waitFor("▸ this folder", 3*time.Second)
	h.send("\r") // takes wt itself; a new folder, so on to Repo
	h.waitFor("› Repo", 3*time.Second)
	h.waitFor(`Folder    wt\  ✓`, 3*time.Second)
	h.send(shiftEnter)
	h.waitFor("PS ", 15*time.Second)
	if got := waitSaved(t, h, home, 1); !strings.EqualFold(got[0][0], wt) {
		t.Fatalf("started in %q, want %q", got[0][0], wt)
	}
	h.send(keyF5 + "q")
	h.send("y")
	h.waitExit(10 * time.Second)
}
