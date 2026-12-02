package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// md renders Markdown w cells wide and strips the styles.
func md(text string, w int) string {
	return strings.Join(stripped(renderMarkdown(text, w)), "\n")
}

func checkWidth(t *testing.T, lines []string, w int) {
	t.Helper()
	for i, l := range lines {
		if n := ansi.StringWidth(l); n > w {
			t.Errorf("line %d is %d cells, more than %d: %q", i, n, w, ansi.Strip(l))
		}
	}
}

const sampleReply = "## Fix\n" +
	"The loop came from the **session check** running before `setCookie`.\n" +
	"I moved it, and see [the docs](https://example.com/docs) for why.\n" +
	"\n" +
	"- first change\n" +
	"- second change, with a longer line that has to wrap under the text\n" +
	"  - nested\n" +
	"\n" +
	"1. Run `go test ./...`\n" +
	"2. Commit\n" +
	"\n" +
	"| File | Change | Lines |\n" +
	"|------|--------|------:|\n" +
	"| `auth.go` | moved the check | 12 |\n" +
	"| login_test.go | added a test | 140 |\n" +
	"\n" +
	"```go\n" +
	"func main() {\n" +
	"\tfmt.Println(\"hi\")\n" +
	"}\n" +
	"```\n" +
	"\n" +
	"> Note: this is *quoted*.\n" +
	"\n" +
	"---\n" +
	"Done."

func TestRenderMarkdown(t *testing.T) {
	got := md(sampleReply, 50)
	want := "" +
		"Fix\n" +
		"\n" +
		"The loop came from the session check running\n" +
		"before setCookie.\n" +
		"I moved it, and see the docs for why.\n" +
		"\n" +
		"• first change\n" +
		"• second change, with a longer line that has to\n" +
		"  wrap under the text\n" +
		"  • nested\n" +
		"\n" +
		"1. Run go test ./...\n" +
		"2. Commit\n" +
		"\n" +
		"┌───────────────┬─────────────────┬───────┐\n" +
		"│ File          │ Change          │ Lines │\n" +
		"├───────────────┼─────────────────┼───────┤\n" +
		"│ auth.go       │ moved the check │    12 │\n" +
		"│ login_test.go │ added a test    │   140 │\n" +
		"└───────────────┴─────────────────┴───────┘\n" +
		"\n" +
		"  func main() {\n" +
		"      fmt.Println(\"hi\")\n" +
		"  }\n" +
		"\n" +
		"│ Note: this is quoted.\n" +
		"\n" +
		"────────────────────────────────────────\n" +
		"\n" +
		"Done."
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	checkWidth(t, renderMarkdown(sampleReply, 50), 50)
}

func TestRenderMarkdownStyles(t *testing.T) {
	lines := renderMarkdown(sampleReply, 50)
	find := func(text string) string {
		for _, l := range lines {
			if strings.Contains(ansi.Strip(l), text) {
				return l
			}
		}
		t.Fatalf("no line with %q", text)
		return ""
	}
	has := func(l, text string, st mdStyle) bool { return strings.Contains(l, span{text, st}.render()) }
	if l := find("Fix"); !has(l, "Fix", inBold) {
		t.Errorf("heading is bold: %q", l)
	}
	if l := find("session check"); !has(l, "session", inBold) || !has(l, "check", inBold) {
		t.Errorf("bold: %q", l)
	}
	if l := find("setCookie"); !has(l, "setCookie", inCode) {
		t.Errorf("inline code: %q", l)
	}
	if l := find("the docs"); !has(l, "docs", inLink) || strings.Contains(ansi.Strip(l), "example.com") {
		t.Errorf("link: %q", l)
	}
	if l := find("quoted"); !has(l, "quoted", inItalic) {
		t.Errorf("italic: %q", l)
	}
	if l := find("func main"); !has(l, "func main() {", inCode) {
		t.Errorf("code block: %q", l)
	}
	if l := find("First change"[1:]); strings.Contains(l, faintSeq) {
		t.Errorf("prose isn't faint: %q", l)
	}
	// Each line is styled on its own: nothing open at its end.
	for _, l := range lines {
		if i := strings.LastIndex(l, "\x1b["); i >= 0 && !strings.HasPrefix(l[i:], "\x1b[m") {
			t.Errorf("line ends inside a style: %q", l)
		}
	}
}

func TestParseInline(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain text", "plain text"},
		{"**bold** and *it* and _it_ and __b__", "<b>bold</b> and <i>it</i> and <i>it</i> and <b>b</b>"},
		{"***both***", "<b><i>both</i></b>"},
		{"**Label:** text", "<b>Label:</b> text"},
		{"snake_case_name and 2 * 3 * 4", "snake_case_name and 2 * 3 * 4"},
		{"`a * b` and ``x ` y``", "<c>a * b</c> and <c>x ` y</c>"},
		{"[text](http://x.y) ![alt](img.png)", "<l>text</l> <l>alt</l>"},
		{`\*not italic\*`, "*not italic*"},
		{"**unclosed", "**unclosed"},
		{"*a **b** c*", "<i>a </i><b><i>b</i></b><i> c</i>"},
	} {
		var b strings.Builder
		for _, p := range parseInline(c.in, 0) {
			text := p.text
			if p.st&inCode != 0 {
				text = "<c>" + text + "</c>"
			}
			if p.st&inLink != 0 {
				text = "<l>" + text + "</l>"
			}
			if p.st&inItalic != 0 {
				text = "<i>" + text + "</i>"
			}
			if p.st&inBold != 0 {
				text = "<b>" + text + "</b>"
			}
			b.WriteString(text)
		}
		if got := strings.NewReplacer("</b><b>", "", "</i><i>", "").Replace(b.String()); got != c.want {
			t.Errorf("parseInline(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRenderMarkdownNarrow(t *testing.T) {
	// Wrapped list items line up under their text; a word wider than the
	// line is broken; a code line is cut with "…", not wrapped.
	text := "1. a numbered item that wraps\n- supercalifragilisticexpialidocious\n\n```\nconst x = someVeryLongFunctionName(argumentOne)\n```"
	lines := renderMarkdown(text, 16)
	checkWidth(t, lines, 16)
	got := strings.Join(stripped(lines), "\n")
	want := "" +
		"1. a numbered\n" +
		"   item that\n" +
		"   wraps\n" +
		"• supercalifragi\n" +
		"  listicexpialid\n" +
		"  ocious\n" +
		"\n" +
		"  const x = som…"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderTableSqueezed(t *testing.T) {
	// A bit too wide: the widest column narrows and its cells wrap.
	text := "| Name | Description |\n|---|---|\n| api | the service that answers the requests |\n"
	lines := renderMarkdown(text, 30)
	checkWidth(t, lines, 30)
	got := strings.Join(stripped(lines), "\n")
	want := "" +
		"┌──────┬─────────────────────┐\n" +
		"│ Name │ Description         │\n" +
		"├──────┼─────────────────────┤\n" +
		"│ api  │ the service that    │\n" +
		"│      │ answers the         │\n" +
		"│      │ requests            │\n" +
		"└──────┴─────────────────────┘"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderTableTooWide(t *testing.T) {
	// Far too wide for the pane: each row becomes a list item.
	text := "| Session | Agent | Status | Branch | Context |\n|---|---|---|---|---|\n" +
		"| api | claude | working | main | 42% |\n| web | codex | idle | feature/login | — |\n"
	lines := renderMarkdown(text, 24)
	checkWidth(t, lines, 24)
	got := strings.Join(stripped(lines), "\n")
	want := "" +
		"• Session: api\n" +
		"  Agent: claude\n" +
		"  Status: working\n" +
		"  Branch: main\n" +
		"  Context: 42%\n" +
		"• Session: web\n" +
		"  Agent: codex\n" +
		"  Status: idle\n" +
		"  Branch: feature/login\n" +
		"  Context: —"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderTableCells(t *testing.T) {
	if got := tableCells("| a | `x|y` | b \\| c |"); strings.Join(got, ",") != "a,`x|y`,b | c" {
		t.Errorf("cells: %q", got)
	}
	// A row with missing cells is padded; not a table without a separator.
	got := md("| a | b |\n|---|---|\n| 1 |\n", 40)
	if !strings.Contains(got, "│ 1 │   │") {
		t.Errorf("short row:\n%s", got)
	}
	if got := md("a | b\nc | d", 40); got != "a | b\nc | d" {
		t.Errorf("no separator, no table:\n%s", got)
	}
}

func TestRenderMarkdownLists(t *testing.T) {
	text := "- [ ] todo\n- [x] done\n\n- loose\n\n- items\n    - deep\n* star\n+ plus"
	got := md(text, 40)
	want := "• [ ] todo\n• [x] done\n\n• loose\n\n• items\n  • deep\n• star\n• plus"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Headings drop their markers, but not a # that's part of the text.
	if got := md("# Using C#\n### Notes ###", 40); got != "Using C#\n\nNotes" {
		t.Errorf("headings:\n%s", got)
	}
	// Lines indented under an item continue it.
	if got := md("- one\n  continued\n- two", 40); got != "• one continued\n• two" {
		t.Errorf("continuation:\n%s", got)
	}
}

func BenchmarkRenderConversation(b *testing.B) {
	var conv []convEntry
	for range 100 {
		conv = append(conv, convEntry{user: true, prompt: "fix the login redirect loop"},
			convEntry{parts: []convPart{{text: sampleReply}, {tool: "Bash", summary: "go test ./..."}, {text: sampleReply}}})
	}
	for b.Loop() {
		renderConversation(conv, false, 100)
	}
}
