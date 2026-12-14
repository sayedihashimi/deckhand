package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// handledKeys reads model.go, diff.go and configscreen.go and returns the
// key strings handleKey (and the new-session dialog, the diff preview and
// the config screen) handle, by the help group they belong in.
func handledKeys(t *testing.T) map[string][]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "model.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	df, err := parser.ParseFile(fset, "diff.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cf, err := parser.ParseFile(fset, "configscreen.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	isKey := func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.Ident:
			return e.Name == "key"
		case *ast.CallExpr: // k.String()
			if s, ok := e.Fun.(*ast.SelectorExpr); ok {
				return s.Sel.Name == "String"
			}
		}
		return false
	}
	lit := func(e ast.Expr) (string, bool) {
		if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
			s, err := strconv.Unquote(b.Value)
			return s, err == nil
		}
		return "", false
	}
	// collect returns every literal compared with the key under n: switch
	// cases and key == "...".
	collect := func(n ast.Node) []string {
		var out []string
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SwitchStmt:
				if n.Tag != nil && isKey(n.Tag) {
					for _, c := range n.Body.List {
						for _, e := range c.(*ast.CaseClause).List {
							if s, ok := lit(e); ok {
								out = append(out, s)
							}
						}
					}
				}
			case *ast.BinaryExpr:
				if n.Op == token.EQL && isKey(n.X) {
					if s, ok := lit(n.Y); ok {
						out = append(out, s)
					}
				}
			}
			return true
		})
		return out
	}

	got := map[string][]string{}
	for _, d := range df.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "diffKey" {
			got[helpDiff] = collect(fn.Body)
		}
	}
	// The config screen, its agent form and profile picker, and the keys
	// that toggle a choice.
	configFuncs := map[string]bool{"configKey": true, "formKey": true, "pickerKey": true, "isToggleKey": true}
	for _, d := range cf.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && configFuncs[fn.Name.Name] {
			delete(configFuncs, fn.Name.Name)
			got[helpConfig] = append(got[helpConfig], collect(fn.Body)...)
		}
	}
	for name := range configFuncs {
		t.Errorf("configscreen.go has no %s; update handledKeys", name)
	}
	// The scratch pad: padKey, and its editor's keys.
	padFuncs := map[string]bool{"padKey": true, "editKey": true, "changeKey": true}
	for _, file := range []string{"pad.go", "padeditor.go"} {
		pf, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range pf.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && padFuncs[fn.Name.Name] {
				delete(padFuncs, fn.Name.Name)
				got[helpPad] = append(got[helpPad], collect(fn.Body)...)
			}
		}
	}
	for name := range padFuncs {
		t.Errorf("pad.go and padeditor.go have no %s; update handledKeys", name)
	}
	// The archive: archiveKey.
	af, err := parser.ParseFile(fset, "archiveui.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range af.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "archiveKey" {
			got[helpArchive] = collect(fn.Body)
		}
	}
	if len(got[helpArchive]) == 0 {
		t.Error("archiveui.go has no archiveKey; update handledKeys")
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch fn.Name.Name {
		case "update": // newDialog.update
			got[helpDialog] = append(got[helpDialog], collect(fn.Body)...)
		case "handleKey":
			for _, st := range fn.Body.List {
				switch st := st.(type) {
				case *ast.IfStmt:
					// Keys handled before anything else (F1), not the
					// prompts' own keys.
					if b, ok := st.Cond.(*ast.BinaryExpr); ok && b.Op == token.EQL && isKey(b.X) {
						if s, ok := lit(b.Y); ok {
							got[helpList] = append(got[helpList], s)
							got[helpTerminal] = append(got[helpTerminal], s)
							got[helpConfig] = append(got[helpConfig], s)
						}
					}
				case *ast.SwitchStmt:
					if isKey(st.Tag) { // the sidebar
						got[helpList] = append(got[helpList], collect(st)...)
						continue
					}
					for _, c := range st.Body.List { // switch m.focus
						cc := c.(*ast.CaseClause)
						for _, e := range cc.List {
							id, _ := e.(*ast.Ident)
							switch {
							case id == nil:
							case id.Name == "focusTerminal":
								got[helpTerminal] = append(got[helpTerminal], collect(cc)...)
							case id.Name == "focusDialog":
								got[helpDialog] = append(got[helpDialog], collect(cc)...)
							}
						}
					}
				}
			}
		}
	}
	return got
}

// Every key handleKey handles must be in the help table, in the right
// group. If this fails after adding a key, add it to helpGroups in help.go.
func TestHelpCoversHandledKeys(t *testing.T) {
	got := handledKeys(t)
	for _, title := range []string{helpList, helpTerminal, helpDialog, helpDiff, helpConfig, helpPad, helpArchive} {
		if len(got[title]) < 3 {
			t.Fatalf("%s: found only %q in model.go; has handleKey changed shape?", title, got[title])
		}
		inTable := map[string]bool{}
		for _, e := range helpGroupByTitle(title).entries {
			for _, k := range e.match {
				inTable[k] = true
			}
		}
		for _, k := range got[title] {
			if !inTable[k] {
				t.Errorf("%s: key %q is handled but not in the help table (helpGroups in help.go)", title, k)
			}
		}
	}
	for _, k := range []string{"?", "f1", "shift+pgup", "ctrl+q", "o", "K", "ctrl+s", "ctrl+p", "shift+down"} {
		found := false
		for _, g := range got {
			for _, h := range g {
				found = found || h == k
			}
		}
		if !found {
			t.Errorf("key %q not found in model.go or configscreen.go; the parser missed it", k)
		}
	}
}

// The back key (F5) is compared with listOpts, not a literal, so
// handledKeys can't see it; check its help entries directly.
func TestHelpCoversBackKey(t *testing.T) {
	for _, title := range []string{helpList, helpTerminal} {
		found := false
		for _, e := range helpGroupByTitle(title).entries {
			found = found || slices.Contains(e.match, defaultBackKey)
		}
		if !found {
			t.Errorf("%s: F5 isn't in the help table", title)
		}
	}
	if f := footerHints(helpTerminal, false); !strings.Contains(f, "F5 list") || strings.Contains(f, "ctrl+q") {
		t.Errorf("session footer should show F5, not ctrl+q: %q", f)
	}
}

func TestFooterFits(t *testing.T) {
	full, short := footerHints(helpList, false), footerHints(helpList, true)
	if !strings.Contains(full, "? help") || !strings.Contains(short, "? help") {
		t.Errorf("footer should mention ? help: %q", full)
	}
	if w := ansi.StringWidth(short); w > 120 {
		t.Errorf("short footer is %d cells, want ≤ 120: %q", w, short)
	}
	if !strings.Contains(footerHints(helpTerminal, false), "F1 help") {
		t.Errorf("session footer: %q", footerHints(helpTerminal, false))
	}
	m := testModel("api")
	m.width, m.height = 120, 32
	if f := ansi.Strip(m.renderFooter(120)); !strings.Contains(f, "? help") || !strings.Contains(f, "q quit") {
		t.Errorf("footer at 120 cells: %q", f)
	}
}

func press(m *model, k tea.KeyPressMsg) { m.handleKey(k) }

func TestHelpOpenClose(t *testing.T) {
	m := testModel("api")
	m.width, m.height = 120, 32
	f1 := tea.KeyPressMsg{Code: tea.KeyF1}
	if f1.String() != "f1" {
		t.Fatalf("F1 is %q", f1.String())
	}
	for _, c := range []struct {
		name  string
		focus focusArea
		open  tea.KeyPressMsg
		close tea.KeyPressMsg
	}{
		{"? then esc", focusSidebar, tea.KeyPressMsg{Code: '?', Text: "?"}, tea.KeyPressMsg{Code: tea.KeyEscape}},
		{"F1 then ?", focusSidebar, f1, tea.KeyPressMsg{Code: '?', Text: "?"}},
		{"F1 then F1", focusSidebar, f1, f1},
		// The session isn't running, so stay put rather than going through
		// the terminal branch: F1 is checked before it.
		{"F1 in a session then F1", focusTerminal, f1, f1},
		{"F1 in the dialog then esc", focusDialog, f1, tea.KeyPressMsg{Code: tea.KeyEscape}},
		{"F1 in the config screen then esc", focusConfig, f1, tea.KeyPressMsg{Code: tea.KeyEscape}},
	} {
		m.focus, m.help = c.focus, nil
		press(m, c.open)
		if m.help == nil {
			t.Errorf("%s: help didn't open", c.name)
			continue
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyDown}) // scrolls, doesn't close
		press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
		press(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
		if m.help == nil || m.confirm != nil || m.help.filter != "xq" {
			t.Errorf("%s: letters should go to the filter, not act", c.name)
			continue
		}
		press(m, tea.KeyPressMsg{Code: tea.KeyF12}) // ignored
		press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
		if m.help == nil || m.help.filter != "" {
			t.Errorf("%s: ctrl+u should clear the filter", c.name)
			continue
		}
		press(m, c.close)
		if m.help != nil {
			t.Errorf("%s: help didn't close", c.name)
		}
		if m.focus != c.focus {
			t.Errorf("%s: focus %v, want %v", c.name, m.focus, c.focus)
		}
	}
	// ? while typing a filter is text, not help.
	m.focus = focusSidebar
	press(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	press(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if m.help != nil || m.filterInput == nil || m.filterInput.Value() != "?" {
		t.Errorf("? in the filter: help=%v", m.help != nil)
	}
}

// helpScreen draws the help over an empty main pane, w×h.
func helpScreen(m *model, w, h int) (string, []string) {
	lines := m.overlayHelp(make([]string, h), w, h)
	return ansi.Strip(strings.Join(lines, "\n")), lines
}

// At 120×32, the screenshot size, the help opened from each context shows
// that context's group first and in full, then as many others as fit; the
// rest scroll, and the last line says how many groups are left.
func TestHelpRender(t *testing.T) {
	for _, c := range []struct {
		focus   focusArea
		context string
	}{
		{focusSidebar, helpList},
		{focusTerminal, helpTerminal},
		{focusDialog, helpDialog},
		{focusConfig, helpConfig},
	} {
		t.Run(c.context, func(t *testing.T) {
			m := testModel("api")
			m.width, m.height = 120, 32
			m.focus = c.focus
			m.openHelp()
			if m.help.context != c.context {
				t.Fatalf("context %q, want %q", m.help.context, c.context)
			}
			sw := m.sidebarWidth()
			mw, h := m.width-sw-1, m.height-1
			screen, lines := helpScreen(m, mw, h)
			if len(lines) != h {
				t.Fatalf("%d lines, want %d", len(lines), h)
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w != mw {
					t.Errorf("line %d is %d cells, want %d: %q", i, w, mw, ansi.Strip(l))
				}
			}
			// The context's group is first, right under the title, and
			// every entry of it shows.
			rows := strings.Split(screen, "\n")
			first := -1
			for i, r := range rows {
				if strings.Contains(r, "Keys") {
					first = i + 2
					break
				}
			}
			if first < 0 || first >= len(rows) || !strings.Contains(rows[first], c.context) {
				t.Fatalf("%q should be the first group:\n%s", c.context, screen)
			}
			if !strings.Contains(rows[first-2], "Keys · "+c.context) {
				t.Errorf("title should name the context: %q", rows[first-2])
			}
			g := helpGroupByTitle(c.context)
			for _, e := range g.entries {
				if !strings.Contains(screen, e.keys) || !strings.Contains(screen, e.desc[:min(len(e.desc), 12)]) {
					t.Errorf("%s: missing %q %q:\n%s", c.context, e.keys, e.desc, screen)
				}
			}
			// Two columns: at least one other group shows beside it.
			others := 0
			for _, o := range helpGroups {
				if o.title != c.context && strings.Contains(screen, o.title) {
					others++
				}
			}
			if others == 0 {
				t.Errorf("no other group shows:\n%s", screen)
			}
			// All the groups don't fit, so the last line counts the rest.
			last := rows[len(rows)-2] // above the bottom border
			if !strings.Contains(last, "more group") {
				t.Errorf("last line should say how many more groups: %q\n%s", last, screen)
			}
			// Scrolling shows every group and entry, and the tail.
			seen := screen
			for i := 0; i < 100; i++ {
				m.helpKey("down")
				s, _ := helpScreen(m, mw, h)
				seen += s
			}
			for _, o := range helpGroups {
				if !strings.Contains(seen, o.title) {
					t.Errorf("group %q never shows", o.title)
				}
				for _, e := range o.entries {
					if !strings.Contains(seen, e.keys) {
						t.Errorf("%s: key %q never shows", o.title, e.keys)
					}
				}
			}
			end, _ := helpScreen(m, mw, h)
			for _, want := range []string{"Status icons", "not running", "Config file:"} {
				if !strings.Contains(end, want) {
					t.Errorf("scrolled to the end, missing %q:\n%s", want, end)
				}
			}
			if strings.Contains(end, "more") {
				t.Errorf("scrolled to the end, nothing should be left:\n%s", end)
			}
		})
	}

	// Wide and tall: everything fits without scrolling.
	m := testModel("api")
	m.openHelp()
	if s, _ := helpScreen(m, 120, 60); strings.Contains(s, "↑↓ scroll") || !strings.Contains(s, "Config file:") || !strings.Contains(s, helpConfig) {
		t.Errorf("120×60 should fit:\n%s", s)
	}

	// Small: one column, it scrolls.
	m.help.context = helpConfig
	s, small := helpScreen(m, 60, 15)
	if len(small) != 15 || !strings.Contains(s, "more group") || !strings.Contains(s, "Keys") || !strings.Contains(s, helpConfig) {
		t.Fatalf("small:\n%s", s)
	}
	for i := 0; i < 200; i++ {
		m.helpKey("down")
	}
	s, _ = helpScreen(m, 60, 15)
	if !strings.Contains(s, "Config file:") || strings.Contains(s, "more") {
		t.Errorf("scrolled to the end:\n%s", s)
	}
	m.helpKey("up")
	if m.help.scroll <= 0 {
		t.Errorf("scroll after up = %d", m.help.scroll)
	}
}

// The config screen's footers come from the help table.
func TestConfigFooter(t *testing.T) {
	t.Setenv("DECKHAND_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	m := testModel("api")
	m.width, m.height = 120, 32
	m.openConfigScreen()
	for _, c := range []struct {
		name string
		set  func()
		want []string
	}{
		{"screen", func() {}, []string{"↑↓/tab move", "ctrl+s save", "esc leave without saving", "F1 help"}},
		{"form", func() { m.cfg.openForm(-1) }, []string{"↑↓/tab move", "enter done", "esc cancel"}},
		{"picker", func() { m.cfg.picker = &profilePicker{} }, []string{"↑↓ choose", "enter pick", "esc back"}},
	} {
		c.set()
		f := ansi.Strip(m.renderFooter(120))
		for _, w := range c.want {
			if !strings.Contains(f, w) {
				t.Errorf("%s footer %q: missing %q", c.name, f, w)
			}
		}
		if c.name != "screen" && strings.Contains(f, "ctrl+s") {
			t.Errorf("%s footer has the screen's hints: %q", c.name, f)
		}
	}
}

// Keys while the help is open: printable characters (the old scroll and
// close letters too) type a filter, backspace and ctrl+u edit it, esc
// clears it and then closes, ? and F1 always close, and the arrows, PgUp/Dn
// and Home/End still scroll.
func TestHelpFilterKeys(t *testing.T) {
	m := testModel("api")
	m.width, m.height = 120, 32
	m.openHelp()
	for _, k := range []tea.KeyPressMsg{
		{Code: 'j', Text: "j"}, {Code: 'k', Text: "k"}, {Code: 'g', Text: "g"},
		{Code: 'G', Text: "G", Mod: tea.ModShift}, {Code: 'q', Text: "q"},
		{Code: tea.KeySpace, Text: " "}, {Code: '1', Text: "1"}, {Code: '/', Text: "/"},
	} {
		press(m, k)
	}
	if m.help == nil || m.help.filter != "jkgGq 1/" {
		t.Fatalf("filter = %q, want %q", m.help.filter, "jkgGq 1/")
	}
	if m.help.scroll != 0 {
		t.Errorf("typing scrolled to %d", m.help.scroll)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.help.filter != "jkgGq 1" {
		t.Errorf("after backspace %q", m.help.filter)
	}
	press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if m.help.filter != "" {
		t.Errorf("after ctrl+u %q", m.help.filter)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyBackspace}) // nothing to delete
	if m.help == nil || m.help.filter != "" {
		t.Fatal("backspace on an empty filter should do nothing")
	}

	// Scrolling still works, with or without a filter.
	m.help.filter = "a"
	for _, c := range []struct {
		key  tea.KeyPressMsg
		want int
	}{
		{tea.KeyPressMsg{Code: tea.KeyDown}, 1},
		{tea.KeyPressMsg{Code: tea.KeyPgDown}, 11},
		{tea.KeyPressMsg{Code: tea.KeyUp}, 10},
		{tea.KeyPressMsg{Code: tea.KeyPgUp}, 0},
		{tea.KeyPressMsg{Code: tea.KeyEnd}, 1 << 20},
		{tea.KeyPressMsg{Code: tea.KeyHome}, 0},
	} {
		press(m, c.key)
		if m.help.scroll != c.want {
			t.Errorf("%s: scroll %d, want %d", c.key, m.help.scroll, c.want)
		}
	}
	m.helpMouse(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.help.scroll != 1 || m.help.filter != "a" {
		t.Errorf("wheel: scroll %d filter %q", m.help.scroll, m.help.filter)
	}

	// esc clears the filter, then closes.
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.help == nil || m.help.filter != "" {
		t.Fatalf("first esc should clear the filter, not close")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.help != nil {
		t.Error("second esc should close")
	}

	// ? and F1 close even with a filter.
	for _, k := range []tea.KeyPressMsg{{Code: '?', Text: "?"}, {Code: tea.KeyF1}} {
		m.openHelp()
		m.help.filter = "arch"
		press(m, k)
		if m.help != nil {
			t.Errorf("%s with a filter should close", k)
		}
	}
}

// With a filter, every entry is still drawn; the ones that don't match,
// and the groups with no match, in the muted style; the ones that do in
// their normal colors. The title shows the filter.
// sgrBefore is the SGR sequence that ends right before the plain-text
// byte offset pos of line (counted with escapes stripped), or "" when the
// text there doesn't follow one.
func sgrBefore(line string, pos int) string {
	raw, plain := 0, 0
	for raw < len(line) && plain < pos {
		if loc := sgrRe.FindStringIndex(line[raw:]); loc != nil && loc[0] == 0 {
			raw += loc[1]
			continue
		}
		raw++
		plain++
	}
	// Skip sequences at pos, keeping the last.
	last := ""
	for raw < len(line) {
		loc := sgrRe.FindStringIndex(line[raw:])
		if loc == nil || loc[0] != 0 {
			break
		}
		last = line[raw : raw+loc[1]]
		raw += loc[1]
	}
	return last
}

var sgrRe = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// sgrBold reports whether an SGR sequence turns bold on. It skips the
// arguments of extended colors (38;5;n, 38;2;r;g;b), whose numbers can be 1.
func sgrBold(seq string) bool {
	m := sgrRe.FindString(seq)
	if m == "" {
		return false
	}
	ps := strings.FieldsFunc(m[2:len(m)-1], func(r rune) bool { return r == ';' || r == ':' })
	for i := 0; i < len(ps); i++ {
		switch ps[i] {
		case "1":
			return true
		case "38", "48", "58":
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			}
		}
	}
	return false
}

func TestSgrBold(t *testing.T) {
	for seq, want := range map[string]bool{
		"\x1b[1m": true, "\x1b[1;38;2;1;2;3m": true, "\x1b[38;2;1;1;1m": false,
		"\x1b[38;5;1m": false, "\x1b[38;5;1;1m": true, "\x1b[m": false, "": false, "\x1b[22m": false,
	} {
		if got := sgrBold(seq); got != want {
			t.Errorf("sgrBold(%q) = %v, want %v", seq, got, want)
		}
	}
}

// helpEntryStyles finds e's first line in the help's lines and returns the
// SGR sequences its keys and its description start with.
func helpEntryStyles(lines []string, e helpEntry) (keySGR, descSGR string, ok bool) {
	keys := withListKeys(e.keys)
	// The entry's first line: its keys at the start of a column, then its
	// description (in full, or the start of it when it wraps).
	for _, desc := range []string{regexp.QuoteMeta(e.desc) + `(?:\s|$)`, regexp.QuoteMeta(e.desc[:min(len(e.desc), 10)])} {
		re := regexp.MustCompile(`(?:^|\s{2})(` + regexp.QuoteMeta(keys) + `)\s+(` + desc + `)`)
		for _, ln := range lines {
			if m := re.FindStringSubmatchIndex(ansi.Strip(ln)); m != nil {
				return sgrBefore(ln, m[2]), sgrBefore(ln, m[4]), true
			}
		}
	}
	return "", "", false
}

func TestHelpFilterRender(t *testing.T) {
	m := testModel("api")
	m.openHelp()
	m.help.filter = "ARCHIVE it"
	l := m.helpContent(96, 200) // tall enough for every group
	words := m.help.filterWords()
	plain := ansi.Strip(strings.Join(l.lines, "\n"))
	if !strings.Contains(ansi.Strip(l.lines[0]), "filter: ARCHIVE it") || strings.Contains(plain, "no matches") {
		t.Errorf("title: %q", ansi.Strip(l.lines[0]))
	}
	prefix := func(s lipgloss.Style) string { r := s.Render("X"); return r[:strings.Index(r, "X")] }
	dimPrefix, normalPrefix, hitKeyPrefix := prefix(stHelpDim), prefix(stHelpKey), prefix(stHelpHitKey)
	if dimPrefix == normalPrefix || dimPrefix == "" {
		t.Fatalf("the dim and key styles render alike (%q); is NO_COLOR set?", dimPrefix)
	}
	if !sgrBold(hitKeyPrefix) || !sgrBold(prefix(stHelpHit)) || sgrBold(dimPrefix) || sgrBold(normalPrefix) {
		t.Fatalf("styles: hit key %q, hit %q, dim %q, key %q", hitKeyPrefix, prefix(stHelpHit), dimPrefix, normalPrefix)
	}
	matched := 0
	for _, g := range helpGroups {
		any := false
		for _, e := range g.entries {
			keys := withListKeys(e.keys)
			keySGR, descSGR, ok := helpEntryStyles(l.lines, e)
			if !ok {
				t.Errorf("%s: %q %q isn't drawn", g.title, keys, e.desc)
				continue
			}
			if helpMatches(e, words) {
				any = true
				matched++
				// Bold, the keys still in the accent color.
				if keySGR != hitKeyPrefix || !sgrBold(descSGR) {
					t.Errorf("%s: %q matches but isn't drawn bold: keys %q, description %q", g.title, keys, keySGR, descSGR)
				}
			} else if keySGR != dimPrefix || descSGR != dimPrefix || sgrBold(keySGR) || sgrBold(descSGR) {
				t.Errorf("%s: %q doesn't match but isn't dimmed (or is bold): keys %q, description %q", g.title, keys, keySGR, descSGR)
			}
		}
		title := stHelpGroup.Render(g.title)
		if !any {
			title = stHelpDimGroup.Render(g.title)
		}
		if !strings.Contains(strings.Join(l.lines, "\n"), title) {
			t.Errorf("group %q should be drawn %s", g.title, map[bool]string{true: "normally", false: "dimmed"}[any])
		}
	}
	// Only the list's "x del: archive it; on a group: delete" has both
	// words.
	if matched != 1 {
		t.Errorf("%d entries match %q, want 1", matched, m.help.filter)
	}

	// No filter: every entry as before, keys in the accent color and
	// nothing bold.
	m.help.filter = ""
	l = m.helpContent(96, 200)
	for _, g := range helpGroups {
		for _, e := range g.entries {
			keySGR, descSGR, ok := helpEntryStyles(l.lines, e)
			if !ok {
				t.Errorf("no filter: %s: %q isn't drawn", g.title, e.keys)
			} else if keySGR != normalPrefix || sgrBold(descSGR) {
				t.Errorf("no filter: %s: %q: keys %q, description %q, want %q and not bold", g.title, e.keys, keySGR, descSGR, normalPrefix)
			}
		}
	}

	// Nothing matches: every entry is dimmed, and the title says so.
	m.help.filter = "zzzz"
	l = m.helpContent(96, 200)
	if !strings.Contains(ansi.Strip(l.lines[0]), "filter: zzzz · no matches") || len(l.hits) != 0 {
		t.Errorf("no matches title: %q", ansi.Strip(l.lines[0]))
	}
	if strings.Contains(strings.Join(l.lines, "\n"), normalPrefix+"enter") {
		t.Error("with no matches, nothing should be drawn in the key color")
	}
	for _, g := range helpGroups {
		for _, e := range g.entries {
			if keySGR, descSGR, _ := helpEntryStyles(l.lines, e); sgrBold(keySGR) || sgrBold(descSGR) {
				t.Errorf("no matches: %s: %q is bold", g.title, e.keys)
			}
		}
	}
}

func TestHelpMatches(t *testing.T) {
	e := helpEntry{keys: "K R A", desc: "end; R: restart; A: archive"}
	for f, want := range map[string]bool{
		"": true, "arch": true, "ARCH": true, "restart arch": true, "k r": true,
		"restart quit": false, "zz": false, "  ": true,
	} {
		if got := helpMatches(e, strings.Fields(strings.ToLower(f))); got != want {
			t.Errorf("%q: %v, want %v", f, got, want)
		}
	}
}

// When the filter changes, the view scrolls to the first match if it's
// off screen, and leaves it alone if it's showing.
func TestHelpFilterScrollsToMatch(t *testing.T) {
	m := testModel("api")
	m.openHelp()
	w, h := 60, 15 // one column, it scrolls
	helpScreen(m, w, h)
	// "picker: back to the form" is in the config group, far down. Space
	// comes as the key "space".
	for _, k := range []string{"p", "i", "c", "k", "e", "r", ":", "space", "b", "a", "c", "k"} {
		m.helpKey(k)
	}
	if m.help.filter != "picker: back" {
		t.Fatalf("filter %q", m.help.filter)
	}
	s, _ := helpScreen(m, w, h)
	if !strings.Contains(s, "picker: back to the form") {
		t.Errorf("the first match should be in view:\n%s", s)
	}
	at := m.help.scroll
	if at == 0 {
		t.Fatal("it should have scrolled")
	}
	// Scrolling by hand isn't undone by the next draw.
	m.helpKey("down")
	helpScreen(m, w, h)
	if m.help.scroll != at+1 {
		t.Errorf("scroll %d after down, want %d", m.help.scroll, at+1)
	}
	// A match that's already showing doesn't move the view.
	m.helpKey("backspace")
	helpScreen(m, w, h)
	if m.help.scroll != at+1 {
		t.Errorf("scroll %d after backspace, want %d (the match was showing)", m.help.scroll, at+1)
	}
	// Back to a match near the top: it scrolls up to it.
	m.helpKey("ctrl+u")
	for _, k := range []string{"s", "e", "l", "e", "c", "t", "space", "a", "space", "s", "e", "s", "s"} {
		m.helpKey(k)
	}
	s, _ = helpScreen(m, w, h)
	if !strings.Contains(s, "select a session") || m.help.scroll >= at {
		t.Errorf("should scroll back up to the first match (scroll %d):\n%s", m.help.scroll, s)
	}
}

func TestHelpFooterFilter(t *testing.T) {
	m := testModel("api")
	m.openHelp()
	if f := m.helpFooter(); !strings.Contains(f, "type to filter") || !strings.Contains(f, "esc, ? or F1 close") {
		t.Errorf("footer: %q", f)
	}
	m.help.filter = "x"
	if f := m.helpFooter(); !strings.Contains(f, "esc clear") || !strings.Contains(f, "ctrl+u") {
		t.Errorf("footer with a filter: %q", f)
	}
}
