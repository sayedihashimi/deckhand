package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Browsing inside the new-session dialog's folder list, and its places.
//
// → (or ctrl+b) on a highlighted folder puts "folder\" in the box, so the
// list shows its subfolders, with "this folder" first and highlighted:
// enter or shift+enter takes it. ← goes up a level, with the folder we came
// from highlighted; at a place or a drive root it goes back to the list an
// empty box shows. Typed letters filter, as in any path.
//
// With the box empty, the list shows recent folders, then the places: every
// [[paths.alias]] by name, with its real folder beside it, then ~. ctrl+p
// shows only the places. → on a place lists its subfolders (the box shows
// "alias\"), and enter takes the place itself.

const (
	maxRecentInList = 5  // recent folders in the empty box's list
	maxEmptyList    = 10 // recent folders and places in it
)

// places are the starting points an empty box lists: the path aliases in
// the order the config file has them, then the home folder. Missing
// folders are left out.
func places() []folderSuggestion {
	aliases := slices.Clone(pathAliases)
	slices.SortStableFunc(aliases, func(a, b pathAlias) int { return a.order - b.order })
	var out []folderSuggestion
	seen := map[string]bool{}
	add := func(path, name string) {
		if path == "" || seen[dirKey(path)] || !isDir(path) {
			return
		}
		seen[dirKey(path)] = true
		out = append(out, folderSuggestion{Path: path, Place: name})
	}
	for _, a := range aliases {
		add(a.prefix, a.name)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(cleanPrefix(home), "~")
	}
	return out
}

// emptySuggestions is the list for an empty box: recent folders, then the
// places, or only the places (ctrl+p).
func (d *newDialog) emptySuggestions() []folderSuggestion {
	var out []folderSuggestion
	if !d.placesOnly {
		for _, r := range d.recents {
			if len(out) == maxRecentInList {
				break
			}
			out = append(out, folderSuggestion{Path: r, Recent: true})
		}
	}
	out = append(out, places()...)
	if len(out) > maxEmptyList && !d.placesOnly {
		out = out[:maxEmptyList]
	}
	return out
}

// isPlace reports whether p is one of the places.
func isPlace(p string) bool {
	return slices.ContainsFunc(places(), func(pl folderSuggestion) bool { return dirKey(pl.Path) == dirKey(p) })
}

// thisFolder is the first row of a listed folder ("C:\src\"): the folder
// itself, so enter takes it.
func thisFolder(input, cwd string) (folderSuggestion, bool) {
	if !endsWithSep(strings.TrimSpace(input)) {
		return folderSuggestion{}, false
	}
	p := resolvePath(input, cwd)
	if !isDir(p) {
		return folderSuggestion{}, false
	}
	return folderSuggestion{Path: p, This: true}, true
}

// into lists the folder p: the box gets "p\" and "this folder" is
// highlighted.
func (d *newDialog) into(p string) {
	d.setInput(displayInput(withSep(p)))
	if len(d.sugg) > 0 && d.sugg[0].This {
		d.hi = 0
	}
}

// intoHighlighted is → and ctrl+b: into the highlighted folder. ctrl+b
// (orTyped) with nothing highlighted goes into the typed folder, the one a
// typed path is in, or the current directory. It reports whether it
// handled the key.
func (d *newDialog) intoHighlighted(orTyped bool) bool {
	if d.hi >= 0 && d.hi < len(d.sugg) {
		if !d.sugg[d.hi].This { // "this folder" is already listed
			d.into(d.sugg[d.hi].Path)
		}
		return true
	}
	if orTyped {
		d.into(d.browseStart())
		return true
	}
	return false
}

// browseStart is where ctrl+b goes with nothing highlighted: the typed
// folder, the folder a typed path is in, or the current directory.
func (d *newDialog) browseStart() string {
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

// canGoUp reports whether ← means up a level: a folder is listed (the box
// ends with \) and something is highlighted or the cursor is at the end.
// Otherwise ← moves the cursor.
func (d *newDialog) canGoUp() bool {
	in := d.input()
	if !endsWithSep(strings.TrimSpace(in.Value())) {
		return false
	}
	return d.hi >= 0 || in.Position() >= len([]rune(in.Value()))
}

// up is ← in a listed folder: its parent, with the folder we came from
// highlighted. From a place or a drive root, back to the empty box's list,
// with the place highlighted.
func (d *newDialog) up() {
	p := resolvePath(d.input().Value(), d.cwd)
	if parent := filepath.Dir(p); isPlace(p) || parent == p {
		d.setInput("")
	} else {
		d.setInput(displayInput(withSep(parent)))
	}
	for i, s := range d.sugg {
		if !s.This && dirKey(s.Path) == dirKey(p) {
			d.hi = i
			break
		}
	}
}

// togglePlaces is ctrl+p: only the places, with the box emptied, or back
// to the whole list.
func (d *newDialog) togglePlaces() {
	only := !d.placesOnly
	d.setInput("")
	d.placesOnly = only
	d.refresh()
	if only && len(d.sugg) > 0 {
		d.hi = 0
	}
}

// completeTab is tab: the highlighted (or first) folder, completed with a
// \ so the list shows what's inside it. Not "this folder": tab goes on to
// the first subfolder.
func (d *newDialog) completeTab() {
	i := d.hi
	if i < 0 || i >= len(d.sugg) || d.sugg[i].This {
		i = slices.IndexFunc(d.sugg, func(s folderSuggestion) bool { return !s.This })
	}
	if i >= 0 {
		d.setInput(displayInput(withSep(d.sugg[i].Path)))
	}
}

// jumpToStart is whether enter on Folder goes straight to Start when
// nothing below needs attention (needsAttention).
const jumpToStart = true

// accept is enter on Folder or Repo: the highlighted suggestion goes into
// the box (otherwise it keeps what's typed), then on to the next row, or
// from Folder to Start when nothing below needs attention. A folder that
// isn't there, or a repo that isn't git, stays put and says so.
func (d *newDialog) accept() tea.Cmd {
	if d.hi >= 0 && d.hi < len(d.sugg) {
		in := d.input()
		in.SetValue(displayInput(d.sugg[d.hi].Path))
		in.CursorEnd()
		if d.field == fieldRepo {
			d.repoSet = true
		}
	}
	d.hi = -1
	d.placesOnly = false
	if d.field == fieldFolder {
		if t := d.target(); !isDir(t) {
			d.err = "Folder not found: " + t
			d.refresh()
			return nil
		}
		d.err = ""
		d.syncRepo()
		if jumpToStart && !d.needsAttention() {
			return d.setField(fieldStart)
		}
		return d.moveField(1)
	}
	if r := d.repoTarget(); r != "" && (!isDir(r) || !inGitRepo(r)) {
		d.err = "Not a git repo: " + r
		d.refresh()
		return nil
	}
	d.err = ""
	return d.moveField(1)
}

// needsAttention reports whether a row below Folder wants a look before
// starting: the Repo row, when it applies and holds something that isn't a
// git repo, or is empty for a folder not used before (so nobody left it
// empty last time). Worktree and Group always have a value.
func (d *newDialog) needsAttention() bool {
	if !d.applies(fieldRepo) {
		return false
	}
	if r := d.repoTarget(); r != "" {
		return !isDir(r) || !inGitRepo(r)
	}
	t := d.target()
	return !slices.ContainsFunc(d.recents, func(r string) bool { return dirKey(r) == dirKey(t) })
}

// applies reports whether a row can be used: Repo only when the folder
// isn't in git, Worktree only when there's a repo. A row that doesn't
// apply is dimmed, says why (notApplied) and is skipped.
func (d *newDialog) applies(f int) bool {
	switch f {
	case fieldRepo:
		return !d.folderIsGit()
	case fieldWorktree:
		return d.gitRepo() != ""
	}
	return true
}

// notApplied is why a row doesn't apply.
func (d *newDialog) notApplied(f int) string {
	switch f {
	case fieldRepo:
		return "— the folder is in git"
	case fieldWorktree:
		return "— needs a git folder or a code repo"
	}
	return ""
}
