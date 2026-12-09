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

// TestE2EDialogPastePath pastes a path copied with Explorer's Copy as path
// (in quotes, here with Windows Terminal's CR after it) into the
// new-session dialog with the Agent row selected and a few letters already
// typed in the folder box. The paste goes to the folder box, replaces the
// letters, loses its quotes, and the session starts in that folder.
//
// The folder is on a subst drive (S:\pasted project) to keep the paste
// short. In win32-input-mode the console sends each pasted character as
// two key records of about 18 bytes, so a long temporary path (as on CI)
// takes the paste past the 4096 records Bubble Tea's reader takes in one
// read. A read that ends inside a record loses a few bytes in
// ultraviolet's eventScanner.scanEvents, which counts the bytes of the
// paste markers' records twice. The paste then has a record's tail in it,
// or loses its end marker and never arrives.
func TestE2EDialogPastePath(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "pwsh.exe"), "./testdata/keyapp").CombinedOutput(); err != nil {
		t.Fatalf("build keyapp: %v\n%s", err, out)
	}
	dir := filepath.Join(substDrive(t, t.TempDir()), "pasted project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	path := bin + ";" + os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, wtEnv(home, path), t.TempDir())

	h.waitFor("No sessions yet", 10*time.Second)
	h.wtType("n")
	h.waitFor("start now", 5*time.Second)
	h.wtType("xq")
	h.wtKey(vkUp, 0, wtEnhanced) // to the Agent row
	time.Sleep(300 * time.Millisecond)
	h.send("\x1b[200~\"" + dir + "\"\r\x1b[201~")
	h.waitFor("pasted project", 5*time.Second)
	h.wtKey(vkReturn, '\r', wtShift) // shift+enter: start now
	h.waitFor("keyapp ready", 10*time.Second)

	deadline := time.Now().Add(10 * time.Second)
	var got []string
	for time.Now().Before(deadline) {
		got = savedDirs(home)
		if len(got) > 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(got) != 1 || !strings.EqualFold(got[0], dir) {
		t.Fatalf("saved session folders %q, want %q; screen:\n%s", got, dir, h.screen())
	}

	h.wtCtrlQ()
	h.waitFor("n new", 5*time.Second)
	h.wtType("q")
	h.wtType("y")
	h.waitExit(10 * time.Second)
}

// savedDirs is the folder of each session in sessions.json.
func savedDirs(home string) []string {
	data, err := os.ReadFile(filepath.Join(home, "sessions.json"))
	if err != nil {
		return nil
	}
	var list []struct {
		Dir string `json:"dir"`
	}
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	var out []string
	for _, s := range list {
		out = append(out, s.Dir)
	}
	return out
}
