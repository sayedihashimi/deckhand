package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
)

// Fuzzy jump: a bare word, or several ("deck wt"), in a folder box of the
// new-session dialog matches anywhere in the full paths of the folders
// deckhand knows about: recent folders, the zoxide database (if zoxide is
// installed), the folders under [paths] roots, the path aliases' targets
// and the folders in the current directory. A typed path ("C:\src\ap",
// "..\", "~\") still lists that directory (folderSuggestions).
//
// zoxide and the roots scan are loaded in the background (jumpLoadCmd) and
// cached for the process, so typing never waits for them.

// jumpConfig is the [paths] settings for the jump.
type jumpConfig struct {
	Roots      []string `toml:"roots"`
	RootsDepth int      `toml:"roots_depth"`
	Zoxide     *bool    `toml:"zoxide"`
}

// jumpOptions are the settings in effect.
type jumpOptions struct {
	Roots  []string // expanded (~), cleaned
	Depth  int      // levels scanned under each root
	Zoxide bool     // read zoxide's database when zoxide is on PATH
}

const (
	defaultRootsDepth = 2
	maxRootsDepth     = 6
	maxRootFolders    = 5000 // folders kept from the roots scan
	maxZoxideFolders  = 5000
	jumpRefreshAfter  = 2 * time.Minute // a dialog opened later reloads
)

var jumpSettings = jumpOptions{Depth: defaultRootsDepth, Zoxide: true}

// loadJumpConfig reads [paths] roots, roots_depth and zoxide.
func loadJumpConfig() (jumpOptions, error) {
	data, err := os.ReadFile(configPath())
	if errors.Is(err, os.ErrNotExist) {
		return jumpOptions{Depth: defaultRootsDepth, Zoxide: true}, nil
	}
	if err != nil {
		return jumpOptions{Depth: defaultRootsDepth, Zoxide: true}, err
	}
	return parseJumpConfig(string(data))
}

func parseJumpConfig(text string) (jumpOptions, error) {
	opts := jumpOptions{Depth: defaultRootsDepth, Zoxide: true}
	var cfg struct {
		Paths jumpConfig `toml:"paths"`
	}
	if _, err := toml.Decode(text, &cfg); err != nil {
		return opts, fmt.Errorf("%s: %w", configPath(), err)
	}
	if cfg.Paths.Zoxide != nil {
		opts.Zoxide = *cfg.Paths.Zoxide
	}
	if d := cfg.Paths.RootsDepth; d != 0 {
		if d < 1 || d > maxRootsDepth {
			return opts, fmt.Errorf("%s: paths.roots_depth is %d; use 1 to %d", configPath(), d, maxRootsDepth)
		}
		opts.Depth = d
	}
	for i, r := range cfg.Paths.Roots {
		r = strings.TrimSpace(r)
		if r == "" {
			return opts, fmt.Errorf("%s: paths.roots %d is empty", configPath(), i+1)
		}
		opts.Roots = append(opts.Roots, filepath.Clean(expandHome(r)))
	}
	return opts, nil
}

func (o jumpOptions) key() string {
	return fmt.Sprintf("%v|%d|%v", o.Roots, o.Depth, o.Zoxide)
}

// zoxideEntry is one folder from zoxide's database, with its score.
type zoxideEntry struct {
	Path  string
	Score float64
}

// zoxideQuery lists zoxide's folders. Tests replace it.
var zoxideQuery = runZoxideQuery

// runZoxideQuery runs "zoxide query -l -s", if zoxide is on PATH.
func runZoxideQuery() ([]zoxideEntry, error) {
	exe, err := exec.LookPath("zoxide")
	if err != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "query", "--list", "--score")
	var out bytes.Buffer
	cmd.Stdout = &out
	err = cmd.Run()
	// zoxide exits 1 when there's nothing to list.
	entries := parseZoxide(out.Bytes(), maxZoxideFolders)
	if len(entries) == 0 && err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return entries, nil
}

// parseZoxide reads "zoxide query -l -s" output: "  12.5 C:\src\app" lines.
func parseZoxide(data []byte, limit int) []zoxideEntry {
	var out []zoxideEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() && len(out) < limit {
		line := strings.TrimSpace(sc.Text())
		score, path, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		s, err := strconv.ParseFloat(score, 64)
		path = strings.TrimSpace(path)
		if err != nil || path == "" {
			continue
		}
		out = append(out, zoxideEntry{Path: path, Score: s})
	}
	return out
}

// scanSubdirs lists the folders in dir for the roots scan, without
// following links or junctions (which could loop). Tests replace it.
var scanSubdirs = func(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// skipScan reports whether the roots scan leaves a folder out (and what's
// under it): hidden ones and build or package output.
func skipScan(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "bin", "obj":
		return true
	}
	return false
}

// scanRoots lists each root and the folders under it, depth levels deep,
// breadth first, up to limit folders in all.
func scanRoots(roots []string, depth int, list func(string) []string, limit int) []string {
	type item struct {
		dir   string
		level int
	}
	var out []string
	seen := map[string]bool{}
	var queue []item
	for _, r := range roots {
		if k := dirKey(r); !seen[k] && isDir(r) {
			seen[k] = true
			out = append(out, r)
			queue = append(queue, item{r, 0})
		}
	}
	for len(queue) > 0 && len(out) < limit {
		it := queue[0]
		queue = queue[1:]
		if it.level >= depth {
			continue
		}
		for _, name := range list(it.dir) {
			if skipScan(name) {
				continue
			}
			p := filepath.Join(it.dir, name)
			if k := dirKey(p); seen[k] {
				continue
			} else {
				seen[k] = true
			}
			out = append(out, p)
			if len(out) >= limit {
				break
			}
			queue = append(queue, item{p, it.level + 1})
		}
	}
	return out
}

// jumpStore is the background-loaded part of the candidates, shared by
// every dialog for the life of the process.
type jumpStore struct {
	mu       sync.Mutex
	zoxide   []zoxideEntry
	roots    []string
	key      string // jumpOptions.key of what's loaded
	loadedAt time.Time
	loading  bool
	version  int // bumped by each load, so dialogs rebuild their list
}

var jumpCache = &jumpStore{}

// jumpLoadedMsg says the background load finished.
type jumpLoadedMsg struct{}

// jumpLoadCmd loads zoxide's folders and scans the roots in the
// background, unless that was done recently with the same settings. It
// returns nil when there's nothing to do.
func jumpLoadCmd() tea.Cmd {
	opts := jumpSettings
	key := opts.key()
	jumpCache.mu.Lock()
	fresh := jumpCache.key == key && time.Since(jumpCache.loadedAt) < jumpRefreshAfter
	if fresh || jumpCache.loading {
		jumpCache.mu.Unlock()
		return nil
	}
	jumpCache.loading = true
	jumpCache.mu.Unlock()
	return func() tea.Msg {
		var z []zoxideEntry
		if opts.Zoxide {
			var err error
			if z, err = zoxideQuery(); err != nil {
				debugf("zoxide: %v", err)
			}
		}
		r := scanRoots(opts.Roots, opts.Depth, scanSubdirs, maxRootFolders)
		jumpCache.mu.Lock()
		jumpCache.zoxide, jumpCache.roots = z, r
		jumpCache.key, jumpCache.loadedAt = key, time.Now()
		jumpCache.loading = false
		jumpCache.version++
		jumpCache.mu.Unlock()
		debugf("jump: %d zoxide folders, %d under roots", len(z), len(r))
		return jumpLoadedMsg{}
	}
}

// jumpCand is one folder the jump can find.
type jumpCand struct {
	path  string
	disp  string // as shown and matched: displayPath, or name\ for a folder in cwd
	low   string // disp in lower case (ASCII only, so offsets match disp)
	prior float64
	tag   string // "recent", "zoxide", "alias" or ""
}

// buildJumpCands merges the sources, best known first: recent folders
// (newest first), zoxide's (by score), alias targets, the folders in cwd,
// then the roots scan. A folder found twice keeps its first entry, with
// the zoxide score added to a recent folder's.
func buildJumpCands(recents []string, zox []zoxideEntry, aliases []pathAlias, cwdChildren []string, roots []string, cwd string) []jumpCand {
	var out []jumpCand
	at := map[string]int{}
	add := func(p, disp string, prior float64, tag string) {
		if p == "" {
			return
		}
		k := dirKey(p)
		if i, ok := at[k]; ok {
			out[i].prior += prior
			return
		}
		at[k] = len(out)
		if disp == "" {
			disp = displayPath(p)
		}
		out = append(out, jumpCand{path: p, disp: disp, low: asciiLower(disp), prior: prior, tag: tag})
	}
	for i, r := range recents {
		// The newest folder gets the most; zoxide's scores are frecency
		// points, so this keeps recent folders ahead of most of them.
		add(r, "", 1000/float64(i+1), "recent")
	}
	for _, z := range zox {
		add(z.Path, "", z.Score, "zoxide")
	}
	for _, a := range aliases {
		add(a.prefix, "", 1, "alias")
	}
	for _, name := range cwdChildren {
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		add(filepath.Join(cwd, name), name+`\`, 0.5, "")
	}
	for _, r := range roots {
		add(r, "", 0, "")
	}
	return out
}

// asciiLower lowers ASCII letters only, so byte offsets stay the same.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// jumpWords splits a query into its words, lower-cased.
func jumpWords(q string) []string { return strings.Fields(asciiLower(q)) }

// isJumpQuery reports whether input is words to jump with, not a path.
func isJumpQuery(input string) bool {
	in := strings.TrimSpace(input)
	return in != "" && !isPathLike(in)
}

// Scores for where the last word matches. It's weighted toward the
// folder's own name; earlier words add a little (wordScore).
const (
	tierNameExact    = 100
	tierNamePrefix   = 80
	tierNameBoundary = 70 // after - _ . or a space in the name
	tierNameContains = 60
	tierNameLetters  = 30 // letters in order in the name
	tierParentStart  = 20 // at the start of a parent folder's name
	tierParent       = 10 // inside a parent folder's name
)

// jumpMatch scores how well words match low, a lower-cased path, and
// returns the byte offsets of the matched letters. The words must appear
// in order; the last one is matched against the folder's name first. 0 is
// no match.
func jumpMatch(low string, words []string) (int, []int) {
	if len(words) == 0 {
		return 0, nil
	}
	trimmed := strings.TrimRight(low, `\/`)
	bs := strings.LastIndexAny(trimmed, `\/`) + 1
	name := trimmed[bs:]
	last := words[len(words)-1]

	type option struct {
		tier  int
		marks []int
	}
	var opts []option
	span := func(from, n int) []int {
		m := make([]int, n)
		for i := range m {
			m[i] = from + i
		}
		return m
	}
	if i := strings.Index(name, last); i >= 0 {
		tier := tierNameContains
		switch {
		case name == last:
			tier = tierNameExact
		case i == 0:
			tier = tierNamePrefix
		case isWordBreak(name[i-1]):
			tier = tierNameBoundary
		default:
			// A later match may start a word: "app" in "myapp-app".
			for j := i + 1; j+len(last) <= len(name); j++ {
				if strings.HasPrefix(name[j:], last) && isWordBreak(name[j-1]) {
					i, tier = j, tierNameBoundary
					break
				}
			}
		}
		opts = append(opts, option{tier, span(bs+i, len(last))})
	} else if m := lettersInOrder(name, last, bs); m != nil {
		opts = append(opts, option{tierNameLetters, m})
	}
	// In a parent folder: the last place it starts a folder's name, else
	// the last place it's found.
	parents := trimmed[:bs]
	if i := lastSegmentStart(parents, last); i >= 0 {
		opts = append(opts, option{tierParentStart, span(i, len(last))})
	} else if i := strings.LastIndex(parents, last); i >= 0 {
		opts = append(opts, option{tierParent, span(i, len(last))})
	}

	for _, o := range opts {
		score, marks, ok := matchHead(trimmed[:o.marks[0]], words[:len(words)-1])
		if ok {
			return o.tier*10 + score, append(marks, o.marks...)
		}
	}
	return 0, nil
}

// matchHead matches the earlier words, in order, in the part of the path
// before the last word's match.
func matchHead(head string, words []string) (int, []int, bool) {
	score, pos := 0, 0
	var marks []int
	for _, w := range words {
		if i := strings.Index(head[pos:], w); i >= 0 {
			i += pos
			s := 2
			switch {
			case i == 0 || isSep(head[i-1]):
				s = 4
				if end := i + len(w); end == len(head) || isSep(head[end]) {
					s = 6
				}
			case isWordBreak(head[i-1]):
				s = 3
			}
			score += s
			for k := 0; k < len(w); k++ {
				marks = append(marks, i+k)
			}
			pos = i + len(w)
			continue
		}
		m := lettersInOrder(head[pos:], w, pos)
		if m == nil {
			return 0, nil, false
		}
		score++
		marks = append(marks, m...)
		pos = m[len(m)-1] + 1
	}
	return score, marks, true
}

func isWordBreak(c byte) bool { return c == '-' || c == '_' || c == '.' || c == ' ' }

// lettersInOrder finds w's letters in order in s, returning their offsets
// (plus base), or nil.
func lettersInOrder(s, w string, base int) []int {
	var marks []int
	i := 0
	for j := 0; j < len(s) && i < len(w); j++ {
		if s[j] == w[i] {
			marks = append(marks, base+j)
			i++
		}
	}
	if i < len(w) {
		return nil
	}
	return marks
}

// lastSegmentStart is the last offset in s where w starts a folder name.
func lastSegmentStart(s, w string) int {
	for i := strings.LastIndex(s, w); i >= 0; i = strings.LastIndex(s[:i], w) {
		if i == 0 || isSep(s[i-1]) {
			return i
		}
	}
	return -1
}

// jumpSuggestions ranks the candidates for a query: by match, then by
// frecency (recent use and zoxide score), then shallower folders first,
// then by name.
func jumpSuggestions(query string, cands []jumpCand, limit int) []folderSuggestion {
	words := jumpWords(query)
	type hit struct {
		c     *jumpCand
		score int
		marks []int
		depth int
	}
	var hits []hit
	for i := range cands {
		c := &cands[i]
		if s, m := jumpMatch(c.low, words); s > 0 {
			hits = append(hits, hit{c, s, m, strings.Count(strings.TrimRight(c.low, `\/`), `\`)})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.c.prior != b.c.prior {
			return a.c.prior > b.c.prior
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return a.c.low < b.c.low
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]folderSuggestion, len(hits))
	for i, h := range hits {
		sort.Ints(h.marks)
		out[i] = folderSuggestion{Path: h.c.path, Recent: h.c.tag == "recent", Jump: true, Disp: h.c.disp, Tag: h.c.tag, Marks: h.marks}
	}
	return out
}

// jumpCands is the dialog's candidate list, rebuilt when the background
// load brings new folders.
func (d *newDialog) jumpCands() []jumpCand {
	jumpCache.mu.Lock()
	version, zox, roots := jumpCache.version, jumpCache.zoxide, jumpCache.roots
	jumpCache.mu.Unlock()
	if d.jump == nil || d.jumpVersion != version {
		d.jump = buildJumpCands(d.recents, zox, pathAliases, d.lister.list(d.cwd), roots, d.cwd)
		d.jumpVersion = version
	}
	return d.jump
}

// pickBest highlights the best match for typed words that aren't a folder
// themselves, so enter takes it ("deck wt", enter) and shift+enter starts
// there.
func (d *newDialog) pickBest() {
	d.autoHi = false
	v := d.input().Value()
	if d.hi < 0 && len(d.sugg) > 0 && isJumpQuery(v) && !isDir(resolvePath(v, d.cwd)) {
		d.hi = 0
		d.autoHi = true
	}
}

// jumpLoaded refreshes the suggestions with the newly loaded folders,
// keeping the highlighted one.
func (d *newDialog) jumpLoaded() {
	if !isJumpQuery(d.input().Value()) {
		return
	}
	keep := ""
	if !d.autoHi && d.hi >= 0 && d.hi < len(d.sugg) {
		keep = d.sugg[d.hi].Path
	}
	d.hi = -1
	d.refresh()
	for i, s := range d.sugg {
		if keep != "" && s.Path == keep {
			d.hi = i
		}
	}
	if keep == "" {
		d.pickBest()
	}
}

// renderJumpRow is one jump suggestion: the path as shown, with the
// matched letters in the accent color and shortened in the middle when
// it's too wide, then where it came from.
func renderJumpRow(indent string, sg folderSuggestion, hi bool, w int) string {
	tag := ""
	if sg.Tag != "" {
		tag = "  " + sg.Tag
	}
	base := lipgloss.NewStyle()
	lead := indent + "  "
	if hi {
		base = base.Bold(true)
		lead = indent + lipgloss.NewStyle().Foreground(colAccent).Render("▸ ")
	}
	mark := base.Foreground(colAccent)
	runes, marked := middleTruncate(sg.Disp, sg.Marks, w-len(indent)-3-len(tag))
	var b strings.Builder
	b.WriteString(lead)
	for i := 0; i < len(runes); {
		j := i
		for j < len(runes) && marked[j] == marked[i] {
			j++
		}
		if marked[i] {
			b.WriteString(mark.Render(string(runes[i:j])))
		} else {
			b.WriteString(base.Render(string(runes[i:j])))
		}
		i = j
	}
	return b.String() + stMuted.Render(tag)
}

// middleTruncate returns s's runes, with whether each was matched (marks
// are byte offsets), shortened to width with a … in the middle. It keeps
// more of the end, where the folder's name is.
func middleTruncate(s string, marks []int, width int) ([]rune, []bool) {
	set := map[int]bool{}
	for _, m := range marks {
		set[m] = true
	}
	var runes []rune
	var marked []bool
	for off, r := range s {
		runes = append(runes, r)
		marked = append(marked, set[off])
	}
	n := len(runes)
	if n <= width || width < 5 {
		return runes, marked
	}
	head := (width - 1) / 3
	tail := width - 1 - head
	r := append(append(append([]rune{}, runes[:head]...), '…'), runes[n-tail:]...)
	m := append(append(append([]bool{}, marked[:head]...), false), marked[n-tail:]...)
	return r, m
}
