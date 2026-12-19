package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Set DECKHAND_DEBUG to a file path to log key handling, mouse clicks, state
// changes and errors. DECKHAND_DEBUG_LEVEL=bytes adds the bytes forwarded to
// each agent, which hold everything typed or pasted into it. The file is
// capped (DECKHAND_DEBUG_MAX_MB, 10 MB by default): past the cap it's renamed
// to <name>.1, replacing an older one, and a new file starts.

const debugDefaultMaxMB = 10

// Debug levels. debugLevelBytes also logs the raw text sent to agents.
const (
	debugLevelDefault = iota
	debugLevelBytes
)

var (
	debugOnce sync.Once
	debugLog  *debugFile // nil when DECKHAND_DEBUG isn't set
	debugMu   sync.Mutex // guards debugLog's writes and rollovers
)

// debugFile is the log at one path. Each line is appended with its own
// open, write and close, so no process keeps the file open: the main and a
// temporary instance can share the path, and either can rename it at the
// cap while the other runs (Windows can't rename a file another process
// has open). Appends from two processes don't interleave within a line.
type debugFile struct {
	path  string
	limit int64 // roll over once the file reaches this many bytes
	level int

	size      int64 // the file's size, as of the last stat plus our writes since
	unchecked int64 // bytes we wrote since the last stat
	nextCheck int64 // stat again once unchecked reaches this
}

func newDebugFile(path string, limit int64, level int) *debugFile {
	l := &debugFile{path: path, limit: limit, level: level}
	l.check() // an earlier run may have left it at or past the cap
	return l
}

func openDebug() {
	debugOnce.Do(func() {
		if p := os.Getenv("DECKHAND_DEBUG"); p != "" {
			debugLog = newDebugFile(p, debugLimit(os.Getenv("DECKHAND_DEBUG_MAX_MB")), debugLevel(os.Getenv("DECKHAND_DEBUG_LEVEL")))
		}
	})
}

// resetDebug forgets the debug settings, so that the next debugf reads the
// environment again. For tests.
func resetDebug() {
	debugMu.Lock()
	defer debugMu.Unlock()
	debugOnce = sync.Once{}
	debugLog = nil
}

// debugLimit is the cap in bytes for a DECKHAND_DEBUG_MAX_MB value: a
// positive number of megabytes (fractions allowed), or the default.
func debugLimit(s string) int64 {
	mb, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !(mb > 0 && mb <= 1<<20) {
		mb = debugDefaultMaxMB
	}
	return max(int64(mb*(1<<20)), 1)
}

func debugLevel(s string) int {
	if strings.EqualFold(strings.TrimSpace(s), "bytes") {
		return debugLevelBytes
	}
	return debugLevelDefault
}

// debugging reports whether debugf writes anywhere, so that callers can skip
// building a log line nobody reads.
func debugging() bool {
	openDebug()
	return debugLog != nil
}

// debugBytes reports whether the log takes the raw text sent to agents
// (DECKHAND_DEBUG_LEVEL=bytes).
func debugBytes() bool {
	openDebug()
	return debugLog != nil && debugLog.level >= debugLevelBytes
}

func debugf(format string, args ...any) {
	openDebug()
	if debugLog == nil {
		return
	}
	line := time.Now().Format("15:04:05.000") + " " + fmt.Sprintf(format, args...) + "\n"
	debugMu.Lock()
	defer debugMu.Unlock()
	debugLog.write([]byte(line))
}

// write appends b, and rolls the file over once it reaches the cap. The
// caller holds debugMu.
func (l *debugFile) write(b []byte) {
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	n, _ := f.Write(b)
	f.Close()
	l.size += int64(n)
	l.unchecked += int64(n)
	if l.size >= l.limit || l.unchecked >= l.nextCheck {
		l.check()
	}
}

// check stats the file and rolls it over if it has reached the cap. Our
// own count of the size is only a lower bound when another instance writes
// to the file too, and it's too high once the other one rolls it over, so
// check runs at least every sixteenth of the cap that we write.
func (l *debugFile) check() {
	l.size = l.stat()
	if l.size >= l.limit {
		l.roll()
		l.size = l.stat()
	}
	l.unchecked = 0
	step := max(l.limit/16, 1)
	if l.size < l.limit {
		l.nextCheck = min(l.limit-l.size, step)
	} else {
		// The rollover failed: another process is rolling it, or has it
		// open for a write right now. Keep writing, and try again later.
		l.nextCheck = step
	}
}

func (l *debugFile) stat() int64 {
	if fi, err := os.Stat(l.path); err == nil {
		return fi.Size()
	}
	return 0
}

// roll renames the file to <name>.1, replacing an older one. A lock file
// keeps two processes from rolling it at once: without it, both could see
// the file past the cap, and the second rename would move the first one's
// new, nearly empty file over the full .1 it had just made.
func (l *debugFile) roll() {
	lock := l.path + ".lock"
	lf, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		// Someone else is rolling it. A lock left by a process that died
		// mid-rollover is cleared once it's old, and a later check rolls.
		if fi, err := os.Stat(lock); err == nil && time.Since(fi.ModTime()) > 10*time.Second {
			os.Remove(lock)
		}
		return
	}
	lf.Close()
	defer os.Remove(lock)
	// Under the lock, look again: the other process may have just rolled it.
	if l.stat() >= l.limit {
		os.Rename(l.path, l.path+".1")
	}
}

// copyInput forwards encoded keys and terminal replies from the emulator to
// the agent. The bytes hold whatever is typed or pasted, so the log gets
// them only at DECKHAND_DEBUG_LEVEL=bytes, and just their count otherwise.
func copyInput(dst io.Writer, src io.Reader, id string) {
	buf := make([]byte, 4096)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if debugBytes() {
				debugf("to %s: %q", shortID(id), buf[:n])
			} else {
				debugf("to %s: %d bytes", shortID(id), n)
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				debugf("write to %s failed: %v", shortID(id), werr)
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// keyLog is how the debug log shows k. A key that types text where the
// text is kept (into an agent, the pad, a dialog or any input field) shows
// as "(text)" at the default level, so that an always-on log doesn't hold
// what was typed, passwords included. Keys with ctrl or alt, named keys
// such as enter and f5, and the list's own letter keys show in full, as
// they do at DECKHAND_DEBUG_LEVEL=bytes.
func (m *model) keyLog(k tea.Key) string {
	if !debugBytes() && typesText(k) && (m.focus != focusSidebar || m.mouseTaker() != "") {
		return fmt.Sprintf("(text) mod=%d", k.Mod)
	}
	return fmt.Sprintf("%q code=%d mod=%d", k.String(), k.Code, k.Mod)
}

// typesText reports whether k types text: it has text, and no modifier
// other than shift and the lock keys.
func typesText(k tea.Key) bool {
	return k.Text != "" && k.Mod&^(tea.ModShift|tea.ModCapsLock|tea.ModNumLock|tea.ModScrollLock) == 0
}
