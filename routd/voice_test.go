package routd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/turns"
)

func TestPersonaVoiceYAMLBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "PERSONA.md")
	if err := os.WriteFile(path, []byte("---\nvoice: |\n  af_bella\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readSoulVoice(path); got != "af_bella" {
		t.Errorf("voice = %q, want af_bella", got)
	}
}

// --- outbound: send_voice synthesizes via TTS then delivers ---

// ttsStub stands in for ttsd's /v1/audio/speech: returns fixed Opus bytes and
// records the request body so the test can assert the synthesis params.
func ttsStub(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			http.Error(w, "not found", 404)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		reqs = append(reqs, body)
		w.Write([]byte("OggSfake-opus-bytes"))
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func TestSendVoice_SynthesizesAndDelivers(t *testing.T) {
	db := memDB(t)

	tts, reqs := ttsStub(t)
	cache := t.TempDir()
	dl := &recChannel{pid: "vp-1"}
	srv := NewServer(db, nil, dl, nil, 0, "")
	srv.SetTTS(TTSConfig(true, tts.URL, "af_bella", "kokoro", 5*time.Second, cache))

	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "#deploy", "tg:42", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	fns := srv.buildRoutdFns(turnMCP{folder: "demo", topic: "#deploy", chatJID: "tg:42", turnID: "t1"})

	pid, _, err := fns.SendVoice("tg:42", "hello there", "", "demo", "", "")
	if err != nil {
		t.Fatalf("SendVoice: %v", err)
	}
	if pid != "vp-1" {
		t.Fatalf("platform id=%q want vp-1", pid)
	}
	if len(dl.voices) != 1 {
		t.Fatalf("deliver.voices=%d want 1", len(dl.voices))
	}
	v := dl.voices[0]
	if v.jid != "tg:42" {
		t.Errorf("voice jid=%q want tg:42", v.jid)
	}
	// threadID falls back to the turn's topic when the caller passes none.
	if v.threadID != "#deploy" {
		t.Errorf("voice threadID=%q want #deploy (turn topic)", v.threadID)
	}
	// The synthesized Opus was cached to a .ogg under the cache dir and handed
	// to the turn.Channels as a path on disk.
	if !strings.HasPrefix(v.audioPath, cache) || !strings.HasSuffix(v.audioPath, ".ogg") {
		t.Errorf("voice audioPath=%q want %s/*.ogg", v.audioPath, cache)
	}
	if data, _ := os.ReadFile(v.audioPath); string(data) != "OggSfake-opus-bytes" {
		t.Errorf("cached audio=%q want the stub's bytes", data)
	}
	// Synthesis request shape: opus format + the configured voice/model.
	if len(*reqs) != 1 {
		t.Fatalf("TTS hit %d times want 1", len(*reqs))
	}
	rb := (*reqs)[0]
	if rb["response_format"] != "opus" || rb["voice"] != "af_bella" || rb["model"] != "kokoro" || rb["input"] != "hello there" {
		t.Errorf("synthesize body=%+v want opus/af_bella/kokoro/'hello there'", rb)
	}
}

// A second send of the same (text, voice, model) reuses the cached file — the
// TTS service is hit exactly once (memoization parity with gated).
func TestSendVoice_CachesSynthesis(t *testing.T) {
	db := memDB(t)
	tts, reqs := ttsStub(t)
	dl := &recChannel{pid: "vp"}
	srv := NewServer(db, nil, dl, nil, 0, "")
	srv.SetTTS(TTSConfig(true, tts.URL, "v", "m", 5*time.Second, t.TempDir()))

	for i := range 2 {
		if _, err := srv.sendVoice("tg:7", "same text", "", "", "", "", ""); err != nil {
			t.Fatalf("sendVoice #%d: %v", i, err)
		}
	}
	if len(*reqs) != 1 {
		t.Fatalf("TTS hit %d times, want 1 (second call should hit cache)", len(*reqs))
	}
}

// PERSONA.md `voice:` frontmatter resolves the voice when the caller passes
// none and overrides the instance default (gated resolveVoice parity).
func TestSendVoice_ResolvesPersonaVoice(t *testing.T) {
	db := memDB(t)
	tts, reqs := ttsStub(t)
	groups := t.TempDir()
	os.MkdirAll(filepath.Join(groups, "demo"), 0o755)
	os.WriteFile(filepath.Join(groups, "demo", "PERSONA.md"),
		[]byte("---\nvoice: bf_emma\n---\nbody\n"), 0o644)

	srv := NewServer(db, nil, &recChannel{pid: "vp"}, nil, 0, "")
	srv.SetDirs(groups, "")
	srv.SetTTS(TTSConfig(true, tts.URL, "instance_default", "m", 5*time.Second, t.TempDir()))

	if _, err := srv.sendVoice("tg:1", "hi", "", "demo", "", "", ""); err != nil {
		t.Fatalf("sendVoice: %v", err)
	}
	if (*reqs)[0]["voice"] != "bf_emma" {
		t.Errorf("voice=%v want bf_emma (PERSONA.md frontmatter)", (*reqs)[0]["voice"])
	}
}

// TTS off → the send_voice fn returns an Unsupported error and never touches
// the TTS service (faithful to gated with TTS_ENABLED=false).
func TestSendVoice_SkipsWhenDisabled(t *testing.T) {
	db := memDB(t)
	var hit bool
	tts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer tts.Close()

	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	// Zero-value tts config: Enabled=false (SetTTS not called).
	if _, err := srv.sendVoice("tg:1", "hello", "", "", "", "", ""); err == nil {
		t.Fatal("send_voice with TTS off should error (unsupported)")
	}
	if hit {
		t.Error("TTS endpoint hit while disabled")
	}
	if len(dl.voices) != 0 {
		t.Error("delivered voice while TTS disabled")
	}
}

// Text is validated BEFORE TTS: empty / oversize never reaches the service
// (mirror of gateway TestSendVoice_RejectsEmptyAndOversize).
func TestSendVoice_RejectsEmptyAndOversize(t *testing.T) {
	db := memDB(t)
	var hit bool
	tts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer tts.Close()
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	srv.SetTTS(TTSConfig(true, tts.URL, "v", "m", 5*time.Second, t.TempDir()))

	if _, err := srv.sendVoice("tg:1", "", "", "", "", "", ""); err == nil {
		t.Error("empty text should be rejected before TTS")
	}
	if _, err := srv.sendVoice("tg:1", strings.Repeat("a", 6000), "", "", "", "", ""); err == nil {
		t.Error("6000-char text should be rejected before TTS")
	}
	if hit {
		t.Error("TTS endpoint hit on invalid text")
	}
	if len(dl.voices) != 0 {
		t.Error("delivered voice on invalid text")
	}
}

// --- inbound: enrichAttachments downloads media + transcribes voice ---

func enrichLoop(t *testing.T, media mediaConfig) (*DB, *Loop, string) {
	t.Helper()
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	groups := t.TempDir()
	os.MkdirAll(filepath.Join(groups, "demo"), 0o755)
	l := NewLoop(db, &recRunner{}, LoopConfig{GroupsDir: groups, Media: media})
	l.StopQueue()
	return db, l, groups
}

func voiceAtt(url string) string {
	raw, _ := json.Marshal([]chanlib.InboundAttachment{{URL: url, Mime: "audio/ogg", Filename: "note.ogg"}})
	return string(raw)
}

// inferenceStub serves only what sidecar/whisper/main.py serves: POST
// /inference, a multipart form with the part "file" and an optional field
// "language", answered with {text, language}. Any other path answers 404, as
// the live server does.
func inferenceStub(t *testing.T, text func(lang string) string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/inference" {
			http.Error(w, `{"detail":"Not Found"}`, 404)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, `{"detail":"field required: file"}`, http.StatusUnprocessableEntity)
			return
		}
		defer file.Close()
		audio, _ := io.ReadAll(file)
		if len(audio) == 0 || header.Header.Get("Content-Type") == "" {
			t.Errorf("file part: %d bytes, content type %q", len(audio), header.Header.Get("Content-Type"))
		}
		if r.URL.Query().Has("model") || r.MultipartForm.Value["model"] != nil {
			t.Error("routd sent a model; the whisper server owns it")
		}
		lang := r.FormValue("language")
		json.NewEncoder(w).Encode(map[string]string{"text": text(lang), "language": lang})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEnrich_TranscribesVoiceAttachment(t *testing.T) {
	whisper := inferenceStub(t, func(string) string { return "  hello from whisper  " })
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("fake-ogg-audio"))
	}))
	defer mediaSrv.Close()

	db, l, groups := enrichLoop(t, mediaConfig{
		Enabled: true, MaxBytes: 1 << 20, WhisperURL: whisper.URL, VoiceEnabled: true,
	})

	// The timestamp is part of the message's coordinate, so the fixture stamps
	// it the way every adapter does — a row written without one is stored at an
	// instant its caller does not hold, and every later address of it misses.
	msg := &core.Message{ID: "m1", ChatJID: "tg:1", Content: "voice msg",
		Timestamp: time.Now().UTC(), Attachments: voiceAtt(mediaSrv.URL + "/n.ogg")}
	if err := db.PutMessage(*msg); err != nil {
		t.Fatal(err)
	}
	l.enrichAttachments(context.Background(), msg, "demo", false)

	// Transcript inlined into the in-memory message...
	if !strings.Contains(msg.Content, "transcript=\"hello from whisper\"") {
		t.Errorf("content missing transcript: %q", msg.Content)
	}
	if msg.Attachments != "" {
		t.Errorf("attachments not cleared: %q", msg.Attachments)
	}
	// ...the <attachment> block points at the in-container media path...
	if !strings.Contains(msg.Content, core.ContainerHome+"/media/") {
		t.Errorf("content missing container media path: %q", msg.Content)
	}
	// ...the file was downloaded into the group's dated media dir...
	day := time.Now().Format("20060102")
	mediaDir := groupfolder.GroupMediaDir(filepath.Join(groups, "demo"), day)
	files, _ := os.ReadDir(mediaDir)
	if len(files) != 1 {
		t.Fatalf("media dir has %d files, want 1", len(files))
	}
	if data, _ := os.ReadFile(filepath.Join(mediaDir, files[0].Name())); string(data) != "fake-ogg-audio" {
		t.Errorf("downloaded file=%q want fake-ogg-audio", data)
	}
	// ...and the rewrite was persisted (later turns' observed context sees it).
	got, _ := messages.MessagesSince(db.Store, "tg:1", time.Time{})
	if len(got) != 1 || !strings.Contains(got[0].Content, "transcript=") {
		t.Errorf("persisted row not enriched: %+v", got)
	}
}

// Media off → enrich is a no-op: no download, no transcription, attachments
// preserved (faithful to gated with MEDIA_ENABLED=false).
func TestEnrich_SkipsWhenDisabled(t *testing.T) {
	var hit bool
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer mediaSrv.Close()

	_, l, _ := enrichLoop(t, mediaConfig{Enabled: false})
	atts := voiceAtt(mediaSrv.URL + "/n.ogg")
	msg := &core.Message{ID: "m1", ChatJID: "tg:1", Content: "voice", Attachments: atts}
	l.enrichAttachments(context.Background(), msg, "demo", false)

	if hit {
		t.Error("media server hit while media disabled")
	}
	if msg.Attachments != atts {
		t.Error("attachments mutated while media disabled")
	}
	if strings.Contains(msg.Content, "<attachment") {
		t.Errorf("content rewritten while disabled: %q", msg.Content)
	}
}

// Voice transcription off (media on, VoiceEnabled false) → the file still
// downloads and gets an <attachment> block, but no transcript.
func TestEnrich_DownloadsWithoutTranscriptWhenVoiceOff(t *testing.T) {
	var whisperHit bool
	whisper := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { whisperHit = true }))
	defer whisper.Close()
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("audio"))
	}))
	defer mediaSrv.Close()

	db, l, _ := enrichLoop(t, mediaConfig{
		Enabled: true, MaxBytes: 1 << 20, WhisperURL: whisper.URL, VoiceEnabled: false,
	})
	msg := &core.Message{ID: "m1", ChatJID: "tg:1", Content: "v", Timestamp: time.Now().UTC(), Attachments: voiceAtt(mediaSrv.URL + "/n.ogg")}
	if err := db.PutMessage(*msg); err != nil {
		t.Fatal(err)
	}
	if err := l.enrichAttachments(context.Background(), msg, "demo", false); err != nil {
		t.Fatal(err)
	}

	if whisperHit {
		t.Error("whisper hit while VoiceEnabled=false")
	}
	if !strings.Contains(msg.Content, "<attachment") || strings.Contains(msg.Content, "transcript=") {
		t.Errorf("want attachment block without transcript, got %q", msg.Content)
	}
}

// TestObservedMessages_GetEnriched verifies that messages routed to an observe
// folder (is_observed=1, no turn) still get their attachments downloaded. This
// was a bug: only trigger messages got enriched, observed messages had raw URLs.
func TestObservedMessages_GetEnriched(t *testing.T) {
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("image-bytes"))
	}))
	defer mediaSrv.Close()

	db, l, groups := enrichLoop(t, mediaConfig{Enabled: true, MaxBytes: 1 << 20})

	// Set up an observe route: tg:** → demo?observe (observe mode, no agent turn)
	// Route target "demo?observe" parses to {Folder:"demo", Mode:"observe"}
	if _, err := routes.PutRouteRow(db.Store, core.Route{Seq: 1, Match: "tg:**", Target: "demo?observe"}); err != nil {
		t.Fatal(err)
	}

	// Simulate an inbound message with attachment to the observed JID
	att, _ := json.Marshal([]chanlib.InboundAttachment{{URL: mediaSrv.URL + "/img.png", Mime: "image/png", Filename: "img.png"}})
	msg := core.Message{ID: "obs-1", ChatJID: "tg:123", Content: "check this image", Attachments: string(att), Timestamp: time.Now(), Verb: "message"}
	if err := db.PutMessage(msg); err != nil {
		t.Fatal(err)
	}

	// Process via the observe path: route resolution + observe
	processChats(t, l)

	// Verify: message should be enriched (attachment downloaded, content rewritten)
	rows, _ := messages.MessagesSince(db.Store, "tg:123", time.Time{})
	if len(rows) == 0 {
		t.Fatal("message not found")
	}
	if !strings.Contains(rows[0].Content, "<attachment") {
		t.Errorf("observed message not enriched: %q", rows[0].Content)
	}
	// The file should exist in the media dir
	files, _ := filepath.Glob(filepath.Join(groups, "demo", "media", "*", "img.png"))
	if len(files) == 0 {
		t.Error("media file not downloaded for observed message")
	}
}

// --- helper parity (mirror of gateway HTTP-helper tests) ---

func TestDownloadFile_OversizeErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.bin")
	if err := downloadFile(context.Background(), filepath.Dir(dest), srv.URL, dest, nil, 10); err == nil {
		t.Fatal("downloadFile accepted oversize body; would silently truncate")
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("oversize download left a partial file behind")
	}
}

func TestDownloadFile_AtLimitSucceeds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(strings.Repeat("x", 10)))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "ok.bin")
	if err := downloadFile(context.Background(), filepath.Dir(dest), srv.URL, dest, nil, 10); err != nil {
		t.Fatalf("body exactly at limit should succeed: %v", err)
	}
	if data, _ := os.ReadFile(dest); len(data) != 10 {
		t.Errorf("wrote %d bytes, want 10", len(data))
	}
}

// A whisper answer other than 200 yields no transcript and one WARN line that
// names the URL, the status and the start of the body. Without the line every
// voice note lost its transcript and nothing said so (BUGS L979).
func TestTranscribeOnce_LogsNon200(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.ogg")
	os.WriteFile(f, []byte("audio"), 0o644)
	for _, status := range []int{404, 500} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, `{"detail":"refused here"}`, status)
			}))
			defer srv.Close()
			logs := captureLogs(t)
			if got := transcribeOnce(context.Background(), srv.URL, f, "", "audio/ogg"); got != "" {
				t.Errorf("transcribeOnce on %d = %q, want empty", status, got)
			}
			var lines []string
			for line := range strings.SplitSeq(logs.String(), "\n") {
				if strings.Contains(line, "whisper") {
					lines = append(lines, line)
				}
			}
			if len(lines) != 1 {
				t.Fatalf("want one whisper log line, got %q", lines)
			}
			for _, want := range []string{"level=WARN", "status=" + strconv.Itoa(status), srv.URL + "/inference", "refused here"} {
				if !strings.Contains(lines[0], want) {
					t.Errorf("log line %q lacks %q", lines[0], want)
				}
			}
		})
	}
}

// A file the sender attached and routd could not fetch must not write NOTHING
// into the turn: the agent then runs on a message that names a file it never
// received, and neither it nor the user can see anything is missing. An
// adapter restart empties the in-memory /files/<id> map, so 12 of these landed
// on sloth in six seconds after one restart (BUGS L163).
func TestEnrich_AnUnfetchableAttachmentIsVisibleToTheAgent(t *testing.T) {
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer gone.Close()

	db, l, _ := enrichLoop(t, mediaConfig{Enabled: true, MaxBytes: 1 << 20})
	raw, _ := json.Marshal([]chanlib.InboundAttachment{
		{URL: gone.URL + "/lost.png", Mime: "image/png", Filename: "lost.png"},
	})
	msg := &core.Message{ID: "m1", ChatJID: "tg:1", Content: "look at this",
		Timestamp: time.Now().UTC(), Attachments: string(raw)}
	if err := db.PutMessage(*msg); err != nil {
		t.Fatal(err)
	}

	l.enrichAttachments(context.Background(), msg, "demo", false)

	if !strings.Contains(msg.Content, "unavailable=") {
		t.Fatalf("a dropped attachment left no trace in the turn: %q", msg.Content)
	}
	if !strings.Contains(msg.Content, `filename="lost.png"`) {
		t.Errorf("the notice does not name the file: %q", msg.Content)
	}
	// It must not claim a path the agent could try to read.
	if strings.Contains(msg.Content, "path=") {
		t.Errorf("the notice offers a path to a file that is not there: %q", msg.Content)
	}
}

// The success path must be untouched: a file that DOES arrive still carries the
// path the agent reads it from, and no unavailable marker.
func TestEnrich_AFetchedAttachmentCarriesItsPathAndNoNotice(t *testing.T) {
	served := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("PNGDATA"))
	}))
	defer served.Close()

	db, l, _ := enrichLoop(t, mediaConfig{Enabled: true, MaxBytes: 1 << 20})
	raw, _ := json.Marshal([]chanlib.InboundAttachment{
		{URL: served.URL + "/ok.png", Mime: "image/png", Filename: "ok.png"},
	})
	msg := &core.Message{ID: "m3", ChatJID: "tg:1", Content: "see",
		Timestamp: time.Now().UTC(), Attachments: string(raw)}
	if err := db.PutMessage(*msg); err != nil {
		t.Fatal(err)
	}

	l.enrichAttachments(context.Background(), msg, "demo", false)

	if !strings.Contains(msg.Content, "path=") {
		t.Fatalf("a fetched attachment lost its path: %q", msg.Content)
	}
	if strings.Contains(msg.Content, "unavailable=") {
		t.Errorf("a fetched attachment was marked unavailable: %q", msg.Content)
	}
}
