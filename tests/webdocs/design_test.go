package webdocs

// The design-system guard. template/web/CLAUDE.md §"Visual design system"
// says every value lives in assets/hub.css and a page carries classes only.
// These tests fail on a page that carries a value of its own (a <style> tag, a
// second stylesheet, a colour in an attribute), on a hub.css rule that does
// what §Forbidden names, and on a page without the shell. nav_test.go owns the
// sidebar.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// namedColours are the CSS named colours. transparent and currentcolor are not
// among them: they follow whatever theme is under them.
const namedColours = `aliceblue|antiquewhite|aqua|aquamarine|azure|beige|bisque|black|` +
	`blanchedalmond|blue|blueviolet|brown|burlywood|cadetblue|chartreuse|chocolate|coral|` +
	`cornflowerblue|cornsilk|crimson|cyan|darkblue|darkcyan|darkgoldenrod|darkgray|darkgreen|` +
	`darkgrey|darkkhaki|darkmagenta|darkolivegreen|darkorange|darkorchid|darkred|darksalmon|` +
	`darkseagreen|darkslateblue|darkslategray|darkslategrey|darkturquoise|darkviolet|deeppink|` +
	`deepskyblue|dimgray|dimgrey|dodgerblue|firebrick|floralwhite|forestgreen|fuchsia|gainsboro|` +
	`ghostwhite|gold|goldenrod|gray|green|greenyellow|grey|honeydew|hotpink|indianred|indigo|` +
	`ivory|khaki|lavender|lavenderblush|lawngreen|lemonchiffon|lightblue|lightcoral|lightcyan|` +
	`lightgoldenrodyellow|lightgray|lightgreen|lightgrey|lightpink|lightsalmon|lightseagreen|` +
	`lightskyblue|lightslategray|lightslategrey|lightsteelblue|lightyellow|lime|limegreen|linen|` +
	`magenta|maroon|mediumaquamarine|mediumblue|mediumorchid|mediumpurple|mediumseagreen|` +
	`mediumslateblue|mediumspringgreen|mediumturquoise|mediumvioletred|midnightblue|mintcream|` +
	`mistyrose|moccasin|navajowhite|navy|oldlace|olive|olivedrab|orange|orangered|orchid|` +
	`palegoldenrod|palegreen|paleturquoise|palevioletred|papayawhip|peachpuff|peru|pink|plum|` +
	`powderblue|purple|rebeccapurple|red|rosybrown|royalblue|saddlebrown|salmon|sandybrown|` +
	`seagreen|seashell|sienna|silver|skyblue|slateblue|slategray|slategrey|snow|springgreen|` +
	`steelblue|tan|teal|thistle|tomato|turquoise|violet|wheat|white|whitesmoke|yellow|yellowgreen`

// colourLiteral matches a colour spelled out: hex, a colour function, a name.
const colourLiteral = `#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|light-dark)\(|` +
	`(?:^|[\s:,(])(?:` + namedColours + `)(?:$|[\s;,)!/])`

var (
	colourLiteralRe = regexp.MustCompile(`(?i)` + colourLiteral)

	// colourRe is what makes a page's attribute a defect: a colour written on a
	// page does not follow the theme toggle, and an image behind it does not
	// either. A style that carries only geometry is not matched. The var()
	// alternative lists the colour tokens of hub.css :root.
	colourRe = regexp.MustCompile(`(?i)` + colourLiteral +
		`|\bcolor-mix\(|\burl\(|var\(\s*--(?:bg|card|code-bg|border|bright|fg|dim|accent[23]?)\b`)

	// colourAttrs are the attributes a browser reads a colour from.
	colourAttrs = map[string]bool{
		"style": true, "color": true, "bgcolor": true, "fill": true,
		"stroke": true, "stop-color": true, "flood-color": true,
	}

	cssCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	tokenBlockRe = regexp.MustCompile(`:root[^{}]*\{[^{}]*\}`)
	// declarationRe captures a property and its value; a selector's colon is
	// not followed by `;` or `}` before the next `{`.
	declarationRe = regexp.MustCompile(`([-a-z]+)\s*:([^;{}]*)[;}]`)
)

// styleExceptions maps a page, by its path under the site root, to the reason
// it may break the rule. An entry is a decision, so the list starts empty.
var styleExceptions = map[string]string{}

// shellLess is the one page that does not carry the docs shell: the landing
// page, by design.
const shellLess = "index.html"

// lineOf returns the 1-based line of byte offset i in s.
func lineOf(s string, i int) int {
	return 1 + strings.Count(s[:i], "\n")
}

// rel names a page by its path under the site root.
func rel(t *testing.T, f string) string {
	t.Helper()
	r, err := filepath.Rel(filepath.Join(pubDir, siteRoot), f)
	if err != nil {
		t.Fatalf("rel %s: %v", f, err)
	}
	return filepath.ToSlash(r)
}

// styleViolations reports every <style> tag, every stylesheet other than the
// one hub.css and every colour-carrying attribute in body, as "line N: ..."
// strings.
func styleViolations(body string) []string {
	var out []string
	line, sheets := 1, 0
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return out
		}
		at := line
		// counted before TagAttr, which rewrites the raw bytes in place
		line += bytes.Count(z.Raw(), []byte("\n"))
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := z.Token()
		if tag.Data == "style" {
			out = append(out, fmt.Sprintf("line %d: <style> block", at))
		}
		attrs := map[string]string{}
		for _, a := range tag.Attr {
			attrs[a.Key] = a.Val
			if !colourAttrs[a.Key] {
				continue
			}
			if c := colourRe.FindString(a.Val); c != "" {
				out = append(out, fmt.Sprintf("line %d: %s attribute carries a colour (%s)",
					at, a.Key, strings.Trim(c, " \t\n:,(;)!/")))
			}
		}
		if tag.Data == "link" && strings.EqualFold(attrs["rel"], "stylesheet") {
			sheets++
			if sheets > 1 || !strings.HasSuffix(attrs["href"], "assets/hub.css") {
				out = append(out, fmt.Sprintf("line %d: stylesheet besides hub.css (%s)", at, attrs["href"]))
			}
		}
	}
}

// sheetViolations reports what hub.css does that §Forbidden names: a colour
// spelled out outside the :root token blocks, a gradient, a left accent bar.
func sheetViolations(css string) []string {
	rules := tokenBlockRe.ReplaceAllString(cssCommentRe.ReplaceAllString(css, ""), "")
	var out []string
	for _, m := range declarationRe.FindAllStringSubmatch(rules, -1) {
		property, value := m[1], strings.TrimSpace(m[2])
		declaration := property + ": " + value
		switch {
		case colourLiteralRe.MatchString(value):
			out = append(out, "colour outside the token blocks: "+declaration)
		case strings.Contains(value, "gradient("):
			out = append(out, "gradient: "+declaration)
		case (strings.HasPrefix(property, "border-left") || strings.HasPrefix(property, "border-inline-start")) &&
			strings.Contains(value, "var(--accent"):
			out = append(out, "left accent bar: "+declaration)
		}
	}
	return out
}

// TestStyleSheetKeepsItsColoursInTokens holds hub.css to §Forbidden.
func TestStyleSheetKeepsItsColoursInTokens(t *testing.T) {
	css, err := os.ReadFile(filepath.Join(pubDir, siteRoot, "assets", "hub.css"))
	if err != nil {
		t.Fatalf("read hub.css: %v", err)
	}
	for _, v := range sheetViolations(string(css)) {
		t.Errorf("hub.css %s (template/web/CLAUDE.md §Forbidden)", v)
	}
}

// TestSheetGuardSeesWhatItGuards runs the hub.css detector over samples that
// must trip it and samples that must not.
func TestSheetGuardSeesWhatItGuards(t *testing.T) {
	bad := []string{
		".x { color: #ff0000; }",
		".x { color: white }",
		".x { border: 1px solid rgb(1,2,3); }",
		".x { color: oklch(60% .1 20); }",
		".x { background: color-mix(in srgb, red 10%, var(--bg)); }",
		".x { background: linear-gradient(var(--bg), var(--card)); }",
		".x { border-left: 3px solid var(--accent); }",
		"@media (max-width: 1px) { .x { color: #fff; } }",
	}
	for _, s := range bad {
		if len(sheetViolations(s)) == 0 {
			t.Errorf("detector missed %q", s)
		}
	}
	ok := []string{
		":root { --bg: #fafaf8; }",
		`:root[data-theme="dark"] { --bg: #0a0e1a; }`,
		"/* #fff, white */ .x { white-space: nowrap; }",
		".tan:hover { color: var(--accent); background: transparent; }",
		".x { background: color-mix(in srgb, var(--accent) 7%, var(--bg)); }",
		".x { border-left: 1px solid var(--border); }",
	}
	for _, s := range ok {
		if v := sheetViolations(s); len(v) != 0 {
			t.Errorf("detector flagged %q: %v", s, v)
		}
	}
}

// TestWebDocsPagesCarryNoStyleOfTheirOwn fails on a <style> tag, or on an
// inline style attribute carrying a colour, in any page.
func TestWebDocsPagesCarryNoStyleOfTheirOwn(t *testing.T) {
	scanned := 0
	for _, f := range htmlFiles(t) {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		scanned++
		name := rel(t, f)
		if _, ok := styleExceptions[name]; ok {
			continue
		}
		for _, v := range styleViolations(string(body)) {
			t.Errorf("%s %s — the value belongs in assets/hub.css under a class, "+
				"or the page does not need it (template/web/CLAUDE.md §Forbidden)", f, v)
		}
	}
	// 120 today.
	if scanned < 100 {
		t.Fatalf("only %d pages scanned for style rules; the walk is broken", scanned)
	}
}

// TestStyleGuardSeesWhatItGuards runs the detector over samples that must
// trip it and samples that must not, so a regex that stops matching fails
// here instead of reporting a clean site.
func TestStyleGuardSeesWhatItGuards(t *testing.T) {
	bad := []string{
		"<style>.x{}</style>",
		"<STYLE type=\"text/css\">",
		"<style/media=all>.x{}</style>",
		`<p style="color: white">`,
		`<p style="background: url(tile.png)">`,
		`<p style=color:red>`,
		`<p style="color: &#35;ff0000">`,
		`<p style="color: oklch(60% .1 20)">`,
		`<p style="color: lab(60% 10 20)">`,
		`<p style="color: light-dark(black, white)">`,
		`<svg><path fill="#ff0000"/></svg>`,
		`<svg><path stroke="#000"/></svg>`,
		`<font color="red">`,
		`<link rel="stylesheet" href="assets/hub.css"><link rel="stylesheet" href="own.css">`,
		`<link rel=stylesheet href=own.css>`,
		`<p style="color: #fff">`,
		`<p style="color:#8b6914">`,
		`<p style='background: rgb(1,2,3)'>`,
		`<p style="background: rgba(1,2,3,.5)">`,
		`<p style="color: hsl(10 20% 30%)">`,
		`<p style="background: color-mix(in srgb, red 10%, blue)">`,
		`<p style="color: var(--dim)">`,
		`<p style="border: 1px solid var(--border)">`,
		`<p style="color: var(--accent2)">`,
		"<p\n style=\"margin: 0;\n color: var(--fg)\">",
	}
	for _, s := range bad {
		if len(styleViolations(s)) == 0 {
			t.Errorf("detector missed %q", s)
		}
	}
	ok := []string{
		`<p class="dim">`,
		`<p style="margin-top: 2em">`,
		`<a href="#a" id="style">`,
		`<link rel="stylesheet" href="../assets/hub.css">`,
		`<p style="width: var(--w-nav)">`,
		`<p style="white-space: nowrap">`,
		`<svg><path fill="none" stroke="currentColor"/></svg>`,
		`<code>color="red" &lt;style&gt;</code>`,
	}
	for _, s := range ok {
		if v := styleViolations(s); len(v) != 0 {
			t.Errorf("detector flagged %q: %v", s, v)
		}
	}
	if got := styleViolations("a\nb\n<style>"); len(got) != 1 || !strings.HasPrefix(got[0], "line 3:") {
		t.Errorf("line number wrong: %v", got)
	}
}

// TestWebDocsOnlyTheLandingIsShellLess requires every page except the landing
// page to carry the docs shell, and the landing page to exist without it and
// with the top bar.
func TestWebDocsOnlyTheLandingIsShellLess(t *testing.T) {
	pages, landing := 0, false
	for _, f := range htmlFiles(t) {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		pages++
		hasShell := strings.Contains(string(body), `class="docs-layout"`)
		if rel(t, f) == shellLess {
			landing = true
			if hasShell {
				t.Errorf("%s carries the docs shell; the landing page has none by design", f)
			}
			if !strings.Contains(string(body), `class="docs-topbar"`) {
				t.Errorf("%s has no docs-topbar; every page carries the top bar", f)
			}
			continue
		}
		if !hasShell {
			t.Errorf("%s has no docs-layout shell — copy the shell from "+
				"concepts/primitives.html (template/web/CLAUDE.md §Visual design system)", f)
		}
	}
	if !landing {
		t.Errorf("the landing page %s does not exist", shellLess)
	}
	if pages < 100 {
		t.Fatalf("only %d pages scanned for the shell; the walk is broken", pages)
	}
}

// rootOverflowRe finds an overflow declaration in a rule whose selector list
// names only html and body.
var rootOverflowRe = regexp.MustCompile(`(?m)^\s*((?:html|body)(?:\s*,\s*(?:html|body))*)\s*\{[^}]*\boverflow(?:-x|-y)?\s*:\s*([a-z]+)`)

// TestShellStaysSticky is BUGS L504: `overflow-x: hidden` on html and body made
// the body the scroll container, so the sticky top bar, sidebar and contents
// rail scrolled away with the page. Only `clip` and `visible` keep the viewport
// as the container that the sticky elements bind to.
func TestShellStaysSticky(t *testing.T) {
	if !rootOverflowRe.MatchString("html, body { max-width: 100vw; overflow-x: hidden; }") {
		t.Fatal("rootOverflowRe no longer matches the rule it guards")
	}
	css, err := os.ReadFile(filepath.Join(pubDir, siteRoot, "assets", "hub.css"))
	if err != nil {
		t.Fatalf("read hub.css: %v", err)
	}
	for _, m := range rootOverflowRe.FindAllStringSubmatch(string(css), -1) {
		if m[2] != "clip" && m[2] != "visible" {
			t.Errorf("hub.css sets overflow %s on %q — the body becomes the scroll "+
				"container and the sticky shell stops sticking; use clip", m[2], m[1])
		}
	}
}

var (
	titleRe = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	h1Re    = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
	tagRe   = regexp.MustCompile(`<[^>]+>`)
)

// pageTitle is the <title> a shell page carries: its h1 without markup, then
// the site name.
func pageTitle(h1 string) string {
	return strings.Join(strings.Fields(tagRe.ReplaceAllString(h1, "")), " ") + " &middot; arizuko"
}

// TestWebDocsTitleNamesTheH1 requires every shell page to carry one h1 and a
// <title> that names it, so a browser tab, a bookmark and a search result
// show the name the page gives itself.
func TestWebDocsTitleNamesTheH1(t *testing.T) {
	if got := pageTitle("Repo worker <span class=\"dim\">(Atlas)</span>"); got != "Repo worker (Atlas) &middot; arizuko" {
		t.Fatalf("pageTitle strips markup wrong: %q", got)
	}
	pages := 0
	for _, f := range htmlFiles(t) {
		if rel(t, f) == shellLess {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		body := string(raw)
		h1s := h1Re.FindAllStringSubmatch(body, -1)
		if len(h1s) != 1 {
			t.Errorf("%s carries %d h1, want 1", rel(t, f), len(h1s))
			continue
		}
		pages++
		want := pageTitle(h1s[0][1])
		got := titleRe.FindStringSubmatch(body)
		if got == nil || got[1] != want {
			t.Errorf("%s: <title> must be %q", rel(t, f), want)
		}
	}
	if pages < 100 {
		t.Fatalf("only %d titles checked; the walk is broken", pages)
	}
}
