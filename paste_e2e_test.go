//go:build e2e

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

// TestE2ETerminalPaste pastes into the fake Claude's terminal with
// win32-input-mode on, as in WezTerm, and a file standing in for the
// clipboard (DECKHAND_TEST_CLIPBOARD). WezTerm pastes the clipboard's CRLF
// as it is, which the reader makes two line breaks each; the agent gets one
// CR for each line end, with the real blank line kept. Then a paste that
// isn't the clipboard, with CR alone as Windows Terminal sends it (which the
// reader makes LF), arrives with CR too.
func TestE2ETerminalPaste(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "claude.exe"), "./testdata/hookapp").CombinedOutput(); err != nil {
		t.Fatalf("build hookapp: %v\n%s", err, out)
	}
	proj := filepath.Join(t.TempDir(), "api")
	_ = os.MkdirAll(proj, 0o755)
	input := filepath.Join(t.TempDir(), "input.txt")
	script := "event SessionStart\nprint \\e[?2004h\ninput " + input + "\nsay hookapp ready\n"
	if err := os.WriteFile(filepath.Join(proj, "hookapp.txt"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	saved := fmt.Sprintf(`[{"id":"paste-0001","name":"api","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, proj)
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(home, "clipboard.txt")
	_ = os.WriteFile(clip, []byte("alpha\r\n\r\nbeta\r\ngamma"), 0o600)
	path := bin + ";" + os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, append(wtEnv(home, path), "DECKHAND_TEST_CLIPBOARD="+clip), t.TempDir())

	h.waitFor("api", 10*time.Second)
	h.wtType("1")
	h.waitFor("hookapp ready", 15*time.Second)
	h.send("\x1b[200~alpha\r\n\r\nbeta\r\ngamma\x1b[201~")
	const fixed = "\x1b[200~alpha\r\rbeta\rgamma\x1b[201~"
	waitFile(t, input, fixed, 10*time.Second)

	h.send("\x1b[200~one\rtwo\x1b[201~")
	waitFile(t, input, fixed+"\x1b[200~one\rtwo\x1b[201~", 10*time.Second)

	h.wtCtrlQ()
	h.waitFor("n new", 5*time.Second)
	h.wtType("q")
	h.wtType("y")
	h.waitExit(10 * time.Second)
}

// TestE2ETerminalPastePwsh pastes a script copied with CRLF line ends into
// pwsh, which reads key events, not VT: each CR is Enter, so the lines run
// in order. (An LF would be ctrl+enter, which PSReadLine takes as "insert a
// line above".) WezTerm pastes the clipboard's CRLF as it is; Windows
// Terminal pastes it with CR alone, which the reader makes LF.
func TestE2ETerminalPastePwsh(t *testing.T) {
	exe := buildDeckhand(t)
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not found")
	}
	const clipText = "echo first1\r\n\r\necho second2\r\necho third3\r\n"
	for _, c := range []struct{ name, paste string }{
		{"WezTerm", clipText},
		{"Windows Terminal", "echo first1\r\recho second2\recho third3\r"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			saved := fmt.Sprintf(`[{"id":"paste-0002","name":"shell","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, t.TempDir())
			if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
				t.Fatal(err)
			}
			clip := filepath.Join(home, "clipboard.txt")
			_ = os.WriteFile(clip, []byte(clipText), 0o600)
			path := filepath.Dir(pwsh) + ";" + os.Getenv("SystemRoot") + `\System32`
			h := startHarness(t, exe, append(wtEnv(home, path), "DECKHAND_TEST_CLIPBOARD="+clip), t.TempDir())

			h.waitFor("shell", 10*time.Second)
			h.wtType("1")
			h.waitFor("PS ", 20*time.Second)
			time.Sleep(time.Second) // PSReadLine is ready for input
			h.send("\x1b[200~" + c.paste + "\x1b[201~")

			// The output lines, in the order they're on the screen.
			var got []string
			for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
				got = got[:0]
				for _, line := range strings.Split(h.screen(), "\n") {
					if i := strings.LastIndex(line, "│"); i >= 0 {
						line = line[i+len("│"):]
					}
					switch strings.TrimSpace(line) {
					case "first1", "second2", "third3":
						got = append(got, strings.TrimSpace(line))
					}
				}
				if len(got) == 3 {
					break
				}
			}
			if strings.Join(got, " ") != "first1 second2 third3" {
				t.Fatalf("output %q, want first1 second2 third3; screen:\n%s", got, h.screen())
			}

			h.wtCtrlQ()
			h.waitFor("n new", 5*time.Second)
			h.wtType("q")
			h.wtType("y")
			h.waitExit(10 * time.Second)
		})
	}
}
