package routd

// Web-route REST operations share webRoutesHandler with MCP and inject
// REST-specific identity, scope, and folder containment. Presence remains a
// hand-rolled endpoint.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/kronael/arizuko/resreg"
)

// mountWebRoutes wires shared web-route CRUD and the hand-rolled presence reader.
func (s *Server) mountWebRoutes(mux *http.ServeMux) {
	res := s.webRoutesResource()
	res.Gate = s.webRoutesRESTGate
	resreg.RegisterREST(mux, res, s.restCaller(webRoutesTarget))
	mux.HandleFunc("GET /v1/web_presence", s.handleWebPresence)
}

// webRoutesTarget resolves the folder acted on by the shared handler. An
// explicit query/body folder wins; otherwise the JWT folder applies. An empty
// JWT folder means an unrestricted root/service caller. The body is restored
// for resreg.
func webRoutesTarget(r *http.Request, jwtFolder string) string {
	if r.Method == http.MethodGet {
		if q := r.URL.Query().Get("folder"); q != "" {
			return q
		}
		return jwtFolder
	}
	if f := peekBodyFolder(r); f != "" {
		return f
	}
	return jwtFolder
}

// peekBodyFolder reads r.Body to grab the "folder" field, then restores it so
// resreg.decodeRESTArgs can re-read the body (resreg builds the Caller before
// decoding Args). A nil/malformed body yields "".
func peekBodyFolder(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	buf, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(buf))
	var body struct {
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(buf, &body)
	return body.Folder
}

// webRoutesRESTGate applies REST scopes and JWT-folder containment. An empty
// JWT folder is unrestricted.
func (s *Server) webRoutesRESTGate(x resreg.Execution, _ string, _ map[string]string) error {
	return s.scopedRESTGate(x, "routes", "folder")
}

// handleWebPresence is the REST twin of the get_web_presence MCP tool: it
// reports a folder's derived/aliased canonical host + always-works /pub path
// (ipc/README.md). Same renderer (s.webPresence), same folder containment as the
// MCP tool — a scoped caller may only query its own subtree.
func (s *Server) handleWebPresence(w http.ResponseWriter, r *http.Request) {
	_, folder, ok := s.authz(w, r, "routes:read", "routes:read:own_group")
	if !ok {
		return
	}
	q := r.URL.Query().Get("folder")
	if q == "" {
		q = folder
	}
	if q == "" {
		writeErr(w, 400, "missing_field", "folder required")
		return
	}
	if folder != "" && !ownsFolder(folder, q) {
		writeErr(w, 403, "forbidden", "folder outside caller subtree: "+q)
		return
	}
	writeJSON(w, 200, s.webPresence(q))
}
