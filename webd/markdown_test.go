package main

import (
	"github.com/kronael/arizuko/core"
	"strings"
	"testing"
)

func TestRenderMarkdown(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"heading", "# Title", "<h1>Title</h1>"},
		{"list", "- a\n- b", "<li>a</li>"},
		{"table", "| a | b |\n|---|---|\n| 1 | 2 |", "<table>"},
		{"code", "```go\nx := 1\n```", "<pre><code"},
		{"link", "[arizuko](https://example.org/a)", `<a href="https://example.org/a">arizuko</a>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := renderMarkdown(c.src); !strings.Contains(got, c.want) {
				t.Errorf("renderMarkdown(%q) = %q, want it to contain %q", c.src, got, c.want)
			}
		})
	}
}

func TestRenderMarkdownEscapesActiveContent(t *testing.T) {
	for _, src := range []string{"<script>alert(1)</script>", "[x](javascript:alert(1))", `<img src=x onerror=alert(1)>`} {
		got := renderMarkdown(src)
		for _, bad := range []string{"<script", "<img", "javascript:"} {
			if strings.Contains(got, bad) {
				t.Errorf("renderMarkdown(%q) = %q, still contains %q", src, got, bad)
			}
		}
	}
}

// An agent names a placeholder in angle brackets. The page shows the frame's
// html, which holds a comment where the placeholder was.
func TestRenderMarkdown_KeepsAngleBracketText(t *testing.T) {
	for _, src := range []string{
		"Set API_KEY=<your-key> in .env and restart.",
		"<note>\nThe deploy finished.\n</note>",
	} {
		html := frameOf(core.Message{BotMsg: true, Content: src}).HTML
		for _, word := range []string{"your-key", "deploy finished"} {
			if strings.Contains(src, word) && !strings.Contains(html, word) {
				t.Errorf("%q renders without %q: %s", src, word, html)
			}
		}
	}
}

// An agent writes three lines. The page shows them as one.
func TestRenderMarkdown_KeepsLineBreaks(t *testing.T) {
	html := frameOf(core.Message{BotMsg: true, Content: "pong\ngroup: atlas\nsession: none"}).HTML
	if !strings.Contains(html, "<br") {
		t.Fatalf("three lines render as one paragraph with no line break: %s", html)
	}
}
