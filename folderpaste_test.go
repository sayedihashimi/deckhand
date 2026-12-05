package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\src\app`:                `C:\src\app`,
		`"C:\src\some project\app"`: `C:\src\some project\app`,
		`'C:\src\app'`:              `C:\src\app`,
		"  \"C:\\src\\app\"\r\n":    `C:\src\app`,
		"C:\\src\\app\n":            `C:\src\app`,
		`"C:\src\app`:               `"C:\src\app`, // not a pair
		`"C:\src\app'`:              `"C:\src\app'`,
		`""C:\src\app""`:            `"C:\src\app"`, // one pair only
		`"`:                         `"`,
		`""`:                        ``,
		`   `:                       ``,
		`app`:                       `app`,
	} {
		if got := cleanPath(in); got != want {
			t.Errorf("cleanPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPastedWholePath(t *testing.T) {
	old := pathAliases
	pathAliases = []pathAlias{{prefix: `C:\work\notes`, name: "notes"}}
	t.Cleanup(func() { pathAliases = old })
	for s, want := range map[string]bool{
		`C:\src\app`:       true,
		`c:/src/app`:       true,
		`D:\`:              true,
		`\\server\share\x`: true,
		`~`:                true,
		`~\src`:            true,
		`notes\plans`:      true,
		`app`:              false,
		`src\app`:          false,
		`notes`:            false, // a folder name to search for
		`C:`:               false,
		`C:app`:            false,
		`\src`:             false,
		`~src`:             false,
	} {
		if got := pastedWholePath(s); got != want {
			t.Errorf("pastedWholePath(%q) = %v, want %v", s, got, want)
		}
	}
}

// A quoted path typed by hand resolves like the path itself.
func TestResolvePathQuoted(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "cwd")
	want := filepath.Join(t.TempDir(), "some project")
	for _, s := range []string{`"` + want + `"`, `'` + want + `'`, " \"" + want + "\" \r\n"} {
		if got := resolvePath(s, cwd); got != want {
			t.Errorf("resolvePath(%q) = %q, want %q", s, got, want)
		}
	}
	if got := resolvePath(`"app"`, cwd); got != filepath.Join(cwd, "app") {
		t.Errorf("quoted relative: %q", got)
	}
}

// pasteModel is a model with the new-session dialog open, and a folder
// with a space in its name to paste.
func pasteModel(t *testing.T) (*model, string) {
	t.Helper()
	t.Setenv("DECKHAND_HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "some project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := testModel()
	m.width, m.height = 140, 40
	m.dialog = newNewDialog([]Agent{{Name: "claude"}, {Name: "pwsh"}}, 100, nil)
	m.focus = focusDialog
	m.dialog.focusCmd()
	return m, dir
}

func paste(m *model, s string) { m.Update(tea.PasteMsg{Content: s}) }

// Explorer's Copy as path, pasted into the empty folder field, gives the
// folder, without the quotes or the paste's line break.
func TestDialogPasteQuotedPath(t *testing.T) {
	for _, p := range []string{`"%s"`, `'%s'`, "\"%s\"\r\n", "%s\n"} {
		m, dir := pasteModel(t)
		paste(m, strings.ReplaceAll(p, "%s", dir))
		d := m.dialog
		if d.dir.Value() != dir || d.target() != dir {
			t.Errorf("%q: field %q, target %q, want %q", p, d.dir.Value(), d.target(), dir)
		}
	}
}

// A whole path replaces what's in the field: the start folder a temporary
// window fills in, or a few letters typed first.
func TestDialogPasteReplacesField(t *testing.T) {
	m, dir := pasteModel(t)
	d := m.dialog
	d.dir.SetValue(displayInput(t.TempDir())) // as openNewDialog(true) does
	d.dir.CursorEnd()
	paste(m, `"`+dir+`"`)
	if d.dir.Value() != dir || d.target() != dir {
		t.Fatalf("over the start folder: field %q", d.dir.Value())
	}

	d.setInput("")
	for _, r := range "src" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	paste(m, dir)
	if d.dir.Value() != dir {
		t.Errorf("after typing: field %q", d.dir.Value())
	}
}

// A paste that isn't a whole path goes in at the cursor, as before.
func TestDialogPasteInsertsRelative(t *testing.T) {
	m, _ := pasteModel(t)
	d := m.dialog
	d.dir.SetValue(`C:\src\`)
	d.dir.CursorEnd()
	paste(m, "\"app\"\r\n")
	if got := d.dir.Value(); got != `C:\src\app` {
		t.Errorf("at the end: %q", got)
	}
	d.dir.SetCursor(len(`C:\`))
	paste(m, `work\`)
	if got := d.dir.Value(); got != `C:\work\src\app` {
		t.Errorf("in the middle: %q", got)
	}
	paste(m, "  \r\n")
	if got := d.dir.Value(); got != `C:\work\src\app` {
		t.Errorf("blank paste: %q", got)
	}
}

// A paste on the Agent, Worktree or Group row goes to the folder field, as
// typing does.
func TestDialogPasteOnOtherRows(t *testing.T) {
	for _, row := range []int{fieldAgent, fieldWorktree, fieldGroup} {
		m, dir := pasteModel(t)
		d := m.dialog
		d.setGroups([]*group{{Name: "work"}}, "")
		d.setField(row)
		paste(m, `"`+dir+`"`)
		if d.field != fieldFolder || !d.dir.Focused() || d.dir.Value() != dir {
			t.Errorf("row %d: field %d, focused %v, value %q", row, d.field, d.dir.Focused(), d.dir.Value())
		}
		// A relative paste lands in the folder field too.
		d.setField(row)
		d.setInput(`C:\src\`)
		d.setField(row)
		paste(m, "app")
		if d.field != fieldFolder || d.dir.Value() != `C:\src\app` {
			t.Errorf("row %d, relative: field %d, value %q", row, d.field, d.dir.Value())
		}
	}
}

// In the repo field, a pasted path is cleaned up the same way and goes in
// the repo field, not the folder.
func TestDialogPasteRepoField(t *testing.T) {
	m, dir := pasteModel(t)
	d := m.dialog
	notes := t.TempDir()
	repo := fakeGitDir(t, filepath.Join(dir, "api"))
	d.setInput(notes)
	d.setField(fieldRepo)
	d.repo.SetValue(`C:\old\repo`)
	d.repo.CursorEnd()
	paste(m, `"`+repo+`"`+"\r\n")
	if d.field != fieldRepo || d.repo.Value() != repo || !d.repoSet || d.dir.Value() != notes {
		t.Fatalf("repo %q, set %v, folder %q", d.repo.Value(), d.repoSet, d.dir.Value())
	}
	d.hi = -1
	if d.repoTarget() != repo || d.gitRepo() != repo {
		t.Errorf("repo target %q, git %q", d.repoTarget(), d.gitRepo())
	}
	d.repo.SetValue(`""`)
	if d.repoTarget() != "" {
		t.Errorf("empty quotes: repo target %q", d.repoTarget())
	}
}
