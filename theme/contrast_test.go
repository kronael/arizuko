package theme

import (
	"math"
	"regexp"
	"strconv"
	"testing"
)

func block(t *testing.T, header string) map[string]string {
	t.Helper()
	m := regexp.MustCompile(regexp.QuoteMeta(header) + ` \{([^}]*)\}`).FindStringSubmatch(CSS)
	if m == nil {
		t.Fatalf("no %s block", header)
	}
	vars := map[string]string{}
	for _, v := range regexp.MustCompile(`(--[a-z0-9-]+):\s*(#[0-9a-fA-F]{3,6})`).FindAllStringSubmatch(m[1], -1) {
		vars[v[1]] = v[2]
	}
	return vars
}

func lum(t *testing.T, hex string) float64 {
	t.Helper()
	if len(hex) == 4 {
		hex = "#" + string([]byte{hex[1], hex[1], hex[2], hex[2], hex[3], hex[3]})
	}
	var l float64
	for i, k := range []float64{.2126, .7152, .0722} {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatal(err)
		}
		c := float64(n) / 255
		if c <= .03928 {
			c /= 12.92
		} else {
			c = math.Pow((c+.055)/1.055, 2.4)
		}
		l += k * c
	}
	return l
}

func ratio(t *testing.T, a, b string) float64 {
	x, y := lum(t, a), lum(t, b)
	return (math.Max(x, y) + .05) / (math.Min(x, y) + .05)
}

// Buttons and status text meet WCAG 1.4.3 (4.5:1) in both themes.
func TestThemePairsMeetContrast(t *testing.T) {
	for name, header := range map[string]string{"dark": ":root", "light": "[data-theme=light]"} {
		v := block(t, header)
		if name == "light" {
			for k, d := range block(t, ":root") {
				if _, ok := v[k]; !ok {
					v[k] = d
				}
			}
		}
		for _, p := range [][2]string{
			{"--on-accent", "--accent"}, {"--on-danger", "--danger"},
			{"--ok", "--bg"}, {"--warn", "--bg"}, {"--danger", "--bg"}, {"--fg", "--bg"}, {"--dim", "--bg"},
		} {
			if r := ratio(t, v[p[0]], v[p[1]]); r < 4.5 {
				t.Errorf("%s: %s on %s = %.2f:1, want >= 4.5", name, p[0], p[1], r)
			}
		}
	}
}

// A textarea's placeholder takes the theme's dim colour; the browser default,
// #757575, reads below 4.5:1 on both backgrounds.
func TestTextareaPlaceholderUsesTheDimColour(t *testing.T) {
	if !regexp.MustCompile(`textarea::placeholder\s*\{[^}]*var\(--dim\)`).MatchString(CSS) {
		t.Error("no textarea::placeholder rule coloured var(--dim)")
	}
}

func TestDisabledButtonsLookDisabled(t *testing.T) {
	if !regexp.MustCompile(`button:disabled[^{]*\{[^}]*opacity`).MatchString(CSS) {
		t.Error("no button:disabled rule changes the opacity")
	}
}
