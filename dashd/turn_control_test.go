package main

import (
	"context"
	"crypto/ecdsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

type turnControlDashVerifier struct{ keys *auth.KeySet }

func (v turnControlDashVerifier) Verify(r *http.Request) (string, []string, string, error) {
	claims, err := auth.VerifyHTTP(r, v.keys)
	if err != nil {
		return "", nil, "", err
	}
	return claims.Sub, claims.Scope, claims.Extra["arz/folder"], nil
}

// A provider refusal deferred one turn for an hour. The operator page shows the
// breaker and the turn, and its one button makes both due through routd's API.
func TestTurnControlDashboardOperatorRetryAndAudit(t *testing.T) {
	obj := routdDB(t)
	db := routd.OpenOver(obj)
	st := store.NewOver(obj)
	if err := groups.PutGroupRow(st, core.Group{Folder: "a"}); err != nil {
		t.Fatal(err)
	}
	msg := core.Message{ChatJID: "web:a", ID: "held", Sender: "u", Content: "saved", Timestamp: time.Now().UTC(), Verb: "message"}
	if err := db.PutMessage(msg); err != nil {
		t.Fatal(err)
	}
	key, err := messages.MessageKey(msg.ChatJID, core.TS(msg.Timestamp), msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	admission := &turns.TurnAdmission{AttemptID: "attempt", InputLast: messages.MessageCursor(msg), InputKeys: []objstore.Key{key}}
	if _, err := turns.OpenTurnContext(st, "held", "a", "", "web:a", "u", "", admission); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(st, "held")
	later := time.Now().UTC().Add(time.Hour)
	open := turns.TurnControlState{Phase: "open", Episode: "refusal", Reason: "rate_limit", NextProbeAt: later}
	tc.NextAttemptAt, tc.FailureCause = later, "Model unavailable"
	if ok, err := turns.DeferTurn(t.Context(), st, turns.DeferredTurn{Turn: tc, ControlAfter: &open}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	signer, err := auth.NewSigningKey("turn-control-dash")
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(auth.TokenClaims{Sub: "service:dashd", Typ: "service", Scope: []string{"turn_control:read", "turn_control:write"}}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	keys := auth.NewKeySet(map[string]*ecdsa.PublicKey{"turn-control-dash": &signer.Priv.PublicKey})
	upstream := httptest.NewServer(routd.NewServer(db, nil, nil, turnControlDashVerifier{keys}, 0, "").Handler())
	defer upstream.Close()
	d := &dash{routd: obj, routdURL: upstream.URL, svc: func(context.Context) (string, error) { return token, nil }}
	mux := newMux(d)
	get := httptest.NewRecorder()
	mux.ServeHTTP(get, asOperator(httptest.NewRequest("GET", "/dash/turn-control/", nil)))
	page := get.Body.String()
	for _, want := range []string{"Retry now", ">breaker</td>", "every folder", "rate_limit", ">held</td>", "Model unavailable", core.TS(later)} {
		if get.Code != 200 || !strings.Contains(page, want) {
			t.Fatalf("page=%d lacks %q: %s", get.Code, want, page)
		}
	}
	post := func(operator, foreign bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://dash.test/dash/turn-control/retry", strings.NewReader("turn_id=held"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://dash.test")
		if foreign {
			req.Header.Set("Origin", "https://foreign.test")
		}
		if operator {
			req = asOperator(req)
		} else {
			req.Header.Set("X-User-Sub", "member")
			req.Header.Set("X-User-Groups", `["a/**"]`)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	for _, refused := range [][2]bool{{false, false}, {false, true}, {true, true}} {
		if w := post(refused[0], refused[1]); w.Code != 403 {
			t.Fatalf("unauthorized retry operator=%v foreign=%v: %d", refused[0], refused[1], w.Code)
		}
	}
	if after, _ := turns.TurnContextOf(st, "held"); !after.NextAttemptAt.Equal(later) {
		t.Fatalf("a refused retry moved the turn: %+v", after)
	}
	if w := post(true, false); w.Code != 303 {
		t.Fatalf("retry=%d %s", w.Code, w.Body.String())
	}
	after, _ := turns.TurnContextOf(st, "held")
	control, _, err := turns.ReadTurnControl(t.Context(), st)
	if err != nil || after.NextAttemptAt.After(time.Now()) || control.NextProbeAt.After(time.Now()) {
		t.Fatalf("retry left work in the future: turn=%+v control=%+v %v", after, control, err)
	}
	rows, err := audit.Query(t.Context(), obj, audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, row := range rows {
		if row.Action == "turn_control:retry" && row.Outcome == audit.OutcomeOK {
			n++
			if row.Actor != "service:dashd" || row.Surface != audit.SurfaceREST {
				t.Fatalf("audit=%+v", row)
			}
		}
	}
	if n != 1 {
		t.Fatalf("retry audits=%d", n)
	}
}
