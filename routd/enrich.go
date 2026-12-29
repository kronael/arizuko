package routd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/safefs"
	"github.com/kronael/arizuko/store/feeds"
)

// mediaConfig is routd's slice of the media/transcription env.
type mediaConfig struct {
	Enabled      bool
	MaxBytes     int64
	WhisperURL   string
	VoiceEnabled bool
	VideoEnabled bool
	// Bearer yields routd's service token for the adapter /files download;
	// nil → local dev, unauthenticated.
	Bearer func(context.Context) (string, error)
	// Adapters names the hosts that may receive Bearer: a download from any
	// other host carries no Authorization header.
	Adapters *chanreg.Registry
}

// MediaConfig builds the inbound enrichment config for the cmd layer.
func MediaConfig(enabled bool, maxBytes int64, whisperURL string,
	voiceEnabled, videoEnabled bool, bearer func(context.Context) (string, error),
	adapters *chanreg.Registry) mediaConfig {
	return mediaConfig{
		Enabled: enabled, MaxBytes: maxBytes, WhisperURL: whisperURL,
		VoiceEnabled: voiceEnabled, VideoEnabled: videoEnabled, Bearer: bearer, Adapters: adapters,
	}
}

// bearerFor returns the service-token source for a download from rawURL: Bearer
// when rawURL names a registered adapter's own scheme and host, nil otherwise.
func (c mediaConfig) bearerFor(rawURL string) func(context.Context) (string, error) {
	if c.Adapters == nil {
		return nil
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	for _, entry := range c.Adapters.All() {
		adapter, err := url.Parse(entry.URL)
		if err == nil && adapter.Scheme == target.Scheme && adapter.Host == target.Host {
			return c.Bearer
		}
	}
	return nil
}

func (l *Loop) enrichAttachments(ctx context.Context, msg *core.Message, folder string, deferrable bool) error {
	if !l.media.Enabled || msg.Attachments == "" {
		return nil
	}
	snapshot, found, err := feeds.ReadAttachmentRetry(ctx, l.db.Store, *msg)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("attachment message missing: %s", msg.ID)
	}
	caller := msg
	msg = &snapshot.Message
	if snapshot.State == "failed" {
		*caller = *msg
		return nil
	}
	now := time.Now()
	if deferrable && snapshot.State == "pending" && snapshot.NextAt.After(now) {
		return &attachmentDeferred{at: snapshot.NextAt}
	}
	var atts []chanlib.InboundAttachment
	malformed := json.Unmarshal([]byte(msg.Attachments), &atts) != nil || len(atts) == 0
	if malformed {
		atts = []chanlib.InboundAttachment{{}}
	}
	groupPath, err := l.folders.GroupPath(folder)
	if err != nil {
		return err
	}
	day := now.Format("20060102")
	mediaDir := groupfolder.GroupMediaDir(groupPath, day)
	if err := safefs.MkdirAll(l.groupsDir, mediaDir, 0o755, -1); err != nil {
		return err
	}
	langs := readWhisperLanguages(l.groupsDir, groupPath)
	var extra strings.Builder
	var created []string
	var terminal *retry.Decision
	cleanup := func() {
		for _, path := range created {
			removeMedia(l.groupsDir, path)
		}
	}
	for i, att := range atts {
		ext := extFromMime(att.Mime, att.Filename)
		fname := sanitizeFilename(att.Filename)
		if fname == "" {
			fname = sanitizeFilename(fmt.Sprintf("%s-%d%s", msg.ID, i, ext))
		}
		dest := filepath.Join(mediaDir, fname)
		if _, err := os.Stat(dest); err == nil {
			fname = sanitizeFilename(fmt.Sprintf("%s-%d%s", msg.ID, i, ext))
			dest = filepath.Join(mediaDir, fname)
		}
		var failure retry.Failure
		if malformed || att.URL == "" && att.Data == "" {
			failure.Kind = "permanent"
		} else if att.URL == "" {
			raw, err := base64.StdEncoding.DecodeString(att.Data)
			if err != nil || l.media.MaxBytes > 0 && int64(len(raw)) > l.media.MaxBytes {
				failure.Kind = "permanent"
			} else if err = safefs.WriteFile(l.groupsDir, dest, raw, 0o644); err != nil {
				failure.Kind = "permanent"
			} else {
				created = append(created, dest)
			}
		} else if err := downloadFile(ctx, l.groupsDir, att.URL, dest, l.media.bearerFor(att.URL), l.media.MaxBytes); err != nil {
			if errors.Is(err, errFetchPermanent) {
				failure.Kind = "permanent"
			} else if errors.Is(err, errFetchTimeout) {
				failure.Kind = "timeout"
			} else {
				failure = retry.FromError(err, now)
			}
		} else {
			created = append(created, dest)
		}
		if failure.Kind != "" {
			decision := retry.Next(snapshot.Failures, failure, now, time.Time{})
			if !deferrable {
				decision.Stop = true
				decision.NextAt = time.Time{}
			}
			if !decision.Stop {
				cleanup()
				committed, err := feeds.DeferAttachments(ctx, l.db.Store, snapshot, decision, "")
				if err != nil {
					return err
				}
				if !committed {
					return fmt.Errorf("attachment changed during enrichment")
				}
				return &attachmentDeferred{at: decision.NextAt}
			}
			terminal = &decision
			extra.WriteString(unavailableAttachment(att, retry.Notice("Attachment unavailable", decision)))
			continue
		}
		displayName := att.Filename
		if displayName == "" {
			displayName = fname
		}
		transcript := l.transcribeMedia(ctx, dest, att.Mime, langs)
		containerPath := core.ContainerHome + "/media/" + day + "/" + fname
		if transcript != "" {
			fmt.Fprintf(&extra, "\n<attachment path=%q mime=%q filename=%q transcript=%q/>", containerPath, att.Mime, displayName, transcript)
		} else {
			fmt.Fprintf(&extra, "\n<attachment path=%q mime=%q filename=%q/>", containerPath, att.Mime, displayName)
		}
	}
	content := msg.Content + extra.String()
	var committed bool
	if terminal != nil {
		committed, err = feeds.DeferAttachments(ctx, l.db.Store, snapshot, *terminal, content)
	} else {
		committed, err = feeds.CompleteAttachments(ctx, l.db.Store, snapshot, content)
	}
	if err != nil || !committed {
		cleanup()
		if err != nil {
			return err
		}
		return fmt.Errorf("attachment changed during enrichment")
	}
	msg.Content = content
	if terminal == nil {
		msg.Attachments = ""
	}
	*caller = *msg
	return nil
}

// The agent owns the group's tree and can swap a link in after routd's write, so
// a saved attachment is read and removed with no link followed.

func openMedia(root, path string) (*os.File, error) {
	file, err := safefs.OpenFile(root, path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = &os.PathError{Op: "read", Path: path, Err: safefs.ErrNotRegular}
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func removeMedia(root, path string) {
	dir, err := safefs.Pin(root, filepath.Dir(path))
	if err == nil {
		defer dir.Close() //nolint:errcheck // O_PATH fd holds no data
		err = unix.Unlinkat(int(dir.Fd()), filepath.Base(path), 0)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("attachment not removed; check the group's media dir for a link and remove the file by hand", "path", path, "err", err)
	}
}

// transcribeMedia is the transcript of a saved voice or video attachment, or "".
func (l *Loop) transcribeMedia(ctx context.Context, path, mimeType string, langs []string) string {
	voice := l.media.VoiceEnabled && strings.HasPrefix(mimeType, "audio/")
	video := l.media.VideoEnabled && strings.HasPrefix(mimeType, "video/")
	if l.media.WhisperURL == "" || !voice && !video {
		return ""
	}
	file, err := openMedia(l.groupsDir, path)
	if err != nil {
		slog.Warn("attachment not transcribed; the saved file changed, check the group's media dir", "path", path, "err", err)
		return ""
	}
	defer file.Close() //nolint:errcheck // read-only
	name := filepath.Base(path)
	var audio []byte
	if video {
		audio, err = extractVideoAudio(file)
		name, mimeType = strings.TrimSuffix(name, filepath.Ext(name))+"-audio.mp3", "audio/mpeg"
	} else {
		audio, err = io.ReadAll(file)
	}
	if err != nil {
		slog.Warn("attachment not transcribed; check ffmpeg and the groups disk", "path", path, "err", err)
		return ""
	}
	return whisperTranscribe(ctx, l.media.WhisperURL, name, audio, mimeType, langs)
}

type attachmentDeferred struct{ at time.Time }

func (e *attachmentDeferred) Error() string { return errFetchDeferred.Error() }
func (e *attachmentDeferred) Unwrap() error { return errFetchDeferred }

// unavailableAttachment is the ONE renderer for a file that did not arrive:
// the agent is TOLD, otherwise the turn runs on a message that names a file it
// never received and nobody can see anything is missing (BUGS L163).
func unavailableAttachment(att chanlib.InboundAttachment, why string) string {
	name := att.Filename
	if name == "" {
		name = "(unnamed)"
	}
	return fmt.Sprintf("\n<attachment filename=%q mime=%q unavailable=%q/>",
		name, att.Mime, why)
}

// downloadClient fetches inbound attachments. It has no whole-request timeout:
// downloadFile bounds the response headers, then the body by its size.
var downloadClient = &http.Client{}

var (
	fetchHeaderTimeout = 45 * time.Second
	fetchBodyBase      = 30 * time.Second
)

const (
	// fetchBodyRate is the slowest body transfer, in bytes per second, a
	// download is given time for.
	fetchBodyRate = 256 << 10
)

var (
	errFetchPermanent = errors.New("the file is refused")
	errFetchTimeout   = errors.New("attachment download timed out")
	errFetchDeferred  = errors.New("an attachment download failed transiently")
)

// downloadFile writes url's body to dest, a path beneath root that no symlink may cross. An error wrapping errFetchPermanent
// is one a retry cannot fix: a 4xx answer, a body over maxBytes, or a local
// write failure. Every other error is transient.
func downloadFile(ctx context.Context, root, url, dest string, bearer func(context.Context) (string, error), maxBytes int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	deadline := time.AfterFunc(fetchHeaderTimeout, func() { cancel(errFetchTimeout) })
	defer deadline.Stop()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", errFetchPermanent, err)
	}
	if bearer != nil {
		tok, terr := bearer(ctx)
		if terr != nil {
			return fmt.Errorf("service token: %w", terr)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return fetchCause(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		failure := retry.HTTPFailure(resp.StatusCode, resp.Header.Get("Retry-After"), nil, time.Now())
		err := fmt.Errorf("HTTP %d", resp.StatusCode)
		if failure.Kind == "permanent" {
			err = fmt.Errorf("%w: %w", errFetchPermanent, err)
		}
		return &retry.Error{Failure: failure, Err: err}
	}
	size := resp.ContentLength
	if size < 0 {
		size = maxBytes
	}
	deadline.Reset(fetchBodyBase + time.Duration(size/fetchBodyRate)*time.Second)
	f, err := safefs.OpenFile(root, dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("%w: %w", errFetchPermanent, err)
	}
	body := io.Reader(resp.Body)
	if maxBytes > 0 {
		// +1 so a body exactly at the limit reads short and an oversized body
		// trips n > maxBytes instead of truncating.
		body = io.LimitReader(resp.Body, maxBytes+1)
	}
	n, cpErr := io.Copy(f, body)
	if cpErr != nil {
		cpErr = fetchCause(ctx, cpErr)
	}
	if closeErr := f.Close(); cpErr == nil && closeErr != nil {
		cpErr = fmt.Errorf("%w: %w", errFetchPermanent, closeErr)
	}
	if cpErr == nil && maxBytes > 0 && n > maxBytes {
		cpErr = fmt.Errorf("%w: file exceeds %d bytes", errFetchPermanent, maxBytes)
	}
	if cpErr != nil {
		removeMedia(root, dest)
	}
	return cpErr
}

// fetchCause names the deadline that cut a download, which the transport
// reports only as a cancelled context.
func fetchCause(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return fmt.Errorf("%w: %w", cause, err)
	}
	return err
}

func whisperTranscribe(ctx context.Context, baseURL, name string, audio []byte, mimeType string, langs []string) string {
	if len(langs) == 0 {
		langs = []string{""}
	}
	var results []string
	for _, lang := range langs {
		if t := transcribeOnce(ctx, baseURL, name, audio, lang, mimeType); t != "" {
			results = append(results, t)
		}
	}
	return strings.Join(results, "\n")
}

func transcribeOnce(ctx context.Context, baseURL, name string, audio []byte, lang, mimeType string) string {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", mime.FormatMediaType("form-data",
		map[string]string{"name": "file", "filename": name}))
	header.Set("Content-Type", mimeType)
	part, err := form.CreatePart(header)
	if err == nil {
		_, err = part.Write(audio)
	}
	if err == nil && lang != "" {
		err = form.WriteField("language", lang)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		return ""
	}

	url := baseURL + "/inference"
	req, err := http.NewRequestWithContext(ctx, "POST", url, &body)
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		// a failed read still logs the bytes that arrived
		head, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		slog.Warn("whisper refused the transcription", "url", url, "status", resp.StatusCode, "body", string(head))
		return ""
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		// The turn then carries the attachment with no transcript, which reads to
		// the agent as a voice note that said nothing.
		slog.Warn("whisper response will not parse", "url", url, "err", err)
		return ""
	}
	return strings.TrimSpace(out.Text)
}

func readWhisperLanguages(root, groupPath string) []string {
	file, err := openMedia(root, filepath.Join(groupPath, ".whisper-language"))
	if err != nil {
		return nil
	}
	defer file.Close() //nolint:errcheck // read-only
	data, err := io.ReadAll(file)
	if err != nil {
		return nil
	}
	var langs []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if l := strings.TrimSpace(line); l != "" {
			langs = append(langs, l)
		}
	}
	return langs
}

// extractVideoAudio reads the video from its open handle and answers the audio
// from ffmpeg's stdout, so ffmpeg opens no name in the group's tree.
func extractVideoAudio(video *os.File) ([]byte, error) {
	cmd := exec.Command("ffmpeg", "-i", "/proc/self/fd/3", "-vn", "-acodec", "libmp3lame", "-q:a", "4", "-f", "mp3", "pipe:1")
	cmd.ExtraFiles = []*os.File{video}
	return cmd.Output()
}

func sanitizeFilename(name string) string {
	name = filepath.Base(name)
	if name == "." || name == "/" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		if r == '/' || r == '\\' || r == '\x00' {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) > 200 {
		ext := filepath.Ext(s)
		if len(ext) >= 200 {
			s = s[:200]
		} else {
			s = s[:200-len(ext)] + ext
		}
	}
	return s
}

// preferredExts pins canonical extensions the agent's Read tool recognizes:
// mime.ExtensionsByType("image/jpeg") picks .jfif or .jpe depending on the
// host's /etc/mime.types, and Claude cannot load those.
var preferredExts = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
	"audio/ogg":  ".ogg",
	"audio/mpeg": ".mp3",
	"audio/mp4":  ".m4a",
	"video/mp4":  ".mp4",
}

func extFromMime(mimeType, filename string) string {
	if filename != "" {
		if ext := filepath.Ext(filename); ext != "" {
			return strings.ToLower(ext)
		}
	}
	if ext, ok := preferredExts[mimeType]; ok {
		return ext
	}
	exts, _ := mime.ExtensionsByType(mimeType)
	if len(exts) > 0 {
		return exts[0]
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "." + strings.TrimPrefix(mimeType, "image/")
	case strings.HasPrefix(mimeType, "video/"):
		return "." + strings.TrimPrefix(mimeType, "video/")
	case strings.HasPrefix(mimeType, "audio/"):
		return ".mp3"
	}
	return ".bin"
}
