package schema

import (
	"fmt"

	"github.com/kronael/arizuko/objstore"
)

const (
	AttrTurnFolder      = "folder"
	AttrTurnState       = "state"
	AttrTurnRunReturned = "run_returned"
	// AttrTurnStartedAt is when the turn was dispatched, the only attribute
	// used by the expiry sweep. Exported because the move that carries these
	// rows names the instant it re-renders.
	AttrTurnStartedAt = "started_at"
)

func IsActiveTurnState(state string) bool {
	return state == TurnRunning || state == TurnPendingRetry
}

// The lifecycle states a turn passes through. `done` and `expired` are the two
// terminal ones, and they are DISTINCT: expiring a stale turn must not trip the
// done-guard against a legitimate re-dispatch.
const (
	TurnRunning      = "running"
	TurnPendingRetry = "pending_retry"
	TurnDone         = "done"
	TurnExpired      = "expired"
)

// TurnKey is the coordinate of one turn.
func TurnKey(turnID string) (objstore.Key, error) {
	if turnID == "" {
		return objstore.Key{}, fmt.Errorf("turn context carries no turn_id, which is its " +
			"coordinate")
	}
	return objstore.Key{Partition: OwnerRoutd, Sort: turnID}, nil
}

// MissingAttrs names the attributes of `names` that attrs does not carry, so a
// merge can take them away in the same write that sets the rest.
func MissingAttrs(attrs map[string]string, names ...string) []string {
	var gone []string
	for _, name := range names {
		if _, set := attrs[name]; !set {
			gone = append(gone, name)
		}
	}
	return gone
}
