//go:build e2e

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// Typing with Caps Lock on, as WezTerm and Windows Terminal send it in
// win32-input-mode records (see capsRecords): the agent and the scratch pad
// get capitals, shift+letter is lower case, and in the list caps+k moves up
// instead of asking to end the session (K).
func TestE2ECapsLock(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "pwsh.exe"), "./testdata/keyapp").CombinedOutput(); err != nil {
		t.Fatalf("build keyapp: %v\n%s", err, out)
	}
	path := bin + ";" + os.Getenv("SystemRoot") + `\System32`
	for _, term := range []string{"WezTerm", "Windows Terminal"} {
		t.Run(term, func(t *testing.T) {
			wt := term == "Windows Terminal"
			env := weztermEnv(t.TempDir(), path)
			if wt {
				env = wtEnv(t.TempDir(), path)
			}
			h := startHarness(t, exe, env, t.TempDir())
			const vkF6 = 0x75
			typed := capsRecords(wt, "lowerCase", "C")

			h.waitFor("No sessions yet", 10*time.Second)
			h.wtType("n")
			h.waitFor("start now", 5*time.Second)
			h.wtKey(vkReturn, '\r', wtShift) // shift+enter: start now
			h.waitFor("keyapp ready", 10*time.Second)

			// The agent gets the letters as typed.
			h.send(typed)
			agentGot(h, `LOWERcASE`)

			// The scratch pad shows them too, and sends them.
			h.wtKey(vkF6, 0, 0)
			h.waitFor("ctrl+enter send", 5*time.Second)
			h.send(typed)
			h.waitFor("LOWERcASE", 5*time.Second)
			h.wtKey(vkReturn, '\n', wtCtrl)
			// keyapp asked for bracketed paste; x/vt may split it over reads.
			agentGot(h, `LOWERcASE\x1b[200~LOWERcASE\x1b[201~\r`)
			h.wtKey(vkF6, 0, 0)
			h.waitGone("ctrl+enter send", 5*time.Second)

			// In the list, caps+k is k (up), not K (end the session).
			h.wtCtrlQ()
			h.waitFor("n new", 5*time.Second)
			h.send(capsRecords(wt, "k", ""))
			time.Sleep(500 * time.Millisecond)
			if s := h.screen(); strings.Contains(s, "stays in the list") {
				t.Fatalf("caps+k asked to end the session; screen:\n%s", s)
			}
			h.send(capsRecords(wt, "k", "k"))
			h.waitFor("stays in the list", 5*time.Second)
			h.wtType("n")
			h.waitGone("stays in the list", 5*time.Second)

			h.wtType("q")
			h.wtType("y")
			h.waitExit(10 * time.Second)
		})
	}
}

// agentGot waits until what keyapp printed it got, joined, is
// want (keyapp prints each read as got "...", and a read can hold more than
// one key).
func agentGot(h *harness, want string) {
	h.t.Helper()
	var got string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		var b strings.Builder
		for _, line := range strings.Split(h.screen(), "\n") {
			if i := strings.Index(line, `got "`); i >= 0 {
				b.WriteString(strings.TrimSuffix(strings.TrimSpace(line[i+5:]), `"`))
			}
		}
		if got = b.String(); got == want {
			return
		}
	}
	h.t.Fatalf("the agent got %s, want %s; screen:\n%s", got, want, h.screen())
}

// Where deckhand turns on win32-input-mode (Windows Terminal, WezTerm), it
// doesn't push kitty keyboard flags to the terminal, so Windows Terminal
// keeps sending key records with Caps Lock in them instead of plain text
// (see kittyStackFilter). Elsewhere Bubble Tea's push goes out as before.
func TestE2EKittyPush(t *testing.T) {
	exe := buildDeckhand(t)
	path := os.Getenv("SystemRoot") + `\System32`
	for _, c := range []struct {
		term string
		env  func(home, path string) []string
		push bool
	}{
		{"Windows Terminal", wtEnv, false},
		{"WezTerm", weztermEnv, false},
		{"other terminal", envWith, true},
	} {
		t.Run(c.term, func(t *testing.T) {
			emu := vt.NewSafeEmulator(140, 40)
			var mu sync.Mutex
			var seen []string
			note := func(s string) {
				mu.Lock()
				seen = append(seen, s)
				mu.Unlock()
			}
			for _, intro := range []byte{'>', '<', '='} {
				emu.RegisterCsiHandler(ansi.Command(intro, 0, 'u'), func(ansi.Params) bool {
					note(string(intro))
					return true
				})
			}
			h := startHarnessEmu(t, exe, nil, c.env(t.TempDir(), path), t.TempDir(), emu)
			h.waitFor("No sessions yet", 10*time.Second)
			// The query goes out either way, after the push; wait for it.
			time.Sleep(500 * time.Millisecond)
			mu.Lock()
			pushed := slices.Contains(seen, ">")
			got := slices.Clone(seen)
			mu.Unlock()
			if pushed != c.push {
				t.Errorf("kitty push sent: %v, want %v (kitty stack sequences seen: %q)", pushed, c.push, got)
			}
			if !c.push && len(got) > 0 {
				t.Errorf("kitty stack sequences reached the terminal: %q", got)
			}
			if c.push {
				h.send("q")
			} else {
				h.wtType("q")
			}
			h.waitExit(10 * time.Second)
		})
	}
}
