package schema

import (
	"time"

	"github.com/kronael/arizuko/objstore"
)

// RunSuffixHex is how many hex digits separate two runs recorded in the same
// nanosecond.
const RunSuffixHex = 8

// RunStampWidth is the width of a run's position. Exported because the move
// that carries these rows builds one from a legacy row's id.
const RunStampWidth = TsWidth + 1 + RunSuffixHex

const (
	AttrTaskOwner   = "owner"
	AttrTaskNextRun = "next_run"
	AttrTaskStatus  = "status"
)

const TaskStatusFiring = "firing"

func TaskNextRun(it objstore.Item) (time.Time, bool) {
	raw := it.Attrs[AttrTaskNextRun]
	if raw == "" {
		return time.Time{}, false
	}
	run, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return run, true
}
