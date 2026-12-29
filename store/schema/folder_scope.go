package schema

import (
	"strings"

	"github.com/kronael/arizuko/core"

	"github.com/kronael/arizuko/objstore"
)

// FolderScope names ONE entity that carries a folder coordinate, and how to
// read the folder out of one of its items. FolderOf is a function because the
// folder sits somewhere different in each entity.
type FolderScope struct {
	Entity   string
	FolderOf func(objstore.Item) (string, bool)
	// Clear, when non-empty, names the attributes to take away INSTEAD of
	// deleting the item: the item outlives the folder and only its binding
	// goes.
	Clear []string
}

// EntityScopePurge is every scope. groups leads so the folder's own row goes
// first; nothing depends on the order. An entity may appear twice, which is
// why this is a slice: `group_watchers` carries TWO folder coordinates.
var EntityScopePurge = []FolderScope{
	// The folder itself and its children.
	{Entity: Groups,
		FolderOf: func(it objstore.Item) (string, bool) { return it.Key.Sort, true }},

	// Confers.
	{Entity: ACL, FolderOf: func(it objstore.Item) (string, bool) {
		parts := strings.Split(it.Key.Sort, KeySep)
		if len(parts) != 6 {
			return "", false
		}
		return parts[2], true // scope
	}},
	{Entity: ACL, FolderOf: func(it objstore.Item) (string, bool) {
		principal, _, _ := strings.Cut(it.Key.Sort, KeySep)
		return strings.CutPrefix(principal, "folder:")
	}},
	{Entity: ACLMembership, FolderOf: func(it objstore.Item) (string, bool) {
		child, _, ok := strings.Cut(it.Key.Sort, KeySep)
		if !ok {
			return "", false
		}
		return strings.CutPrefix(child, "folder:")
	}},
	{Entity: Secrets, FolderOf: func(it objstore.Item) (string, bool) {
		parts := strings.Split(it.Key.Sort, KeySep)
		if len(parts) != 3 || parts[0] != SecretScopeFolder {
			return "", false
		}
		return parts[1], true // scope_id
	}},
	{Entity: NetworkRules, FolderOf: func(it objstore.Item) (string, bool) {
		folder, _, ok := strings.Cut(it.Key.Sort, KeySep)
		return folder, ok
	}},

	// Routes in: the folder is the target URI's path.
	{Entity: Routes, FolderOf: func(it objstore.Item) (string, bool) {
		parts := strings.SplitN(it.Key.Sort, KeySep, 3)
		if len(parts) != 3 {
			return "", false
		}
		return core.ParseRouteTarget(parts[1]).Folder, true
	}},
	{Entity: ScheduledTasks, FolderOf: attrScope(AttrTaskOwner)},
	{Entity: PendingActions, FolderOf: attrScope(AttrPendGroupFolder)},

	// Reaches the next tenant.
	{Entity: WebRoutes, FolderOf: attrScope(AttrWebFolder)},
	{Entity: RouteTokens, FolderOf: attrScope(AttrTokOwnerFolder)},
	{Entity: GitHubSources, FolderOf: attrScope(AttrGHOwnerFolder)},
	{Entity: GDriveFiles, FolderOf: attrScope(AttrGDOwnerFolder)},
	{Entity: GDriveFiles, FolderOf: attrScope(AttrGDTargetFolder)},

	// Owned assets.
	{Entity: InstalledPackages, FolderOf: func(it objstore.Item) (string, bool) {
		folder, _, ok := strings.Cut(it.Key.Sort, KeySep)
		return folder, ok
	}},

	// The hot tier: each would be inherited by the next tenant of the path.
	{Entity: Sessions, FolderOf: func(it objstore.Item) (string, bool) {
		folder, _, err := SessionCoord(it.Key.Sort)
		return folder, err == nil
	}},
	{Entity: ChatReplyState, FolderOf: attrScope(AttrReplyEngagedFolder)},
	{Entity: SystemMessages, FolderOf: func(it objstore.Item) (string, bool) {
		return SysMsgFolder(it.Key.Sort)
	}},

	// Watches: whichever end the deleted folder is.
	{Entity: GroupWatchers, FolderOf: func(it objstore.Item) (string, bool) {
		observer, _, err := WatcherCoord(it.Key.Sort)
		return observer, err == nil
	}},
	{Entity: GroupWatchers, FolderOf: func(it objstore.Item) (string, bool) {
		_, source, err := WatcherCoord(it.Key.Sort)
		return source, err == nil
	}},

	// The chat outlives the folder (it carries its own dispatch cursor), so the
	// binding goes and not the item.
	{Entity: Chats, FolderOf: attrScope(AttrChatStickyGroup),
		Clear: []string{AttrChatStickyGroup, AttrChatStickyTopic}},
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

// FolderScopeKeep names every other entity and why a group delete leaves it
// alone. With the two purge lists it is a TOTAL classification, and the
// completeness tests keep it total (BUGS L302 is what an untotal list costs a
// reader). `auth_users` and `session_log` belong to other owners.
var FolderScopeKeep = map[string]keepReason{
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

// FolderScopeUnpurged names a table that carries a folder coordinate the delete
// does NOT remove, and what blocks it. A row here outlives its folder and the
// next tenant of the path sees it.
var FolderScopeUnpurged = map[string]string{}

var InviteScopePurge = []FolderScope{
	{Entity: Invites, FolderOf: attrScope(AttrInvTargetGlob)},
	{Entity: InviteRedemptions, FolderOf: attrScope(AttrRedemptionGlob)},
}
