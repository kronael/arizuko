package store

import (
	"strings"

	"github.com/kronael/arizuko/core"

	"github.com/kronael/arizuko/objstore"
)

// entityScope names ONE entity that carries a folder coordinate, and how to
// read the folder out of one of its items. folderOf is a function because the
// folder sits somewhere different in each entity.
type entityScope struct {
	entity   string
	folderOf func(objstore.Item) (string, bool)
	// clear, when non-empty, names the attributes to take away INSTEAD of
	// deleting the item: the item outlives the folder and only its binding
	// goes.
	clear []string
}

// entityScopePurge is every scope. groups leads so the folder's own row goes
// first; nothing depends on the order. An entity may appear twice, which is
// why this is a slice: `group_watchers` carries TWO folder coordinates.
var entityScopePurge = []entityScope{
	// The folder itself and its children.
	{entity: Groups,
		folderOf: func(it objstore.Item) (string, bool) { return it.Key.Sort, true }},

	// Confers.
	{entity: ACL, folderOf: func(it objstore.Item) (string, bool) {
		parts := strings.Split(it.Key.Sort, KeySep)
		if len(parts) != 6 {
			return "", false
		}
		return parts[2], true // scope
	}},
	{entity: ACLMembership, folderOf: func(it objstore.Item) (string, bool) {
		child, _, ok := strings.Cut(it.Key.Sort, KeySep)
		if !ok {
			return "", false
		}
		return strings.CutPrefix(child, "folder:")
	}},
	{entity: Secrets, folderOf: func(it objstore.Item) (string, bool) {
		parts := strings.Split(it.Key.Sort, KeySep)
		if len(parts) != 3 || parts[0] != SecretScopeFolder {
			return "", false
		}
		return parts[1], true // scope_id
	}},
	{entity: NetworkRules, folderOf: func(it objstore.Item) (string, bool) {
		folder, _, ok := strings.Cut(it.Key.Sort, KeySep)
		return folder, ok
	}},

	// Routes in: the folder is the target URI's path.
	{entity: Routes, folderOf: func(it objstore.Item) (string, bool) {
		parts := strings.SplitN(it.Key.Sort, KeySep, 3)
		if len(parts) != 3 {
			return "", false
		}
		return core.ParseRouteTarget(parts[1]).Folder, true
	}},
	{entity: ScheduledTasks, folderOf: attrScope(attrTaskOwner)},
	{entity: PendingActions, folderOf: attrScope(AttrPendGroupFolder)},

	// Reaches the next tenant.
	{entity: WebRoutes, folderOf: attrScope(AttrWebFolder)},
	{entity: RouteTokens, folderOf: attrScope(attrTokOwnerFolder)},
	{entity: GitHubSources, folderOf: attrScope(attrGHOwnerFolder)},
	{entity: GDriveFiles, folderOf: attrScope(attrGDOwnerFolder)},
	{entity: GDriveFiles, folderOf: attrScope(attrGDTargetFolder)},

	// Owned assets.
	{entity: InstalledPackages, folderOf: func(it objstore.Item) (string, bool) {
		folder, _, ok := strings.Cut(it.Key.Sort, KeySep)
		return folder, ok
	}},

	// The hot tier: each would be inherited by the next tenant of the path.
	{entity: Sessions, folderOf: func(it objstore.Item) (string, bool) {
		folder, _, err := sessionCoord(it.Key.Sort)
		return folder, err == nil
	}},
	{entity: ChatReplyState, folderOf: attrScope(AttrReplyEngagedFolder)},
	{entity: SystemMessages, folderOf: func(it objstore.Item) (string, bool) {
		return SysMsgFolder(it.Key.Sort)
	}},

	// Watches: whichever end the deleted folder is.
	{entity: GroupWatchers, folderOf: func(it objstore.Item) (string, bool) {
		observer, _, err := watcherCoord(it.Key.Sort)
		return observer, err == nil
	}},
	{entity: GroupWatchers, folderOf: func(it objstore.Item) (string, bool) {
		_, source, err := watcherCoord(it.Key.Sort)
		return source, err == nil
	}},

	// The chat outlives the folder (it carries its own dispatch cursor), so the
	// binding goes and not the item.
	{entity: Chats, folderOf: attrScope(AttrChatStickyGroup),
		clear: []string{AttrChatStickyGroup, AttrChatStickyTopic}},
}

// attrScope reads the folder out of one named attribute. An item that does not
// carry it holds no folder coordinate and is skipped, never read as the empty
// folder.
func attrScope(name string) func(objstore.Item) (string, bool) {
	return func(it objstore.Item) (string, bool) {
		v, ok := it.Attrs[name]
		return v, ok
	}
}

// keepReason is why a group delete leaves a table alone.
type keepReason struct{ why string }

// keep is the verdict.
func keep(why string) keepReason { return keepReason{why: why} }

// folderScopeKeep names every other entity and why a group delete leaves it
// alone. With the two purge lists it is a TOTAL classification, and the
// completeness tests keep it total (BUGS L302 is what an untotal list costs a
// reader). `auth_users` and `session_log` belong to other owners.
var folderScopeKeep = map[string]keepReason{
	objstore.IndexEntity: keep("shared derived keys follow primary writes; includes migration markers"),
	RoutdWork:            keep("instance control and approval notifications survive folder retirement"),
	OnboardingWork:       keep("instance admission gates; no folder coordinate"),
	// History.
	"audit_log":      keep("the record of the delete itself commits with it"),
	"secret_use_log": keep("history"),
	"session_log":    keep("history"),
	"task_run_logs":  keep("history; a run names a task id the next tenant never mints"),
	"messages":       keep("the transcript of a chat that outlives the folder"),
	Inbound:          keep("accepted messages of a chat, keyed by chat; the worker appends them"),
	// Projections of `messages` with no folder coordinate.
	"message_activity": keep("one partition over every chat; it follows messages"),
	"message_delivery": keep("keyed by delivery status; it follows messages"),

	// Turn history.
	"turn_context": keep("live turns retire before the subtree is purged"),
	"turn_archive": keep("history, keyed by turn id"),
	"turn_results": keep("keyed by turn_id; a re-created folder mints new ones"),
	"turn_control": keep("instance-wide execution state"),

	// No folder coordinate at all.
	"pane_sessions":    keep("keyed by slack thread"),
	"user_profiles":    keep("a person, not a folder"),
	"auth_users":       keep("a person, not a folder"),
	"onboarding":       keep("a person, not a folder"),
	"onboarding_gates": keep("instance-wide"),
	"proxyd_routes":    keep("owner is a package or the instance, never a folder"),
	"resreg_scopes":    keep("one version marker per subsystem, instance-wide"),
	"counters":         keep("one server-minted number per name, instance-wide"),
}

// folderScopeUnpurged names a table that carries a folder coordinate the delete
// does NOT remove, and what blocks it. A row here outlives its folder and the
// next tenant of the path sees it.
var folderScopeUnpurged = map[string]string{}

var inviteScopePurge = []entityScope{
	{entity: Invites, folderOf: attrScope(attrInvTargetGlob)},
	{entity: InviteRedemptions, folderOf: attrScope(attrRedemptionGlob)},
}
