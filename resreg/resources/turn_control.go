package resources

import (
	"context"
	"net/http"
	"reflect"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// TurnControlRow is one thing that waits to run. A row with a TurnID is a
// deferred turn. The row without one is the instance breaker: an empty Folder
// holds every folder, and Cause is the provider's reason for a provider hold.
type TurnControlRow struct {
	TurnID        string `db:"turn_id" yaml:"turn_id" json:"turn_id"`
	Folder        string `yaml:"folder" json:"folder"`
	ChatJID       string `yaml:"chat_jid" json:"chat_jid"`
	Cause         string `yaml:"cause" json:"cause"`
	RetryCount    int    `yaml:"retry_count" json:"retry_count"`
	NextAttemptAt string `yaml:"next_attempt_at" json:"next_attempt_at"`
}

// ListTurnControl is the rows of the resource: the breaker while it holds, then
// each turn waiting for a retry.
func ListTurnControl(ctx context.Context, s *store.Store) ([]TurnControlRow, error) {
	control, _, err := turns.ReadTurnControl(ctx, s)
	if err != nil {
		return nil, err
	}
	running, err := turns.RunningTurns(s)
	if err != nil {
		return nil, err
	}
	rows := []TurnControlRow{}
	if control.Holds(control.Folder) {
		rows = append(rows, TurnControlRow{Folder: control.Folder, Cause: control.Reason,
			NextAttemptAt: core.TS(control.NextProbeAt)})
	}
	for _, tc := range running {
		if tc.State == schema.TurnPendingRetry {
			rows = append(rows, TurnControlRow{TurnID: tc.TurnID, Folder: tc.Folder,
				ChatJID: tc.ChatJID, Cause: tc.FailureCause, RetryCount: tc.RetryCount,
				NextAttemptAt: core.TS(tc.NextAttemptAt)})
		}
	}
	return rows, nil
}

var TurnControlMCPNames = map[resreg.Action]string{
	resreg.ActionList: "list_turn_control", resreg.Action("retry"): "retry_turn_control",
}

func init() {
	resreg.Register(resreg.Resource{
		Name: TurnControlName, Table: "turn_control", RowType: reflect.TypeFor[TurnControlRow](),
		PKFields: []string{"TurnID"},
		Endpoints: []resreg.Endpoint{
			{Action: resreg.ActionList, Verb: "GET", Path: "/v1/turn_control", Status: http.StatusOK},
			{Action: resreg.Action("retry"), Verb: "POST", Path: "/v1/turn_control/retry", Status: http.StatusOK},
		},
		Responses: map[resreg.Action]reflect.Type{resreg.ActionList: reflect.TypeFor[[]TurnControlRow]()},
		MCPNames:  TurnControlMCPNames,
		MCPDoc: map[resreg.Action]string{
			resreg.ActionList: "List what waits to run: each deferred turn with its cause, retry count and next attempt, " +
				"and the instance breaker while it holds folders (the row with no turn_id; an empty folder means every folder). Operator only.",
			resreg.Action("retry"): "Make one row of list_turn_control due now. With turn_id, the deferred turn and the breaker " +
				"that holds its folder become due in one write. Without it, the breaker becomes due and the next turn it held probes. " +
				"The recovery tick, at most 30 s later, runs the work under the normal admission rules. Operator only.",
		},
		MCPArgs: map[resreg.Action][]resreg.MCPArg{
			resreg.Action("retry"): {
				{Name: "turn_id", Type: "string", Description: "Deferred turn from list_turn_control. Omit it for the breaker row."},
			},
		},
	})
}
