package resources

import (
	"errors"
	"net/http"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/resreg"
)

// An agent socket with no folder would read every folder's audit rows, so the
// handler refuses it before the store is touched.
func TestAuditHandlerRefusesAFolderlessAgentCall(t *testing.T) {
	_, err := AuditHandler(nil)(t.Context(), resreg.Execution{
		Action: resreg.ActionList, Surface: audit.SurfaceMCP,
	})
	var he *resreg.HandlerError
	if !errors.As(err, &he) || he.Code != http.StatusForbidden {
		t.Fatalf("err = %v, want 403", err)
	}
}
