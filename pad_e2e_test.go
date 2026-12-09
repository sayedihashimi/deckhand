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

const keyF6 = "\x1b[17~"

// waitFile waits until a file's content is want.
func waitFile(t *testing.T, path, want string, timeout time.Duration) {
	t.Helper()
	var got []byte
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if got, _ = os.ReadFile(path); string(got) == want {
			return
		}
	}
	t.Fatalf("%s: got %q, want %q", filepath.Base(path), got, want)
}

// waitNoFile waits until a file is gone.
func waitNoFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
	}
	t.Fatalf("%s is still there", filepath.Base(path))
}

// e2ePadOpen reads the one saved session's pad_open from sessions.json.
func e2ePadOpen(t *testing.T, home string) (open, ok bool) {
	t.Helper()
	var list []struct {
		PadOpen bool `json:"pad_open"`
	}
	data, err := os.ReadFile(filepath.Join(home, "sessions.json"))
	if err != nil || json.Unmarshal(data, &list) != nil || len(list) != 1 {
		return false, false
	}
	return list[0].PadOpen, true
}

// TestE2EPad opens a session's scratch pad with e and with F6, types in it
// and sends it to the fake Claude, which turned on bracketed paste and
// records what it's sent: the text arrives as one paste, then Enter. F6 in
// the pad closes it, saving the notes, and F6 brings it back with them. The
// pad shows ✎ in the list, is still there after a restart, and removing the
// session (x, keeping the notes) archives it.
func TestE2EPad(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "claude.exe"), "./testdata/hookapp").CombinedOutput(); err != nil {
		t.Fatalf("build hookapp: %v\n%s", err, out)
	}
	proj := filepath.Join(t.TempDir(), "api")
	_ = os.MkdirAll(proj, 0o755)
	input := filepath.Join(t.TempDir(), "input.txt")
	script := "event SessionStart\nprint \\e[?2004h\ninput " + input + "\nsay hookapp ready\n"
	if err := os.WriteFile(filepath.Join(proj, "hookapp.txt"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	const id = "pad-0001"
	saved := fmt.Sprintf(`[{"id":%q,"name":"api","agent":"claude","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, id, proj)
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	path := bin + ";" + os.Getenv("SystemRoot") + `\System32`
	// Windows Terminal's win32-input-mode records, so ctrl+enter arrives as
	// itself. Every key is sent that way, as Windows Terminal does.
	env := wtEnv(home, path)
	h := startHarness(t, exe, env, t.TempDir())
	const vkF5, vkF6, leftAlt = 0x74, 0x75, 0x02

	h.waitFor("api", 10*time.Second)
	h.wtType("1")
	h.waitFor("hookapp ready", 15*time.Second)
	h.wtKey(vkF5, 0, 0)
	h.waitFor("n new", 5*time.Second) // the list's footer

	// e: the pad opens below the terminal, focused.
	h.wtType("e")
	h.waitFor("scratch pad", 5*time.Second)
	h.waitFor("ctrl+enter send", 5*time.Second)
	h.wtType("ask about retries")
	h.waitFor("ask about retries", 5*time.Second)
	h.wtKey(vkReturn, '\r', leftAlt) // alt+enter sends it
	waitFile(t, input, "\x1b[200~ask about retries\x1b[201~\r", 10*time.Second)
	h.waitFor("sent 1 line", 5*time.Second)
	// Sending the whole pad clears it, and ctrl+z brings the text back.
	h.waitFor(padSentPlaceholder, 5*time.Second)
	h.waitGone("ask about retries", 5*time.Second)
	h.wtKey('Z', 0x1a, wtCtrl)
	h.waitFor("ask about retries", 5*time.Second)
	h.waitGone(padSentPlaceholder, 5*time.Second)

	// F6 in the pad closes it: the pane goes, the terminal gets its rows
	// back (sessions.json has it closed) and the notes are saved. F6 brings
	// it back with them. Then a second line, and ctrl+enter sends the whole
	// pad as one paste.
	notes := filepath.Join(home, "notes", id+".md")
	h.wtKey(vkF6, 0, 0)
	h.waitGone("scratch pad", 5*time.Second)
	h.waitGone("ctrl+enter send", 5*time.Second)
	waitFile(t, notes, "ask about retries", 5*time.Second)
	if open, ok := e2ePadOpen(t, home); !ok || open {
		t.Fatalf("sessions.json should have the pad closed (found %v, open %v)", ok, open)
	}
	if strings.Contains(h.screen(), "ask about retries") {
		t.Errorf("the closed pad still shows:\n%s", h.screen())
	}
	h.wtKey(vkF6, 0, 0)
	h.waitFor("ctrl+enter send", 5*time.Second)
	h.waitFor("ask about retries", 5*time.Second)
	h.wtKey(vkReturn, '\r', 0)
	h.wtType("then run the tests")
	h.waitFor("then run the tests", 5*time.Second)
	h.wtKey(vkReturn, '\n', wtCtrl)
	waitFile(t, input, "\x1b[200~ask about retries\x1b[201~\r\x1b[200~ask about retries\rthen run the tests\x1b[201~\r", 10*time.Second)
	h.waitFor("sent 2 lines", 5*time.Second)
	// Both lines went, and the pad is cleared: its file goes once it's
	// saved. ctrl+z brings them back.
	h.waitFor(padSentPlaceholder, 5*time.Second)
	waitNoFile(t, notes, 5*time.Second)
	h.wtKey('Z', 0x1a, wtCtrl)
	h.waitFor("then run the tests", 5*time.Second)
	h.waitGone(padSentPlaceholder, 5*time.Second)

	// The list marks it; the notes are saved when focus leaves the pad.
	h.wtKey(vkF5, 0, 0)
	h.waitFor("✎", 5*time.Second)
	waitFile(t, notes, "ask about retries\nthen run the tests", 5*time.Second)
	t.Logf("with the pad:\n%s", h.screen())
	h.wtType("q")
	h.waitFor("Quit and end 1 running", 5*time.Second)
	h.wtType("y")
	h.waitExit(15 * time.Second)

	// After a restart the pad is open again, with its notes.
	if open, ok := e2ePadOpen(t, home); !ok || !open {
		data, _ := os.ReadFile(filepath.Join(home, "sessions.json"))
		t.Fatalf("sessions.json should remember the open pad: %s", data)
	}
	h = startHarness(t, exe, env, t.TempDir())
	h.waitFor("then run the tests", 10*time.Second)
	h.waitFor("✎", 5*time.Second)

	// x keeps the notes by default, in the archive.
	h.wtType("x")
	h.waitFor("notes are kept (D deletes them)", 5*time.Second)
	h.wtKey(vkReturn, '\r', 0)
	h.waitFor("No sessions yet", 5*time.Second)
	if _, err := os.Stat(notes); err == nil {
		t.Error("the notes are still in notes after x")
	}
	waitFile(t, filepath.Join(home, "notes", "archive", id+" api.md"), "ask about retries\nthen run the tests", 5*time.Second)
	if strings.Contains(h.screen(), "✎") {
		t.Errorf("✎ after the session was removed:\n%s", h.screen())
	}
	h.wtType("q")
	h.waitExit(10 * time.Second)
}

// TestE2EPadClear clears the pad with ctrl+l, which shows a placeholder
// until ctrl+z brings the text back. The session is an exited shell: the
// pad works without it.
func TestE2EPadClear(t *testing.T) {
	exe := buildDeckhand(t)
	home := t.TempDir()
	const id = "pad-0004"
	saved := fmt.Sprintf(`[{"id":%q,"name":"docs","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, id, t.TempDir())
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, wtEnv(home, path), t.TempDir())

	h.waitFor("docs", 10*time.Second)
	h.wtType("e")
	h.waitFor("ctrl+l clear", 5*time.Second) // the pad's footer
	h.wtType("draft to clear")
	h.waitFor("draft to clear", 5*time.Second)
	notes := filepath.Join(home, "notes", id+".md")
	waitFile(t, notes, "draft to clear", 5*time.Second)

	h.wtKey('L', 0x0c, wtCtrl)
	h.waitFor(padClearedPlaceholder, 5*time.Second)
	h.waitGone("draft to clear", 5*time.Second)
	waitNoFile(t, notes, 5*time.Second)
	t.Logf("after ctrl+l:\n%s", h.screen())

	h.wtKey('Z', 0x1a, wtCtrl)
	h.waitFor("draft to clear", 5*time.Second)
	h.waitGone(padClearedPlaceholder, 5*time.Second)
	h.wtKey(0x74, 0, 0) // F5 saves it
	waitFile(t, notes, "draft to clear", 5*time.Second)
	h.wtType("q")
	h.waitExit(10 * time.Second)
}

// TestE2EPadEditor opens the pad in the configured editor (ctrl+o) and
// reloads it when the file changes. The editor is recordapp, which logs
// its arguments.
func TestE2EPadEditor(t *testing.T) {
	exe := buildDeckhand(t)
	bin := t.TempDir()
	rec := filepath.Join(bin, "recordapp.exe")
	if out, err := exec.Command("go", "build", "-o", rec, "./testdata/recordapp").CombinedOutput(); err != nil {
		t.Fatalf("build recordapp: %v\n%s", err, out)
	}
	home := t.TempDir()
	proj := t.TempDir()
	const id = "pad-0002"
	saved := fmt.Sprintf(`[{"id":%q,"name":"docs","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, id, proj)
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(home, "editor.log")
	cfg := filepath.Join(home, "config.toml")
	_ = os.WriteFile(cfg, []byte(fmt.Sprintf("[open]\neditor = '\"%s\" \"%s\" \"{dir}\"'\n", rec, log)), 0o644)
	path := os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, append(envWith(home, path), "DECKHAND_CONFIG="+cfg), t.TempDir())

	h.waitFor("docs", 10*time.Second)
	h.send("e") // an exited session's pad opens too, without starting it
	h.waitFor("ctrl+enter send", 5*time.Second)
	h.send("draft")
	h.waitFor("draft", 5*time.Second)
	h.send("\x0f") // ctrl+o
	notes := filepath.Join(home, "notes", id+".md")
	h.waitFor("opened in the editor", 5*time.Second)
	waitFile(t, notes, "draft", 5*time.Second) // saved first
	var run struct {
		Args []string `json:"args"`
	}
	data, _ := os.ReadFile(log)
	if err := json.Unmarshal(data, &run); err != nil || len(run.Args) != 1 || run.Args[0] != notes {
		t.Fatalf("the editor ran with %s", data)
	}
	// The editor saves the file: the pad reloads.
	if err := os.WriteFile(notes, []byte("draft\r\nedited outside\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.waitFor("edited outside", 5*time.Second)
	h.send(keyF5 + "q")
	h.waitExit(10 * time.Second)
}

// TestE2EPadPaste pastes into the pad every way a terminal does, with
// win32-input-mode on as in Windows Terminal and WezTerm, and a file
// standing in for the clipboard (DECKHAND_TEST_CLIPBOARD): a bracketed
// paste with CRLF line ends (which the reader turns into two line breaks
// each), an SGR right-click, and ctrl+v as a key record.
func TestE2EPadPaste(t *testing.T) {
	exe := buildDeckhand(t)
	home := t.TempDir()
	const id = "pad-0003"
	saved := fmt.Sprintf(`[{"id":%q,"name":"docs","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, id, t.TempDir())
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(home, "clipboard.txt")
	_ = os.WriteFile(clip, []byte("first line\r\n\r\nsecond line\r\n"), 0o600)
	path := os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, append(wtEnv(home, path), "DECKHAND_TEST_CLIPBOARD="+clip), t.TempDir())

	h.waitFor("docs", 10*time.Second)
	h.wtType("e")
	h.waitFor("ctrl+enter send", 5*time.Second)
	h.send("\x1b[200~first line\r\n\r\nsecond line\r\n\x1b[201~")
	h.waitFor("second line", 5*time.Second)

	// A right-click in the pad pastes the clipboard at the cursor.
	_ = os.WriteFile(clip, []byte("from the right-click"), 0o600)
	x, y := -1, -1
	for i, line := range strings.Split(h.screen(), "\n") {
		if j := strings.Index(line, "first line"); j >= 0 {
			x, y = len([]rune(line[:j])), i
		}
	}
	if y < 0 {
		t.Fatalf("no pad text on the screen:\n%s", h.screen())
	}
	h.send(fmt.Sprintf("\x1b[<2;%d;%dM\x1b[<2;%d;%dm", x+5, y+1, x+5, y+1))
	h.waitFor("from the right-click", 5*time.Second)

	// ctrl+v as a key record, as WezTerm sends it.
	_ = os.WriteFile(clip, []byte(" and ctrl+v"), 0o600)
	h.wtKey('V', 0x16, wtCtrl)
	h.waitFor("and ctrl+v", 5*time.Second)
	t.Logf("after pasting:\n%s", h.screen())

	// Leaving the pad saves it: one line break for each CRLF.
	h.wtKey(0x74, 0, 0) // F5
	notes := filepath.Join(home, "notes", id+".md")
	waitFile(t, notes, "first line\n\nsecond line\nfrom the right-click and ctrl+v", 5*time.Second)
	h.wtType("q")
	h.waitExit(10 * time.Second)
}

// TestE2EPadCopyOnSelect drags across two lines of the focused pad with
// SGR mouse reports, as Windows Terminal and WezTerm send them while
// deckhand reports the mouse: letting go copies the selection to the file
// standing in for the clipboard (DECKHAND_TEST_CLIPBOARD), with CRLF line
// ends, and the footer says how much was copied.
func TestE2EPadCopyOnSelect(t *testing.T) {
	exe := buildDeckhand(t)
	home := t.TempDir()
	const id = "pad-0004"
	saved := fmt.Sprintf(`[{"id":%q,"name":"docs","agent":"pwsh","dir":%q,"created":"2026-01-01T00:00:00Z"}]`, id, t.TempDir())
	if err := os.WriteFile(filepath.Join(home, "sessions.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := "first line\nsecond line\n"
	_ = os.MkdirAll(filepath.Join(home, "notes"), 0o700)
	if err := os.WriteFile(filepath.Join(home, "notes", id+".md"), []byte(notes), 0o600); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(home, "clipboard.txt")
	_ = os.WriteFile(clip, []byte("before"), 0o600)
	path := os.Getenv("SystemRoot") + `\System32`
	h := startHarness(t, exe, append(wtEnv(home, path), "DECKHAND_TEST_CLIPBOARD="+clip), t.TempDir())

	h.waitFor("docs", 10*time.Second)
	h.wtType("e")
	h.waitFor("ctrl+enter send", 5*time.Second)
	h.waitFor("second line", 5*time.Second)
	x, y := -1, -1
	for i, line := range strings.Split(h.screen(), "\n") {
		if j := strings.Index(line, "first line"); j >= 0 {
			x, y = len([]rune(line[:j])), i
		}
	}
	if y < 0 {
		t.Fatalf("no pad text on the screen:\n%s", h.screen())
	}
	// A plain click copies nothing.
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x+3, y+1, x+3, y+1))
	time.Sleep(500 * time.Millisecond)
	if got, _ := os.ReadFile(clip); string(got) != "before" {
		t.Fatalf("a click wrote the clipboard: %q", got)
	}
	// Press on "first", drag to the end of "second" on the next line, let go.
	// SGR cells are 1-based; motion with the left button held is 32.
	h.send(fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1))
	h.send(fmt.Sprintf("\x1b[<32;%d;%dM", x+4, y+2))
	h.send(fmt.Sprintf("\x1b[<32;%d;%dM", x+7, y+2))
	h.send(fmt.Sprintf("\x1b[<0;%d;%dm", x+7, y+2))
	waitFile(t, clip, "first line\r\nsecond", 5*time.Second)
	h.waitFor("Copied 17 chars", 5*time.Second)
	t.Logf("after the drag:\n%s", h.screen())
	h.wtKey(0x74, 0, 0) // F5
	h.wtType("q")
	h.waitExit(10 * time.Second)
}
