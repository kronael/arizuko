package runed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/secrets"
)

// loginFiles maps a login's secret key to the file its CLI reads in the guest.
// A key absent here reaches the guest as an environment variable.
var loginFiles = map[string]string{
	"CODEX_AUTH_JSON": gvisorCodexDir + "/" + codexLoginFile,
	"AGY_AUTH_JSON":   gvisorRunDir + "/.gemini/antigravity-cli/antigravity-oauth-token-unified",
}

const (
	loginStagePrefix = "login-"
	// loginTTL is the life of the one-time code codex prints, the shortest-lived
	// challenge of the three CLIs.
	loginTTL = 15 * time.Minute
	// maxLoginLine bounds one event: a credential file is a few KiB.
	maxLoginLine      = 1 << 20
	loginWriteTimeout = 5 * time.Second
	loginExitGrace    = 5 * time.Second
)

// stageLogins writes the login files of one turn into its ipc dir and returns
// their mounts. They are writable because a CLI refreshes its token in place.
func stageLogins(ipcDir string, values map[string]string) ([]core.Mount, error) {
	uid, _ := container.RunUID()
	var mounts []core.Mount
	for key, guest := range loginFiles {
		if values[key] == "" {
			continue
		}
		host := filepath.Join(ipcDir, loginStagePrefix+key)
		if err := os.WriteFile(host, []byte(values[key]), 0o600); err != nil {
			return nil, err
		}
		if err := os.Chown(host, uid, uid); err != nil {
			return nil, err
		}
		mounts = append(mounts, core.Mount{Host: host, Container: guest})
	}
	return mounts, nil
}

// isUsableLogin refuses what a killed CLI leaves behind: a torn or empty file.
func isUsableLogin(key string, data []byte) bool {
	if key == "CODEX_AUTH_JSON" {
		return usableCodexLogin(data)
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(data, &fields) == nil && len(fields) > 0
}

// takeLogins removes the staged files and returns the ones the guest refreshed.
func takeLogins(ipcDir string, values map[string]string) map[string]string {
	var refreshed map[string]string
	for key := range loginFiles {
		host := filepath.Join(ipcDir, loginStagePrefix+key)
		data, err := os.ReadFile(host)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			slog.Error("staged login unreadable; a token refreshed in this turn is lost", "key", key, "err", err)
		} else if string(data) != values[key] && isUsableLogin(key, data) {
			if refreshed == nil {
				refreshed = map[string]string{}
			}
			refreshed[key] = string(data)
		}
		if err := os.Remove(host); err != nil {
			slog.Error("staged login not removed", "path", host, "err", err)
		}
	}
	return refreshed
}

// liveLogins holds the guest connection of each sign-in that runs now.
type liveLogins struct {
	mu    sync.Mutex
	conns map[string]net.Conn
}

func (l *liveLogins) add(id string, conn net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conns == nil {
		l.conns = map[string]net.Conn{}
	}
	l.conns[id] = conn
}

func (l *liveLogins) remove(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.conns, id)
}

var errLoginEnded = errors.New("this sign-in has ended")

// sendCode writes under the lock, so two codes never mix on one connection.
func (l *liveLogins) sendCode(id string, req runedv1.LoginCodeRequest) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	conn := l.conns[id]
	if conn == nil {
		return errLoginEnded
	}
	if err := conn.SetWriteDeadline(time.Now().Add(loginWriteTimeout)); err != nil {
		return err
	}
	return json.NewEncoder(conn).Encode(req)
}

// handleLogin runs one vendor CLI's sign-in in a sandbox of its own and streams
// what it reports. Dropping the request ends the sign-in.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req runedv1.LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	if _, ok := secrets.LoginOf(req.Service); !ok {
		writeErr(w, 404, "unknown_service", "no login for "+req.Service)
		return
	}
	id := "login-" + randHex(8)
	dir := filepath.Join(s.mgr.cfg.IpcDir, "."+id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, 500, "login_failed", err.Error())
		return
	}
	defer os.Remove(dir) //nolint:errcheck // the listener below removed its socket
	socket, err := net.Listen("unix", groupfolder.IpcSocket(dir))
	if err != nil {
		writeErr(w, 500, "login_failed", err.Error())
		return
	}
	defer socket.Close() //nolint:errcheck // closed first when the guest ends
	// the relay dials as the agent's uid
	uid, _ := container.RunUID()
	if err := os.Chown(groupfolder.IpcSocket(dir), uid, uid); err != nil {
		writeErr(w, 500, "login_failed", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), loginTTL)
	defer cancel()
	stop := context.AfterFunc(r.Context(), cancel)
	defer stop()
	ended := make(chan RunResult, 1)
	stdin, _ := json.Marshal(req)
	go func() {
		result := s.mgr.agent.Run(ctx, Turn{
			Handle: id,
			Mounts: []core.Mount{{Host: dir, Container: ipcMount}},
			Env:    map[string]string{"ARIZUKO_AGENT": "ant-login"},
			Stdin:  stdin,
			Egress: []string{"*"},
		})
		// ends an Accept that no guest will answer
		_ = socket.Close()
		ended <- result
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	send := func(event runedv1.LoginEvent) {
		if event.Kind == runedv1.LoginDone || event.Kind == runedv1.LoginFailed {
			stop() // the caller leaves on this one, and the guest still has to exit
		}
		// a caller that left cancels ctx, which ends the guest
		_ = json.NewEncoder(w).Encode(event)
		_ = http.NewResponseController(w).Flush()
	}
	send(runedv1.LoginEvent{Kind: runedv1.LoginStarted, ID: id})
	last := s.relayLogin(ctx, socket, id, send)
	if last == runedv1.LoginDone || last == runedv1.LoginFailed {
		grace := time.AfterFunc(loginExitGrace, cancel)
		defer grace.Stop()
		<-ended
		return
	}
	cancel()
	result := <-ended
	text := result.Error
	if text == "" {
		text = "the sign-in ended without a result"
	}
	send(runedv1.LoginEvent{Kind: runedv1.LoginFailed, Error: text})
}

// relayLogin forwards the guest's events until one is final, the guest ends or
// ctx does, and returns the kind of the last one. The turn relay first opens and
// drops a probe connection, so a connection without an event is not the guest.
func (s *Server) relayLogin(ctx context.Context, socket net.Listener, id string, send func(runedv1.LoginEvent)) (last string) {
	for last == "" {
		conn, err := socket.Accept()
		if err != nil {
			return ""
		}
		last = s.relayLoginConn(ctx, conn, id, send)
	}
	return last
}

func (s *Server) relayLoginConn(ctx context.Context, conn net.Conn, id string, send func(runedv1.LoginEvent)) (last string) {
	s.logins.add(id, conn)
	defer s.logins.remove(id)
	defer conn.Close() //nolint:errcheck // the guest is done with it; it also ends a stuck sendCode
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, maxLoginLine)
	for lines.Scan() {
		var event runedv1.LoginEvent
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			slog.Error("login guest sent an unreadable event", "id", id)
			return runedv1.LoginStarted
		}
		send(event)
		last = event.Kind
		if last == runedv1.LoginDone || last == runedv1.LoginFailed {
			return last
		}
	}
	return last
}

func (s *Server) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	var req runedv1.LoginCodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	err := s.logins.sendCode(r.PathValue("id"), req)
	if errors.Is(err, errLoginEnded) {
		writeErr(w, 404, "unknown_login", err.Error())
		return
	}
	if err != nil {
		writeErr(w, 502, "login_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
