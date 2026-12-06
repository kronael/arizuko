package dashstore

import (
	"context"
	"time"

	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/tasks"
)

// The portal's status dots. Each one comes as a pair: a total for an operator,
// who sees everything, and the folder-bearing column for a scoped caller, whom
// authz.go filters row by row. The pair is what makes the two answers the same
// question — a lone total would count rows the caller may not see.
//
// The list halves carry their own ceiling because a dot is a nudge, not a
// report: past the limit the number is "at least this many" and the page still
// renders.

// GroupFolders lists group folders in path order, up to the dot's ceiling. The
// folder IS the groups coordinate, so the read arrives in path order.
func (s *Store) GroupFolders() ([]string, error) {
	return groups.GroupFolders(s.st(), 500)
}

// ErroredChatJIDs lists those chats' JIDs. The caller resolves each JID to the
// folder it routes into, because a JID does not name its own folder.
//
// IT READS THE CHAT'S OWN FLAG rather than its messages: the chat already
// answers the question, and routd's own reader takes the same flag.
func (s *Store) ErroredChatJIDs() ([]string, error) {
	return chats.ErroredChatJIDs(s.st())
}

// failedRunWindow is how far back the failed-run dot looks.
const failedRunWindow = 24 * time.Hour

// failedRunCeiling is the dot's own limit: past it the number is "at least this
// many" and the page still renders.
const failedRunCeiling = 1000

// FailedTaskOwners lists the owning folder of each of those runs, one row per
// run rather than per task: the count above counts runs too, and a pair that
// aggregated differently would disagree with itself. They read through ONE
// method for that reason.
//
// It is the one read here that crosses the boundary, and it CANNOT be one
// statement: a run log and a task are two entities, and an entity has no join.
// So the log names the task ids and the task partition answers who owns them. A
// run whose task is gone is dropped.
func (s *Store) FailedTaskOwners() ([]string, error) {
	runs, err := s.failedRuns()
	if err != nil {
		return nil, err
	}
	st := s.st()
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.TaskID)
	}
	owners := map[string]string{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		owner, known := owners[id]
		if !known {
			t, ok, err := tasks.TaskByID(st, id)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			owner = t.Owner
			owners[id] = owner
		}
		out = append(out, owner)
	}
	return out, nil
}

// failedRuns is the window both halves of the dot read, so neither can drift
// from the other about which runs it counts.
func (s *Store) failedRuns() ([]tasks.TaskRunLog, error) {
	return tasks.FailedRunsSince(context.Background(), s.st(), time.Now().Add(-failedRunWindow), failedRunCeiling)
}
