package main

import (
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The folder browser: ctrl+b in a folder box of the new-session dialog
// lists the folders (only folders) in one directory, starting at the typed
// path or the current directory. ↑/↓ move, → or enter goes into the
// highlighted folder, ← or backspace (or the .. row at the top) goes up,
// typing filters the list,
// . (with no filter) or ctrl+enter picks the directory being shown, and
// esc goes back to the box with its text unchanged.

const browseRows = 8 // folders shown at a time

const parentRow = ".." // the first row, unless at a drive root or filtering

type folderBrowser struct {
	dir    string
	names  []string // the folders in dir, sorted
	filter string
	hi     int // in shown()
	top    int // first row shown
	list   func(string) []string
}

func newFolderBrowser(dir string, list func(string) []string) *folderBrowser {
	b := &folderBrowser{list: list}
	b.enter(dir, "")
	return b
}

// enter shows dir, with the folder named sel highlighted if it's there.
func (b *folderBrowser) enter(dir, sel string) {
	b.dir = dir
	b.filter = ""
	b.names = nil
	for _, n := range b.list(dir) {
		if !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "$") {
			b.names = append(b.names, n)
		}
	}
	sort.SliceStable(b.names, func(i, j int) bool { return strings.ToLower(b.names[i]) < strings.ToLower(b.names[j]) })
	b.hi, b.top = 0, 0
	if b.hasParent() && len(b.names) > 0 {
		b.hi = 1 // the first folder, not ..
	}
	for i, n := range b.shown() {
		if sel != "" && n != parentRow && strings.EqualFold(n, sel) {
			b.hi = i
		}
	}
	b.scroll()
}

// hasParent is whether dir has a folder above it (it isn't a drive root).
func (b *folderBrowser) hasParent() bool {
	return filepath.Dir(b.dir) != b.dir
}

// shown is the folders that match the filter: prefix matches first, then
// substrings, then letters in order (matchScore), each by name.
func (b *folderBrowser) shown() []string {
	if b.filter == "" {
		if b.hasParent() {
			return append([]string{parentRow}, b.names...)
		}
		return b.names
	}
	type scored struct {
		name  string
		score int
	}
	var ms []scored
	for _, n := range b.names {
		if s := matchScore(n, b.filter); s > 0 {
			ms = append(ms, scored{n, s})
		}
	}
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].score > ms[j].score })
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.name
	}
	return out
}

func (b *folderBrowser) move(delta int) {
	n := len(b.shown())
	b.hi = max(0, min(n-1, b.hi+delta))
	b.scroll()
}

func (b *folderBrowser) scroll() {
	if b.hi < b.top {
		b.top = b.hi
	}
	if b.hi >= b.top+browseRows {
		b.top = b.hi - browseRows + 1
	}
	b.top = max(b.top, 0)
}

func (b *folderBrowser) setFilter(f string) {
	b.filter = f
	b.hi, b.top = 0, 0
}

// up goes to the parent folder, with the one we came from highlighted.
func (b *folderBrowser) up() {
	parent := filepath.Dir(b.dir)
	if parent == b.dir {
		return // a drive root
	}
	b.enter(parent, filepath.Base(b.dir))
}

// highlighted is the highlighted folder's path, or "".
func (b *folderBrowser) highlighted() string {
	s := b.shown()
	if b.hi < 0 || b.hi >= len(s) {
		return ""
	}
	if s[b.hi] == parentRow {
		return filepath.Dir(b.dir)
	}
	return filepath.Join(b.dir, s[b.hi])
}

// browseStart is where ctrl+b starts: the highlighted suggestion, the
// typed folder, the folder a typed path is in, or the current directory.
func (d *newDialog) browseStart() string {
	if d.hi >= 0 && d.hi < len(d.sugg) {
		return d.sugg[d.hi].Path
	}
	v := d.input().Value()
	if strings.TrimSpace(v) == "" || isJumpQuery(v) {
		return d.cwd
	}
	p := resolvePath(v, d.cwd)
	if isDir(p) {
		return p
	}
	if dir := filepath.Dir(p); isDir(dir) {
		return dir
	}
	return d.cwd
}

func (d *newDialog) openBrowse() {
	d.browse = newFolderBrowser(d.browseStart(), d.lister.list)
	d.err = ""
}

// browseUpdate handles a message while the browser is open. A paste
// filters, like typing.
func (d *newDialog) browseUpdate(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return d.browseKey(msg)
	case tea.PasteMsg:
		line, _, _ := strings.Cut(msg.Content, "\n")
		d.browse.setFilter(d.browse.filter + strings.TrimSpace(line))
	}
	return nil
}

// browseKey is a key in the browser.
func (d *newDialog) browseKey(k tea.KeyPressMsg) tea.Cmd {
	b := d.browse
	pick := func(p string) tea.Cmd {
		d.browse = nil
		d.setInput(displayInput(withSep(p)))
		return nil
	}
	switch k.String() {
	case "esc":
		d.browse = nil
		return nil
	case "up":
		b.move(-1)
	case "down":
		b.move(1)
	case "pgup":
		b.move(-browseRows)
	case "pgdown":
		b.move(browseRows)
	case "home":
		b.move(-len(b.names))
	case "end":
		b.move(len(b.names))
	case "right", "enter":
		if k.String() == "enter" && len(b.names) == 0 && b.filter == "" {
			return pick(b.dir) // nothing inside: enter takes this one
		}
		if s := b.shown(); b.hi < len(s) && s[b.hi] == parentRow {
			b.up()
		} else if p := b.highlighted(); p != "" {
			b.enter(p, "")
		}
	case "left":
		b.up()
	case "backspace":
		if b.filter != "" {
			r := []rune(b.filter)
			b.setFilter(string(r[:len(r)-1]))
		} else {
			b.up()
		}
	case "ctrl+enter", "ctrl+j":
		return pick(b.dir)
	case ".":
		if b.filter == "" {
			return pick(b.dir)
		}
		b.setFilter(b.filter + ".")
	default:
		if k.Text != "" && k.Mod&^(tea.ModShift|tea.ModCapsLock|tea.ModNumLock) == 0 {
			b.setFilter(b.filter + k.Text)
		}
	}
	return nil
}

// renderBrowse is the browser, shown under the box it was opened from.
func (m *model) renderBrowse(w int) []string {
	b := m.dialog.browse
	const indent = "             "
	head := stMuted.Render(indent+"Browse ") + displayPath(withSep(b.dir))
	if b.filter != "" {
		head += stMuted.Render("  filter ") + lipgloss.NewStyle().Foreground(colAccent).Render(b.filter)
	}
	out := []string{fit(head, w)}
	shown := b.shown()
	if len(b.names) == 0 || len(shown) == 0 {
		msg := "no folders here: . or enter picks this one"
		if b.filter != "" {
			msg = "no matching folders"
		}
		out = append(out, fit(stMuted.Render(indent+"  "+msg), w))
	}
	end := min(len(shown), b.top+browseRows)
	for i := b.top; i < end; i++ {
		name := shown[i] + `\`
		if shown[i] == parentRow {
			name = parentRow + stMuted.Render("  up to "+displayPath(withSep(filepath.Dir(b.dir))))
		}
		line := indent + "  " + name
		style := lipgloss.NewStyle()
		if i == b.hi {
			line = indent + lipgloss.NewStyle().Foreground(colAccent).Render("▸ ") + name
			style = style.Bold(true)
		}
		more := ""
		switch {
		case i == b.top && b.top > 0:
			more = stMuted.Render("  ↑ more")
		case i == end-1 && end < len(shown):
			more = stMuted.Render("  ↓ more")
		}
		out = append(out, fit(style.Render(line)+more, w))
	}
	return out
}

const browseHint = "   ↑↓ choose · → or enter open · ← or .. up · type to filter · . pick this folder · esc back"
