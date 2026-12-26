package main

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/settings"
)

const settingsRoot = "/dash/settings/"

type settingField struct {
	settings.View
	Input, Error string
	Stored, Mask bool
}

var settingsForm = template.Must(template.New("settings").Parse(`
{{range .}}
<section>
<h2><label for="{{.Key}}" style="overflow-wrap:anywhere">{{.Key}}</label></h2>
<p>{{.Help}}</p>
{{if .Error}}<p id="{{.Key}}-error" role="alert">{{.Error}}</p>{{end}}
<p>Value: <strong style="overflow-wrap:anywhere">{{.Value}}</strong> <span class="dim">({{.Source}})</span></p>
<form method="post">
<input type="hidden" name="key" value="{{.Key}}">
{{if .Secret}}<input id="{{.Key}}" name="value" {{if .Error}}aria-invalid="true" aria-describedby="{{.Key}}-error" {{end}} type="password" required autocomplete="new-password" style="max-width:100%">
{{else}}<input id="{{.Key}}" name="value" {{if .Error}}aria-invalid="true" aria-describedby="{{.Key}}-error" {{end}} type="text" value="{{.Input}}" style="max-width:100%">{{end}}
<button type="submit" name="action" value="save">Save</button>
{{if .Mask}}<button type="submit" name="action" value="mask" formnovalidate class="btn btn-secondary" onclick="return confirm('Disable this secret? The daemon then runs without it.')">Disable</button>{{end}}
{{if .Stored}}<button type="submit" name="action" value="clear" formnovalidate class="btn btn-secondary" onclick="return confirm('Clear the stored value? The service goes back to .env or the default.')">Clear</button>{{end}}
</form>
</section>
{{end}}`))

func (d *dash) handleSettings(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	service := r.PathValue("service")
	kind := settings.ServiceKind(service)
	if kind == "" || (kind != service && !slices.Contains(d.settingsVariants, service)) {
		http.NotFound(w, r)
		return
	}
	path := "/v1/" + resources.DaemonSettingsName + "/" + service
	if r.Method == http.MethodPost {
		d.saveSetting(w, r, service, path)
		return
	}
	d.renderSettings(w, r, service, path, http.StatusOK, settingField{})
}

func (d *dash) renderSettings(w http.ResponseWriter, r *http.Request, service, path string, status int, rejected settingField) {
	services := crumb{Label: "Services", Href: "/dash/services/"}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var stored, applied settings.Applied
	if err := d.readUpstream(ctx, "authd", d.authdURL, path, &stored); err != nil {
		pageError(w, r, http.StatusServiceUnavailable, "Saved settings are unavailable.", service, services)
		return
	}
	base := "http://" + service + ":8080"
	switch service {
	case "routd":
		base = d.routdURL
	case "onbod":
		base = d.onbodURL
	}
	daemonCtx, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	err := d.readUpstream(daemonCtx, service, base, settings.AppliedPath, &applied)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	pageTopFor(w, r, service, services)
	saved := r.Method == http.MethodGet && r.URL.Query().Get("saved") == "1"
	if saved {
		_, _ = fmt.Fprint(w, `<p>Settings saved.</p>`)
	}
	if service == "routd" {
		_, _ = fmt.Fprint(w, `<p>Changes apply when no agent turn is running.</p>`)
	} else if saved {
		_, _ = fmt.Fprint(w, `<p>The service restarts when it sees the new revision.</p>`)
	}
	switch {
	case err != nil:
		applied.Keys = stored.Keys
		_, _ = fmt.Fprint(w, `<p>The daemon did not report its settings. Showing saved settings.</p>`)
	case stored.Revision != applied.Revision:
		_, _ = fmt.Fprintf(w, `<p>Saved revision %d is pending. Revision %d is in force. <a href="%s%s/">Refresh</a></p>`,
			stored.Revision, applied.Revision, settingsRoot, esc(service))
	default:
		_, _ = fmt.Fprintf(w, `<p>Revision %d is in force.</p>`, stored.Revision)
	}
	overridden := map[string]bool{}
	for _, view := range stored.Keys {
		overridden[view.Key] = view.Source == "stored"
	}
	fields := make([]settingField, 0, len(applied.Keys))
	for _, view := range applied.Keys {
		field := settingField{View: view, Stored: overridden[view.Key],
			Mask: view.Secret && view.Source == ".env" && view.Value == "set"}
		if !view.Secret {
			field.Input = view.Value
		}
		if view.Key == rejected.Key {
			field.Input, field.Error = rejected.Input, rejected.Error
		}
		fields = append(fields, field)
	}
	// A write failure means the browser disconnected.
	_ = settingsForm.Execute(w, fields)
	pageClose(w, r)
}

func (d *dash) saveSetting(w http.ResponseWriter, r *http.Request, service, path string) {
	if !requireSameOrigin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*settings.MaxValueBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form.", http.StatusBadRequest)
		return
	}
	key := r.PostForm.Get("key")
	def, err := settings.Lookup(service, key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rejected := settingField{View: settings.View{Key: key}}
	value := r.PostForm.Get("value")
	var method string
	var body any
	switch r.PostForm.Get("action") {
	case "save":
		if def.Secret && value == "" {
			rejected.Error = "Enter a secret to save. Use Clear to remove a stored override."
			d.renderSettings(w, r, service, path, http.StatusBadRequest, rejected)
			return
		}
		if !def.Secret {
			rejected.Input = value
		}
		method, body = http.MethodPut, resources.DaemonSettingInput{Value: &value}
	case "mask":
		if !def.Secret {
			http.Error(w, "Invalid action.", http.StatusBadRequest)
			return
		}
		value = ""
		method, body = http.MethodPut, resources.DaemonSettingInput{Value: &value}
	case "clear":
		method = http.MethodDelete
	default:
		http.Error(w, "Invalid action.", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	actor := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("X-User-Sub")), "user:")
	_, status, err := d.bearerCallAs(ctx, d.authdURL, method, path+"/"+key, body, actor)
	if err != nil || status != http.StatusNoContent {
		message := "Settings are unavailable. Try again."
		switch status {
		case http.StatusUnprocessableEntity:
			message = "The value was rejected."
		case http.StatusConflict:
			message = "Settings changed. Reload and try again."
		}
		if status < 400 || status > 599 {
			status = http.StatusServiceUnavailable
		}
		rejected.Error = message
		d.renderSettings(w, r, service, path, status, rejected)
		return
	}
	http.Redirect(w, r, settingsRoot+service+"/?saved=1", http.StatusSeeOther)
}
