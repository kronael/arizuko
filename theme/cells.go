package theme

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// ParseTS accepts the timestamp layouts arizuko rows carry. Tolerant on
// purpose: adapters store platform timestamps truncated to the second while
// routd writes RFC3339Nano, so one layout cannot read both.
func ParseTS(ts string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, ts); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func ShortTS(ts string) string {
	for i, r := range ts {
		if r == 'T' || r == ' ' {
			rest := ts[i+1:]
			if len(rest) >= 5 {
				return rest[:5]
			}
		}
	}
	if len(ts) > 16 {
		return ts[:16]
	}
	return ts
}

func RelativeTS(ts string) string {
	t, ok := ParseTS(ts)
	if !ok {
		return ShortTS(ts)
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// OrDash is the cell for a value the row does not have: a dash, never blank.
func OrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// AbbrTS is a timestamp cell: the relative time, the full value on hover.
func AbbrTS(ts string) string {
	if strings.TrimSpace(ts) == "" {
		return "—"
	}
	return `<abbr title="` + html.EscapeString(ts) + `">` + html.EscapeString(RelativeTS(ts)) + `</abbr>`
}
