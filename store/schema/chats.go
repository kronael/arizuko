package schema

import (
	"fmt"
	"strings"
)

const (
	// Exported because folder_scope.go reads the folder to decide a purge and
	// the move that carries these rows names the instant it re-renders.
	AttrReplyEngagedUntil  = "engaged_until"
	AttrReplyEngagedFolder = "engaged_folder"
)

const (
	// Exported: the move that carries these rows names the cursor it must NOT
	// re-render, and folder_scope.go reads the group pin and clears both.
	AttrChatAgentCursor = "agent_cursor"
	AttrChatStickyGroup = "sticky_group"
	AttrChatStickyTopic = "sticky_topic"
	AttrChatInputFirst  = "input_first"
	AttrChatInputLast   = "input_last"
)

const FlagSet = "1"

const (
	// AttrSessObservedCursor is the ambient window's watermark.
	AttrSessObservedCursor = "observed_cursor"
)

// SessionCoord splits a sort key back into (folder, topic). A key that does
// not split is a LOUD fault: it names an item nobody wrote.
func SessionCoord(sort string) (folder, topic string, err error) {
	folder, topic, ok := strings.Cut(sort, KeySep)
	if !ok {
		return "", "", fmt.Errorf("session %q does not split into (folder, topic)", sort)
	}
	return folder, topic, nil
}

// SysMsgFolder reads the folder out of one item's coordinate. Exported because
// folder_scope.go decides a purge from it.
func SysMsgFolder(sortKey string) (string, bool) {
	folder, _, ok := strings.Cut(sortKey, KeySep)
	return folder, ok
}
