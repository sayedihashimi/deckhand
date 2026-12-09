package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The new-session dialog's keys (#116): enter takes a row and moves on,
// shift+enter starts from any row, ↑/↓ stay inside a list, → and ← browse
// it, and an empty box lists recent folders and places.

var (
	kEnter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	kAltEnter  = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
	kCtrlEnter = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl}
	kTab       = tea.KeyPressMsg{Code: tea.KeyTab}
	kShiftTab  = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	kUp        = tea.KeyPressMsg{Code: tea.KeyUp}
	kDown      = tea.KeyPressMsg{Code: tea.KeyDown}
	kLeft      = tea.KeyPressMsg{Code: tea.KeyLeft}
	kRight     = tea.KeyPressMsg{Code: tea.KeyRight}
	kCtrlB     = tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
	kCtrlP     = tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
)

func TestDialogKeyStrings(t *testing.T) {
	for k, want := range map[tea.KeyPressMsg]string{
		kEnter: "enter", shiftEnterKey(): "shift+enter", kAltEnter: "alt+enter", kCtrlEnter: "ctrl+enter",
		kTab: "tab", kShiftTab: "shift+tab", kCtrlB: "ctrl+b", kCtrlP: "ctrl+p",
	} {
		if k.String() != want {
			t.Errorf("%q, want %q", k.String(), want)
		}
	}
}

// dialogScene is a folder tree for the dialog: plans (not git) and cli (a
// git repo) under root, with alpha\beta and alps beside them.
type dialogScene struct {
	root, plans, cli, alpha, beta string
}

func newDialogScene(t *testing.T) dialogScene {
	t.Helper()
	root := t.TempDir()
	s := dialogScene{root: root, plans: filepath.Join(root, "plans"), alpha: filepath.Join(root, "alpha"),
		beta: filepath.Join(root, "alpha", "beta")}
	for _, d := range []string{s.plans, s.beta, filepath.Join(root, "alps")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.cli = fakeGitDir(t, filepath.Join(root, "cli"))
	return s
}

// dialogModel opens the dialog on a model whose sessions start for
// pretend, in cwd, after saving recents (newest first) and code repos.
func dialogModel(t *testing.T, cwd string, recents []string, codeRepos map[string]string) (*model, *[]*Session) {
	t.Helper()
	started := fakeStart(t)
	p := prefs{}
	for i := len(recents) - 1; i >= 0; i-- {
		p.useDir(recents[i])
	}
	for dir, repo := range codeRepos {
		p.setCodeRepo(dir, repo)
	}
	if err := p.save(); err != nil {
		t.Fatal(err)
	}
	m := testModel()
	m.width, m.height = 140, 40
	m.dialog = newNewDialog([]Agent{{Name: "pwsh"}, {Name: "claude"}}, 100, nil)
	m.dialog.cwd = cwd
	m.dialog.refresh()
	m.dialog.syncRepo()
	m.dialog.focusCmd()
	m.focus = focusDialog
	return m, started
}

func dialogType(m *model, s string) {
	for _, r := range s {
		press(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func dialogScreen(m *model) string { return ansi.Strip(strings.Join(m.renderDialog(200), "\n")) }

// enter on Folder takes the highlighted folder and goes to Repo; enter on
// the last row goes to Start, and enter on Start starts.
func TestDialogEnterMovesOn(t *testing.T) {
	sc := newDialogScene(t)
	m, started := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	dialogType(m, "plan")
	press(m, kDown) // the plans folder
	if d.hi != 0 || d.sugg[0].Path != sc.plans {
		t.Fatalf("hi %d, sugg %v", d.hi, jumpPaths(d.sugg))
	}
	press(m, kEnter)
	if d.field != fieldRepo || resolvePath(d.dir.Value(), sc.root) != sc.plans {
		t.Fatalf("field %d, box %q", d.field, d.dir.Value())
	}
	dialogType(m, "cli")
	press(m, kEnter) // a git repo: on to Worktree
	if d.field != fieldWorktree || d.repoTarget() != sc.cli {
		t.Fatalf("field %d, repo %q", d.field, d.repoTarget())
	}
	press(m, kEnter)
	if d.field != fieldStart || len(*started) != 0 {
		t.Fatalf("field %d, started %d", d.field, len(*started))
	}
	if s := dialogScreen(m); !strings.Contains(s, "[Start]   pwsh in "+displayPath(sc.plans)+", code repo cli") ||
		!strings.Contains(s, "enter start · shift+tab back · esc cancel") {
		t.Errorf("Start row:\n%s", s)
	}
	press(m, kEnter)
	if len(*started) != 1 || m.dialog != nil {
		t.Fatalf("enter on Start: started %d, dialog %v", len(*started), m.dialog != nil)
	}
	if s := (*started)[0]; s.Dir != sc.plans || s.CodeRepo != sc.cli {
		t.Errorf("started in %q with repo %q", s.Dir, s.CodeRepo)
	}
}

// shift+enter (and ESC CR, ctrl+enter) starts from every row.
func TestDialogStartsFromEveryRow(t *testing.T) {
	sc := newDialogScene(t)
	for _, k := range []tea.KeyPressMsg{shiftEnterKey(), kAltEnter, kCtrlEnter} {
		for _, f := range []int{fieldAgent, fieldFolder, fieldRepo, fieldWorktree, fieldGroup, fieldStart} {
			m, started := dialogModel(t, sc.root, nil, nil)
			m.dialog.setGroups([]*group{{Name: "app"}}, "app")
			m.dialog.setInput(sc.plans)
			m.dialog.setField(fieldRepo)
			m.dialog.setInput(sc.cli)
			m.dialog.setField(f)
			press(m, k)
			if len(*started) != 1 || m.dialog != nil {
				t.Errorf("%s on row %d: started %d", k.String(), f, len(*started))
				continue
			}
			if s := (*started)[0]; s.Dir != sc.plans || s.CodeRepo != sc.cli || s.Group != "app" {
				t.Errorf("%s on row %d: %q %q %q", k.String(), f, s.Dir, s.CodeRepo, s.Group)
			}
		}
	}
	// On Folder, shift+enter takes the highlighted folder.
	m, started := dialogModel(t, sc.root, nil, nil)
	dialogType(m, "alp") // alpha, the best match, is highlighted
	press(m, shiftEnterKey())
	if len(*started) != 1 || (*started)[0].Dir != sc.alpha {
		t.Errorf("shift+enter on a highlighted folder: %v", *started)
	}
}

// shift+tab goes back a row from every row; tab and enter go forward on
// rows without a box.
func TestDialogShiftTabBack(t *testing.T) {
	sc := newDialogScene(t)
	m, _ := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	d.setGroups([]*group{{Name: "app"}}, "")
	d.setInput(sc.plans)
	d.setField(fieldRepo)
	d.setInput(sc.cli)
	d.setField(fieldStart)
	var got []int
	for range 6 {
		press(m, kShiftTab)
		got = append(got, d.field)
	}
	if want := []int{fieldGroup, fieldWorktree, fieldRepo, fieldFolder, fieldAgent, fieldAgent}; !slices.Equal(got, want) {
		t.Errorf("shift+tab: %v, want %v", got, want)
	}
	press(m, kTab) // Agent: next row
	if d.field != fieldFolder {
		t.Errorf("tab on Agent: field %d", d.field)
	}
	d.setField(fieldWorktree)
	press(m, kTab)
	if d.field != fieldGroup {
		t.Errorf("tab on Worktree: field %d", d.field)
	}
	if d.dir.Value() != sc.plans || d.repo.Value() != sc.cli {
		t.Errorf("moving changed the boxes: %q %q", d.dir.Value(), d.repo.Value())
	}
}

// tab still completes, and goes past "this folder" to the first subfolder.
func TestDialogTabCompletes(t *testing.T) {
	sc := newDialogScene(t)
	m, _ := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	d.setInput(displayInput(withSep(sc.root)) + "alp")
	press(m, kTab)
	if resolvePath(d.dir.Value(), sc.root) != sc.alpha || !endsWithSep(d.dir.Value()) || d.field != fieldFolder {
		t.Fatalf("tab: %q", d.dir.Value())
	}
	if len(d.sugg) != 2 || !d.sugg[0].This || d.sugg[1].Path != sc.beta {
		t.Fatalf("after tab: %+v", d.sugg)
	}
	press(m, kTab)
	if resolvePath(d.dir.Value(), sc.root) != sc.beta {
		t.Fatalf("tab past this folder: %q", d.dir.Value())
	}
}

// #115: ↓ off the end of the list doesn't change the box or leave the row,
// and after → into a folder, enter on "this folder" keeps exactly it.
func TestDialogDownStaysInList(t *testing.T) {
	sc := newDialogScene(t)
	m, _ := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	box := displayInput(withSep(sc.root))
	d.setInput(box)
	for range len(d.sugg) + 3 {
		press(m, kDown)
	}
	if d.field != fieldFolder || d.dir.Value() != box || d.hi != len(d.sugg)-1 {
		t.Fatalf("↓ past the end: field %d, box %q, hi %d", d.field, d.dir.Value(), d.hi)
	}
	// ↑ back to the box, then to the row above: the box is as typed.
	for range len(d.sugg) + 1 {
		press(m, kUp)
	}
	if d.field != fieldAgent || d.dir.Value() != box {
		t.Fatalf("↑: field %d, box %q", d.field, d.dir.Value())
	}

	d.setField(fieldFolder)
	d.setInput(box)
	press(m, kDown) // this folder
	press(m, kDown) // alpha
	press(m, kRight)
	if resolvePath(d.dir.Value(), sc.root) != sc.alpha || d.hi != 0 || !d.sugg[0].This {
		t.Fatalf("→: box %q, hi %d", d.dir.Value(), d.hi)
	}
	press(m, kEnter)
	if d.target() != sc.alpha || resolvePath(d.dir.Value(), sc.root) != sc.alpha || d.field == fieldFolder {
		t.Fatalf("enter on this folder: box %q, field %d", d.dir.Value(), d.field)
	}
}

// → lists a folder's subfolders with "this folder" first, ← goes up with
// the folder we left highlighted, ctrl+b does what → does, and letters
// filter.
func TestDialogBrowseInList(t *testing.T) {
	sc := newDialogScene(t)
	m, _ := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	dialogType(m, "alpha")
	press(m, kDown)
	press(m, kCtrlB) // like →
	if !endsWithSep(d.dir.Value()) || resolvePath(d.dir.Value(), sc.root) != sc.alpha {
		t.Fatalf("ctrl+b: %q", d.dir.Value())
	}
	if len(d.sugg) != 2 || !d.sugg[0].This || d.sugg[1].Path != sc.beta || d.hi != 0 {
		t.Fatalf("listed: %+v hi %d", d.sugg, d.hi)
	}
	if s := dialogScreen(m); !strings.Contains(s, "▸ this folder") || !strings.Contains(s, `beta\`) {
		t.Errorf("list:\n%s", s)
	}
	press(m, kLeft)
	if resolvePath(d.dir.Value(), sc.root) != sc.root || d.hi < 0 || d.sugg[d.hi].Path != sc.alpha {
		t.Fatalf("←: box %q, hi %d", d.dir.Value(), d.hi)
	}
	dialogType(m, "cl") // filters the root's folders
	if d.dir.Value() != displayInput(withSep(sc.root))+"cl" || len(d.sugg) == 0 || d.sugg[0].Path != sc.cli {
		t.Fatalf("filter: %q %v", d.dir.Value(), jumpPaths(d.sugg))
	}
	// Typing words, ← moves the cursor.
	d.setInput("alp")
	press(m, kLeft)
	if d.dir.Value() != "alp" || d.dir.Position() != 2 {
		t.Fatalf("← in a word: %q at %d", d.dir.Value(), d.dir.Position())
	}
	// ctrl+b with nothing highlighted lists the typed folder.
	d.setInput(displayInput(sc.alpha))
	press(m, kCtrlB)
	if !endsWithSep(d.dir.Value()) || resolvePath(d.dir.Value(), sc.root) != sc.alpha {
		t.Fatalf("ctrl+b on a typed folder: %q", d.dir.Value())
	}
}

// An empty box lists recent folders, then the places: the aliases and ~.
// → on a place lists it as alias\, ← goes back, letters match place
// names, ctrl+p shows only places, and the Repo row has them too.
func TestDialogPlaces(t *testing.T) {
	sc := newDialogScene(t)
	home := filepath.Join(sc.root, "home")
	_ = os.MkdirAll(home, 0o755)
	proj := filepath.Join(sc.root, "projects")
	_ = os.MkdirAll(filepath.Join(proj, "site"), 0o755)
	setAliases(t, home, [2]string{proj, "proj"}, [2]string{filepath.Join(sc.root, "gone"), "gone"})
	m, _ := dialogModel(t, sc.root, []string{sc.plans}, nil)
	d := m.dialog
	type row struct {
		path, place string
		recent      bool
	}
	var got []row
	for _, s := range d.sugg {
		got = append(got, row{s.Path, s.Place, s.Recent})
	}
	if want := []row{{sc.plans, "", true}, {proj, "proj", false}, {home, "~", false}}; !slices.Equal(got, want) {
		t.Fatalf("empty box: %+v, want %+v", got, want)
	}
	s := dialogScreen(m)
	for _, want := range []string{"recent", "places", `proj\`, `~\`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(strings.ToLower(s), strings.ToLower(proj)) {
		t.Errorf("the places show an alias's prefix:\n%s", s)
	}
	if d.target() != sc.root {
		t.Errorf("an empty box starts in the current directory, not %q", d.target())
	}

	press(m, kDown)
	press(m, kDown) // proj
	press(m, kRight)
	if d.dir.Value() != `proj\` || len(d.sugg) != 2 || !d.sugg[0].This || d.sugg[1].Path != filepath.Join(proj, "site") {
		t.Fatalf("→ on a place: %q %+v", d.dir.Value(), d.sugg)
	}
	press(m, kLeft)
	if d.dir.Value() != "" || d.hi != 1 || d.sugg[1].Place != "proj" {
		t.Fatalf("← at a place: %q hi %d", d.dir.Value(), d.hi)
	}
	press(m, kEnter) // takes the place itself
	if d.dir.Value() != `proj\` || d.target() != proj {
		t.Fatalf("enter on a place: %q", d.dir.Value())
	}

	d.setField(fieldFolder)
	d.setInput("")
	dialogType(m, "pro")
	if !slices.Contains(jumpPaths(d.sugg), proj) {
		t.Errorf("letters should match the place name: %v", jumpPaths(d.sugg))
	}
	press(m, kCtrlP)
	if d.dir.Value() != "" || !d.placesOnly || len(d.sugg) != 2 || d.sugg[0].Place != "proj" || d.hi != 0 {
		t.Fatalf("ctrl+p: %+v", d.sugg)
	}
	press(m, kCtrlP)
	if d.placesOnly || len(d.sugg) != 3 {
		t.Fatalf("ctrl+p again: %+v", d.sugg)
	}

	d.setInput(sc.plans)
	d.setField(fieldRepo)
	if !slices.ContainsFunc(d.sugg, func(s folderSuggestion) bool { return s.Place == "proj" }) {
		t.Errorf("the Repo row should list the places: %+v", d.sugg)
	}
}

// Repo and Worktree are always shown; one that doesn't apply says why and
// is skipped.
func TestDialogRowsAlwaysShown(t *testing.T) {
	sc := newDialogScene(t)
	m, _ := dialogModel(t, sc.root, nil, nil)
	d := m.dialog
	d.setInput(sc.cli)
	press(m, kEnter) // a git folder: nothing needs attention
	if d.field != fieldStart {
		t.Fatalf("enter on a git folder: field %d", d.field)
	}
	if s := dialogScreen(m); !strings.Contains(s, "Repo      — the folder is in git") || !strings.Contains(s, "Worktree   on   off") {
		t.Errorf("git folder:\n%s", s)
	}
	press(m, kShiftTab)
	press(m, kShiftTab) // past Repo
	if d.field != fieldFolder {
		t.Errorf("shift+tab should skip Repo: field %d", d.field)
	}

	d.setInput(sc.plans)
	press(m, kEnter) // a new folder: Repo needs a look
	if d.field != fieldRepo {
		t.Fatalf("field %d, want Repo", d.field)
	}
	if s := dialogScreen(m); !strings.Contains(s, "Worktree  — needs a git folder or a code repo") {
		t.Errorf("no repo:\n%s", s)
	}
	press(m, kEnter) // skips Worktree
	if d.field != fieldStart {
		t.Errorf("enter should skip Worktree: field %d", d.field)
	}
	press(m, kUp)
	if d.field != fieldRepo {
		t.Errorf("↑ should skip Worktree: field %d", d.field)
	}
}

// enter on Folder jumps to Start only when nothing below needs attention.
func TestDialogJumpToStart(t *testing.T) {
	sc := newDialogScene(t)
	used := filepath.Join(sc.root, "used")
	withRepo := filepath.Join(sc.root, "with-repo")
	badRepo := filepath.Join(sc.root, "bad-repo")
	for _, d := range []string{used, withRepo, badRepo} {
		_ = os.MkdirAll(d, 0o755)
	}
	for _, c := range []struct {
		folder string
		want   int
	}{
		{sc.plans, fieldRepo},   // never used: pick a repo or leave it empty
		{used, fieldStart},      // used before, with no repo
		{withRepo, fieldStart},  // the repo from last time
		{badRepo, fieldRepo},    // last time's repo isn't git any more
		{sc.cli, fieldStart},    // in git
		{sc.root + `\nope`, -1}, // not there: stays, with the reason
	} {
		m, _ := dialogModel(t, sc.root, []string{used, withRepo, badRepo}, map[string]string{withRepo: sc.cli, badRepo: sc.plans})
		d := m.dialog
		d.setInput(c.folder)
		press(m, kEnter)
		if c.want == -1 {
			if d.field != fieldFolder || !strings.Contains(d.err, "Folder not found") {
				t.Errorf("%s: field %d, err %q", c.folder, d.field, d.err)
			}
			continue
		}
		if d.field != c.want {
			t.Errorf("%s: field %d, want %d", c.folder, d.field, c.want)
		}
	}
}
