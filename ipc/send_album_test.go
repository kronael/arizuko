package ipc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
)

// send_file with `files` sends one album of checked files, records a row per
// platform id, and refuses a path or caption that a single file may not carry.
func TestSendFileAlbum(t *testing.T) {
	dir := t.TempDir()
	sock := dir + "/gated.sock"
	if err := os.MkdirAll(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"world/a.png", "world/b.png", "secret.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var rows []outboundRow
	var sent []chanlib.AlbumItem
	var bodies []string
	calls := 0
	routd := RoutdFns{
		GroupsDir: dir,
		SendAlbum: func(_ string, items []chanlib.AlbumItem, _, _, _ string) ([]string, string, error) {
			calls++
			sent = items
			for _, it := range items {
				data, err := os.ReadFile(it.Path)
				if err != nil {
					t.Error(err)
				}
				bodies = append(bodies, string(data))
			}
			return []string{"m1", "m2"}, "", nil
		},
	}
	db := captureStore(&rows)
	db.DefaultFolderForJID = func(string) string { return "world" }
	stop, err := ServeMCP(sock, routd, db, "world", true, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	file := func(name, caption string) map[string]any {
		return map[string]any{"filepath": core.ContainerHome + "/" + name, "caption": caption}
	}
	send := func(args map[string]any) (map[string]any, string) {
		args["chatJid"] = "telegram:group/1"
		return callTool(t, sock, "send_file", args)
	}

	out, errText := send(map[string]any{"files": []any{file("a.png", "one"), file("b.png", "two")}})
	if errText != "" {
		t.Fatalf("album: %s", errText)
	}
	if out["id"] != "m1" || len(out["ids"].([]any)) != 2 || out["ids"].([]any)[1] != "m2" {
		t.Fatalf("result = %v", out)
	}
	if !slices.Equal(bodies, []string{"world/a.png", "world/b.png"}) || sent[0].Name != "a.png" || sent[1].Caption != "two" {
		t.Fatalf("sent %+v bodies %v", sent, bodies)
	}
	if len(rows) != 2 || rows[0].PlatformID != "m1" || rows[0].Content != "one" ||
		rows[1].PlatformID != "m2" || rows[1].Content != "two" || rows[0].ID == rows[1].ID {
		t.Fatalf("rows = %+v", rows)
	}

	for name, args := range map[string]map[string]any{
		"escape":  {"files": []any{file("a.png", ""), file("../secret.png", "")}},
		"status":  {"files": []any{file("a.png", ""), file("b.png", "<status>x</status>")}},
		"one":     {"files": []any{file("a.png", "")}},
		"neither": {},
		"both": {"filepath": core.ContainerHome + "/a.png",
			"files": []any{file("a.png", ""), file("b.png", "")}},
		"top caption": {"caption": "lost", "files": []any{file("a.png", ""), file("b.png", "")}},
	} {
		if _, errText := send(args); strings.TrimSpace(errText) == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	if calls != 1 || len(rows) != 2 {
		t.Fatalf("a refused call sent: calls %d rows %d", calls, len(rows))
	}
}
