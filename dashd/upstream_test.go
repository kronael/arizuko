package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// upstreamAnswering serves one fixed answer and records the bearer it was shown.
func upstreamAnswering(t *testing.T, status int, body string) (base string, bearer *string) {
	t.Helper()
	bearer = new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*bearer = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, bearer
}

func TestReadUpstreamDecodesA2xxAnswer(t *testing.T) {
	base, bearer := upstreamAnswering(t, http.StatusOK, `{"folder":"team"}`)
	d := &dash{svc: func(context.Context) (string, error) { return "tok", nil }}
	var out struct{ Folder string }
	if err := d.readUpstream(context.Background(), "routd", base, "/v1/groups/team", &out); err != nil {
		t.Fatalf("readUpstream: %v", err)
	}
	if out.Folder != "team" {
		t.Errorf("decoded %+v, want folder team", out)
	}
	if *bearer != "Bearer tok" {
		t.Errorf("Authorization = %q, want the service bearer", *bearer)
	}
}

// Any answer outside 2xx is a refusal that keeps the code and the body, and is
// never decoded: a 404 or a 300 with a JSON body must not read as data.
func TestReadUpstreamRefusesOutside2xx(t *testing.T) {
	for _, status := range []int{http.StatusMultipleChoices, http.StatusNotFound, http.StatusInternalServerError} {
		base, _ := upstreamAnswering(t, status, `{"folder":"team","message":"boom"}`)
		var out struct{ Folder string }
		err := (&dash{}).readUpstream(context.Background(), "routd", base, "/v1/groups/team?x=1", &out)
		var refused *upstreamStatus
		if !errors.As(err, &refused) {
			t.Fatalf("status %d: err = %v, want an upstreamStatus", status, err)
		}
		if refused.status != status || string(refused.body) != `{"folder":"team","message":"boom"}` {
			t.Errorf("status %d: refusal = %d %q", status, refused.status, refused.body)
		}
		if want := fmt.Sprintf("routd /v1/groups/team: status %d", status); err.Error() != want {
			t.Errorf("status %d: error = %q, want %q", status, err.Error(), want)
		}
		if out.Folder != "" {
			t.Errorf("status %d: the refused body was decoded into %+v", status, out)
		}
		if got := routdFailure(err); !strings.HasSuffix(got, ": boom") || !strings.HasPrefix(got, "routd said ") {
			t.Errorf("status %d: routdFailure = %q, want routd's own message", status, got)
		}
	}
}

func TestReadUpstreamSeparatesUnreadableFromUnreachable(t *testing.T) {
	base, _ := upstreamAnswering(t, http.StatusOK, `not json`)
	var out struct{ Folder string }
	err := (&dash{}).readUpstream(context.Background(), "routd", base, "/v1/groups", &out)
	if got := routdFailure(err); !strings.HasPrefix(got, "could not read routd's answer: ") {
		t.Errorf("garbled answer: routdFailure = %q (err %v)", got, err)
	}

	err = (&dash{}).readUpstream(context.Background(), "routd", "http://127.0.0.1:1", "/v1/groups", &out)
	if got := routdFailure(err); !strings.HasPrefix(got, "could not reach routd: ") {
		t.Errorf("unreachable daemon: routdFailure = %q (err %v)", got, err)
	}
}
