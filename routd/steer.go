package routd

import (
	"cmp"
	"context"
	"fmt"
	"github.com/kronael/arizuko/store/turns"
	"log/slog"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/store/tasks"
)

// steer consumes the latest message of a routed chat BEFORE it reaches a turn:
// sticky navigation (@group / #topic), then slash commands, then the #topic
// prefix and the external route. True means consumed — the caller advances the
// cursor and skips the turn. at says a leading @name already selected folder,
// so no external route overrides it.
func (l *Loop) steer(chatJID string, last core.Message, folder string, at bool) bool {
	if l.handleStickyCommand(chatJID, last, folder) {
		return true
	}
	if l.handleCommand(chatJID, last, folder) {
		return true
	}
	return l.tryExternalRoute(chatJID, last, folder, at)
}

func (l *Loop) canSteer(chatJID string, msg core.Message, folder string, at bool) bool {
	if IsSteerCommand(msg) {
		return true
	}
	if !msg.BotMsg && !core.IsScheduledSender(msg.Sender) {
		_, text := typedText(msg.Content)
		if isStickyCommand(text) || rePrefixHash.MatchString(text) {
			return true
		}
	}
	if at {
		return false
	}
	target := l.resolveTarget(chatJID, msg, folder)
	return target != "" && router.IsAuthorizedRoutingTarget(folder, target)
}

// ack sends a steering acknowledgement to the chat; no-op without turn.Channels.
func (l *Loop) ack(chatJID, text string) { l.ackTo(chatJID, "", text) }

// ackTo is ack as a reply to a row: webd files a send under the topic of its
// reply id, so a web conversation shows only the acks sent so.
func (l *Loop) ackTo(chatJID, replyTo, text string) {
	if l.channels != nil {
		_, _ = turn.SendText(l.channels, chatJID, text, replyTo, "", "", "ack-"+core.MsgID(""), "")
	}
}

func isStickyCommand(content string) bool {
	t := strings.TrimSpace(content)
	if len(t) == 0 || (t[0] != '@' && t[0] != '#') {
		return false
	}
	return !strings.ContainsAny(t, " \n")
}

// handleStickyCommand pins (or resets) the chat's @group / #topic navigation.
// An @ to an unknown folder is NOT consumed: a bare @ at message start has too
// many meanings to swallow. On a web: chat the pin moves every conversation of
// the folder, so only a sender with access to the folder may set it; anyone
// else is told so and the row is consumed.
func (l *Loop) handleStickyCommand(chatJID string, msg core.Message, folder string) bool {
	if msg.BotMsg || msg.Hops > 0 || core.IsScheduledSender(msg.Sender) {
		return false
	}
	_, content := typedText(msg.Content)
	if !isStickyCommand(content) {
		return false
	}
	name := content[1:]
	if content[0] == '@' && name != "" && !l.db.GroupExists(name) {
		slog.Debug("@-prefix: unknown group, passing to agent", "chat_jid", chatJID, "name", name)
		return false
	}
	reply := webReplyID(chatJID, msg)
	if !l.mayPin(chatJID, folder, msg.Sender) ||
		(content[0] == '@' && name != "" && !l.mayPin(chatJID, name, msg.Sender)) {
		l.ackTo(chatJID, reply, "Pinning a topic or a group needs access to this group.")
		return true
	}
	switch content[0] {
	case '@':
		if name == "" {
			_ = chats.SetStickyGroup(l.db.Store, chatJID, "")
			l.ackTo(chatJID, reply, "routing reset to default")
			return true
		}
		_ = chats.SetStickyGroup(l.db.Store, chatJID, name)
		l.ackTo(chatJID, reply, "routing → "+name)
		return true
	case '#':
		_ = chats.SetStickyTopic(l.db.Store, chatJID, name)
		if name == "" {
			l.ackTo(chatJID, reply, "topic reset to default")
		} else {
			l.ackTo(chatJID, reply, "topic → "+name)
		}
		return true
	}
	return false
}

// webReplyID is the row an answer to msg replies to on a web chat, so webd
// files the answer in the conversation that sent it; other chats take none.
func webReplyID(chatJID string, msg core.Message) string {
	if core.JidPlatform(chatJID) == "web" {
		return msg.ID
	}
	return ""
}

// mayPin reports whether sender may set the chat's sticky pin toward folder.
// Any sender may on a chat of a platform; on a web: chat the sender needs the
// same access to the folder as webd's signed-in door (auth.MayInteract), so a
// guest, a sender without access and a denied sender hold none.
func (l *Loop) mayPin(chatJID, folder, sender string) bool {
	if core.JidPlatform(chatJID) != "web" {
		return true
	}
	ok, err := auth.MayInteract(l.db.Store, sender, folder)
	return err == nil && ok
}

// Slash-command output text is fixed — operators rely on the exact responses.
// /invite and /gate federate to onbod over HTTP; a nil client reports the gap.

// typedText splits a message into the envelope gitd put in front of it and the
// text the person typed: the one reading the sticky and prefix handlers take.
// The envelope is the "[github " location header and the fenced diff hunk that
// can follow it. Any other leading [..] is typed text.
func typedText(raw string) (envelope, typed string) {
	t := strings.TrimSpace(raw)
	if !strings.HasPrefix(t, "[github ") {
		return "", t
	}
	i := strings.Index(t, "]")
	if i < 0 {
		return "", t
	}
	typed = strings.TrimSpace(t[i+1:])
	if strings.HasPrefix(typed, "```") {
		if j := strings.Index(typed, "\n```"); j >= 0 {
			typed = strings.TrimSpace(typed[j+len("\n```"):])
		}
	}
	return strings.TrimSpace(strings.TrimSuffix(t, typed)), typed
}

// cmdText is the text a slash command reads: typedText, and for a message with
// no gitd envelope a leading [..] tag is dropped too, so "[tag] /new" is a
// command on every channel.
func cmdText(raw string) string {
	envelope, t := typedText(raw)
	if envelope == "" && strings.HasPrefix(t, "[") {
		if i := strings.Index(t, "]"); i >= 0 {
			t = strings.TrimSpace(t[i+1:])
		}
	}
	if strings.HasPrefix(t, "@") {
		if i := strings.IndexByte(t, ' '); i >= 0 {
			t = strings.TrimSpace(t[i+1:])
		} else {
			t = ""
		}
	}
	return t
}

// lookupCommand parses a leading slash command, normalizing the Slack \ alias
// and the Telegram @botname suffix. Returns the head ("/new") and its arg.
func lookupCommand(raw string) (head, arg string) {
	t := cmdText(raw)
	if strings.HasPrefix(t, "\\") {
		t = "/" + t[1:]
	}
	if !strings.HasPrefix(t, "/") {
		return "", ""
	}
	h, a, _ := strings.Cut(t, " ")
	h, _, _ = strings.Cut(strings.ToLower(h), "@")
	return h, a
}

// steerCommand runs one slash command. arg is the text after the head; msg is
// the row that carried it.
type steerCommand func(l *Loop, chatJID, folder, arg string, msg core.Message)

// steerCommands is a map, not a switch, so a SECOND reader can ask "is this
// row a command?" without running it: dispatch must find the command in a
// batch before it decides which row to steer (BUGS L336).
var steerCommands = map[string]steerCommand{
	"/new":    func(l *Loop, chat, folder, arg string, _ core.Message) { l.cmdNew(chat, folder, arg) },
	"/chatid": func(l *Loop, chat, _, _ string, _ core.Message) { l.ack(chat, chat) },
	"/ping":   func(l *Loop, chat, folder, _ string, _ core.Message) { l.cmdPing(chat, folder) },
	"/stop":   func(l *Loop, chat, folder, _ string, msg core.Message) { l.cmdStop(chat, folder, msg) },
	"/status": func(l *Loop, chat, folder, _ string, msg core.Message) { l.cmdStatus(chat, folder, msg.Sender) },
	"/root":   func(l *Loop, chat, folder, arg string, msg core.Message) { l.cmdRoot(chat, folder, arg, msg.Sender) },
	"/invite": func(l *Loop, chat, folder, arg string, msg core.Message) { l.cmdInvite(chat, folder, arg, msg.Sender) },
	"/link":   func(l *Loop, chat, _, _ string, msg core.Message) { l.cmdLink(chat, msg.Sender) },
	"/login":  func(l *Loop, chat, _, arg string, msg core.Message) { l.cmdLogin(chat, arg, msg.Sender) },
	"/gate":   func(l *Loop, chat, folder, arg string, msg core.Message) { l.cmdGate(chat, folder, arg, msg.Sender) },
}

// Verdicts must reach the suspended call without waiting for its agent worker.
var verdictCommands = map[string]steerCommand{
	"/approve": func(l *Loop, chat, folder, arg string, msg core.Message) {
		l.cmdResolveHold(chat, folder, arg, msg.Sender, PendingApproved, false)
	},
	"/reject": func(l *Loop, chat, folder, arg string, msg core.Message) {
		l.cmdResolveHold(chat, folder, arg, msg.Sender, PendingRejected, false)
	},
	"/always": func(l *Loop, chat, folder, arg string, msg core.Message) {
		l.cmdResolveHold(chat, folder, arg, msg.Sender, PendingApproved, true)
	},
}

func commandHandler(head string) steerCommand {
	if handler := verdictCommands[head]; handler != nil {
		return handler
	}
	return steerCommands[head]
}

func (l *Loop) handleVerdictCommand(chatJID string, msg core.Message) bool {
	if !IsSteerCommand(msg) {
		return false
	}
	head, arg := lookupCommand(msg.Content)
	handler := verdictCommands[head]
	if handler == nil {
		return false
	}
	handler(l, chatJID, "", arg, msg)
	return true
}

// IsSteerCommand reports whether this row is a slash command handleCommand
// would run. PURE — no store, no send — which lets dispatch call it on every
// row of a batch. A row an agent turn wrote (Hops > 0, stamped by routd alone)
// never runs one: its sender is the person who triggered that turn, and the
// agent must not act as them (BUGS L1018).
func IsSteerCommand(msg core.Message) bool {
	if msg.BotMsg || msg.Hops > 0 || core.IsScheduledSender(msg.Sender) {
		return false
	}
	head, _ := lookupCommand(msg.Content)
	return commandHandler(head) != nil
}

func (l *Loop) handleCommand(chatJID string, msg core.Message, folder string) bool {
	if !IsSteerCommand(msg) {
		return false
	}
	head, arg := lookupCommand(msg.Content)
	commandHandler(head)(l, chatJID, folder, arg, msg)
	l.publishRoundDone(chatJID, msg.ID, "success", "")
	return true
}

// cmdPing reports the resolved folder, its session prefix, the queue's in-flight
// run count and the registered-group count.
//
// The count is TURNS, not guests: `queue.ActiveCount()` counts what the queue holds,
// and one turn is one guest only while nothing is queued behind it. It said
// "containers" until the substrate stopped having any (BUGS `L389`).
func (l *Loop) cmdPing(chatJID, folder string) {
	sessID, _ := chats.GetSession(l.db.Store, folder, "")
	nGroups := len(groups.AllGroups(l.db.Store))
	active := l.q.ActiveCount()
	sess := "none"
	if sessID != "" {
		sess = sessID[:min(8, len(sessID))]
	}
	l.ack(chatJID, fmt.Sprintf(
		"pong\ngroup: %s\nsession: %s\nactive turns: %d\nregistered groups: %d",
		folder, sess, active, nGroups))
}

// cmdStop cancels the turns of the conversation the row was sent in and asks
// runed to kill the spawn of each; other topics and chats of the folder keep
// running. A turn belongs to the stop when it replies in the command's chat and
// ran in the command's effective topic (turnTopic), or ran at the top level of a
// chat that replies in threads and the command is typed in the thread rooted
// on the turn's trigger.
//
// A spawn runed holds while routd has no turn of the conversation on record is
// runed's to reap at its run timeout.
//
// The answers name the TURN. A turn is a sandbox, and an operator who reads
// "container" goes looking for one with `docker ps` (BUGS `L389`).
func (l *Loop) cmdStop(chatJID, folder string, msg core.Message) {
	_, pin := l.db.StickyState(chatJID)
	topic := turnTopic(pin, msg, l.resolve(chatJID, msg).TopicPinned)
	owns := func(tc turns.TurnContext) bool {
		if cmp.Or(tc.ReturnTo, tc.ChatJID) != chatJID {
			return false
		}
		root, threaded := strings.CutPrefix(tc.TriggerMsgID, tc.ChatJID+"/")
		return tc.Topic == topic || (tc.Topic == "" && topic != "" && threaded && root == topic)
	}
	reply := webReplyID(chatJID, msg)
	canceled, err := l.q.Cancel(folder, owns)
	if err != nil {
		slog.Error("cancel turns", "folder", folder, "topic", topic, "err", err)
		l.ackTo(chatJID, reply, "Failed to stop the turn.")
		return
	}
	notified := turn.HasStoppedStatus(l.db.Store, chatJID, canceled)
	stopper, ok := l.runner.(RunStopper)
	if !ok {
		if !notified {
			l.ackTo(chatJID, reply, "No active turn for this chat.")
		}
		return
	}
	killed := false
	for _, id := range canceled {
		res, err := stopper.StopFolder(context.Background(), folder, id)
		if err != nil {
			slog.Warn("cmdStop: runed stop failed", "jid", chatJID, "folder", folder, "turn_id", id, "err", err)
			continue
		}
		killed = killed || res.Killed
	}
	if notified {
		return
	}
	if killed {
		l.ackTo(chatJID, reply, turn.RenderStatus(turn.Status{Phase: "stopped"}))
	} else {
		l.ackTo(chatJID, reply, "No active turn for this chat.")
	}
}

// denyNonOperator is the ONE gate the operator-only slash commands share and
// the one place their refusal is worded; true means refused. The ack NAMES the
// principal tested: IsOperator reads the sender string verbatim, so an operator
// whose grant row names a different platform id reads a bare "operator only"
// as the platform refusing everybody (BUGS L333, L334). The WARN is the
// operator-side half: a steer denial writes no message row and no audit row,
// so without it the refusal leaves NO trace on the instance.
func (l *Loop) denyNonOperator(chatJID, sender, cmd string) bool {
	if l.db.IsOperator(sender) {
		return false
	}
	slog.Warn("operator command denied: the sender holds no ** grant",
		"cmd", cmd, "chat_jid", chatJID, "sender", sender)
	l.ack(chatJID, fmt.Sprintf(
		"Permission denied: %s requires an operator grant (**); %q has none.", cmd, sender))
	return true
}

// cmdStatus reports instance-wide counts, operator-only: instance-wide
// visibility is a `**` privilege, not a folder position (a top-level world is a
// tenant like any other).
func (l *Loop) cmdStatus(chatJID, folder, sender string) {
	if l.denyNonOperator(chatJID, sender, "/status") {
		return
	}
	nChannels := 0
	if l.srv != nil && l.srv.reg != nil {
		nChannels = len(l.srv.reg.All())
	}
	nGroups := len(groups.AllGroups(l.db.Store))
	active := l.q.ActiveCount()
	errored := l.db.CountErroredChats()
	tasks := tasks.CountActiveTasks(l.db.Store)
	l.ack(chatJID, fmt.Sprintf(
		"status\nchannels: %d\ngroups: %d\nactive turns: %d\nerrored chats: %d\nactive tasks: %d",
		nChannels, nGroups, active, errored, tasks))
}

// cmdRoot raises the caller's message to a root turn — the ONLY path to root,
// gated on the operator `**` grant, NOT on folder shape (a top-level world is
// a tenant). The arg is re-injected in place and registered in
// pendingElevation, so runTurn spawns it Elevated; the reply lands back here.
func (l *Loop) cmdRoot(chatJID, folder, arg, sender string) {
	if l.denyNonOperator(chatJID, sender, "/root") {
		return
	}
	if arg == "" {
		l.ack(chatJID, "Usage: /root <message>")
		return
	}
	// Elevation is one-shot: this message only.
	msg := core.Message{
		ID:        core.MsgID("root-" + folder),
		ChatJID:   chatJID,
		Sender:    sender,
		Content:   arg,
		Timestamp: time.Now().UTC(),
	}
	l.pendingElevation.Store(msg.ID, struct{}{})
	if err := l.db.PutMessage(msg); err != nil {
		l.pendingElevation.Delete(msg.ID)
		slog.Warn("cmdRoot: put message", "jid", chatJID, "folder", folder, "err", err)
		l.ack(chatJID, "Failed to raise root turn.")
		return
	}
	l.q.EnqueueMessageCheck(chatJID)
}

// cmdInvite mints an invite via onbod's POST /v1/invites, operator-only. The
// target is the folder + "/" so the redeemer picks a username under it.
func (l *Loop) cmdInvite(chatJID, folder, arg, sender string) {
	if l.denyNonOperator(chatJID, sender, "/invite") {
		return
	}
	maxUses := 1
	if arg != "" {
		n, err := strconv.Atoi(strings.TrimSpace(arg))
		if err != nil || n < 1 {
			l.ack(chatJID, "Usage: /invite [max_uses]")
			return
		}
		maxUses = n
	}
	if l.onbod == nil {
		l.ack(chatJID, "Invites are managed by onbod; run `arizuko invite` (ONBOD_URL not wired).")
		return
	}
	if _, err := auth.CheckGrant(l.db.Store, auth.Caller{Principal: sender}, auth.Ask{}, auth.Mutation{Row: acl.InviteGrantRow(folder + "/")}); err != nil {
		l.ack(chatJID, "Failed to create invite.")
		return
	}
	inv, err := l.onbod.CreateInvite(folder+"/", sender, maxUses, nil)
	if err != nil {
		slog.Warn("cmdInvite: onbod create failed", "jid", chatJID, "folder", folder, "err", err)
		l.ack(chatJID, "Failed to create invite.")
		return
	}
	l.ack(chatJID, fmt.Sprintf("Invite to a new group under %s, for %d use(s): %s",
		folder, maxUses, core.InviteURL(l.webHost, inv.Token)))
}

// cmdLink answers with the page that links the sender's chat identity to a web
// account. The sender wrote the command, so no grant is asked; the account side
// consents on the page. In a group anyone could open the link first and take the
// identity, so only a direct chat gets one.
func (l *Loop) cmdLink(chatJID, sender string) {
	switch core.JidPlatform(sender) {
	case "", "web", "hook", "anon":
		l.ack(chatJID, "This chat has no platform account to link.")
		return
	}
	base := core.PublicBaseURL(l.webHost)
	if base == "" {
		l.ack(chatJID, "This instance has no web host, so there is no page to link on.")
		return
	}
	isGroup, err := chats.ChatIsGroup(l.db.Store, chatJID)
	if err == nil && isGroup {
		l.ack(chatJID, "Send /link to me in a direct message.")
		return
	}
	var token string
	if err == nil {
		token, err = onboarding.IssuePairingLink(context.Background(), l.db.Store, sender, "")
	}
	if err != nil {
		slog.Warn("cmdLink: mint failed", "jid", chatJID, "sender", sender, "err", err)
		l.ack(chatJID, "Failed to create the link.")
		return
	}
	l.ack(chatJID, fmt.Sprintf("Open this within %d minutes to link this chat to your account: %s/pair/%s",
		int(onboarding.PairingTTL.Minutes()), base, token))
}

// cmdLogin answers with the page that signs the sender's account in to a model
// service, operator-only.
func (l *Loop) cmdLogin(chatJID, service, sender string) {
	if l.denyNonOperator(chatJID, sender, "/login") {
		return
	}
	login, ok := secrets.LoginOf(strings.ToLower(strings.TrimSpace(service)))
	if !ok {
		names := make([]string, 0, len(secrets.Logins))
		for _, known := range secrets.Logins {
			names = append(names, known.Service)
		}
		l.ack(chatJID, "Usage: /login "+strings.Join(names, "|"))
		return
	}
	base := core.PublicBaseURL(l.webHost)
	if base == "" {
		l.ack(chatJID, "This instance has no web host, so there is no page to sign in on.")
		return
	}
	text := fmt.Sprintf("Sign in to %s here: %s/dash/me/logins/%s", login.Service, base, login.Service)
	account, err := l.db.AccountOf(sender)
	if err != nil {
		slog.Warn("cmdLogin: account lookup failed", "sender", sender, "err", err)
		l.ack(chatJID, "Failed to read your account.")
		return
	}
	if account == sender && core.JidPlatform(chatJID) != "web" {
		text += "\nThis chat is not linked to your account yet. Send /link to me in a direct message, so that your messages here use the login."
	}
	l.ack(chatJID, text)
}

// cmdGate manages the onboarding gates via onbod's /v1/gates, operator-only.
func (l *Loop) cmdGate(chatJID, folder, arg, sender string) {
	if l.denyNonOperator(chatJID, sender, "/gate") {
		return
	}
	parts := strings.Fields(arg)
	action := ""
	if len(parts) > 0 {
		action = parts[0]
	}
	// Validate the shape BEFORE touching onbod, so an unknown subcommand gets
	// the usage line even with no onbod wired.
	switch action {
	case "", "list", "add", "rm", "enable", "disable":
	default:
		l.ack(chatJID, "Usage: /gate [list|add|rm|enable|disable]")
		return
	}
	if l.onbod == nil {
		l.ack(chatJID, "Gates are managed by onbod (ONBOD_URL not wired).")
		return
	}
	switch action {
	case "", "list":
		gates, err := l.onbod.ListGates()
		if err != nil {
			l.ack(chatJID, "Failed to list gates.")
			return
		}
		if len(gates) == 0 {
			l.ack(chatJID, "no gates")
			return
		}
		var b strings.Builder
		for _, g := range gates {
			en := "enabled"
			if !g.Enabled {
				en = "disabled"
			}
			fmt.Fprintf(&b, "%s %d/day %s\n", g.Gate, g.LimitPerDay, en)
		}
		l.ack(chatJID, strings.TrimRight(b.String(), "\n"))
	case "add":
		if len(parts) < 3 {
			l.ack(chatJID, "Usage: /gate add <spec> <N>")
			return
		}
		n, err := strconv.Atoi(strings.TrimSuffix(parts[2], "/day"))
		if err != nil || n < 1 {
			l.ack(chatJID, "Usage: /gate add <spec> <N>")
			return
		}
		if err := l.onbod.PutGate(parts[1], n); err != nil {
			l.ack(chatJID, "Failed to add gate.")
			return
		}
		l.ack(chatJID, fmt.Sprintf("gate added: %s %d/day", parts[1], n))
	case "rm":
		if len(parts) < 2 {
			l.ack(chatJID, "Usage: /gate rm <spec>")
			return
		}
		if err := l.onbod.DeleteGate(parts[1]); err != nil {
			l.ack(chatJID, "Failed to remove gate.")
			return
		}
		l.ack(chatJID, "gate removed: "+parts[1])
	case "enable", "disable":
		if len(parts) < 2 {
			l.ack(chatJID, "Usage: /gate "+action+" <spec>")
			return
		}
		if err := l.onbod.EnableGate(parts[1], action == "enable"); err != nil {
			l.ack(chatJID, "Failed to "+action+" gate.")
			return
		}
		l.ack(chatJID, "gate "+action+"d: "+parts[1])
	}
}

// cmdNew clears the folder's session (root or #topic) AND re-injects trailing
// text as a fresh inbound, so `/new look into X` clears then processes "look
// into X". The consumed /new row advances the cursor, so the follow-up runs on
// a clean session on the next pass.
func (l *Loop) cmdNew(chatJID, folder, arg string) {
	label := "Session cleared."
	followup := ""
	if strings.HasPrefix(strings.TrimSpace(arg), "#") {
		label = "Topic session cleared."
		name, rest, _ := parsePrefix(arg)
		_ = chats.DeleteSession(l.db.Store, folder, "#"+name)
		if rest != "" {
			followup = "#" + name + " " + rest
		}
	} else {
		_ = chats.DeleteSession(l.db.Store, folder, "")
		followup = strings.TrimSpace(arg)
	}
	if followup == "" {
		l.ack(chatJID, label)
		return
	}
	_ = l.db.PutMessage(core.Message{
		ID:        core.MsgID("cmd-new"),
		ChatJID:   chatJID,
		Sender:    "user",
		Content:   followup,
		Timestamp: time.Now().UTC(),
	})
	l.q.EnqueueMessageCheck(chatJID)
	l.ack(chatJID, label+" Processing your message...")
}

// Navigation prefixes sit at the very start of the message; mid-content
// @mentions / #tags are references, not nav.
var rePrefixHash = regexp.MustCompile(`^\s*#(\w[\w-]*)`)

func parsePrefix(text string) (name, rest string, ok bool) {
	for _, re := range []*regexp.Regexp{router.RePrefixAt, rePrefixHash} {
		m := re.FindStringSubmatchIndex(text)
		if m == nil {
			continue
		}
		return text[m[2]:m[3]], strings.TrimSpace(text[m[1]:]), true
	}
	return "", "", false
}

// tryExternalRoute re-appends a #topic-prefixed message under that topic, or
// delegates the message to the group a reply, the sticky pin or a routing rule
// names outside the current folder. A leading @name that selected folder
// (at) is final: resolveFolder decided it.
func (l *Loop) tryExternalRoute(chatJID string, msg core.Message, folder string, at bool) bool {
	if l.handlePrefixLayer(chatJID, msg) {
		return true
	}
	if at {
		return false
	}
	target := l.resolveTarget(chatJID, msg, folder)
	if target != "" && router.IsAuthorizedRoutingTarget(folder, target) {
		l.delegate(target, msg.Content, chatJID)
		return true
	}
	return false
}

// handlePrefixLayer re-appends the stripped message under topic="#name".
func (l *Loop) handlePrefixLayer(chatJID string, msg core.Message) bool {
	if msg.BotMsg || msg.Hops > 0 || core.IsScheduledSender(msg.Sender) {
		return false
	}
	envelope, typed := typedText(msg.Content)
	if !rePrefixHash.MatchString(typed) {
		return false
	}
	name, stripped, ok := parsePrefix(typed)
	if !ok || name == "" {
		return false
	}
	// The envelope stays with the message, so the turn that takes it still
	// reads where it sits and which id a reply names.
	if envelope != "" {
		stripped = envelope + "\n\n" + stripped
	}
	_ = l.db.PutMessage(core.Message{
		ID:        core.MsgID("topic"),
		ChatJID:   chatJID,
		Sender:    msg.Sender,
		Name:      msg.Name,
		Content:   stripped,
		Topic:     "#" + name,
		Timestamp: time.Now().UTC(),
	})
	l.q.EnqueueMessageCheck(chatJID)
	return true
}

// leadingAt reads the leading @name of a message through the typed text, so
// the envelope gitd adds in front never hides it. rest is the message without
// the prefix, envelope kept.
func leadingAt(content string) (name, rest string, ok bool) {
	envelope, typed := typedText(content)
	m := router.RePrefixAt.FindStringSubmatchIndex(typed)
	if m == nil {
		return "", "", false
	}
	rest = strings.TrimSpace(typed[m[1]:])
	if envelope != "" {
		rest = envelope + "\n\n" + rest
	}
	return typed[m[2]:m[3]], rest, true
}

// takeAtName hands a message its leading @name selected for target to the turn
// without the prefix, and opens the conversation for target: later messages in
// this chat and thread follow the engagement rules, as after a reply.
func (l *Loop) takeAtName(chatJID string, m core.Message, target string) core.Message {
	if _, rest, ok := leadingAt(m.Content); ok {
		m.Content = rest
	}
	if l.engagementTTL > 0 {
		topic := (&chatReads{db: l.db, chatJID: chatJID}).effectiveTopic(m.Topic)
		if err := l.db.SetEngagement(chatJID, topic, target, l.engagementTTL); err != nil {
			slog.Error("@name: engage the target", "target", target, "jid", chatJID, "err", err)
		}
	}
	return m
}

// findNamedGroup resolves @name to the nearest existing <ancestor>/<name>,
// walking up from folder: folder/name, then parent/name, and so on. The walk
// stops at the top-level world (the first path segment), so a name never
// reaches another tenant. "" when no such group exists.
func (l *Loop) findNamedGroup(folder, name string) string {
	for cur := folder; cur != "" && cur != "."; cur = path.Dir(cur) {
		if cand := cur + "/" + name; l.db.GroupExists(cand) {
			return cand
		}
		if !strings.Contains(cur, "/") {
			break
		}
	}
	return ""
}

// resolveTarget picks a delegation target distinct from selfFolder: a reply to
// a bot row routed elsewhere, then the chat's sticky group, then the route
// table. "" when the target is self or none applies.
func (l *Loop) resolveTarget(chatJID string, msg core.Message, selfFolder string) string {
	if msg.ReplyToID != "" {
		if routed := messages.RoutedToByMessageID(l.db.Store, chatJID, msg.ReplyToID); routed != "" {
			if routed != selfFolder {
				return routed
			}
			return ""
		}
	}
	if sticky, _ := l.db.StickyState(chatJID); sticky != "" {
		if sticky != selfFolder {
			return sticky
		}
		return ""
	}
	routes, err := routes.RouteTable(l.db.Store)
	if err != nil || len(routes) == 0 {
		return ""
	}
	rt := router.ResolveRouteTarget(msg, routes)
	if rt.Folder != "" && rt.Folder != selfFolder {
		return rt.Folder
	}
	return ""
}

func (l *Loop) delegate(targetFolder, prompt, originJID string) {
	if !l.db.GroupExists(targetFolder) {
		l.ack(originJID, fmt.Sprintf("no group %q — create it first with register_group(folder=%q, jid=<chat jid>), then retry", targetFolder, targetFolder))
		return
	}
	if _, err := messages.PostGroup(l.db.PutMessage, targetFolder, prompt, originJID); err != nil {
		slog.Warn("group post failed", "target", targetFolder, "err", err)
		l.ack(originJID, err.Error())
		return
	}
	l.q.EnqueueMessageCheck(targetFolder)
}

// cmdResolveHold records a human's verdict on a held tool call (template/web/pub/arizuko/reference/grants.html).
// The agent's call is suspended on the row, so the verdict IS the answer: the
// waiter runs or refuses the call inside that turn; there is no out-of-turn
// dispatcher. Who may answer is decided inside resolveHoldInto, the SAME core
// the REST face runs. `standing` is /always: `yes` plus the skip-approval
// rule, one batch. There is no /never: acl rows carry no verdict identity
// (template/web/pub/arizuko/reference/grants.html).
func (l *Loop) cmdResolveHold(chatJID, folder, arg, sender, verdict string, standing bool) {
	id, note, _ := strings.Cut(strings.TrimSpace(arg), " ")
	if id == "" {
		l.ack(chatJID, "Usage: /approve <id> [note]  |  /reject <id> [note]  |  /always <id> [note]")
		return
	}
	ctx := context.Background()
	ws := &store.WriteSet{}
	p, err := l.db.resolveHoldInto(ctx, ws, id, verdict, sender, strings.TrimSpace(note), standing,
		fmt.Errorf("pending action %q %w (by someone else)", id, ErrPendingResolved))
	if err != nil {
		l.ack(chatJID, "Failed: "+err.Error())
		return
	}
	if err := l.db.Apply(ctx, ws); err != nil {
		l.ack(chatJID, "Failed: "+err.Error())
		return
	}
	switch {
	case verdict == PendingRejected:
		l.ack(chatJID, fmt.Sprintf("⛔ rejected (%s).", id))
	case standing:
		l.ack(chatJID, fmt.Sprintf("✅ ok (%s). %s Undo: revoke the %s%s skip row on the grants page.",
			id, p.RuleText, auth.HoldPrefix, p.Tool))
	default:
		l.ack(chatJID, fmt.Sprintf("✅ ok (%s) — the agent runs it now.", id))
	}
}
