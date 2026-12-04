package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The kitty keyboard stack sequences Bubble Tea writes are dropped, and
// everything else, including look-alikes, goes through.
func TestKittyStackFilter(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"bubble tea push", "a" + ansi.PushKittyKeyboard(1) + "b", "ab"},
		{"bubble tea pop", "a" + ansi.PopKittyKeyboard(1) + "b", "ab"},
		{"bubble tea set", "a" + ansi.KittyKeyboard(1, 1) + "b", "ab"},
		{"push and pop without numbers", "\x1b[>u\x1b[<u", ""},
		{"set with flags and mode", "\x1b[=31;2u", ""},
		{"query stays", ansi.RequestKittyKeyboard, ansi.RequestKittyKeyboard},
		{"modifyOtherKeys stays", ansi.SetModifyOtherKeys2 + ansi.ResetModifyOtherKeys, ansi.SetModifyOtherKeys2 + ansi.ResetModifyOtherKeys},
		{"xtversion stays", "\x1b[>0q", "\x1b[>0q"},
		{"tertiary DA stays", "\x1b[=c", "\x1b[=c"},
		{"push with two params stays", "\x1b[>1;2u", "\x1b[>1;2u"},
		{"other CSI stays", "\x1b[2J\x1b[?25l\x1b[31mred\x1b[m", "\x1b[2J\x1b[?25l\x1b[31mred\x1b[m"},
		{"ESC then a push", "\x1b\x1b[>1u!", "\x1b!"},
		{"broken sequence, then a push", "\x1b[>1\x1b[>1ux", "\x1b[>1x"},
		{"text and UTF-8", "✳ name\r\n", "✳ name\r\n"},
	}
	for _, c := range cases {
		var f kittyStackFilter
		if got := string(f.Filter(nil, []byte(c.in))); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		// The same, a byte per write.
		var g kittyStackFilter
		var out []byte
		for i := 0; i < len(c.in); i++ {
			out = g.Filter(out, []byte{c.in[i]})
		}
		if string(out) != c.want {
			t.Errorf("%s, a byte at a time: %q, want %q", c.name, out, c.want)
		}
	}
}

// kittyFilteredFile filters Write and WriteString, says it wrote all of p,
// and still has the file's Fd for Bubble Tea's console setup.
func TestKittyFilteredFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	o := &kittyFilteredFile{File: file}
	if o.Fd() != file.Fd() {
		t.Error("Fd isn't the file's")
	}
	in := "x" + ansi.PushKittyKeyboard(1) + "\x1b[>"
	if n, err := o.Write([]byte(in)); n != len(in) || err != nil {
		t.Errorf("Write: %d, %v; want %d, nil", n, err, len(in))
	}
	if n, err := o.WriteString("1uy" + ansi.PopKittyKeyboard(1)); n != 3+len(ansi.PopKittyKeyboard(1)) || err != nil {
		t.Errorf("WriteString: %d, %v", n, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "xy" {
		t.Errorf("file has %q, want %q", got, "xy")
	}
}
