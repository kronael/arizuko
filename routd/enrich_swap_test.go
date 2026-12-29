package routd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
)

// outsideFile is a file beyond the group's tree that a swapped link points at.
func outsideFile(t *testing.T, name string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func enrichOne(t *testing.T, db *DB, loop *Loop, atts ...chanlib.InboundAttachment) {
	t.Helper()
	raw, _ := json.Marshal(atts)
	msg := &core.Message{ID: "m", ChatJID: "tg:1", Timestamp: time.Now().UTC(), Attachments: string(raw)}
	if err := db.PutMessage(*msg); err != nil {
		t.Fatal(err)
	}
	// the outcome each caller checks is on disk
	_ = loop.enrichAttachments(context.Background(), msg, "demo", true)
}

// The agent swaps the day's media dir for a link while routd downloads; routd's
// removal of a file it wrote deletes nothing through that link.
func TestRemovingAnAttachmentFollowsNoLink(t *testing.T) {
	// More than the loopback buffers hold: the server's write of it returns only
	// once routd reads, so routd has opened the destination by then.
	const chunk = 16 << 20
	for _, c := range []struct {
		name    string
		respond func(w http.ResponseWriter, swap func())
		first   []chanlib.InboundAttachment
		victim  string
	}{
		{"a later attachment is deferred", func(w http.ResponseWriter, swap func()) {
			swap()
			w.WriteHeader(503)
		}, []chanlib.InboundAttachment{{Data: "aGVsbG8=", Filename: "note.txt"}}, "note.txt"},
		{"the download is over the size cap", func(w http.ResponseWriter, swap func()) {
			_, _ = w.Write(make([]byte, chunk))
			swap()
			_, _ = w.Write(make([]byte, chunk+1))
		}, nil, "big.bin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, loop, groups := enrichLoop(t, mediaConfig{Enabled: true, MaxBytes: 2 * chunk})
			outside, victim := outsideFile(t, c.victim)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				c.respond(w, func() {
					day := filepath.Join(groups, "demo", "media", time.Now().Format("20060102"))
					if err := os.Rename(day, day+".moved"); err != nil {
						t.Error(err)
					}
					if err := os.Symlink(outside, day); err != nil {
						t.Error(err)
					}
				})
			}))
			defer server.Close()

			enrichOne(t, db, loop, append(c.first, chanlib.InboundAttachment{URL: server.URL, Filename: "big.bin"})...)

			if _, err := os.Stat(victim); err != nil {
				t.Errorf("a file outside the group was removed through a link: %v", err)
			}
		})
	}
}

// A link the agent planted where the extracted audio would land is not written
// through: ffmpeg is given no name in the group's tree.
func TestVideoAudioIsNotWrittenThroughALink(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nfor arg do out=$arg; done\nif [ \"$out\" = pipe:1 ]; then printf audio; else printf audio > \"$out\"; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	whisper := inferenceStub(t, func(string) string { return "transcribed" })
	db, loop, groups := enrichLoop(t, mediaConfig{Enabled: true, WhisperURL: whisper.URL, VideoEnabled: true})
	_, victim := outsideFile(t, "victim")
	day := filepath.Join(groups, "demo", "media", time.Now().Format("20060102"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(day, "clip-audio.mp3")); err != nil {
		t.Fatal(err)
	}

	enrichOne(t, db, loop, chanlib.InboundAttachment{Data: "dmlkZW8=", Mime: "video/mp4", Filename: "clip.mp4"})

	if got, err := os.ReadFile(victim); err != nil || string(got) != "secret" {
		t.Errorf("a file outside the group now reads %q, err %v", got, err)
	}
}

// What routd transcribes is read through a handle that follows no link.
func TestASwappedAttachmentIsNotOpened(t *testing.T) {
	groups := t.TempDir()
	_, victim := outsideFile(t, "victim")
	swapped := filepath.Join(groups, "note.ogg")
	if err := os.Symlink(victim, swapped); err != nil {
		t.Fatal(err)
	}
	if file, err := openMedia(groups, swapped); err == nil {
		_ = file.Close()
		t.Fatal("a link pointing outside the group was opened")
	}
}

// The language list is the agent's own file: a link there reads nothing outside.
func TestWhisperLanguagesFollowNoLink(t *testing.T) {
	_, outside := outsideFile(t, "secret.txt")
	group := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(group, ".whisper-language")); err != nil {
		t.Fatal(err)
	}
	if got := readWhisperLanguages(group, group); got != nil {
		t.Errorf("read %q through a link", got)
	}
}
