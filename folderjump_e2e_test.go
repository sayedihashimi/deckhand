//go:build e2e

package main

import (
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

// TestE2EFolderJump types two words in the new-session dialog and starts a
// session in a deep folder under [paths] roots, found in the background
// scan: "deck pick", enter.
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
	h.waitFor("Start in", 5*time.Second)
	h.send("deck pick")
	picker := filepath.Join(src, "work", "deckhand-wt", "folder-picker")
	h.waitFor("Start in  "+displayPath(picker)+"  ✓", 5*time.Second)
	if strings.Contains(h.screen(), "node_modules") {
		t.Fatalf("node_modules isn't scanned:\n%s", h.screen())
	}
	t.Logf("dialog:\n%s", h.screen())
	h.send("\r")
	h.waitFor("PS ", 15*time.Second)
	h.waitFor("folder-picker  pwsh", 3*time.Second)
	h.send(keyF5 + "q")
	h.send("y")
	h.waitExit(10 * time.Second)
}

// TestE2EFolderBrowse opens the folder browser with ctrl+b, goes down two
// levels and back up one, filters, picks a folder with . and starts there.
// esc first returns to the box unchanged.
func TestE2EFolderBrowse(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	root := substDrive(t, t.TempDir()) // short paths, so CI's long temp path isn't cut off
	jumpTree(t, root)
	home := t.TempDir()
	h := startHarness(t, exe, envWith(home, path), root)

	h.waitFor("No sessions yet", 10*time.Second)
	h.send("n")
	h.waitFor("Start in", 5*time.Second)
	h.send("zz")
	h.send("\x02") // ctrl+b
	h.waitFor("Browse "+withSep(displayPath(root)), 3*time.Second)
	h.waitFor(`elsewhere\`, 3*time.Second)
	h.send("\x1b")
	h.waitGone("Browse ", 3*time.Second)
	h.waitFor("Start in  "+displayPath(filepath.Join(root, "zz"))+"  ✗", 3*time.Second)

	h.send("\x02")
	h.waitFor("Browse "+withSep(displayPath(root)), 3*time.Second)
	h.send("s")      // filter: src
	h.send("\x1b[C") // → into src
	h.waitFor("Browse "+withSep(displayPath(filepath.Join(root, "src"))), 3*time.Second)
	h.send("\x1b[B\r") // ↓ work, enter into it
	h.waitFor("Browse "+withSep(displayPath(filepath.Join(root, "src", "work"))), 3*time.Second)
	h.send("\x1b[D") // ← back up to src, with work highlighted
	h.waitFor("Browse "+withSep(displayPath(filepath.Join(root, "src"))), 3*time.Second)
	h.send("\r") // into work
	h.waitFor("Browse "+withSep(displayPath(filepath.Join(root, "src", "work"))), 3*time.Second)
	h.send("deck\r") // filter, into deckhand-wt
	wt := filepath.Join(root, "src", "work", "deckhand-wt")
	h.waitFor("Browse "+withSep(displayPath(wt)), 3*time.Second)
	h.waitFor(`other\`, 3*time.Second)
	h.send(".") // pick deckhand-wt
	h.waitGone("Browse ", 3*time.Second)
	h.waitFor("Start in  "+displayPath(wt)+"  ✓", 3*time.Second)
	h.send("\r")
	h.waitFor("PS ", 15*time.Second)
	h.waitFor("deckhand-wt  pwsh", 3*time.Second)
	h.send(keyF5 + "q")
	h.send("y")
	h.waitExit(10 * time.Second)
}
