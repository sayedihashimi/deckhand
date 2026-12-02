package main

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A small Markdown renderer for the conversation view: the subset Claude
// writes (paragraphs, headings, lists, quotes, bold and italic, inline code,
// links, fenced code and tables), drawn for the terminal at a given width.
// Every line it returns is styled on its own (no style carries over to the
// next line) and is at most the width wide.
//
// It differs from CommonMark in one way on purpose: a line break inside a
// paragraph is kept, since Claude writes "**Label:** text" lines one under
// the other and doesn't hard-wrap its prose.

// mdStyle is a set of inline styles.
type mdStyle uint8

const (
	inBold mdStyle = 1 << iota
	inItalic
	inCode
	inLink
	inMuted
	inStyleCount = 1 << iota
)

var colCode = lipgloss.Color("#7DCFFF")

// mdSGR is each style's opening and closing sequences, worked out once so
// that drawing a span is two string appends.
var mdSGR [inStyleCount][2]string

func init() {
	for st := range inStyleCount {
		s := lipgloss.NewStyle()
		f := mdStyle(st)
		if f&inBold != 0 {
			s = s.Bold(true)
		}
		if f&inItalic != 0 {
			s = s.Italic(true)
		}
		switch {
		case f&inCode != 0:
			s = s.Foreground(colCode)
		case f&inLink != 0:
			s = s.Foreground(colAccent).Underline(true)
		case f&inMuted != 0:
			s = s.Foreground(colMuted)
		}
		if st == 0 {
			continue
		}
		open, close, _ := strings.Cut(s.Render("\x00"), "\x00")
		mdSGR[st] = [2]string{open, close}
	}
}

// span is a run of text in one style.
type span struct {
	text string
	st   mdStyle
}

func (p span) render() string {
	if p.text == "" {
		return ""
	}
	sgr := mdSGR[p.st]
	return sgr[0] + p.text + sgr[1]
}

func renderSpans(spans []span) string {
	var b strings.Builder
	for _, p := range spans {
		b.WriteString(p.render())
	}
	return b.String()
}

func spansWidth(spans []span) int {
	n := 0
	for _, p := range spans {
		n += ansi.StringWidth(p.text)
	}
	return n
}

// Inline ---------------------------------------------------------------------

var mdLinkAt = regexp.MustCompile(`^\[([^\]]*)\]\(([^)\s]*)(?:\s+"[^"]*")?\)`)

// parseInline splits one line (or paragraph) of Markdown into styled spans:
// code spans, links (their text, styled; the URL is dropped), bold and
// italic. Markers that don't pair up stay as they are.
func parseInline(s string, st mdStyle) []span {
	var out []span
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, span{buf.String(), st})
			buf.Reset()
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\\':
			if i+1 < len(s) && strings.IndexByte("\\`*_{}[]()#+-.!|<>~", s[i+1]) >= 0 {
				buf.WriteByte(s[i+1])
				i += 2
				continue
			}
		case '`':
			n := runLen(s, i, '`')
			if end := strings.Index(s[i+n:], strings.Repeat("`", n)); end >= 0 {
				code := s[i+n : i+n+end]
				if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				flush()
				out = append(out, span{code, st | inCode})
				i += 2*n + end
				continue
			}
			buf.WriteString(s[i : i+n]) // unpaired: literal, so it doesn't pair with a later run
			i += n
			continue
		case '!', '[':
			j := i
			if c == '!' {
				j++
			}
			if j < len(s) && s[j] == '[' {
				if m := mdLinkAt.FindStringSubmatch(s[j:]); m != nil && st&inCode == 0 {
					flush()
					text := m[1]
					if text == "" {
						text = m[2]
					}
					out = append(out, parseInline(text, st|inLink)...)
					i = j + len(m[0])
					continue
				}
			}
		case '*', '_':
			n := min(runLen(s, i, c), 3)
			if n == 3 {
				n = 2 // ***x***: bold here, italic inside
			}
			flag := inItalic
			if n == 2 {
				flag = inBold
			}
			if st&flag == 0 && canOpen(s, i, n, c) {
				if end := findClose(s, i+n, n, c); end >= 0 {
					flush()
					out = append(out, parseInline(s[i+n:end], st|flag)...)
					i = end + n
					continue
				}
			}
			buf.WriteString(s[i : i+n])
			i += n
			continue
		}
		buf.WriteByte(c)
		i++
	}
	flush()
	return out
}

func runLen(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// canOpen reports whether n markers at i can open emphasis: text follows
// them, and an underscore isn't inside a word (snake_case).
func canOpen(s string, i, n int, c byte) bool {
	if i+n >= len(s) || isSpace(s[i+n]) {
		return false
	}
	return c != '_' || i == 0 || !isAlnum(s[i-1])
}

// findClose finds where n closing markers start, after text that doesn't
// end in a space. In a longer run (**x*** or *x**), the last n close it.
func findClose(s string, from, n int, c byte) int {
	for j := from; j < len(s); {
		switch s[j] {
		case '`': // skip code spans
			k := runLen(s, j, '`')
			if end := strings.Index(s[j+k:], strings.Repeat("`", k)); end >= 0 {
				j += 2*k + end
				continue
			}
			j += k
			continue
		case c:
			l := runLen(s, j, c)
			ok := j > from && !isSpace(s[j-1]) && l >= n && !(n == 1 && l == 2)
			if ok && c == '_' && j+l < len(s) && isAlnum(s[j+l]) {
				ok = false
			}
			if ok {
				return j + l - n
			}
			j += l
			continue
		}
		j++
	}
	return -1
}

// Wrapping -------------------------------------------------------------------

// wrapSpans word-wraps spans to w cells. The first line starts with first
// and the others with rest, both already styled and pw cells wide.
// Whitespace runs become one space; a word wider than the line is broken.
func wrapSpans(spans []span, w int, first, rest string, pw int) []string {
	avail := max(w-pw, 1)
	var lines []string
	var cur strings.Builder
	curW := 0
	cur.WriteString(first)
	emit := func() {
		lines = append(lines, cur.String())
		cur.Reset()
		cur.WriteString(rest)
		curW = 0
	}
	// A word is the pieces between whitespace, which can mix styles.
	var word []span
	wordW := 0
	put := func() {
		if len(word) == 0 {
			return
		}
		if curW > 0 && curW+1+wordW > avail {
			emit()
		}
		if curW > 0 {
			cur.WriteByte(' ')
			curW++
		}
		for _, p := range word {
			text := p.text
			for curW+ansi.StringWidth(text) > avail {
				head := ""
				if room := avail - curW; room > 0 {
					head = ansi.Truncate(text, room, "")
				}
				if head == "" {
					if curW > 0 {
						emit()
						continue
					}
					// Not even one character fits on an empty line.
					_, size := utf8.DecodeRuneInString(text)
					head = text[:size]
				}
				cur.WriteString(span{head, p.st}.render())
				text = text[len(head):]
				emit()
			}
			cur.WriteString(span{text, p.st}.render())
			curW += ansi.StringWidth(text)
		}
		word, wordW = word[:0], 0
	}
	for _, p := range spans {
		text := p.text
		for text != "" {
			k := strings.IndexAny(text, " \t\n")
			if k < 0 {
				word = append(word, span{text, p.st})
				wordW += ansi.StringWidth(text)
				break
			}
			if k > 0 {
				word = append(word, span{text[:k], p.st})
				wordW += ansi.StringWidth(text[:k])
			}
			put()
			text = text[k+1:]
		}
	}
	put()
	if curW > 0 || len(lines) == 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

// Blocks ---------------------------------------------------------------------

var (
	mdFence    = regexp.MustCompile("^(```+|~~~+)")
	mdHead     = regexp.MustCompile(`^(#{1,6})\s+(.*?)(\s+#+)?\s*$`)
	mdItem     = regexp.MustCompile(`^(\s*)([-*+]|\d{1,9}[.)])(\s+(.*))?$`)
	mdTableSep = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
)

// renderMarkdown draws Markdown in w cells: blocks separated by a blank
// line, each line at most w wide.
func renderMarkdown(text string, w int) []string {
	w = max(w, 4)
	src := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	add := func(block []string) {
		if len(block) == 0 {
			return
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, block...)
	}
	for i := 0; i < len(src); {
		t := strings.TrimSpace(src[i])
		switch {
		case t == "":
			i++
		case mdFence.MatchString(t):
			var block []string
			block, i = codeBlock(src, i, w)
			add(block)
		case mdHead.MatchString(t):
			m := mdHead.FindStringSubmatch(t)
			add(wrapSpans(parseInline(m[2], inBold), w, "", "", 0))
			i++
		case mdRule.MatchString(t):
			add([]string{span{strings.Repeat("─", min(w, 40)), inMuted}.render()})
			i++
		case isTableStart(src, i):
			var rows []string
			rows, i = collect(src, i, func(l string) bool { return strings.Contains(l, "|") && strings.TrimSpace(l) != "" })
			add(renderTable(rows, w))
		case strings.HasPrefix(t, ">"):
			var quoted []string
			quoted, i = collect(src, i, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), ">") })
			for k, l := range quoted {
				l = strings.TrimSpace(l)[1:]
				quoted[k] = strings.TrimPrefix(l, " ")
			}
			bar := span{"│ ", inMuted}.render()
			var block []string
			for _, l := range renderMarkdown(strings.Join(quoted, "\n"), w-2) {
				block = append(block, bar+l)
			}
			add(block)
		case mdItem.MatchString(src[i]):
			var block []string
			block, i = listBlock(src, i, w)
			add(block)
		default:
			var block []string
			for i < len(src) {
				l := strings.TrimSpace(src[i])
				if l == "" || (len(block) > 0 && startsBlock(src, i)) {
					break
				}
				block = append(block, wrapSpans(parseInline(l, 0), w, "", "", 0)...)
				i++
			}
			add(block)
		}
	}
	return out
}

// startsBlock reports whether line i starts something other than a
// paragraph's next line.
func startsBlock(src []string, i int) bool {
	t := strings.TrimSpace(src[i])
	return mdFence.MatchString(t) || mdHead.MatchString(t) || mdRule.MatchString(t) || strings.HasPrefix(t, ">") ||
		mdItem.MatchString(src[i]) || isTableStart(src, i)
}

// collect gathers lines from i while ok holds.
func collect(src []string, i int, ok func(string) bool) ([]string, int) {
	var out []string
	for i < len(src) && ok(src[i]) {
		out = append(out, src[i])
		i++
	}
	return out, i
}

// codeBlock draws a fenced code block from line i: indented, in the code
// colour, with long lines cut with "…" rather than wrapped. It returns the
// line after the closing fence.
func codeBlock(src []string, i, w int) ([]string, int) {
	open := src[i]
	indent := len(open) - len(strings.TrimLeft(open, " \t"))
	fence := mdFence.FindString(strings.TrimSpace(open))
	var code []string
	for i++; i < len(src); i++ {
		t := strings.TrimSpace(src[i])
		if strings.HasPrefix(t, fence[:3]) && strings.Trim(t, fence[:1]) == "" && len(t) >= len(fence) {
			i++
			break
		}
		l := strings.ReplaceAll(src[i], "\t", "    ")
		if lead := len(l) - len(strings.TrimLeft(l, " ")); lead >= indent {
			l = l[indent:]
		} else {
			l = strings.TrimLeft(l, " ")
		}
		code = append(code, strings.TrimRight(l, " "))
	}
	for len(code) > 0 && code[len(code)-1] == "" {
		code = code[:len(code)-1]
	}
	out := make([]string, 0, len(code))
	for _, l := range code {
		if l == "" {
			out = append(out, "")
			continue
		}
		out = append(out, "  "+span{ansi.Truncate(l, max(w-2, 1), "…"), inCode}.render())
	}
	return out, i
}

// listBlock draws the list that starts at line i: bullets become •,
// numbers stay, nesting indents by two cells per level and wrapped lines
// line up under the item's text. Lines indented under an item continue it.
func listBlock(src []string, i, w int) ([]string, int) {
	var out []string
	var stack []int // the indents of the open levels
	for i < len(src) {
		m := mdItem.FindStringSubmatch(src[i])
		if m == nil {
			// A blank line followed by another item: a loose list, which
			// keeps its blank lines and its nesting.
			j := i
			for j < len(src) && strings.TrimSpace(src[j]) == "" {
				j++
			}
			if j == i || j == len(src) || !mdItem.MatchString(src[j]) || mdRule.MatchString(strings.TrimSpace(src[j])) {
				break
			}
			out = append(out, "")
			i = j
			continue
		}
		ind := len(strings.ReplaceAll(m[1], "\t", "    "))
		for len(stack) > 0 && ind < stack[len(stack)-1] {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 || ind > stack[len(stack)-1] {
			stack = append(stack, ind)
		}
		level := min(len(stack)-1, 6)
		marker := m[2]
		if strings.ContainsAny(marker, "-*+") {
			marker = "•"
		}
		text := m[4]
		// Lines indented under the item, up to a blank line or another
		// item, continue its text.
		for i++; i < len(src); i++ {
			l := src[i]
			t := strings.TrimSpace(l)
			if t == "" || mdItem.MatchString(l) || l == strings.TrimLeft(l, " \t") || mdFence.MatchString(t) {
				break
			}
			text += " " + t
		}
		pad := strings.Repeat("  ", level)
		pw := ansi.StringWidth(pad + marker + " ")
		out = append(out, wrapSpans(parseInline(text, 0), w, pad+marker+" ", strings.Repeat(" ", pw), pw)...)
	}
	return out, i
}

// isTableStart reports whether line i is a table's header: it has a "|"
// and the next line is a separator row (|---|:--:|).
func isTableStart(src []string, i int) bool {
	return i+1 < len(src) && strings.Contains(src[i], "|") && mdTableSep.MatchString(strings.TrimSpace(src[i+1])) &&
		strings.Contains(src[i+1], "-")
}

// tableCells splits a table row on the "|" that aren't escaped or in code.
func tableCells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	var b strings.Builder
	inCode := false
	for i := 0; i < len(row); i++ {
		c := row[i]
		switch {
		case c == '\\' && i+1 < len(row) && row[i+1] == '|':
			b.WriteByte('|')
			i++
			continue
		case c == '`':
			inCode = !inCode
		case c == '|' && !inCode:
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	return append(cells, strings.TrimSpace(b.String()))
}

const (
	alignLeft = iota
	alignCenter
	alignRight
)

// minTableCol is the narrowest a column gets when a table is squeezed to
// fit; a table that can't fit with that falls back to a list of rows.
const minTableCol = 6

// renderTable draws a table with box characters and aligned columns. A
// table wider than w first has its widest columns narrowed, with their
// cells wrapped; if it still doesn't fit, each row becomes a list item of
// "Header: value" lines.
func renderTable(rows []string, w int) []string {
	head := tableCells(rows[0])
	n := len(head)
	var align []int
	for _, c := range tableCells(rows[1]) {
		c = strings.TrimSpace(c)
		switch {
		case strings.HasPrefix(c, ":") && strings.HasSuffix(c, ":"):
			align = append(align, alignCenter)
		case strings.HasSuffix(c, ":"):
			align = append(align, alignRight)
		default:
			align = append(align, alignLeft)
		}
	}
	for len(align) < n {
		align = append(align, alignLeft)
	}
	cells := [][][]span{}
	row := func(r []string, st mdStyle) [][]span {
		out := make([][]span, n)
		for k := range n {
			if k < len(r) {
				out[k] = parseInline(r[k], st)
			}
		}
		return out
	}
	cells = append(cells, row(head, inBold))
	for _, r := range rows[2:] {
		cells = append(cells, row(tableCells(r), 0))
	}
	widths := make([]int, n)
	for _, r := range cells {
		for k, c := range r {
			widths[k] = max(widths[k], spansWidth(c), 1)
		}
	}
	avail := w - (3*n + 1)
	sum := 0
	for _, cw := range widths {
		sum += cw
	}
	for sum > avail {
		widest := 0
		for k := range widths {
			if widths[k] > widths[widest] {
				widest = k
			}
		}
		if widths[widest] <= minTableCol {
			return tableAsList(cells, w)
		}
		widths[widest]--
		sum--
	}

	border := func(l, mid, r string) string {
		parts := make([]string, n)
		for k, cw := range widths {
			parts[k] = strings.Repeat("─", cw+2)
		}
		return span{l + strings.Join(parts, mid) + r, inMuted}.render()
	}
	bar := span{"│", inMuted}.render()
	var out []string
	out = append(out, border("┌", "┬", "┐"))
	for ri, r := range cells {
		wrapped := make([][]string, n)
		height := 1
		for k, c := range r {
			wrapped[k] = wrapSpans(c, widths[k], "", "", 0)
			height = max(height, len(wrapped[k]))
		}
		for y := range height {
			var b strings.Builder
			b.WriteString(bar)
			for k := range n {
				l := ""
				if y < len(wrapped[k]) {
					l = wrapped[k][y]
				}
				gap := widths[k] - ansi.StringWidth(l)
				left := 0
				switch align[k] {
				case alignRight:
					left = gap
				case alignCenter:
					left = gap / 2
				}
				b.WriteString(" " + strings.Repeat(" ", left) + l + strings.Repeat(" ", gap-left) + " ")
				b.WriteString(bar)
			}
			out = append(out, b.String())
		}
		if ri == 0 {
			out = append(out, border("├", "┼", "┤"))
		}
	}
	return append(out, border("└", "┴", "┘"))
}

// tableAsList is a table too wide for the pane: each row a list item, with
// a "Header: value" line per cell.
func tableAsList(cells [][][]span, w int) []string {
	var out []string
	head := cells[0]
	for _, r := range cells[1:] {
		for k, c := range r {
			var line []span
			if k < len(head) && len(head[k]) > 0 {
				line = append(append(line, head[k]...), span{":", inBold}, span{" ", 0})
			}
			line = append(line, c...)
			first := "  "
			if k == 0 {
				first = "• "
			}
			out = append(out, wrapSpans(line, w, first, "  ", 2)...)
		}
	}
	return out
}
