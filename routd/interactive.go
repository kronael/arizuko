package routd

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/kronael/arizuko/groupfolder"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

var interactiveHarnesses = []string{"claude", "codex", "pi"}

func (s *Server) handleInteractiveRun(w http.ResponseWriter, r *http.Request) {
	sub, tokenFolder, ok := s.authz(w, r, "runs:run")
	if !ok {
		return
	}
	var body apiv1.InteractiveRunRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	if !groupfolder.IsValidFolder(body.Folder) || (body.Harness != "" && !slices.Contains(interactiveHarnesses, body.Harness)) {
		writeErr(w, 400, "bad_request", "folder or harness invalid")
		return
	}
	if _, err := uuid.Parse(body.TurnID); err != nil {
		writeErr(w, 400, "bad_request", "turn_id must be a UUID")
		return
	}
	if !ownsFolder(tokenFolder, body.Folder) {
		writeErr(w, 403, "forbidden", "folder "+body.Folder+" is outside your folder")
		return
	}
	if !s.db.GroupExists(body.Folder) {
		writeErr(w, 404, "not_found", "unknown folder "+body.Folder)
		return
	}

	// The topic's reservation is held from the session read to the run's end, so
	// a chat turn of this topic waits in routd and no finishing turn can replace
	// the session an attach resumed.
	// the callback always returns nil, so the error is unreachable
	idle, _ := s.loop.q.WithIdleTopic(body.Folder, body.Topic, func() error {
		s.runInteractive(w, r, body, sub)
		return nil
	})
	if !idle {
		writeErr(w, 409, "conflict", "topic "+body.Topic+" of folder "+body.Folder+" has a turn running")
	}
}

func (s *Server) runInteractive(w http.ResponseWriter, r *http.Request, body apiv1.InteractiveRunRequest, sub string) {
	req, account, err := s.loop.runRequest(body.Folder, body.Topic, "", body.TurnID, sub, false, false)
	if errors.As(err, new(groupAgentError)) {
		writeErr(w, 409, "conflict", err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "internal", err.Error())
		return
	}
	if req.Agent != "" && req.Agent != "ant" {
		writeErr(w, 409, "conflict", "group agent "+req.Agent+" has no terminal UI; only ant does")
		return
	}
	req.Interactive = true
	if body.Harness != "" {
		req.Harness = json.RawMessage(`{"backend":"` + body.Harness + `"}`)
	} else {
		req.SessionID = s.db.SessionID(body.Folder, body.Topic)
		if req.SessionID == "" {
			writeErr(w, 409, "conflict", "no stored session for "+body.Folder+" topic "+body.Topic+"; send a message first")
			return
		}
	}

	key, err := s.loop.mintTurnKey(r.Context(), body.Folder, body.TurnID, sub)
	if err != nil {
		writeErr(w, 503, "unavailable", err.Error())
		return
	}
	defer s.loop.revokeTurnKey(body.Folder, body.TurnID, key)
	req.ModelGatewayKey = key.Key

	out, err := s.loop.runGuest(r.Context(), req, account)
	var apiErr *runedv1.APIError
	if errors.As(err, &apiErr) {
		writeErr(w, apiErr.Status, apiErr.Code, apiErr.Msg)
		return
	}
	if err != nil {
		writeErr(w, 503, "unavailable", err.Error())
		return
	}
	if out.Busy {
		writeErr(w, 409, "conflict", "folder "+body.Folder+" is busy or the agent cap is full")
		return
	}
	writeJSON(w, 200, out)
}
