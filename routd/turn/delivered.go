package turn

import (
	"context"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

// Delivered reports whether the turn answered: a bot row in its chat or Discord
// thread, or a successful action on a message.
func Delivered(st *store.Store, tc turns.TurnContext) (bool, error) {
	target := ReturnTarget(tc, tc.ChatJID)
	if messages.TurnHasBotReply(st, target, tc.TurnID) {
		return true, nil
	}
	if tj := DiscordThreadJID(target, tc.Topic); tj != "" && messages.TurnHasBotReply(st, tj, tc.TurnID) {
		return true, nil
	}
	return audit.HasSuccessfulTurnAction(context.Background(), st.Obj(), tc.TurnID, tc.Folder, tc.StartedAt,
		"message.like", "message.dislike", "message.edit", "message.delete", "message.pin", "message.unpin")
}

// DiscordThreadJID is the thread's own JID for a Discord turn whose topic is a
// thread id: discd places a thread under its parent channel's JID with the
// thread id as topic, while the agent replies to `discord:<guild>/<thread>`
// (discd/bot.go chatAndTopic). Empty for any other turn.
func DiscordThreadJID(jid, topic string) string {
	guild, _, ok := strings.Cut(jid, "/")
	if !ok || topic == "" || !strings.HasPrefix(guild, "discord:") {
		return ""
	}
	return guild + "/" + topic
}
