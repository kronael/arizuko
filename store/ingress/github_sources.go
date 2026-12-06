package ingress

// github_sources.go holds every read and write of `github_sources`: one item per
// webhook delivery source, addressed by its source key.
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd). The source key,
// "<kind>/<name>", is the string gitd resolves an inbound delivery by, so the
// verification read is one exact key. ListGitHubSources scans the partition:
// `owner_folder` is an attribute. Coordinate order IS `ORDER BY source`.
//
// `secret` is absent from the RowType, so this file is its only writer: the
// sealed credential never reaches the export an operator reads. `created_at`
// is core.TS at 30 bytes, the width resreg's entity path stamps (BUGS L97).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a source item carries. `source` is the coordinate.
const (
	attrGHSecret       = "secret"
	attrGHTargetFolder = "target_folder"
	attrGHRouteIDs     = "route_ids"
	attrGHCreatedAt    = "created_at"
)

// githubSourceKey is the coordinate of one source.
func githubSourceKey(source string) (objstore.Key, error) {
	if source == "" {
		return objstore.Key{}, errors.New("github source carries no key, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: source}, nil
}

// githubSourceFrom reads one item back.
func githubSourceFrom(it objstore.Item) GitHubSource {
	g := GitHubSource{Source: it.Key.Sort, OwnerFolder: it.Attrs[schema.AttrGHOwnerFolder]}
	g.CreatedAt, _ = time.Parse(core.TSLayout, it.Attrs[attrGHCreatedAt])
	return g
}

// githubSourceItem reads the item one source key names.
func githubSourceItem(ctx context.Context, s *store.Store, key string) (objstore.Item, bool, error) {
	k, err := githubSourceKey(key)
	if err != nil {
		return objstore.Item{}, false, err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.GitHubSources, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: k.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("read github source %q: %w", key, err)
	}
	if len(items) == 0 {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

// GitHubSource is one webhook delivery source gitd verifies (gitd/README.md). Source
// is "<kind>/<name>": repo/<owner>/<repo>, org/<owner> or app/<slug>. The
// sealed secret never leaves the row except through GitHubSourceSecret.
type GitHubSource struct {
	Source      string
	OwnerFolder string
	CreatedAt   time.Time
}

const (
	GitHubSourceRepo = "repo"
	GitHubSourceOrg  = "org"
	GitHubSourceApp  = "app"
)

var githubSegRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// GitHubSourceKey validates (kind, name) and returns the row key. A repo name is
// "<owner>/<repo>"; org and app names are one segment.
func GitHubSourceKey(kind, name string) (string, error) {
	segs := strings.Split(name, "/")
	switch kind {
	case GitHubSourceRepo:
		if len(segs) != 2 {
			return "", fmt.Errorf("repo name must be <owner>/<repo>, got %q", name)
		}
	case GitHubSourceOrg, GitHubSourceApp:
		if len(segs) != 1 {
			return "", fmt.Errorf("%s name must be one segment, got %q", kind, name)
		}
	default:
		return "", fmt.Errorf("kind must be repo, org or app, got %q", kind)
	}
	for _, s := range segs {
		if !githubSegRE.MatchString(s) || s == ".." {
			return "", fmt.Errorf("invalid name segment %q", s)
		}
	}
	return kind + "/" + name, nil
}

// ParseGitHubSourceKey splits a key into kind + name, validating both.
func ParseGitHubSourceKey(key string) (kind, name string, err error) {
	kind, name, found := strings.Cut(key, "/")
	if !found {
		return "", "", fmt.Errorf("source must be <kind>/<name>, got %q", key)
	}
	if _, err := GitHubSourceKey(kind, name); err != nil {
		return "", "", err
	}
	return kind, name, nil
}

// GitHubSourceRoutes renders a mention trigger and an observation fallback for
// every chat level of the source. Narrower sources win. Each JID level needs a
// row because `*` cannot cross `/`.
func GitHubSourceRoutes(key, folder string) ([]core.Route, error) {
	kind, name, err := ParseGitHubSourceKey(key)
	if err != nil {
		return nil, err
	}
	var repo, owner string
	var seq int
	switch kind {
	case GitHubSourceRepo:
		repo, seq = "github:"+name, 10
	case GitHubSourceOrg:
		repo, owner, seq = "github:"+name+"/*", "github:"+name, 20
	case GitHubSourceApp:
		repo, owner, seq = "github:*/*", "github:*", 30
	}
	observe := folder + "?observe#{jid}"
	chats := []string{repo + "/pr/*", repo + "/issue/*", repo}
	if owner != "" {
		chats = append(chats, owner)
	}
	rows := make([]core.Route, 0, 2*len(chats))
	for _, chat := range chats {
		rows = append(rows, core.Route{Seq: seq, Match: "chat_jid=" + chat + " verb=mention", Target: folder + "#{jid}"})
	}
	for _, chat := range chats {
		rows = append(rows, core.Route{Seq: seq * 10, Match: "chat_jid=" + chat, Target: observe})
	}
	return rows, nil
}

var ErrGitHubSourceExists = errors.New("github source already registered")

// AddGitHubSourceInto mints the secret, seals it, and buffers the source item
// and the route rows on the caller's write set. The raw secret is returned
// exactly once and is GENERATED here, never read back out of the sealed
// attribute. The source item is the one write that may refuse (refused is
// ErrGitHubSourceExists' place); the seeded rules are Merges that tolerate a
// rule already there. Every route id is minted before anything is buffered
// (mintRouteIDs).
func AddGitHubSourceInto(ctx context.Context, s *store.Store, ws *store.WriteSet, src GitHubSource,
	target string, refused error) (string, error) {
	if _, _, err := ParseGitHubSourceKey(src.Source); err != nil {
		return "", err
	}
	if src.OwnerFolder == "" || target == "" {
		return "", errors.New("owner_folder and target required")
	}
	rows, err := GitHubSourceRoutes(src.Source, target)
	if err != nil {
		return "", err
	}
	ids, err := routes.MintRouteIDs(ctx, s, len(rows))
	if err != nil {
		return "", err
	}
	for i := range rows {
		rows[i].ID = ids[i]
	}
	routeIDs, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	secret := routes.GenRouteToken()
	sealed, err := s.StoreValue(secret)
	if err != nil {
		return "", err
	}
	ts := src.CreatedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	key, err := githubSourceKey(src.Source)
	if err != nil {
		return "", err
	}
	// Create-if-absent: re-registering a source is REFUSED rather than
	// re-minting the secret GitHub is already signing with.
	if err := ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Put, Entity: schema.GitHubSources, Key: key,
		Attrs: map[string]string{
			attrGHSecret:             sealed,
			schema.AttrGHOwnerFolder: src.OwnerFolder,
			attrGHTargetFolder:       target,
			attrGHRouteIDs:           string(routeIDs),
			attrGHCreatedAt:          core.TS(ts),
		},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}); err != nil {
		return "", err
	}
	for _, r := range rows {
		w, werr := routes.RouteCreateWrite(r, "", "")
		if werr != nil {
			return "", werr
		}
		ws.Add(w)
	}
	return secret, nil
}

// RemoveGitHubSourceInto buffers the deletion of the source owned by ownerFolder
// and of the route rows its registration seeded. A cross-folder key matches
// zero rows. A concurrent change to the owner scope refuses the batch.
func RemoveGitHubSourceInto(ctx context.Context, s *store.Store, ws *store.WriteSet, key, ownerFolder string) (bool, error) {
	var pending store.WriteSet
	var hit bool
	version, err := objstore.ReadConsistent(ctx, s.Obj(), schema.OwnerScope(schema.OwnerRoutd), func(ctx context.Context) error {
		pending = store.WriteSet{}
		var err error
		hit, err = removeGitHubSourceInto(ctx, s, &pending, key, ownerFolder)
		return err
	})
	if err != nil || !hit {
		return false, err
	}
	ws.Add(pending.Writes()...)
	ws.Prove(version)
	return true, nil
}

func removeGitHubSourceInto(ctx context.Context, s *store.Store, ws *store.WriteSet, key, ownerFolder string) (bool, error) {
	it, ok, err := githubSourceItem(ctx, s, key)
	if err != nil {
		return false, err
	}
	// The owner is part of the predicate and not of the coordinate.
	if !ok || it.Attrs[schema.AttrGHOwnerFolder] != ownerFolder {
		return false, nil
	}
	target := it.Attrs[attrGHTargetFolder]
	if !groupfolder.IsValidFolder(target) || !groupfolder.Contains(ownerFolder, target) {
		return false, fmt.Errorf("github source %q has no valid target within owner %q; remove its routes and source manually", key, ownerFolder)
	}
	var ids []int64
	if err := json.Unmarshal([]byte(it.Attrs[attrGHRouteIDs]), &ids); err != nil {
		return false, fmt.Errorf("github source %q has no route identities; remove its routes and source manually", key)
	}
	rows, err := GitHubSourceRoutes(key, target)
	if err != nil {
		return false, err
	}
	if len(ids) != len(rows) {
		return false, fmt.Errorf("github source %q has invalid route identities; remove its routes and source manually", key)
	}
	for i := range rows {
		if ids[i] <= 0 {
			return false, fmt.Errorf("github source %q has invalid route identities; remove its routes and source manually", key)
		}
		rows[i].ID = ids[i]
	}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.GitHubSources, Key: it.Key})
	if err := deleteRoutesMatchingInto(ctx, s, ws, rows); err != nil {
		return false, err
	}
	return true, nil
}

func deleteRoutesMatchingInto(ctx context.Context, s *store.Store, ws *store.WriteSet, seeded []core.Route) error {
	wanted := make(map[objstore.Key]int64, len(seeded))
	for _, r := range seeded {
		key, err := routes.RouteKey(r)
		if err != nil {
			return err
		}
		wanted[key] = r.ID
	}
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Routes, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("read routes: %w", err)
	}
	var writes []objstore.Write
	for _, it := range items {
		r, err := routes.RouteFrom(it)
		if err != nil {
			return err
		}
		id, ok := wanted[it.Key]
		if !ok || (id != 0 && r.ID != id) {
			continue
		}
		writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: schema.Routes, Key: it.Key})
	}
	ws.Add(writes...)
	return nil
}

func githubSourceEvent(s *store.Store, action, key, owner string) audit.Event {
	return s.AuditEvent(audit.CategoryChannel, action, "github_sources/"+key, owner)
}

// AddGitHubSource registers a source and the rules that route it (the CLI
// path), in ONE batch with the row that records them: a source is never
// reachable by fewer rules than it asked for.
func AddGitHubSource(s *store.Store, src GitHubSource, target string) (string, error) {
	ctx := context.Background()
	ws := &store.WriteSet{}
	secret, err := AddGitHubSourceInto(ctx, s, ws, src, target, fmt.Errorf("%w: %s", ErrGitHubSourceExists, src.Source))
	if err != nil {
		return "", err
	}
	_, rec := audit.WriteFor(githubSourceEvent(s, "github_source.register", src.Source, src.OwnerFolder))
	if err := s.Apply(ctx, ws, rec); err != nil {
		return "", err
	}
	return secret, nil
}

// RemoveGitHubSource removes a source and the rules that routed it, in ONE
// batch with the row that records it.
func RemoveGitHubSource(s *store.Store, key, ownerFolder string) (bool, error) {
	ctx := context.Background()
	ws := &store.WriteSet{}
	hit, err := RemoveGitHubSourceInto(ctx, s, ws, key, ownerFolder)
	if err != nil || !hit {
		return hit, err
	}
	_, rec := audit.WriteFor(githubSourceEvent(s, "github_source.revoke", key, ownerFolder))
	if err := s.Apply(ctx, ws, rec); err != nil {
		return true, err
	}
	return true, nil
}

// ListGitHubSources returns the sources owned by ownerFolder; "" lists all.
func ListGitHubSources(s *store.Store, ownerFolder string) ([]GitHubSource, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.GitHubSources, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		return nil, fmt.Errorf("read github sources: %w", err)
	}
	var out []GitHubSource
	for _, it := range items {
		if ownerFolder != "" && it.Attrs[schema.AttrGHOwnerFolder] != ownerFolder {
			continue
		}
		out = append(out, githubSourceFrom(it))
	}
	return out, nil
}

// GitHubSourceSecret returns the raw secret for key, unsealed. ok=false when no
// such source exists.
func GitHubSourceSecret(s *store.Store, key string) (secret string, ok bool, err error) {
	it, ok, err := githubSourceItem(context.Background(), s, key)
	if err != nil || !ok {
		return "", false, err
	}
	secret, err = s.Open(it.Attrs[attrGHSecret])
	if err != nil {
		return "", false, err
	}
	return secret, true, nil
}
