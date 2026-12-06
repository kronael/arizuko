package routd

// routes_match.go binds a route's `match` to the caller (BUGS L1005). A rule
// first-matches in seq order, so a folder-bound caller that may write a rule
// whose match covers a foreign chat takes that chat: inspect, send and the
// inbound all follow the route target. The rule, written once for the MCP and
// REST faces (ROUTING.md § A folder-bound caller writes only a rule for a chat
// of its own):
//
//   - the match must PIN one chat: `chat_jid=<jid>` with no glob character, or
//     `platform=<p> room=<r>` with none. Any other match (a glob, `room=` alone,
//     an empty match, `sender=` or `verb=` alone) covers chats the caller cannot
//     be shown to own, and is refused;
//   - the pinned chat must not resolve outside the caller's folder subtree: no
//     route that matches it (verb, sender and @name ignored) targets a folder
//     outside the subtree, and its route token (without one, the folder its
//     web: or hook: name carries) does not bind it there. A chat no route
//     matches belongs to nobody and may be claimed.
//
// An operator (an empty folder claim, or a turn holding the `**` admin grant)
// is not bound.

import (
	"net/http"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/routes"
)

// pinnedJIDs returns the chats a match names exactly, or nil when it pins none.
func pinnedJIDs(match string) []string {
	var platform, room string
	var jids []string
	for f := range strings.FieldsSeq(match) {
		k, pat, ok := strings.Cut(f, "=")
		if !ok || pat == "" || strings.ContainsAny(pat, `*?[\`) {
			continue
		}
		switch k {
		case "chat_jid":
			jids = append(jids, pat)
		case "platform":
			platform = pat
		case "room":
			room = pat
		}
	}
	if platform != "" && room != "" {
		jids = append(jids, platform+":"+room)
	}
	return jids
}

// chatOutside reports whether jid resolves outside folder's subtree.
func (s *Server) chatOutside(folder, jid string) (bool, error) {
	table, err := routes.RouteTable(s.db.Store)
	if err != nil {
		return false, err
	}
	msg := core.Message{ChatJID: jid}
	for _, r := range table {
		r.Match = chatKeysOnly(r.Match)
		if !router.RouteMatches(r, msg) {
			continue
		}
		if t := core.ParseRouteTarget(r.Target).Folder; t != "" && !groupfolder.Contains(folder, t) {
			return true, nil
		}
	}
	target := s.db.RouteTokenTarget(jid)
	if target == "" {
		target = groupfolder.JidFolder(jid)
	}
	return target != "" && !groupfolder.Contains(folder, target), nil
}

// chatKeysOnly drops the predicates a chat does not carry: verb, sender, at.
func chatKeysOnly(match string) string {
	var kept []string
	for f := range strings.FieldsSeq(match) {
		switch k, _, _ := strings.Cut(f, "="); k {
		case "verb", "sender", "at":
		default:
			kept = append(kept, f)
		}
	}
	return strings.Join(kept, " ")
}

// matchOwned answers nil when a folder-bound caller may write a rule with this
// match: it pins its chats and none resolves outside folder's subtree.
func (s *Server) matchOwned(folder, match string) error {
	jids := pinnedJIDs(match)
	if len(jids) == 0 {
		return resreg.Errorf(http.StatusForbidden,
			"route match %q does not name one chat: use chat_jid=<jid> or platform=<p> room=<r> without globs", match)
	}
	for _, jid := range jids {
		outside, err := s.chatOutside(folder, jid)
		if err != nil {
			return resreg.Errorf(http.StatusInternalServerError, "store_error")
		}
		if outside {
			return resreg.Errorf(http.StatusForbidden, "chat %s is outside your folder", jid)
		}
	}
	return nil
}
