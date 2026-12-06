package schema

import "strings"

const (
	AttrMsgBot        = "is_bot_message"
	AttrMsgVerb       = "verb"
	AttrMsgSource     = "source"
	AttrMsgTurnID     = "turn_id"
	AttrMsgPlatformID = "platform_id"
)

// MsgCoord splits a position back into the instant and the id. A key that does
// not split names an item nobody wrote.
func MsgCoord(sortKey string) (ts, id string, ok bool) {
	return strings.Cut(sortKey, KeySep)
}

// VerbStatus is the verb of a turn's progress row (routd/turn_status.go).
const VerbStatus = "status"
