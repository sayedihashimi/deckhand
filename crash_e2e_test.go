//go:build e2e

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// TestE2ECrashRestoresTerminal crashes deckhand on purpose, with a panic on
// a background goroutine (DECKHAND_TEST_PANIC), as ultraviolet's input
// reader did in #129. The TUI runs in a child process; the parent sees it
// die, turns off the terminal modes the TUI turned on, prints the panic and
// saves it to a crash log, and exits with the child's exit code.
//
// deckhand runs from cmd, as from a shell, with keyapp after it on the same
// console. keyapp reads keys in VT input mode, as a shell would; if the
// console were still in win32-input-mode, it would get each key as a
// CSI ... _ record instead of the character (the junk in #129).
func TestE2ECrashRestoresTerminal(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	keyapp := filepath.Join(bin, "keyapp.exe")
	if out, err := exec.Command("go", "build", "-o", keyapp, "./testdata/keyapp").CombinedOutput(); err != nil {
		t.Fatalf("build keyapp: %v\n%s", err, out)
	}
	home := t.TempDir()
	path := os.Getenv("SystemRoot") + `\System32`

	emu := vt.NewSafeEmulator(120, 32)
	var mu sync.Mutex
	var modes []string // DECSET / DECRST as "1002h", "1002l", ...
	for _, final := range []byte{'h', 'l'} {
		emu.RegisterCsiHandler(ansi.Command('?', 0, final), func(params ansi.Params) bool {
			mu.Lock()
			defer mu.Unlock()
			for _, p := range params {
				modes = append(modes, fmt.Sprintf("%d%c", p.Param(0), final))
			}
			return false // let the emulator act on it too
		})
	}
	seen := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), modes...)
	}

	env := append(weztermEnv(home, path), testPanicEnv+"=f12")
	// cmd runs keyapp only when deckhand fails.
	cmdExe := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	h := startHarnessEmu(t, cmdExe, []string{"/c", exe + " || " + keyapp}, env, t.TempDir(), emu)
	h.waitFor("No sessions yet", 10*time.Second)
	before := len(seen())
	h.wtKey(0x7b, 0, 0) // F12
	h.waitFor("The terminal was reset", 10*time.Second)
	h.waitFor("keyapp ready", 10*time.Second)
	screen := h.screen()
	after := strings.Join(seen()[before:], " ")

	h.wtType("a")
	agentGot(h, `a`)
	h.wtType("q")
	h.waitExit(10 * time.Second)
	for _, want := range []string{"deckhand crashed", "panic: " + testPanicEnv, "Crash log: "} {
		if !strings.Contains(screen, want) {
			t.Errorf("screen lacks %q:\n%s", want, screen)
		}
	}

	// The reset went out after the crash. Which modes ConPTY passes on to
	// the terminal depends on the Windows build, so only those the TUI
	// turned on (and ConPTY passed on) are required to be turned off.
	// ConPTY keeps win32-input-mode (9001) and focus reports (1004) on in
	// the terminal for itself, and doesn't pass on the TUI's requests for
	// them; keyapp checks 9001 above.
	all := seen()
	for _, m := range []string{"1000", "1002", "1003", "1006", "2004", "1049"} {
		on := false
		for _, s := range all[:before] {
			on = on || s == m+"h"
		}
		if on && !strings.Contains(" "+after+" ", " "+m+"l ") {
			t.Errorf("mode %s was turned on and not off after the crash; modes after it: %s", m, after)
		}
	}
	if emu.IsAltScreen() {
		t.Errorf("still in the alternate screen")
	}
	t.Logf("modes before the crash: %s", strings.Join(all[:before], " "))
	t.Logf("modes after the crash: %s", after)

	logs, _ := filepath.Glob(filepath.Join(home, "crashes", "crash-*.log"))
	if len(logs) != 1 {
		t.Fatalf("crash logs: %q, want one", logs)
	}
	data, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	// Exit code 2 is Go's for a panic: the parent saw the child's.
	if !strings.Contains(string(data), "panic: "+testPanicEnv) || !strings.Contains(string(data), "exit code: 2") {
		t.Errorf("crash log lacks the panic or exit code 2:\n%s", data)
	}
	if !strings.Contains(strings.ReplaceAll(screen, "\n", ""), filepath.Base(logs[0])) {
		t.Errorf("screen doesn't name the crash log %s:\n%s", logs[0], screen)
	}
}
