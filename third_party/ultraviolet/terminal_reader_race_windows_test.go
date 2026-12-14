//go:build windows
// +build windows

package uv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	xwindows "github.com/charmbracelet/x/windows"
)

// win32Text is what a console in win32-input-mode (DECSET 9001) sends for
// text it has no key for, such as an SGR mouse report from the terminal: a
// key-down and a key-up record per character, with a virtual key code of 0.
func win32Text(s string) string {
	var b strings.Builder
	for _, r := range s {
		fmt.Fprintf(&b, "\x1b[0;0;%d;1;0;1_\x1b[0;0;%d;0;0;1_", r, r)
	}
	return b.String()
}

// vtRecords is how the console hands s to a reader in VT input mode: one
// key-down record per character.
func vtRecords(s string) []xwindows.InputRecord {
	records := make([]xwindows.InputRecord, 0, len(s))
	for _, r := range s {
		var rec xwindows.InputRecord
		rec.EventType = xwindows.KEY_EVENT
		binary.LittleEndian.PutUint32(rec.Event[0:4], 1) // key down
		binary.LittleEndian.PutUint16(rec.Event[4:6], 1) // repeat count
		binary.LittleEndian.PutUint16(rec.Event[10:12], uint16(r))
		records = append(records, rec)
	}
	return records
}

// TestSerializeWin32RecordsKeepsScannerGraphemes checks that turning console
// records into bytes, which StreamEvents does on its reader goroutine, leaves
// the grapheme buffers of the event scanner alone. The scanner fills and
// drains them on the other goroutine while it decodes win32-input-mode
// records.
func TestSerializeWin32RecordsKeepsScannerGraphemes(t *testing.T) {
	for _, vt := range []bool{true, false} {
		t.Run(fmt.Sprintf("vtInput=%v", vt), func(t *testing.T) {
			d := NewTerminalReader(nil, "")
			d.vtInput = vt
			d.eventScanner.graphemeBuf[0] = []rune{'<'}
			d.eventScanner.graphemeBuf[1] = []rune{'<'}

			var buf bytes.Buffer
			d.serializeWin32InputRecords(vtRecords("a"), &buf)

			for kd, want := range []string{"<", "<"} {
				if got := string(d.eventScanner.graphemeBuf[kd]); got != want {
					t.Errorf("scanner graphemeBuf[%d] = %q after serializing, want %q", kd, got, want)
				}
			}
			if strings.Contains(buf.String(), "<") {
				t.Errorf("serialized records %q contain the scanner's buffered rune", buf.String())
			}
		})
	}
}

// TestWin32MouseReportsDoNotPanic plays the pipeline of StreamEvents on
// Windows: one goroutine serializes console records (streamData), the other
// decodes them (scanEvents). The input is SGR mouse reports wrapped in
// win32-input-mode records, as the console sends them while the mouse moves.
// Both goroutines used to share the scanner's grapheme buffers, so the reader
// could empty the key-up buffer while encodeGraphemeBufs was reading it:
// "index out of range [0] with length 0" at d.graphemeBuf[kd][0].
func TestWin32MouseReportsDoNotPanic(t *testing.T) {
	d := NewTerminalReader(nil, "")
	d.vtInput = true

	var reports strings.Builder
	for i := range 20 {
		fmt.Fprintf(&reports, "\x1b[<35;%d;5M", 10+i)
	}
	records := vtRecords(win32Text(reports.String()))

	readc := make(chan []byte, 16)
	stop := make(chan struct{})
	go func() {
		defer close(readc)
		var buf bytes.Buffer
		for {
			buf.Reset()
			d.serializeWin32InputRecords(records, &buf)
			select {
			case <-stop:
				return
			case readc <- bytes.Clone(buf.Bytes()):
			}
		}
	}()
	defer func() {
		close(stop)
		for range readc { //nolint:revive
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	scan := func(b []byte) (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("scanEvents panicked: %v", r)
			}
		}()
		d.eventScanner.scanEvents(b, true)
		return nil
	}
	for b := range readc {
		if err := scan(b); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			return
		}
	}
}
