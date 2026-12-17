package main

import (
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

func TestRenderMarkdownDropsActiveContent(t *testing.T) {
	for _, src := range []string{"<script>alert(1)</script>", "[x](javascript:alert(1))", `<img src=x onerror=alert(1)>`} {
		got := renderMarkdown(src)
		for _, bad := range []string{"<script", "javascript:", "onerror"} {
			if strings.Contains(got, bad) {
				t.Errorf("renderMarkdown(%q) = %q, still contains %q", src, got, bad)
			}
		}
	}
}
