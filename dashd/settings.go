package main

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/settings"
)

const settingsRoot = "/dash/settings/"

func (d *dash) handleSettingsIndex(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	names := map[string]bool{}
	for _, def := range settings.Definitions("") {
		names[def.Daemon] = true
	}
	for _, name := range d.settingsVariants {
		names[name] = true
	}
	var services []string
	for name := range names {
		services = append(services, name)
	}
	slices.Sort(services)
	pageTopFor(w, r, "Settings", crumb{Label: "Services", Href: "/dash/services/"})
	_, _ = fmt.Fprint(w, `<ul class="plain-list">`)
	for _, service := range services {
		_, _ = fmt.Fprintf(w, `<li><a href="%s%s/">%s</a></li>`, settingsRoot, esc(service), esc(service))
	}
	_, _ = fmt.Fprint(w, `</ul>`)
	pageClose(w, r)
}

type settingField struct {
	Key, Help, Value, Source, Saved, Input, Error string
	Secret, Stored, Pending, Mask                 bool
}

var settingsForm = template.Must(template.New("settings").Parse(`
{{range .}}
<section>
<h2><label for="{{.Key}}" style="overflow-wrap:anywhere">{{.Key}}</label></h2>
<p>{{.Help}}</p>
{{if .Error}}<p id="{{.Key}}-error" role="alert">{{.Error}}</p>{{end}}
<p>Value: <strong style="overflow-wrap:anywhere">{{.Value}}</strong> <span class="dim">({{.Source}})</span></p>
{{if .Pending}}<p style="overflow-wrap:anywhere">Saved: {{.Saved}}</p>{{end}}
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
	crumbs := []crumb{{Label: "Services", Href: "/dash/services/"}, {Label: "Settings", Href: settingsRoot}}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var stored []settings.View
	savedErr := d.readUpstream(ctx, "authd", d.authdURL, path, &stored)
	if savedErr != nil && rejected.Key == "" {
		pageError(w, r, http.StatusServiceUnavailable, "Saved settings are unavailable.", service, crumbs...)
		return
	}
	if savedErr != nil {
		stored = nil
	}
	var applied settings.Applied
	daemonCtx, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	base := "http://" + service + ":8080"
	switch service {
	case "routd":
		if d.routdURL != "" {
			base = d.routdURL
		}
	case "onbod":
		if d.onbodURL != "" {
			base = d.onbodURL
		}
	}
	err := d.readUpstream(daemonCtx, service, base, settings.AppliedPath, &applied)
	if err == nil && len(applied.Keys) != len(settings.Definitions(service)) {
		err = settings.ErrUnknown
	}
	statusPath := "/dash/" + service + "/"
	routeCtx, cancelRoutes := context.WithTimeout(ctx, time.Second)
	defer cancelRoutes()
	hasStatus := slices.Contains(d.routedDashPaths(routeCtx), statusPath)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	pageTopFor(w, r, service, crumbs...)
	saved := r.Method == http.MethodGet && r.URL.Query().Get("saved") == "1"
	if saved {
		_, _ = fmt.Fprint(w, `<p>Settings saved.</p>`)
	}
	if service == "routd" {
		_, _ = fmt.Fprint(w, `<p>Changes apply when no agent turn is running.</p>`)
	} else if saved {
		_, _ = fmt.Fprint(w, `<p>The service restarts when it sees the new revision.</p>`)
	}
	if hasStatus {
		_, _ = fmt.Fprintf(w, `<p><a href="%s">Status of %s</a></p>`, esc(statusPath), esc(service))
	}
	fields, revision := settingFields(service, stored, applied, err == nil)
	for i := range fields {
		if savedErr != nil {
			fields[i].Pending = false
		}
		if fields[i].Key == rejected.Key {
			fields[i].Error, fields[i].Input = rejected.Error, rejected.Input
		}
	}
	switch {
	case savedErr != nil:
		_, _ = fmt.Fprint(w, `<p>Saved settings are unavailable.</p>`)
	case err != nil:
		_, _ = fmt.Fprint(w, `<p>The daemon did not report its settings. Showing saved settings.</p>`)
	case revision != applied.Revision:
		_, _ = fmt.Fprintf(w, `<p>Saved revision %d is pending. Revision %d is in force. <a href="%s%s/">Refresh</a></p>`,
			revision, applied.Revision, settingsRoot, esc(service))
	default:
		_, _ = fmt.Fprintf(w, `<p>Revision %d is in force.</p>`, revision)
	}
	// A write failure means the browser disconnected.
	_ = settingsForm.Execute(w, fields)
	pageClose(w, r)
}

func settingFields(service string, stored []settings.View, applied settings.Applied, live bool) ([]settingField, uint64) {
	saved := settings.Runtime{Overrides: map[string]string{}}
	for _, view := range stored {
		saved.Revision = view.Revision
		if view.Source == "stored" {
			saved.Overrides[view.Key] = view.Value
		}
	}
	_, fallback := saved.Resolve(service, func(string) (string, bool) { return "", false })
	fields := make([]settingField, 0, len(fallback.Keys))
	for _, view := range fallback.Keys {
		field := settingField{Key: view.Key, Help: view.Help, Secret: view.Secret,
			Value: view.Value, Source: view.Source, Stored: view.Source == "stored", Saved: "not stored"}
		if field.Stored {
			field.Saved = view.Value
		}
		if live {
			for _, current := range applied.Keys {
				if current.Key != field.Key {
					continue
				}
				field.Value, field.Source = current.Value, current.Source
				if field.Secret {
					field.Value = settingPresence(field.Value)
					field.Mask = field.Source == ".env" && field.Value == "set"
				}
				field.Pending = (field.Source == "stored") != field.Stored ||
					(field.Stored && field.Value != field.Saved)
				break
			}
		}
		if !field.Secret {
			field.Input = field.Value
		}
		fields = append(fields, field)
	}
	return fields, saved.Revision
}

func settingPresence(value string) string {
	if value == "set" {
		return "set"
	}
	return "not set"
}

func (d *dash) saveSetting(w http.ResponseWriter, r *http.Request, service, path string) {
	origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
	host := auth.PublicHost(r)
	scheme := "http://"
	// Proxyd may receive HTTP from the TLS terminator. The browser still
	// compares the public origins for Sec-Fetch-Site.
	if auth.SecureRequest(r) || (site == "same-origin" && origin == "https://"+host) {
		scheme = "https://"
	}
	if origin != scheme+host || (site != "" && site != "same-origin") {
		http.Error(w, "Same-origin form required.", http.StatusForbidden)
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
	rejected := settingField{Key: key}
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
