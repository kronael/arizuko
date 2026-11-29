package resources

import (
	"net/http"
	"reflect"

	"github.com/kronael/arizuko/resreg"
)

// TurnControlRow is one thing that waits to run. A row with a TurnID is a
// deferred turn. The row without one is the instance breaker: an empty Folder
// holds every folder, and Cause is the provider's reason for a provider hold.
type TurnControlRow struct {
	TurnID        string `db:"turn_id" json:"turn_id"`
	Folder        string `json:"folder"`
	ChatJID       string `json:"chat_jid"`
	Cause         string `json:"cause"`
	RetryCount    int    `json:"retry_count"`
	NextAttemptAt string `json:"next_attempt_at"`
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
