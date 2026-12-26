package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/resreg/resources"
	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store"
)

type settingsMux struct{ *http.ServeMux }

func (m settingsMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/v1/"+resources.DaemonSettingsName+"/") {
		if !checkSettingsRequest(w, r) {
			return
		}
	}
	m.ServeMux.ServeHTTP(w, r)
}

func checkSettingsRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "settings requests do not accept a query string", http.StatusBadRequest)
		return false
	}
	// A JSON escape can use six bytes for one byte of the value.
	const maxBody = 6*settings.MaxValueBytes + 64
	if r.Body == nil {
		r.Body = http.NoBody
	}
	body := http.MaxBytesReader(w, r.Body, maxBody)
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(body)
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			http.Error(w, "settings request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid settings request body", http.StatusBadRequest)
		}
		return false
	}
	if r.Method != http.MethodPut {
		if len(raw) != 0 {
			http.Error(w, "unexpected settings request body", http.StatusBadRequest)
			return false
		}
		r.Body = http.NoBody
		return true
	}

	var input resources.DaemonSettingInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || input.Value == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "expected a JSON object with a string value", http.StatusBadRequest)
		return false
	}
	if len(*input.Value) > settings.MaxValueBytes {
		http.Error(w, "setting value too large", http.StatusUnprocessableEntity)
		return false
	}
	// The REST decoder requires the canonical field name.
	raw, _ = json.Marshal(input)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

func (s *server) mountSettings(mux *http.ServeMux) {
	db := store.NewOver(s.a.obj)
	db.SetSecretKeys(core.SecretKeyring(os.Getenv("SECRETS_KEY"))...)
	resource := resreg.Mount(resources.DaemonSettingsName)
	// Leave Store unset so only the writer records the audit event.
	resource.Authz = settingsAuthz
	resource.Handler = func(ctx context.Context, x resreg.Execution) (any, error) {
		return handleSettings(ctx, db, x)
	}
	resreg.RegisterREST(mux, resource, s.settingsCaller)
	mux.HandleFunc("GET /internal/daemon_settings/{service}", func(w http.ResponseWriter, r *http.Request) {
		s.readOwnSettings(db, w, r)
	})
}

func (s *server) settingsCaller(r *http.Request) (resreg.Caller, error) {
	sub, err := s.a.verifyHTTP(r)
	if err != nil {
		return resreg.Caller{}, errors.New("invalid service bearer")
	}
	caller := resreg.Caller{Sub: sub.Sub, Claims: resreg.ScopeClaims(sub.Scope)}
	if sub.Typ != "service" {
		caller.Sub = ""
	}
	if caller.Sub == "service:dashd" {
		if caller.Claims == nil {
			caller.Claims = map[string]string{}
		}
		caller.Claims["operator"] = strings.TrimSpace(r.Header.Get("X-Operator-Sub"))
	}
	return caller, nil
}

func settingsAuthz(c resreg.Caller, action resreg.Action, _ resreg.Args) (string, map[string]string, error) {
	verb := "read"
	if action.Mutates() {
		verb = "write"
	}
	if c.Sub != "service:dashd" || !auth.HasScope(c.Scopes(), resources.DaemonSettingsName, verb) {
		return "", nil, resreg.Errorf(http.StatusForbidden, "settings management requires dashd")
	}
	if action.Mutates() && c.Claims["operator"] == "" {
		return "", nil, resreg.Errorf(http.StatusBadRequest, "operator required")
	}
	return "", nil, nil
}

func handleSettings(ctx context.Context, db *store.Store, x resreg.Execution) (any, error) {
	service, key := x.Args.Str("service"), x.Args.Str("key")
	if x.Action.Mutates() {
		var value *string
		if x.Action == resreg.ActionUpdate {
			text, ok := x.Args["value"].(string)
			if !ok {
				return nil, resreg.Errorf(http.StatusBadRequest, "expected a JSON string field named value")
			}
			value = &text
		}
		err := settings.Change(ctx, db.AsUser(x.Caller.Claims["operator"]), service, key, value)
		return nil, settingsHTTPError(err)
	}
	snapshot, err := settings.Read(ctx, db, service)
	if err != nil {
		return nil, settingsHTTPError(err)
	}
	if x.Action == resreg.ActionGet {
		def, err := settings.Lookup(service, key)
		if err != nil {
			return nil, settingsHTTPError(err)
		}
		view, err := snapshot.View(db, service, def, def.Default)
		return view, settingsHTTPError(err)
	}
	definitions := settings.Definitions(service)
	views := make([]settings.View, 0, len(definitions))
	for _, def := range definitions {
		view, err := snapshot.View(db, service, def, def.Default)
		if err != nil {
			return nil, settingsHTTPError(err)
		}
		view.Revision = snapshot.Revision
		views = append(views, view)
	}
	return views, nil
}

func settingsHTTPError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, settings.ErrUnknown):
		return resreg.Errorf(http.StatusNotFound, "%s", err)
	case errors.Is(err, settings.ErrInvalid):
		return resreg.Errorf(http.StatusUnprocessableEntity, "%s", err)
	case errors.Is(err, settings.ErrConflict):
		return resreg.Errorf(http.StatusConflict, "%s", err)
	case errors.Is(err, settings.ErrUnavailable):
		return resreg.Errorf(http.StatusServiceUnavailable, "%s", err)
	default:
		return resreg.Errorf(http.StatusInternalServerError, "%s", err)
	}
}

func (s *server) readOwnSettings(db *store.Store, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sub, err := s.a.verifyHTTP(r)
	if err != nil {
		http.Error(w, "invalid service bearer", http.StatusUnauthorized)
		return
	}
	service := r.PathValue("service")
	daemon := settings.ServiceKind(service)
	if daemon == "" || sub.Typ != "service" || sub.Sub != "service:"+daemon {
		http.Error(w, "settings read forbidden", http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "settings requests do not accept query parameters", http.StatusBadRequest)
		return
	}
	snapshot, err := settings.Read(r.Context(), db, service)
	if err != nil {
		http.Error(w, "read settings failed", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set(settings.RevisionHeader, strconv.FormatUint(snapshot.Revision, 10))
	if r.Method == http.MethodHead {
		return
	}
	values, err := snapshot.Overrides(db, service)
	if err != nil {
		http.Error(w, "open settings failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	response := struct {
		Revision  uint64            `json:"revision"`
		Overrides map[string]string `json:"overrides"`
	}{Revision: snapshot.Revision, Overrides: values}
	// A write failure means the caller disconnected.
	_ = json.NewEncoder(w).Encode(response)
}
