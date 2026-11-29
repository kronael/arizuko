package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/dashd/dashstore"
	"github.com/kronael/arizuko/store"
)

const maxSecretValueBytes = 8 << 10 // 8 KiB ceiling per secret value.

type keyPage string

const (
	secretsPage keyPage = "secrets"
	envPage     keyPage = "env"
)

func (p keyPage) path() string  { return "/dash/me/" + string(p) }
func (p keyPage) label() string { return "me_" + string(p) }

// notEnvProfileKeySuffix is appended to every rejection across all three
// verbs (create/update/delete) so a fourth cannot invent a fifth wording
// (BUGS F22: POST already carried the pointer, PATCH/DELETE truncated it).
const notEnvProfileKeySuffix = ": not an env-profile key — use /dash/me/secrets for capability keys"

var envProfileKeyList = sortedEnvProfileKeys()

func sortedEnvProfileKeys() []string {
	out := make([]string, 0, len(store.EnvProfileKeys))
	for k := range store.EnvProfileKeys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (p keyPage) refusal(key string) string {
	_, model := store.EnvProfileKeys[key]
	switch {
	case p == envPage && !model:
		return key + notEnvProfileKeySuffix
	case p == envPage:
		return ""
	case !store.ValidSecretKey(key):
		return "key: must match ^[A-Z][A-Z0-9_]*$"
	case model:
		return key + ": model API key — use /dash/me/env"
	}
	return ""
}

// userSecretWrite is the entry every /dash/me/env and /dash/me/secrets
// mutation shares: the verified caller, the same-origin guard, the sealed
// store. ok=false means the response is already written.
func (d *dash) userSecretWrite(w http.ResponseWriter, r *http.Request) (sub string, ss *store.Store, ok bool) {
	sub, ok = requireUser(w, r)
	if !ok {
		return "", nil, false
	}
	if !requireSameOrigin(w, r) {
		return "", nil, false
	}
	return sub, d.secretStore(), true
}

// secretItem is a stored secret's name and date, the whole of what the /dash/me
// surfaces are allowed to show.
type secretItem = dashstore.SecretKey

func (d *dash) handleMeSecrets(w http.ResponseWriter, r *http.Request) {
	d.listUserKeys(w, r, secretsPage)
}

func (d *dash) handleMeSecretCreate(w http.ResponseWriter, r *http.Request) {
	d.createUserKey(w, r, secretsPage)
}

func (d *dash) handleMeSecretUpdate(w http.ResponseWriter, r *http.Request) {
	d.updateUserKey(w, r, secretsPage)
}

func (d *dash) handleMeSecretDelete(w http.ResponseWriter, r *http.Request) {
	d.deleteUserKey(w, r, secretsPage)
}

func (d *dash) handleMeEnv(w http.ResponseWriter, r *http.Request) {
	d.listUserKeys(w, r, envPage)
}

func (d *dash) handleMeEnvCreate(w http.ResponseWriter, r *http.Request) {
	d.createUserKey(w, r, envPage)
}

func (d *dash) handleMeEnvUpdate(w http.ResponseWriter, r *http.Request) {
	d.updateUserKey(w, r, envPage)
}

func (d *dash) handleMeEnvDelete(w http.ResponseWriter, r *http.Request) {
	d.deleteUserKey(w, r, envPage)
}

// listUserKeys serves the user's key list: an HTML management page for a
// browser (Accept: text/html) and JSON for API callers. Values are never
// returned on either surface.
func (d *dash) listUserKeys(w http.ResponseWriter, r *http.Request, p keyPage) {
	sub, ok := requireUser(w, r)
	if !ok {
		return
	}
	items, err := d.userKeys(sub, p)
	if err != nil {
		slog.Warn(p.label()+" list", "sub", sub, "err", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		if p == envPage {
			d.renderEnvPage(w, r, items)
		} else {
			d.renderSecretsPage(w, r, items)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{string(p): items})
}

func (d *dash) userKeys(sub string, p keyPage) ([]secretItem, error) {
	if p == envPage {
		return d.ds().UserEnvKeys(sub, envProfileKeyList)
	}
	return d.ds().UserSecretKeys(sub)
}

// renderSecretsPage renders the BYOA management page: a key/created table with a
// per-row delete button + an add form. No values displayed. The delete button
// fires DELETE /dash/me/secrets/{key} via fetch (same-origin → passes the CSRF
// guard) and reloads. esc() guards every interpolated key.
func (d *dash) renderSecretsPage(w http.ResponseWriter, r *http.Request, items []secretItem) {
	pageTopFor(w, r, "API keys")
	_, _ = fmt.Fprint(w, `<p class="dim">Your personal API keys. They override the group's keys when the agent runs for you. Once saved, a key's value is hidden — you can replace it but never read it back.</p>`)
	_, _ = fmt.Fprint(w, `<p><a href="/dash/me/connections">OAuth connections &rarr;</a> — connect a provider instead of pasting a token.</p>`)

	if len(items) == 0 {
		_, _ = fmt.Fprint(w, `<p class="empty">No API keys yet.</p>`)
	} else {
		var rows [][]string
		for _, it := range items {
			rows = append(rows, []string{`<code>` + esc(it.Key) + `</code>`, esc(it.CreatedAt), deleteKeyButton(it.Key)})
		}
		// "Updated" not "Added": created_at is reset on every upsert (PutSecretRow
		// ON CONFLICT), so it reflects the last write, not first-create.
		_, _ = fmt.Fprint(w, htmlTable([]string{"Key", "Updated", ""}, rows))
	}

	_, _ = fmt.Fprint(w, htmlSection("Add a key", keyForm(
		`<input type="text" name="key" placeholder="GITHUB_TOKEN" pattern="[A-Z][A-Z0-9_]*" title="uppercase letters, digits, underscore" required size="40">`)))

	_, _ = fmt.Fprint(w, keyPageScript(secretsPage))
	pageClose(w, r)
}

// renderEnvPage renders the model-API-key management page.
func (d *dash) renderEnvPage(w http.ResponseWriter, r *http.Request, items []secretItem) {
	pageTopFor(w, r, "Model API keys")
	_, _ = fmt.Fprint(w, `<p class="dim">Your personal model API keys — injected into your agent container at spawn. They override the platform key. Once saved, the value is hidden; replace to update.</p>`)

	set := map[string]string{}
	for _, it := range items {
		set[it.Key] = it.CreatedAt
	}

	// Show all env-profile keys; those set by the user are editable rows,
	// those not set show the operator fallback note.
	var rows [][]string
	for _, k := range envProfileKeyList {
		if at, ok := set[k]; ok {
			rows = append(rows, []string{`<code>` + esc(k) + `</code>`, esc(at), deleteKeyButton(k)})
		} else {
			rows = append(rows, []string{`<code>` + esc(k) + `</code>`, `<span class="dim">platform key active</span>`, ""})
		}
	}
	_, _ = fmt.Fprint(w, htmlTable([]string{"Key", "Updated", ""}, rows))

	_, _ = fmt.Fprint(w, htmlSection("Set a key", keyForm(`<select name="key">`+envKeyOptions(set)+`</select>`)))

	_, _ = fmt.Fprint(w, keyPageScript(envPage))
	pageClose(w, r)
}

func envKeyOptions(set map[string]string) string {
	var b strings.Builder
	for _, k := range envProfileKeyList {
		label := k
		if _, ok := set[k]; ok {
			label += " (replace)"
		}
		b.WriteString(`<option value="` + esc(k) + `">` + esc(label) + `</option>`)
	}
	return b.String()
}

func deleteKeyButton(key string) string {
	return fmt.Sprintf(
		`<button type="button" class="btn btn-danger" onclick="delKey('%s')">delete</button>`,
		esc(key))
}

func keyForm(nameInput string) string {
	return `<form onsubmit="return addKey(event)">` +
		htmlFormRow("Name", nameInput) +
		htmlFormRow("Value", `<input type="password" name="value" autocomplete="off" required size="40">`) +
		`<p><button type="submit">save</button></p>` +
		`</form>` +
		`<p id="key-err" class="banner-err" style="display:none"></p>`
}

// keyPageScript drives the add/delete forms with fetch (same-origin → CSRF
// guard passes). Keys are URL-encoded into the path; the server re-validates the
// key and the value, so the client checks are UX only.
func keyPageScript(p keyPage) string {
	return fmt.Sprintf(`<script>
async function addKey(e){
  e.preventDefault();
  var f=e.target, err=document.getElementById('key-err');
  err.style.display='none';
  var res=await fetch('%[1]s',{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({key:f.key.value,value:f.value.value})});
  if(res.ok){location.reload();}
  else{err.textContent=await res.text();err.style.display='block';}
  return false;
}
async function delKey(k){
  if(!confirm('Delete '+k+'?'))return;
  var res=await fetch('%[1]s/'+encodeURIComponent(k),{method:'DELETE'});
  if(res.ok){location.reload();}
  else{var err=document.getElementById('key-err');err.textContent=await res.text();err.style.display='block';}
}
</script>`, p.path())
}

type secretWriteBody struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func parseSecretBody(w http.ResponseWriter, r *http.Request) (secretWriteBody, error) {
	var body secretWriteBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSecretValueBytes+1024)).Decode(&body); err != nil {
		return body, err
	}
	body.Key = strings.TrimSpace(body.Key)
	if body.Value == "" {
		return body, errors.New("value: empty value rejected")
	}
	if len(body.Value) > maxSecretValueBytes {
		return body, fmt.Errorf("value: exceeds %d bytes", maxSecretValueBytes)
	}
	return body, nil
}

func (d *dash) createUserKey(w http.ResponseWriter, r *http.Request, p keyPage) {
	sub, ss, ok := d.userSecretWrite(w, r)
	if !ok {
		return
	}
	body, err := parseSecretBody(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if refusal := p.refusal(body.Key); refusal != "" {
		http.Error(w, refusal, http.StatusBadRequest)
		return
	}
	// Seal at rest via secretStore (SECRETS_KEY keyring): PutSecretRow upserts the
	// `v2:` ciphertext — the same encoding routd's broker reads back through
	// ConnectorSecrets. A capability credential reaches a tool on the host and
	// never the container env (SECURITY.md § "Door 2 spends the credential inside a tool call").
	if err := ss.PutSecretRow(store.ScopeUser, sub, body.Key, body.Value); err != nil {
		slog.Warn(p.label()+" create", "sub", sub, "key", body.Key, "err", err)
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	emitSecretSet(sub, body.Key)
	slog.Info(p.label()+" create", "sub", sub, "key", body.Key)
	w.WriteHeader(http.StatusNoContent)
}

// emitSecretSet records a user-secret write in audit_log WITHOUT the plaintext
// value (audit_log is at rest; the value must never land there).
func emitSecretSet(sub, key string) {
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategorySecret,
		Action:   "secret.set",
		Actor:    "user:" + sub,
		ActorSub: sub,
		Surface:  audit.SurfaceREST,
		Resource: "secrets/user/" + sub + "/" + key,
		Scope:    "user",
		Outcome:  audit.OutcomeOK,
	})
}

func (d *dash) updateUserKey(w http.ResponseWriter, r *http.Request, p keyPage) {
	sub, ss, ok := d.userSecretWrite(w, r)
	if !ok {
		return
	}
	key := r.PathValue("key")
	if refusal := p.refusal(key); refusal != "" {
		http.Error(w, refusal, http.StatusBadRequest)
		return
	}
	body, err := parseSecretBody(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Key != "" && body.Key != key {
		http.Error(w, "key: body key must match path", http.StatusBadRequest)
		return
	}
	// PATCH is update-only: 404 when the key was never set (the create path is
	// POST). Existence is asked of the store without opening the value; the
	// reseal goes through secretStore so the new value lands as a `v2:`
	// ciphertext.
	switch err := d.ds().UserSecretExists(sub, key); {
	case errors.Is(err, dashstore.ErrSecretMissing):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		slog.Warn(p.label()+" update exists", "sub", sub, "key", key, "err", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	if err := ss.PutSecretRow(store.ScopeUser, sub, key, body.Value); err != nil {
		slog.Warn(p.label()+" update", "sub", sub, "key", key, "err", err)
		http.Error(w, "write failed", http.StatusInternalServerError)
		return
	}
	emitSecretSet(sub, key)
	slog.Info(p.label()+" update", "sub", sub, "key", key)
	w.WriteHeader(http.StatusNoContent)
}

func (d *dash) deleteUserKey(w http.ResponseWriter, r *http.Request, p keyPage) {
	sub, ss, ok := d.userSecretWrite(w, r)
	if !ok {
		return
	}
	key := r.PathValue("key")
	if refusal := p.refusal(key); refusal != "" {
		http.Error(w, refusal, http.StatusBadRequest)
		return
	}
	// One writer: DeleteSecretRow owns the WHERE clause + the 0-rows → 404 case
	// (ErrSecretNotFound). No keyring needed to delete, but routing through the
	// store keeps the delete SQL in one place with create/update.
	switch err := ss.DeleteSecretRow(store.ScopeUser, sub, key); {
	case errors.Is(err, store.ErrSecretNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		slog.Warn(p.label()+" delete", "sub", sub, "key", key, "err", err)
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	audit.Emit(context.Background(), audit.Event{
		Category: audit.CategorySecret,
		Action:   "secret.delete",
		Actor:    "user:" + sub,
		ActorSub: sub,
		Surface:  audit.SurfaceREST,
		Resource: "secrets/user/" + sub + "/" + key,
		Scope:    "user",
		Outcome:  audit.OutcomeOK,
	})
	slog.Info(p.label()+" delete", "sub", sub, "key", key)
	w.WriteHeader(http.StatusNoContent)
}
