package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"net/http"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/theme"
)

// chatPage is what the one chat page needs from the server. The script reads
// everything else from the URL and the JSON endpoints.
type chatPage struct {
	Mode    string // "user": the signed-in person, "guest": a route token
	Title   string
	Folder  string // guest: the agent the token names
	Token   string // guest only
	Store   string // guest only: the localStorage key suffix, a hash of the token
	Me      string // the key the viewer's own messages carry in frame.by
	Refused string // user: the agent the person asked for and may not open
	Rail    template.HTML
	CSS     template.CSS
	Scripts template.HTML
}

var chatTmpl = template.Must(template.New("chat").Parse(`<!DOCTYPE html><html lang="en"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<title>{{.Title}}</title>
<style>{{.CSS}}</style>
<link rel="stylesheet" href="/assets/chat.css">
{{.Scripts}}
</head><body>
{{.Rail}}
<div id="chat" class="chat" data-mode="{{.Mode}}" data-pane="conv"{{if .Token}} data-token="{{.Token}}"{{end}}{{if .Store}} data-store="{{.Store}}"{{end}}{{if .Me}} data-me="{{.Me}}"{{end}}{{if .Folder}} data-folder="{{.Folder}}"{{end}}{{if .Refused}} data-refused="{{.Refused}}"{{end}}>
<aside class="side" aria-label="Agents and conversations">
{{if eq .Mode "user"}}<h2 id="agents-h">Agents</h2><ul id="agents" aria-labelledby="agents-h"></ul>{{else}}<ul id="agents" hidden></ul>{{end}}
<h2 id="convs-h">Conversations</h2>
<button id="new" type="button" class="btn-secondary">New conversation</button>
<ul id="convs" aria-labelledby="convs-h"></ul>
</aside>
<main class="main">
<header class="head">
<button id="back" type="button" class="btn-secondary back">‹ Conversations</button>
<div class="who"><h1 id="title">{{.Title}}</h1><p id="subtitle" class="dim"></p></div>
<button id="stop" type="button" class="btn-secondary" hidden>Stop</button>
</header>
{{if not .Refused}}<p class="dim aud">Shared with everyone who can open this agent.</p>{{end}}
<div id="thread" role="log" aria-live="polite" aria-label="Conversation"><button id="older" type="button" class="btn-secondary older" hidden>Show older messages</button>{{if .Refused}}<div class="banner-err">You do not have access to {{.Refused}}. <a href="/me/">Back to your agents</a></div>{{end}}</div>
<button id="jump" type="button" class="btn-secondary jump" hidden>New messages</button>
<p id="err" role="alert" class="err" hidden></p>
<form id="composer" class="composer">
<label for="msg" class="sr-only">Message</label>
<ul id="files" class="files" aria-label="Attached files" hidden></ul>
{{if eq .Mode "user"}}<button id="attach" type="button" class="btn-secondary attach" aria-label="Attach files" hidden{{if .Refused}} disabled{{end}}><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 11.5l-8.6 8.6a5.5 5.5 0 0 1-7.8-7.8l8.6-8.6a3.7 3.7 0 0 1 5.2 5.2l-8.6 8.6a1.8 1.8 0 0 1-2.6-2.6l7.9-7.9"/></svg></button>
<input id="picker" type="file" multiple hidden>{{end}}
<textarea id="msg" rows="1" placeholder="Write a message"{{if .Refused}} disabled{{end}}></textarea>
<button id="send" type="submit"{{if .Refused}} disabled{{end}}>Send</button>
</form>
</main>
</div>
<script src="/assets/chat.js" defer></script>
</body></html>`))

// storeKey names a guest's browser-storage entry without the link in it.
func storeKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:16])
}

// senderSecret keys senderKey: webd's own AUTHD_SERVICE_KEY, which is in webd's
// environment already and nobody else's, so a key cannot be recomputed from a
// guessed sub or address. Empty in local dev.
var senderSecret []byte

// senderKey names a sender in frames without exposing the sender's id.
func senderKey(sender string) string {
	mac := hmac.New(sha256.New, senderSecret)
	mac.Write([]byte(auth.BareSub(sender)))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

// shellCSS is the dash's stylesheet with the instance's accent, so the chat
// reads as part of the dash.
func (s *server) shellCSS() template.CSS {
	css := theme.CSS + theme.ShellCSS
	if s.cfg.accent != "" {
		css += ":root{--accent:" + s.cfg.accent + "}"
	}
	return template.CSS(css)
}

// writeChatPage renders the one chat page. The signed-in page and the guest
// page are this template with a different mode.
func (s *server) writeChatPage(w http.ResponseWriter, status int, p chatPage) {
	p.CSS = s.shellCSS()
	p.Scripts = template.HTML(theme.ThemeScript + theme.ToggleScript)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = chatTmpl.Execute(w, p)
}

// handleChatPage serves GET /me/: the chat of the signed-in person, in the
// dash shell. The agent and conversation come from ?folder= and ?topic=.
func (s *server) handleChatPage(w http.ResponseWriter, r *http.Request) {
	sub := userSub(r)
	p := chatPage{Mode: "user", Title: s.cfg.assistant, Me: senderKey(userSub(r)), Rail: template.HTML(s.rail(r, sub))}
	status := http.StatusOK
	if f := strings.Trim(r.URL.Query().Get("folder"), "/"); f != "" && !s.mayFolder(r, f) {
		p.Refused, p.Title, status = f, f, http.StatusForbidden
	}
	s.writeChatPage(w, status, p)
}

// rail is the dash's icon rail for the chat page. Operators see the same
// links as in the dash.
func (s *server) rail(r *http.Request, sub string) string {
	links := append([]theme.NavLink(nil), theme.NavLinks...)
	links[0].Label = s.cfg.assistant
	name := userName(r)
	if name == "" {
		_, name, _ = strings.Cut(sub, ":")
		if name == "" {
			name = sub
		}
	}
	operator := auth.IsOperatorSub(s.stRoutd, auth.BareSub(sub))
	profile := name
	if operator {
		profile += " (operator)"
	}
	return theme.Rail(links, r.URL.Path, operator, profile)
}
