package schema

import (
	"crypto/rand"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

func (StateIndexes) Companions(entity string, before, after objstore.Item) []objstore.Write {
	switch entity {
	case TurnControl:
		return []objstore.Write{routdWork("control", "singleton", time.Time{})}
	case TurnContexts:
		if before.Attrs[AttrTurnState] != after.Attrs[AttrTurnState] || before.Attrs[AttrTurnRunReturned] != after.Attrs[AttrTurnRunReturned] {
			return []objstore.Write{routdWork("control", "singleton", time.Time{})}
		}
		return nil
	case Chats:
		for _, name := range []string{AttrChatAgentCursor, AttrChatInputFirst, AttrChatInputLast} {
			if before.Attrs[name] != after.Attrs[name] {
				return []objstore.Write{routdWork("control", "singleton", time.Time{})}
			}
		}
		return nil
	case Routes, Groups:
		return []objstore.Write{routdWork("control", "singleton", time.Time{})}
	case PendingActions:
	default:
		return onboardingCompanions(entity, before, after)
	}
	if after.Attrs[AttrPendStatus] == "held" {
		return nil
	}
	if before.Attrs[objstore.IndexRevision] != "" && before.Attrs[AttrPendStatus] == after.Attrs[AttrPendStatus] && before.Attrs[AttrPendExpiresAt] == after.Attrs[AttrPendExpiresAt] {
		return nil
	}
	id := after.Key.Sort
	if id == "" {
		id = before.Key.Sort
	}
	if id == "" {
		return nil
	}
	return []objstore.Write{routdWork("approvals", id, time.Time{})}
}

func routdWork(kind, id string, due time.Time) objstore.Write {
	return objstore.Write{Op: objstore.Merge, Entity: RoutdWork, Key: objstore.Key{Partition: kind, Sort: id}, Attrs: map[string]string{"generation": rand.Text(), "due": core.TS(due)}}
}
