package turn

import (
	"fmt"
	"strings"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/turns"
)

// DeliveryPlace is where one turn delivery lands: a chat, and the thread inside
// it as either an existing thread id or the message a new thread roots on.
type DeliveryPlace struct {
	JID, ThreadID, ThreadRoot string
}

// Topic is the thread the delivered row is stored under.
func (p DeliveryPlace) Topic() string {
	if p.ThreadID != "" {
		return p.ThreadID
	}
	return p.ThreadRoot
}

// PlaceDelivery places a delivery to jid for turn tc: the delegation return
// address, the turn's topic, or a new thread on the trigger when the chat
// threads replies.
func PlaceDelivery(st *store.Store, tc turns.TurnContext, jid, explicitThread string, reply bool) (DeliveryPlace, error) {
	p := DeliveryPlace{JID: jid, ThreadID: explicitThread}
	if jid == tc.ChatJID {
		p.JID = ReturnTarget(tc, jid)
	}
	if jid != tc.ChatJID && jid != ReturnTarget(tc, tc.ChatJID) {
		return p, nil
	}
	if tc.Topic != "" {
		if p.ThreadID == "" {
			p.ThreadID = tc.Topic
		}
		return p, nil
	}
	trigger := TriggerThread(tc)
	if reply && p.ThreadID != "" && p.ThreadID == trigger &&
		p.JID == tc.ChatJID {
		p.ThreadRoot, p.ThreadID = p.ThreadID, ""
		return p, nil
	}
	if reply && p.ThreadID == "" && p.JID == tc.ChatJID {
		on, err := chats.ChatThreadReplies(st, p.JID)
		if err != nil {
			return p, fmt.Errorf("%w: chat thread preference could not be read: %v", chanlib.ErrPermanent, err)
		}
		if on {
			p.ThreadRoot = trigger
		}
	}
	return p, nil
}

// TriggerThread is the thread that a reply starts on the turn's trigger: the bare
// platform id every adapter sends as a topic; teled and slakd spell the trigger
// row id "<jid>/<id>".
func TriggerThread(tc turns.TurnContext) string {
	return strings.TrimPrefix(core.PlatformMsgID(tc.TriggerMsgID), tc.ChatJID+"/")
}

// inAnotherWorld reports whether routes give jid to another world and folder's
// own takes no message of it. An agent of folder is refused every delivery there,
// so its status line stays out too.
func inAnotherWorld(st *store.Store, folder, jid string) bool {
	owner := routes.DefaultFolderForJID(st, jid)
	world, _, _ := strings.Cut(folder, "/")
	return owner != "" && !SameWorld(owner, folder) && !routes.RoutableToFolder(st, jid, world)
}

// SameWorld reports whether two folders share their first segment.
func SameWorld(a, b string) bool {
	x, _, _ := strings.Cut(a, "/")
	y, _, _ := strings.Cut(b, "/")
	return x == y
}
