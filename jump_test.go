package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// No test reads the real zoxide database.
func init() {
	zoxideQuery = func() ([]zoxideEntry, error) { return nil, nil }
}

func jumpPaths(s []folderSuggestion) []string {
	var out []string
	for _, x := range s {
		out = append(out, x.Path)
	}
	return out
}

func cands(paths ...string) []jumpCand { return buildJumpCands(nil, nil, nil, nil, paths, "") }

func TestParseZoxide(t *testing.T) {
	got := parseZoxide([]byte("   8.0 C:\\src\\app\r\n  12.5 C:\\src\\my app\n\nbad\n x C:\\y\n"), 10)
	want := []zoxideEntry{{`C:\src\app`, 8}, {`C:\src\my app`, 12.5}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := parseZoxide([]byte("1 a\n2 b\n3 c\n"), 2); len(got) != 2 {
		t.Fatalf("limit: %v", got)
	}
}

func TestJumpMultiWord(t *testing.T) {
	c := cands(`C:\src\deckhand`, `C:\src\deckhand-wt`, `C:\src\deckhand-wt\folder-picker`, `C:\src\tools\wt`, `C:\other`)
	got := jumpPaths(jumpSuggestions("deck wt", c, 8))
	want := []string{`C:\src\deckhand-wt`, `C:\src\deckhand-wt\folder-picker`}
	if !slices.Equal(got, want) {
		t.Fatalf("deck wt: got %v, want %v", got, want)
	}
	// The words go in order.
	if got := jumpPaths(jumpSuggestions("wt deck", c, 8)); slices.Contains(got, `C:\src\deckhand-wt`) {
		t.Fatalf("wt deck shouldn't match deckhand-wt: %v", got)
	}
	// The last word picks the folder; earlier ones narrow it.
	if got := jumpPaths(jumpSuggestions("deck picker", c, 8)); len(got) != 1 || got[0] != `C:\src\deckhand-wt\folder-picker` {
		t.Fatalf("deck picker: %v", got)
	}
	// Letters in order work for the folder's name.
	if got := jumpPaths(jumpSuggestions("fpk", c, 8)); len(got) != 1 || got[0] != `C:\src\deckhand-wt\folder-picker` {
		t.Fatalf("fpk: %v", got)
	}
}

func TestJumpNameBeforeParent(t *testing.T) {
	c := cands(`C:\src\api\docs`, `C:\src\myapi`, `C:\src\api-gateway`, `C:\src\api`, `C:\src\web\rapid`, `C:\src\old_api`)
	got := jumpPaths(jumpSuggestions("api", c, 8))
	want := []string{
		`C:\src\api`,         // the name
		`C:\src\api-gateway`, // starts the name
		`C:\src\old_api`,     // a word in the name
		`C:\src\myapi`,       // inside the name
		`C:\src\web\rapid`,
		`C:\src\api\docs`, // only in a parent
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestJumpTieBreakByFrecency(t *testing.T) {
	zox := []zoxideEntry{{`C:\a\api`, 3}, {`C:\b\api`, 40}}
	c := buildJumpCands(nil, zox, nil, nil, []string{`C:\c\api`}, "")
	got := jumpPaths(jumpSuggestions("api", c, 8))
	want := []string{`C:\b\api`, `C:\a\api`, `C:\c\api`}
	if !slices.Equal(got, want) {
		t.Fatalf("by zoxide score: got %v, want %v", got, want)
	}
	// A recent folder beats zoxide's, and its score adds up.
	c = buildJumpCands([]string{`C:\c\api`, `C:\a\api`}, zox, nil, nil, nil, "")
	got = jumpPaths(jumpSuggestions("api", c, 8))
	want = []string{`C:\c\api`, `C:\a\api`, `C:\b\api`}
	if !slices.Equal(got, want) {
		t.Fatalf("recent first: got %v, want %v", got, want)
	}
	s := jumpSuggestions("api", c, 8)
	if s[0].Tag != "recent" || s[2].Tag != "zoxide" {
		t.Fatalf("tags: %+v", s)
	}
	// Equal everything else: shallower first.
	got = jumpPaths(jumpSuggestions("api", cands(`C:\x\y\api`, `C:\x\api`), 8))
	if got[0] != `C:\x\api` {
		t.Fatalf("shallower first: %v", got)
	}
}

func TestJumpMarks(t *testing.T) {
	c := cands(`C:\src\deckhand-wt`)
	s := jumpSuggestions("deck wt", c, 8)
	if len(s) != 1 {
		t.Fatal(s)
	}
	var hl strings.Builder
	for _, m := range s[0].Marks {
		hl.WriteByte(s[0].Disp[m])
	}
	if hl.String() != "deckwt" {
		t.Fatalf("marks %v pick %q", s[0].Marks, hl.String())
	}
}

func TestJumpCwdChildrenShowName(t *testing.T) {
	c := buildJumpCands([]string{`C:\work\alpha`}, nil, nil, []string{"alpha", "alps", ".git"}, nil, `C:\work`)
	s := jumpSuggestions("alp", c, 8)
	var disp []string
	for _, x := range s {
		disp = append(disp, x.Disp)
	}
	// The recent one keeps its full path; the other is shown by name.
	if !slices.Equal(disp, []string{`C:\work\alpha`, `alps\`}) {
		t.Fatalf("got %q", disp)
	}
}

func TestScanRoots(t *testing.T) {
	root := t.TempDir()
	tree := map[string][]string{
		root:                                      {"app", ".git", "node_modules", "lib"},
		filepath.Join(root, "app"):                {"src", "bin", "obj"},
		filepath.Join(root, "app", "src"):         {"deep"},
		filepath.Join(root, "lib"):                {"core"},
		filepath.Join(root, "node_modules"):       {"x"},
		filepath.Join(root, "app", "src", "deep"): {"deeper"},
	}
	list := func(d string) []string { return tree[d] }
	got := scanRoots([]string{root, root, filepath.Join(root, "missing")}, 2, list, 100)
	want := []string{root, filepath.Join(root, "app"), filepath.Join(root, "lib"), filepath.Join(root, "app", "src"), filepath.Join(root, "lib", "core")}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%v\nwant\n%v", got, want)
	}
	if got := scanRoots([]string{root}, 2, list, 3); len(got) != 3 {
		t.Fatalf("limit: %v", got)
	}
	if got := scanRoots([]string{root}, 3, list, 100); !slices.Contains(got, filepath.Join(root, "app", "src", "deep")) {
		t.Fatalf("depth 3: %v", got)
	}
}

func TestParseJumpConfig(t *testing.T) {
	o, err := parseJumpConfig("")
	if err != nil || !o.Zoxide || o.Depth != 2 || len(o.Roots) != 0 {
		t.Fatalf("defaults: %+v %v", o, err)
	}
	o, err = parseJumpConfig("[paths]\nroots = ['C:\\src', 'D:\\work\\']\nroots_depth = 3\nzoxide = false\n\n[[paths.alias]]\nprefix = 'C:\\src'\nname = 'src'\n")
	if err != nil || o.Zoxide || o.Depth != 3 || !slices.Equal(o.Roots, []string{`C:\src`, `D:\work`}) {
		t.Fatalf("got %+v %v", o, err)
	}
	for _, bad := range []string{"[paths]\nroots_depth = 9\n", "[paths]\nroots = ['']\n", "[paths]\nroots = 'x'\n"} {
		if _, err := parseJumpConfig(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestJumpLoadCmd(t *testing.T) {
	root := t.TempDir()
	oldSet, oldZ, oldScan := jumpSettings, zoxideQuery, scanSubdirs
	t.Cleanup(func() {
		jumpSettings, zoxideQuery, scanSubdirs = oldSet, oldZ, oldScan
		jumpCache = &jumpStore{}
	})
	calls := 0
	zoxideQuery = func() ([]zoxideEntry, error) {
		calls++
		return []zoxideEntry{{`C:\z\api`, 5}}, nil
	}
	scanSubdirs = func(d string) []string {
		if d == root {
			return []string{"api"}
		}
		return nil
	}
	jumpCache = &jumpStore{}
	jumpSettings = jumpOptions{Roots: []string{root}, Depth: 2, Zoxide: true}
	cmd := jumpLoadCmd()
	if cmd == nil {
		t.Fatal("no load")
	}
	if _, ok := cmd().(jumpLoadedMsg); !ok {
		t.Fatal("want jumpLoadedMsg")
	}
	if jumpLoadCmd() != nil {
		t.Fatal("a fresh cache shouldn't reload")
	}
	if len(jumpCache.zoxide) != 1 || !slices.Equal(jumpCache.roots, []string{root, filepath.Join(root, "api")}) {
		t.Fatalf("cache: %+v", jumpCache)
	}
	// Turning zoxide off reloads without it.
	jumpSettings.Zoxide = false
	if cmd := jumpLoadCmd(); cmd == nil {
		t.Fatal("new settings should reload")
	} else {
		cmd()
	}
	if calls != 1 || len(jumpCache.zoxide) != 0 {
		t.Fatalf("zoxide off: calls %d, %+v", calls, jumpCache.zoxide)
	}
}

func TestMiddleTruncate(t *testing.T) {
	s := `C:\src\one\two\three\target`
	r, m := middleTruncate(s, []int{len(s) - 6}, 16)
	if string(r) != `C:\sr…ree\target` {
		t.Fatalf("got %q", string(r))
	}
	if !m[len(m)-6] || m[len(m)-5] {
		t.Fatalf("marks %v", m)
	}
	if r, _ := middleTruncate("short", nil, 16); string(r) != "short" {
		t.Fatal(string(r))
	}
}

// testDialog is a new-session dialog over a fake folder tree, so nothing
// reads the disk or the user's prefs.
func testDialog(cwd string, tree map[string][]string, recents []string) *newDialog {
	l := newDirLister()
	for k, v := range tree {
		l.cache[strings.ToLower(filepath.Clean(k))] = v
	}
	d := &newDialog{
		agents:  []Agent{{Name: "pwsh"}},
		field:   fieldFolder,
		dir:     textinput.New(),
		repo:    textinput.New(),
		cwd:     cwd,
		recents: recents,
		lister:  l,
		hi:      -1,
	}
	d.refresh()
	return d
}

func typeInto(d *newDialog, s string) {
	for _, r := range s {
		k := tea.KeyPressMsg{Code: r, Text: string(r)}
		if r == ' ' {
			k = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		}
		d.update(k)
	}
}

func TestDialogJumpPicksBest(t *testing.T) {
	old := jumpCache
	t.Cleanup(func() { jumpCache = old })
	jumpCache = &jumpStore{roots: []string{`Q:\src`, `Q:\src\deckhand`, `Q:\src\deckhand-wt`, `Q:\src\deckhand-wt\folder-picker`}, version: 1}
	d := testDialog(`Q:\home`, map[string][]string{`Q:\home`: {"notes"}}, nil)
	d.dir.Focus()
	typeInto(d, "deck pick")
	if d.hi != 0 || d.target() != `Q:\src\deckhand-wt\folder-picker` {
		t.Fatalf("hi %d, target %q, sugg %v", d.hi, d.target(), jumpPaths(d.sugg))
	}
	// ↑ goes back to what's typed.
	d.update(tea.KeyPressMsg{Code: tea.KeyUp})
	if d.hi != -1 {
		t.Fatalf("hi %d", d.hi)
	}
	// A typed path isn't a jump.
	d.setInput(`Q:\src\`)
	if len(d.sugg) > 0 && d.sugg[0].Jump {
		t.Fatalf("a path lists the folder: %+v", d.sugg)
	}
	// New folders loaded in the background show up and get picked.
	d.setInput("gadget")
	if len(d.sugg) != 0 {
		t.Fatalf("nothing matches yet: %v", jumpPaths(d.sugg))
	}
	jumpCache.roots = append(jumpCache.roots, `Q:\src\gadget`)
	jumpCache.version++
	d.update(jumpLoadedMsg{})
	if d.hi != 0 || d.target() != `Q:\src\gadget` {
		t.Fatalf("after load: hi %d, target %q", d.hi, d.target())
	}
}

func TestDialogBrowse(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{`api`, `web\client`, `web\server`, `.git`} {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	web := filepath.Join(root, "web")
	d := testDialog(root, nil, nil)
	d.dir.Focus()
	key := func(s string) {
		var k tea.KeyPressMsg
		switch s {
		case "home":
			k = tea.KeyPressMsg{Code: tea.KeyHome}
		case "down":
			k = tea.KeyPressMsg{Code: tea.KeyDown}
		case "right":
			k = tea.KeyPressMsg{Code: tea.KeyRight}
		case "left":
			k = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "enter":
			k = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			k = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "backspace":
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "ctrl+b":
			k = tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
		default:
			k = tea.KeyPressMsg{Code: rune(s[0]), Text: s}
		}
		d.update(k)
	}
	typeInto(d, "zz")
	key("ctrl+b")
	if d.browse == nil || d.browse.dir != root || !slices.Equal(d.browse.shown(), []string{"..", "api", "web"}) || d.browse.hi != 1 {
		t.Fatalf("browse: %+v", d.browse)
	}
	// esc leaves the box as it was.
	key("esc")
	if d.browse != nil || d.dir.Value() != "zz" {
		t.Fatalf("esc: %+v %q", d.browse, d.dir.Value())
	}
	key("ctrl+b")
	key("down")  // web
	key("right") // into web
	if d.browse.dir != web {
		t.Fatalf("dir %q", d.browse.dir)
	}
	key("s") // filter: server
	if !slices.Equal(d.browse.shown(), []string{"server"}) {
		t.Fatalf("filter: %v", d.browse.shown())
	}
	key("backspace") // clears the filter, then goes up
	key("left")
	if d.browse.dir != root || d.browse.highlighted() != web {
		t.Fatalf("up: %q %q", d.browse.dir, d.browse.highlighted())
	}
	// The .. row at the top goes up too, with the folder we left highlighted.
	key("enter") // into web
	key("home")  // ..
	key("enter")
	if d.browse.dir != root || d.browse.highlighted() != web {
		t.Fatalf("..: %q %q", d.browse.dir, d.browse.highlighted())
	}
	key("enter") // into web
	key("enter") // into client, which has no folders
	key(".")     // pick it
	if d.browse != nil || d.target() != filepath.Join(web, "client") {
		t.Fatalf("picked %q, target %q", d.dir.Value(), d.target())
	}
	// Starting at a typed path: the folder it's in.
	d.setInput(displayInput(filepath.Join(web, "cl")))
	key("ctrl+b")
	if d.browse.dir != web {
		t.Fatalf("start %q", d.browse.dir)
	}
	// enter on a folder with nothing inside picks it.
	key("enter") // into client
	key("enter")
	if d.browse != nil || d.target() != filepath.Join(web, "client") {
		t.Fatalf("enter in an empty folder: %q", d.target())
	}
}

// The sample config's [paths] works once uncommented.
func TestSampleJumpConfig(t *testing.T) {
	if _, err := parseJumpConfig(sampleConfig); err != nil {
		t.Fatalf("sample config: %v", err)
	}
	var lines []string
	in := false
	for _, l := range strings.Split(sampleConfig, "\n") {
		switch {
		case l == "# [paths]":
			in = true
			lines = append(lines, "[paths]")
		case in && strings.HasPrefix(l, "# ") && strings.Contains(l, "="):
			lines = append(lines, strings.TrimPrefix(l, "# "))
		case in:
			in = false
		}
	}
	o, err := parseJumpConfig(strings.Join(lines, "\n"))
	if err != nil || len(o.Roots) != 2 || o.Roots[0] != `C:\src` || o.Depth != 2 || !o.Zoxide {
		t.Fatalf("uncommented sample %q: %+v %v", lines, o, err)
	}
}
