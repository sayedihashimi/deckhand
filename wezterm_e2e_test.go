//go:build e2e

// e2e tests for WezTerm on Windows, which (like Windows Terminal) sends keys
// as win32-input-mode records, and for terminals with shift+enter remapped
// to send ESC CR.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func weztermEnv(home, path string) []string {
	return append(envWith(home, path), "TERM_PROGRAM=WezTerm")
}

// savedPwshSession writes a sessions.json with one exited pwsh session in a
// folder named proj-a, and returns the deckhand home.
func savedPwshSession(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	proj := filepath.Join(t.TempDir(), "proj-a")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	saved := fmt.Sprintf(`[{"id":"orig-0001","name":"orig","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z","started":true}]`, proj)
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// listShown waits until the session list is shown (or hidden, with the
// status line naming keyLabel).
func (h *harness) listShown(shown bool, keyLabel string) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		top := strings.SplitN(h.screen(), "\n", 2)[0]
		if strings.Contains(top, "deckhand") == shown && (shown || strings.Contains(top, keyLabel+" list")) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.t.Fatalf("list shown should be %v; screen:\n%s", shown, h.screen())
}

// TestE2EWezTermKeys runs deckhand as if in WezTerm (TERM_PROGRAM=WezTerm),
// so it turns on win32-input-mode. It checks the default toggle key F3 and
// shift+enter as records.
func TestE2EWezTermKeys(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	home := savedPwshSession(t)
	h := startHarness(t, exe, weztermEnv(home, path), t.TempDir())
	const vkF3 = 0x72

	h.waitFor("⏎ restart · ⇧⏎ new", 10*time.Second)
	h.wtKey(vkF3, 0, 0)
	h.listShown(false, "F3")
	h.wtKey(vkF3, 0, 0)
	h.listShown(true, "F3")

	h.wtKey(vkReturn, '\r', wtShift)
	h.waitFor("PS ", 15*time.Second)
	if got := sessionOrder(t, home); len(got) != 2 || got[0] != "orig|proj-a|pwsh|" || got[1] != "proj-a|proj-a|pwsh|" {
		t.Fatalf("after shift+enter: %q; screen:\n%s", got, h.screen())
	}

	h.wtCtrlQ()
	h.waitFor("n new", 5*time.Second)
	h.wtType("q")
	h.wtType("y")
	h.waitExit(10 * time.Second)
}

// TestE2EEscEnterInList sends ESC CR, what a terminal with shift+enter
// remapped to it sends (Windows Terminal's sendInput "\u001b\r", a common
// setup for Claude Code). In the list it starts a new session like the
// selected one, as shift+enter does.
func TestE2EEscEnterInList(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	home := savedPwshSession(t)
	h := startHarness(t, exe, envWith(home, path), t.TempDir())

	h.waitFor("⏎ restart · ⇧⏎ new", 10*time.Second)
	h.send("\x1b\r")
	h.waitFor("PS ", 15*time.Second)
	if got := sessionOrder(t, home); len(got) != 2 || got[1] != "proj-a|proj-a|pwsh|" {
		t.Fatalf("after ESC CR: %q; screen:\n%s", got, h.screen())
	}

	h.send("\x11") // ctrl+q
	h.waitFor("n new", 5*time.Second)
	h.send("q")
	h.send("y")
	h.waitExit(10 * time.Second)
}

// TestE2EWezTermCtrlBackslashRelease configures ctrl+\ as the toggle key and
// sends it the way WezTerm was seen to deliver it in win32-input-mode: the
// ctrl press, then only the ctrl+\ release (the press never arrives), then
// the ctrl release. The lone release must count as the press.
func TestE2EWezTermCtrlBackslashRelease(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
	home := savedPwshSession(t)
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfg, []byte("[list]\ntoggle_key = 'ctrl+\\'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := startHarness(t, exe, append(weztermEnv(home, path), "DECKHAND_CONFIG="+cfg), t.TempDir())
	res, _, _ := procVkKeyScan.Call(uintptr('\\'))
	vkBackslash := int(res & 0xff)
	weztermCtrlBackslash := func() {
		h.send(win32Key(vkControl, scanCode(vkControl), 0, wtCtrl, true) +
			win32Key(vkBackslash, scanCode(vkBackslash), 0x1c, wtCtrl, false) +
			win32Key(vkControl, scanCode(vkControl), 0, 0, false))
	}

	h.waitFor("⏎ restart · ⇧⏎ new", 10*time.Second)
	weztermCtrlBackslash()
	h.listShown(false, `ctrl+\`)
	weztermCtrlBackslash()
	h.listShown(true, `ctrl+\`)

	h.wtType("q")
	h.waitExit(10 * time.Second)
}

// A left click in the list selects the session, with deckhand in
// win32-input-mode as in WezTerm: the press and the release arrive
// separately, as a real click's do, and the console hands each mouse report
// on as characters in key records. DECKHAND_DEBUG logs each click with the
// row it hit (#133).
func TestE2EWezTermListClick(t *testing.T) {
	exe := buildDeckhand(t)
	home := savedThree(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")
	env := append(weztermEnv(home, os.Getenv("SystemRoot")+`\System32`), "DECKHAND_DEBUG="+logPath)
	h := startHarness(t, exe, env, t.TempDir())
	h.waitOrder("sess-alpha", "sess-bravo", "sess-charlie")

	for _, name := range []string{"sess-charlie", "sess-alpha", "sess-bravo"} {
		_, y := h.screenPos(name)
		h.send(fmt.Sprintf("\x1b[<0;7;%dM", y+1))
		time.Sleep(50 * time.Millisecond)
		h.send(fmt.Sprintf("\x1b[<0;7;%dm", y+1))
		deadline := time.Now().Add(3 * time.Second)
		for !h.selected(name) {
			if time.Now().After(deadline) {
				t.Fatalf("a click on %s didn't select it; screen:\n%s", name, h.screen())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	h.wtType("q")
	h.waitExit(10 * time.Second)

	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`mouse click left x=6`, `session "sess-charlie"`, `mouse release left`} {
		if !strings.Contains(string(log), want) {
			t.Errorf("debug log lacks %q:\n%s", want, log)
		}
	}
}

// selected reports whether the list's selection bar is on the session
// named name.
func (h *harness) selected(name string) bool {
	for _, line := range strings.Split(h.sidebarText(), "\n") {
		if strings.HasPrefix(line, "▌") && strings.Contains(line, name) {
			return true
		}
	}
	return false
}
