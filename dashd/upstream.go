package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// routdCall performs an authenticated call against routd's /v1 face with the
// service:dashd bearer. body nil → no request body.
func (d *dash) routdCall(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	return d.bearerCall(ctx, d.routdURL, method, path, body)
}

// bearerCall performs an authenticated call against a sibling daemon's /v1 face with
// the service:dashd bearer. base is the daemon's URL; body nil means no request body.
//
// It deliberately does NOT forward X-User-Sub/-Groups the way proxydCall does: proxyd
// authorizes the FORWARDED operator identity, routd and authd authorize the BEARER.
// Sending them would suggest the backend narrows the answer per viewer, and it does
// not. One helper for both callers, because the credential and the header discipline
// are the thing that must not drift.
func (d *dash) bearerCall(ctx context.Context, base, method, path string, body any) ([]byte, int, error) {
	return d.bearerCallAs(ctx, base, method, path, body, "")
}

func (d *dash) bearerCallAs(ctx context.Context, base, method, path string, body any, operator string) ([]byte, int, error) {
	resp, err := d.openBearer(ctx, base, method, path, body, operator)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return buf, resp.StatusCode, err
}

// openBearer is bearerCallAs with the answer unread; the caller closes its body.
func (d *dash) openBearer(ctx context.Context, base, method, path string, body any, operator string) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if operator != "" {
		req.Header.Set("X-Operator-Sub", operator)
	}
	if d.svc != nil {
		tok, terr := d.svc(ctx)
		if terr != nil {
			return nil, terr
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return http.DefaultClient.Do(req)
}

func upstreamMessage(body []byte) string {
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil {
		if e.Message != "" {
			return e.Message
		}
		if e.Error != "" {
			return e.Error
		}
	}
	return strings.TrimSpace(string(body))
}

func upstreamErr(daemon string, status int, body []byte) string {
	return fmt.Sprintf("%s said %d: %s", daemon, status, upstreamMessage(body))
}

type upstreamStatus struct {
	route  string
	status int
	body   []byte
}

func (e *upstreamStatus) Error() string {
	return fmt.Sprintf("%s: status %d", e.route, e.status)
}

type unreadable struct{ error }

func (d *dash) readUpstream(ctx context.Context, daemon, base, path string, out any) error {
	body, status, err := d.bearerCall(ctx, base, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		route, _, _ := strings.Cut(path, "?")
		return &upstreamStatus{route: daemon + " " + route, status: status, body: body}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return unreadable{err}
	}
	return nil
}

func (d *dash) readRoutd(ctx context.Context, path string, out any) error {
	return d.readUpstream(ctx, "routd", d.routdURL, path, out)
}

func routdFailure(err error) string {
	var refused *upstreamStatus
	if errors.As(err, &refused) {
		return upstreamErr("routd", refused.status, refused.body)
	}
	var garbled unreadable
	if errors.As(err, &garbled) {
		return "could not read routd's answer: " + err.Error()
	}
	return "could not reach routd: " + err.Error()
}
