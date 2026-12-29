package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/kronael/arizuko/dashd/dashstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/secrets"
)

// logins.go signs the operator's account in to a model service with the
// vendor's own CLI, which runed runs (runed/README.md § Endpoints).

const maxLoginEvent = 1 << 20

// loginState is the last event of one sign-in. isCodeSent hides the code form
// while the CLI checks what the person pasted.
type loginState struct {
	event      runedv1.LoginEvent
	id         string
	isCodeSent bool
	cancel     context.CancelFunc
}

// loginStates holds the sign-ins of this process by account and service. A
// restart ends them; the person starts again.
type loginStates struct {
	mu sync.Mutex
	m  map[string]*loginState
}

func loginKey(sub, service string) string { return sub + "\x00" + service }

// start registers a sign-in and ends the one it replaces.
func (l *loginStates) start(key string, cancel context.CancelFunc) *loginState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if old := l.m[key]; old != nil {
		old.cancel()
	}
	if l.m == nil {
		l.m = map[string]*loginState{}
	}
	state := &loginState{event: runedv1.LoginEvent{Kind: runedv1.LoginStarted}, cancel: cancel}
	l.m[key] = state
	return state
}

// set records an event. The first final one stands: what a canceled sign-in says
// afterwards is no news.
func (l *loginStates) set(state *loginState, event runedv1.LoginEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state.event.Kind == runedv1.LoginDone || state.event.Kind == runedv1.LoginFailed {
		return
	}
	if event.ID != "" {
		state.id = event.ID
	}
	event.Credential = ""
	state.event = event
}

func (l *loginStates) setCodeSent(state *loginState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state.isCodeSent = true
}

func (l *loginStates) snapshot(key string) (loginState, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state := l.m[key]
	if state == nil {
		return loginState{}, false
	}
	return *state, true
}

// codeTarget returns the sign-in that waits for a pasted code and its id at
// runed, or nil.
func (l *loginStates) codeTarget(key string) (*loginState, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state := l.m[key]
	if state == nil || state.event.Kind != runedv1.LoginChallenge {
		return nil, ""
	}
	return state, state.id
}

// finish runs store for a sign-in that is still the current one, so a sign-out
// or a newer sign-in cannot be undone by an older one that completes.
func (l *loginStates) finish(key string, state *loginState, store func() error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[key] != state {
		return errors.New("this sign-in was replaced")
	}
	return store()
}

func (l *loginStates) remove(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if state := l.m[key]; state != nil {
		state.cancel()
		delete(l.m, key)
	}
}

// loginRequest is the entry every /dash/me/logins route shares. ok=false means
// the response is already written.
func (d *dash) loginRequest(w http.ResponseWriter, r *http.Request) (sub string, login secrets.Login, ok bool) {
	if !d.requireOperator(w, r) {
		return "", secrets.Login{}, false
	}
	if r.Method != http.MethodGet && !requireSameOrigin(w, r) {
		return "", secrets.Login{}, false
	}
	login, ok = secrets.LoginOf(r.PathValue("service"))
	if !ok {
		http.Error(w, "unknown service", http.StatusNotFound)
		return "", secrets.Login{}, false
	}
	return reviewerSub(r), login, true
}

// whatsappService is the one service `/login` names that is no person's account.
const whatsappService = "whatsapp"

// handleLogin is where `/login <service>` leads. A word that names no service
// leads to the list of them all.
func (d *dash) handleLogin(w http.ResponseWriter, r *http.Request) {
	service := r.PathValue("service")
	if service == whatsappService {
		http.Redirect(w, r, whatsappPairPath, http.StatusSeeOther)
		return
	}
	if _, ok := secrets.LoginOf(service); !ok {
		http.Redirect(w, r, "/dash/me/connections", http.StatusSeeOther)
		return
	}
	sub, login, ok := d.loginRequest(w, r)
	if !ok {
		return
	}
	pageTopFor(w, r, "Sign in to "+login.Service,
		crumb{"/dash/me/connections", "Connections"},
		crumb{"", login.Service},
	)
	_, _ = fmt.Fprintf(w, `<p class="dim">The agent uses this %s account for the messages you send. Other people's messages do not use it.</p>`, esc(login.Service))
	d.renderLogin(w, sub, login)
	pageClose(w, r)
}

func (d *dash) handleLoginStatus(w http.ResponseWriter, r *http.Request) {
	sub, login, ok := d.loginRequest(w, r)
	if ok {
		d.renderLogin(w, sub, login)
	}
}

func (d *dash) handleLoginStart(w http.ResponseWriter, r *http.Request) {
	sub, login, ok := d.loginRequest(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	state := d.signIns.start(loginKey(sub, login.Service), cancel)
	go func() {
		defer cancel()
		if err := d.runLogin(ctx, sub, login, state); err != nil {
			slog.Warn("login failed", "sub", sub, "service", login.Service, "err", err)
			d.signIns.set(state, runedv1.LoginEvent{Kind: runedv1.LoginFailed, Error: err.Error()})
		}
	}()
	slog.Info("login started", "sub", sub, "service", login.Service)
	d.renderLogin(w, sub, login)
}

func (d *dash) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	sub, login, ok := d.loginRequest(w, r)
	if !ok {
		return
	}
	code := strings.TrimSpace(r.FormValue("code"))
	state, id := d.signIns.codeTarget(loginKey(sub, login.Service))
	if state == nil || code == "" {
		http.Error(w, "no sign-in waits for this code", http.StatusBadRequest)
		return
	}
	if err := d.sendLoginCode(r.Context(), id, code); err != nil {
		d.signIns.set(state, runedv1.LoginEvent{Kind: runedv1.LoginFailed, Error: err.Error()})
		state.cancel()
	} else {
		d.signIns.setCodeSent(state)
	}
	d.renderLogin(w, sub, login)
}

func (d *dash) sendLoginCode(ctx context.Context, id, code string) error {
	body, status, err := d.bearerCall(ctx, d.runedURL, http.MethodPost,
		"/v1/logins/"+id+"/code", runedv1.LoginCodeRequest{Code: code})
	if err != nil {
		return fmt.Errorf("could not reach runed: %w", err)
	}
	if status != http.StatusOK {
		return errors.New(upstreamErr("runed", status, body))
	}
	return nil
}

func (d *dash) handleLoginDelete(w http.ResponseWriter, r *http.Request) {
	sub, login, ok := d.loginRequest(w, r)
	if !ok {
		return
	}
	d.signIns.remove(loginKey(sub, login.Service))
	err := secrets.DeleteSecretRow(d.secretStore(), secrets.ScopeUser, sub, login.Key)
	if err != nil && !errors.Is(err, secrets.ErrSecretNotFound) {
		slog.Warn("login delete", "sub", sub, "service", login.Service, "err", err)
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	if err == nil {
		emitSecretDelete(sub, login.Key)
	}
	d.renderLogin(w, sub, login)
}

// runLogin follows one sign-in at runed to its end and stores the credential.
func (d *dash) runLogin(ctx context.Context, sub string, login secrets.Login, state *loginState) error {
	stream, err := d.openLogin(ctx, login.Service)
	if err != nil {
		return err
	}
	defer stream.Close() //nolint:errcheck // read to its end or abandoned
	lines := bufio.NewScanner(stream)
	lines.Buffer(nil, maxLoginEvent)
	for lines.Scan() {
		var event runedv1.LoginEvent
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			return fmt.Errorf("read runed's answer: %w", err)
		}
		if event.Kind == runedv1.LoginDone {
			err := d.signIns.finish(loginKey(sub, login.Service), state, func() error {
				return secrets.PutSecretRow(d.secretStore(), secrets.ScopeUser, sub, login.Key, event.Credential)
			})
			if err != nil {
				return fmt.Errorf("store the login: %w", err)
			}
			emitSecretSet(sub, login.Key)
			slog.Info("login stored", "sub", sub, "service", login.Service)
		}
		d.signIns.set(state, event)
		if event.Kind == runedv1.LoginDone || event.Kind == runedv1.LoginFailed {
			return nil
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("read runed's answer: %w", err)
	}
	return errors.New("the sign-in ended without a result")
}

// openLogin starts the sign-in; the caller closes the event stream.
func (d *dash) openLogin(ctx context.Context, service string) (io.ReadCloser, error) {
	resp, err := d.openBearer(ctx, d.runedURL, http.MethodPost, "/v1/logins", runedv1.LoginRequest{Service: service}, "")
	if err != nil {
		return nil, fmt.Errorf("could not reach runed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close() //nolint:errcheck // the answer is an error either way
		text, _ := io.ReadAll(io.LimitReader(resp.Body, maxLoginEvent))
		return nil, errors.New(upstreamErr("runed", resp.StatusCode, text))
	}
	return resp.Body, nil
}

// renderLogin writes the one block of the page that changes. It polls itself
// while the CLI works, and stands still while the person has a code to paste.
func (d *dash) renderLogin(w http.ResponseWriter, sub string, login secrets.Login) {
	path := "/dash/login/" + login.Service
	state, found := d.signIns.snapshot(loginKey(sub, login.Service))
	button := func(label string) string {
		return fmt.Sprintf(`<p><button type="button" hx-post="%s/start" hx-target="#login" hx-swap="outerHTML">%s</button></p>`, path, label)
	}
	var body string
	isWaiting := false
	switch {
	case found && state.event.Kind == runedv1.LoginStarted:
		isWaiting = true
		body = `<p>Starting the sign-in…</p>`
	case found && state.event.Kind == runedv1.LoginChallenge:
		isWaiting = state.event.Code != "" || state.isCodeSent
		body = renderChallenge(path, state)
	case found && state.event.Kind == runedv1.LoginFailed:
		body = `<div class="banner-err">Sign-in failed: ` + esc(state.event.Error) + `</div>` + button("Try again")
	default:
		body = d.renderStoredLogin(sub, login, button)
	}
	poll := ""
	if isWaiting {
		poll = fmt.Sprintf(` hx-get="%s/status" hx-trigger="every 2s" hx-swap="outerHTML"`, path)
	}
	_, _ = fmt.Fprintf(w, `<div id="login"%s>%s</div>`, poll, body)
}

func renderChallenge(path string, state loginState) string {
	link := fmt.Sprintf(`<li><a href="%s" target="_blank" rel="noopener noreferrer">Open the sign-in page</a> and sign in.</li>`, esc(state.event.URL))
	if state.event.Code != "" {
		return `<ol>` + link + `<li>Enter this code there: <strong class="code-xl">` + esc(state.event.Code) + `</strong></li></ol>` +
			`<p class="dim">This page updates when you are done. The code works for 15 minutes.</p>`
	}
	if state.isCodeSent {
		return `<p>Checking the code…</p>`
	}
	return `<ol>` + link + `<li>Copy the code it shows and paste it here.</li></ol>` +
		fmt.Sprintf(`<form hx-post="%s/code" hx-target="#login" hx-swap="outerHTML">`, path) +
		htmlFormRow("Code", `<input type="text" name="code" autocomplete="off" required size="40">`) +
		`<p><button type="submit">Finish</button></p></form>`
}

func (d *dash) renderStoredLogin(sub string, login secrets.Login, button func(string) string) string {
	err := d.ds().UserSecretExists(sub, login.Key)
	if errors.Is(err, dashstore.ErrSecretMissing) {
		return button("Sign in")
	}
	if err != nil {
		slog.Warn("login read", "sub", sub, "service", login.Service, "err", err)
		return `<div class="banner-err">Could not read your logins.</div>`
	}
	return `<p><span class="dot dot-ok"></span>Signed in.</p>` + button("Sign in again") +
		fmt.Sprintf(`<p><button type="button" class="btn btn-danger" hx-delete="/dash/login/%s" hx-target="#login" hx-swap="outerHTML">Sign out</button></p>`, login.Service)
}

// renderLoginList is the connections page's list of everything `/login` opens.
func renderLoginList() string {
	var rows [][]string
	add := func(service, use string) {
		rows = append(rows, []string{`<a href="/dash/login/` + service + `">` + service + `</a>`, use})
	}
	for _, login := range secrets.Logins {
		add(login.Service, "Your own account. The agent uses it for the messages you send.")
	}
	add(whatsappService, "The number the bot answers on.")
	return htmlSection("Sign in", htmlTable([]string{"Service", "Used for"}, rows))
}
