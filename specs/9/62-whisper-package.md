---
status: partial
---

# specs/9/62 — speech to text ships as the `whisper` package

A service package `whisper` runs arizuko's own transcription image beside
`kokoro`. routd sends each inbound voice note to it and writes the text into
the `transcript=` attribute of the attachment, as it does today. The release
then carries both halves of voice: `ttsd` and `kokoro` speak, `whisper`
listens.

This spec is `partial`. The wire is built (`L979` fixed in
`590b7b1fe43ab7c0ca58c248b8c3b3930c6c3d35`): `transcribeOnce` posts the
multipart form to `/inference`, sends no model, and logs each non-200 answer.
routd no longer reads `WHISPER_MODEL`. Acceptance 1 and 2 pass. Not built:
the bearer token, the package files, the removal of `Config.WhisperModel` and
the `[voice]` model line, the `acquire` skill section and the retirement of
the host unit. Acceptance 5 and 6 need a release on krons.

## Voice transcription returns no text on both live instances

krons and sloth set `MEDIA_ENABLED`, `VOICE_TRANSCRIPTION_ENABLED` and
`WHISPER_BASE_URL=http://host.docker.internal:8178`. That address is the host
unit `/etc/systemd/system/whisper.service`, which runs the image
`kanipi-whisper`. Nothing in this repository starts, pins or upgrades the
unit. Three defects follow from the split, all measured:

- **The wire does not match** (BUGS `L979`). routd POSTs the raw audio to
  `/v1/audio/transcriptions` (`routd/enrich.go:347`). The server routes only
  `POST /inference`, a multipart form: its `openapi.json` lists
  `['/inference']` and the routd path answers 404 (2026-11-30). routd reads
  any non-200 as "no transcript", so every voice note reaches the agent with
  no text.
- **The model has two owners** (BUGS `L514`). routd sends `model=turbo`
  (`core/config.go:33`). The server loads one model from its own
  `WHISPER_MODEL` at start and ignores the request field. `large-v3` cost
  3.0 GB, almost all in swap, until the operator edited the unit to
  `large-v3-turbo` (1.53 GiB). The edit lives in a unit file outside the
  repo, so a re-provision of the host can bring `large-v3` back.
- **A skill calls an address the guest never gets** (BUGS `L437`).
  `ant/skills/acquire/SKILL.md:39-42` tells the agent to curl
  `$WHISPER_BASE_URL/inference`. `turnEnv` (`runed/render.go:102`) emits no
  such key, so the call goes nowhere.

The server code already lives in the repo: `sidecar/whisper/main.py` is the
image's `/app/main.py` plus a bearer check. It is built by hand
(`sidecar/README.md` § "Build") and no package runs it.

## Where it fits

```
┌─────────┐ voice note ┌──────────────────────────────┐ <attachment … transcript=…> ┌──────┐
│ adapter ├───────────►│ routd enrich                 ├────────────────────────────►│ turn │
└─────────┘            │ transcribeOnce (changed)     │                             └──────┘
                       └──────────────┬───────────────┘
                                      │ POST /inference, multipart file + language,
                                      │ Authorization: Bearer (changed)
                     ┌────────────────┴─────────────────┐
                     ▼                                  ▼
┌───────────────────────────────────────┐  ┌────────────────────────────────────┐
│ whisper service package (new)         │  │ host whisper.service,              │
│ image arizuko-whisper from            │  │ kanipi-whisper on :8178 (removed)  │
│ sidecar/whisper, :8080,               │  └────────────────────────────────────┘
│ WHISPER_MODEL=large-v3-turbo          │
└───────────────────────────────────────┘
┌───────────────────────────────────────────────────┐
│ ant/skills/acquire § Audio transcription (removed) │
└───────────────────────────────────────────────────┘
```

The package follows `ttsd` and `kokoro`
(`template/services/ttsd/arizuko.yml`, `template/services/kokoro/`): a compose
fragment, a manifest whose `env` defaults point routd at the service, and a
scoped `env/whisper.env`. No daemon, resource or table is added. The guest
gets no new key and no new address.

```yaml
- path: template/services/whisper/arizuko.yml (new)
  job: the package manifest; installing it points routd at the service
  names:
    - "env: WHISPER_BASE_URL default http://whisper:8080"
    - "env: WHISPER_MODEL default large-v3-turbo"
    - "env: WHISPER_AUTH_TOKEN generate: true"
    - "env: VOICE_TRANSCRIPTION_ENABLED default 'true'"
  never: sets MEDIA_ENABLED; downloading attachments stays the operator's switch
- path: template/services/whisper/whisper.yml (new)
  job: the compose fragment
  names:
    - "image arizuko-whisper:latest, command uvicorn main:app --host 0.0.0.0 --port 8080"
    - "env_file ../env/whisper.env, mem_limit 2g"
  never: reads the shared .env
- path: compose/compose.go (changed)
  job: scoped env keys per daemon
  names:
    - 'daemonKeys["whisper"] = {WHISPER_MODEL, WHISPER_AUTH_TOKEN}'
    - "routd: WHISPER_AUTH_TOKEN added, WHISPER_MODEL removed"
    - "runed: WHISPER_BASE_URL and WHISPER_MODEL removed"
  never: hands WHISPER_* to the guest
- path: routd/enrich.go (changed)
  job: posts one attachment to the transcription service
  names:
    - "transcribeOnce(ctx, baseURL, token, path, lang, mime string) string"
    - "mediaConfig.WhisperToken (new), mediaConfig.WhisperModel (removed)"
  never: chooses the model
- path: routd/cmd/routd/main.go (changed)
  job: reads WHISPER_AUTH_TOKEN; stops reading WHISPER_MODEL
- path: core/config.go (changed)
  job: DefaultWhisperModel and Config.WhisperModel (removed)
- path: container/runner.go (changed)
  job: WriteGatewayCaps writes "[voice] enabled" without a model line
- path: Makefile (changed)
  job: "images" builds arizuko-whisper from sidecar/whisper
- path: sidecar/README.md (changed)
  job: names the package as the one way the image runs
- path: ant/skills/acquire/SKILL.md (changed)
  job: the "Audio transcription" section and the transcription words of its description (removed)
```

## The wire is the server's `/inference`

The server code is the code that runs in production today. routd changes to
its shape, never the reverse.

```go
// routd/enrich.go:340-357 — current
func transcribeOnce(ctx context.Context, baseURL, model, path, lang, mime string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	url := baseURL + "/v1/audio/transcriptions"
	req, err := http.NewRequestWithContext(ctx, "POST", url, f)
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", mime)
	q := req.URL.Query()
	q.Set("model", model)
	if lang != "" {
		q.Set("language", lang)
	}
	req.URL.RawQuery = q.Encode()
```

Proposed:

```go
func transcribeOnce(ctx context.Context, baseURL, token, path, lang, mime string) string {
	// multipart/form-data: part "file" carries the audio with its mime type,
	// field "language" is present only when lang != "".
	url := baseURL + "/inference"
	req, err := http.NewRequestWithContext(ctx, "POST", url, body)
	// ...
	req.Header.Set("Content-Type", form.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// A non-200 answer logs once at WARN with the URL and the status,
	// then returns "" as today.
```

The response `{text, language}` already decodes into the `Text` field that
`transcribeOnce` reads (`routd/enrich.go:368-376`), so the parse does not
change. The non-200 log is the one behaviour this spec adds beyond the
shape: `L979` stayed invisible because the failure wrote nothing.

**Why `/inference` and not an OpenAI-shaped path.** The image that serves
krons and sloth speaks `/inference`, and the repo already holds that code.
An OpenAI-shaped server would need a new image, a model download step and a
`model` field routd must fill, which brings `L514` back. The one caveat:
routd can then not point at OpenAI's cloud or a LiteLLM gateway without a
code change. No instance asks for that today.

## The server owns the model

```go
// core/config.go:33 — current
DefaultWhisperModel  = "turbo"
```

```go
// container/runner.go:179-183 — current
func WriteGatewayCaps(groupDir string, cfg *core.Config) {
	var b strings.Builder
	fmt.Fprintf(&b, "[voice]\nenabled = %v\nmodel = %q\n\n",
		cfg.VoiceEnabled, cfg.WhisperModel)
```

Proposed: `DefaultWhisperModel`, `Config.WhisperModel` and the `model` line
of `[voice]` are removed. `WHISPER_MODEL` is read by one process, the
`whisper` container, from `env/whisper.env`. The package default is
`large-v3-turbo`, the model the operator chose on 2026-10-21 and measured at
1.53 GiB. The fragment's `mem_limit: 2g` makes a larger model fail at its
own start, in its own container, and never swap the guests out.

## The guest does not transcribe

`ant/skills/acquire/SKILL.md:37-49` loses its "Audio transcription" section,
and its description at `:4-5` loses "transcribe (whisper)" and "transcribe
this". Audio that arrives
in a chat is transcribed by routd before the turn and reaches the agent as
`transcript=` (`routd/enrich.go:188`). Audio the agent downloads itself is
not transcribed. That path never worked (`L437`), so no agent loses a
capability it had. The guest gets no `WHISPER_BASE_URL`. `L437` records why:
the address is internal, so the turn's egress proxy is not in the path, and
the key would give every turn an ungated host service.

## The host unit retires after the package answers

The operator installs the package on krons, then on sloth, with
`arizuko package add -i <inst> whisper` and a restart. The instance `.env`
then drops its `WHISPER_BASE_URL` line so the package default applies. The
operator then stops and disables `whisper.service`, removes the unit file
and removes the `kanipi-whisper` image. Each step is an action on a live
host, so each waits for the owner.

## Acceptance

1. `go test ./routd/ -run 'Voice|Media|Transcribe'` passes against a fake
   server that answers only `POST /inference` with a multipart `file` part,
   and the same test fails with the current `transcribeOnce`.
2. A routd test with a server that answers 404 asserts one WARN line that
   names the URL and the status.
3. `go test ./compose/` asserts that `env/whisper.env` holds `WHISPER_MODEL`
   and `WHISPER_AUTH_TOKEN` and no `commonKeys` secret, and that
   `env/runed.env` holds no `WHISPER_` key.
4. `git grep -n 'WHISPER_BASE_URL' -- ant/` returns nothing.
5. On krons, a voice note sent in Telegram reaches the turn with a non-empty
   `transcript=` attribute, read from the session transcript
   (`groups/<folder>/.claude/projects/-home-node/<session>.jsonl`).
6. On krons, `docker stats` shows the `whisper` container under 2 GiB after
   that note.

## Estimate

One to two days: the routd request and its tests, the two fragment files,
the compose key lists, the removals, the web pages `concepts/voice.html` and
`reference/env.html`. The live install on krons and sloth is the owner's
step and is not counted.

## Open questions

1. **The service token.** `sidecar/whisper/Dockerfile:6-8` binds to
   `127.0.0.1` and allows `0.0.0.0` only with `WHISPER_AUTH_TOKEN` set. The
   package must bind `0.0.0.0` on the compose network. `kokoro` runs on the same network with
   no token (`template/services/kokoro/kokoro.yml`). Keep the token, which
   costs one generated key that routd reads, or drop the image's rule and run
   open like `kokoro`? **Recommendation: keep the token.** The image's own
   rule asks for it, and it keeps the service routd's even if a guest finds a
   path to the compose network.
2. **Audio the agent downloads.** A podcast fetched with `yt-dlp` gets no
   transcript after this spec. Give the turn a transcription tool on the
   routd MCP socket, which reuses `transcribeOnce` under a grant, or leave it
   out? **Recommendation: leave it out** until a group asks; no group has
   used the path, because it never worked.
