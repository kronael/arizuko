package compose

import (
	"strings"
	"testing"
)

// The chat page wears the dash's name and accent, so webd reads what dashd reads.
func TestBrandingReachesWebd(t *testing.T) {
	dir := seed(t, "ASSISTANT_NAME=Atlas\nDASH_ACCENT_COLOR=#0a7\n")
	gen(t, dir)
	for key, want := range map[string]string{"ASSISTANT_NAME": "Atlas", "DASH_ACCENT_COLOR": "#0a7"} {
		if got := readEnvFileKey(dir+"/env/webd.env", key); got != want {
			t.Errorf("webd.env %s=%q, want %q", key, got, want)
		}
	}
}

// The pages the chat replaced have no route row.
func TestNoRouteForTheRemovedWebdPages(t *testing.T) {
	for _, r := range coreProxydRoutes {
		for _, gone := range []string{"/panel/", "/x/", "/static/"} {
			if strings.HasPrefix(r.Path, gone) {
				t.Errorf("route %s is still served", r.Path)
			}
		}
	}
}
