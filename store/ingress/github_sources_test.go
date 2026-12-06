package ingress

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestGitHubSourceKey(t *testing.T) {
	good := map[[2]string]string{
		{"repo", "kronael/arizuko"}: "repo/kronael/arizuko",
		{"org", "kronael"}:          "org/kronael",
		{"app", "arizuko-krons"}:    "app/arizuko-krons",
	}
	for in, want := range good {
		got, err := GitHubSourceKey(in[0], in[1])
		if err != nil || got != want {
			t.Errorf("GitHubSourceKey(%q,%q) = %q, %v; want %q", in[0], in[1], got, err, want)
		}
		kind, name, err := ParseGitHubSourceKey(got)
		if err != nil || kind != in[0] || name != in[1] {
			t.Errorf("ParseGitHubSourceKey(%q) = %q, %q, %v", got, kind, name, err)
		}
	}
	bad := [][2]string{
		{"repo", "kronael"}, {"repo", "kronael/arizuko/pr"}, {"org", "kronael/arizuko"},
		{"app", ""}, {"user", "kronael"}, {"repo", "-kronael/arizuko"},
		{"org", ".."}, {"repo", "kronael/a b"}, {"org", "kron ael"},
	}
	for _, in := range bad {
		if key, err := GitHubSourceKey(in[0], in[1]); err == nil {
			t.Errorf("GitHubSourceKey(%q,%q) = %q, want error", in[0], in[1], key)
		}
	}
	for _, key := range []string{"kronael", "user/kronael", "repo/kronael", ""} {
		if _, _, err := ParseGitHubSourceKey(key); err == nil {
			t.Errorf("ParseGitHubSourceKey(%q) accepted", key)
		}
	}
}

// The whole seeded set, in order: a wildcard or a verb that drifts in any one
// row changes which folder a repository's traffic reaches (BUGS L417).
func TestGitHubSourceRoutes(t *testing.T) {
	cases := []struct {
		key  string
		want []core.Route
	}{
		{"repo/kronael/arizuko", []core.Route{
			{Seq: 10, Match: "chat_jid=github:kronael/arizuko/pr/* verb=mention", Target: "eng#{jid}"},
			{Seq: 10, Match: "chat_jid=github:kronael/arizuko/issue/* verb=mention", Target: "eng#{jid}"},
			{Seq: 10, Match: "chat_jid=github:kronael/arizuko verb=mention", Target: "eng#{jid}"},
			{Seq: 100, Match: "chat_jid=github:kronael/arizuko/pr/*", Target: "eng?observe#{jid}"},
			{Seq: 100, Match: "chat_jid=github:kronael/arizuko/issue/*", Target: "eng?observe#{jid}"},
			{Seq: 100, Match: "chat_jid=github:kronael/arizuko", Target: "eng?observe#{jid}"},
		}},
		{"org/kronael", []core.Route{
			{Seq: 20, Match: "chat_jid=github:kronael/*/pr/* verb=mention", Target: "eng#{jid}"},
			{Seq: 20, Match: "chat_jid=github:kronael/*/issue/* verb=mention", Target: "eng#{jid}"},
			{Seq: 20, Match: "chat_jid=github:kronael/* verb=mention", Target: "eng#{jid}"},
			{Seq: 20, Match: "chat_jid=github:kronael verb=mention", Target: "eng#{jid}"},
			{Seq: 200, Match: "chat_jid=github:kronael/*/pr/*", Target: "eng?observe#{jid}"},
			{Seq: 200, Match: "chat_jid=github:kronael/*/issue/*", Target: "eng?observe#{jid}"},
			{Seq: 200, Match: "chat_jid=github:kronael/*", Target: "eng?observe#{jid}"},
			{Seq: 200, Match: "chat_jid=github:kronael", Target: "eng?observe#{jid}"},
		}},
		{"app/arizuko-krons", []core.Route{
			{Seq: 30, Match: "chat_jid=github:*/*/pr/* verb=mention", Target: "eng#{jid}"},
			{Seq: 30, Match: "chat_jid=github:*/*/issue/* verb=mention", Target: "eng#{jid}"},
			{Seq: 30, Match: "chat_jid=github:*/* verb=mention", Target: "eng#{jid}"},
			{Seq: 30, Match: "chat_jid=github:* verb=mention", Target: "eng#{jid}"},
			{Seq: 300, Match: "chat_jid=github:*/*/pr/*", Target: "eng?observe#{jid}"},
			{Seq: 300, Match: "chat_jid=github:*/*/issue/*", Target: "eng?observe#{jid}"},
			{Seq: 300, Match: "chat_jid=github:*/*", Target: "eng?observe#{jid}"},
			{Seq: 300, Match: "chat_jid=github:*", Target: "eng?observe#{jid}"},
		}},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			got, err := GitHubSourceRoutes(c.key, "eng")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("rows = %d, want %d: %+v", len(got), len(c.want), got)
			}
			for i, w := range c.want {
				if got[i].Seq != w.Seq || got[i].Match != w.Match || got[i].Target != w.Target {
					t.Errorf("row %d = {%d %q %q}, want {%d %q %q}", i,
						got[i].Seq, got[i].Match, got[i].Target, w.Seq, w.Match, w.Target)
				}
			}
		})
	}
}

func keyedStore(t *testing.T) *store.Store {
	t.Helper()
	s := storetest.OpenMem(t)
	t.Cleanup(func() { s.Close() })
	s.SetSecretKeys([]byte("k1"))
	seedFolder(t, s, "eng")
	return s
}

func TestGitHubSource_AddListSecretRemove(t *testing.T) {
	s := keyedStore(t)
	secret, err := AddGitHubSource(s, GitHubSource{Source: "org/kronael", OwnerFolder: "eng"}, "eng")
	if err != nil {
		t.Fatal(err)
	}
	if len(secret) < 40 {
		t.Fatalf("secret too short: %q", secret)
	}
	stored := storedGitHubSecret(t, s, "org/kronael")
	if !strings.HasPrefix(stored, store.SecretV2Prefix) || strings.Contains(stored, secret) {
		t.Fatalf("secret stored in plaintext: %q", stored)
	}
	got, ok, err := GitHubSourceSecret(s, "org/kronael")
	if err != nil || !ok || got != secret {
		t.Fatalf("GitHubSourceSecret = %q, %v, %v", got, ok, err)
	}
	if _, ok, err := GitHubSourceSecret(s, "org/nobody"); ok || err != nil {
		t.Fatalf("unknown source = %v, %v", ok, err)
	}
	list, err := ListGitHubSources(s, "eng")
	if err != nil || len(list) != 1 || list[0].Source != "org/kronael" || list[0].OwnerFolder != "eng" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if all, _ := ListGitHubSources(s, ""); len(all) != 1 {
		t.Fatalf("list all = %+v", all)
	}
	if other, _ := ListGitHubSources(s, "other"); len(other) != 0 {
		t.Fatalf("list other = %+v", other)
	}
	rows := routes.AllRoutes(s)
	if len(rows) != 8 {
		t.Fatalf("seeded routes = %d, want 8: %+v", len(rows), rows)
	}
	if _, err := AddGitHubSource(s, GitHubSource{Source: "org/kronael", OwnerFolder: "eng"}, "eng"); !errors.Is(err, ErrGitHubSourceExists) {
		t.Fatalf("duplicate register err = %v", err)
	}
	if hit, err := RemoveGitHubSource(s, "org/kronael", "other"); hit || err != nil {
		t.Fatalf("cross-folder revoke = %v, %v", hit, err)
	}
	hit, err := RemoveGitHubSource(s, "org/kronael", "eng")
	if err != nil || !hit {
		t.Fatalf("revoke = %v, %v", hit, err)
	}
	if left := routes.AllRoutes(s); len(left) != 0 {
		t.Fatalf("routes left after revoke: %+v", left)
	}
	if _, ok, _ := GitHubSourceSecret(s, "org/kronael"); ok {
		t.Fatal("source still resolves after revoke")
	}
}

func TestGitHubSource_NoKeyRefuses(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "eng")
	ws := &store.WriteSet{}
	if _, err := AddGitHubSourceInto(context.Background(), s, ws, GitHubSource{Source: "app/x", OwnerFolder: "eng"}, "eng", ErrGitHubSourceExists); !errors.Is(err, store.ErrNoSecretsKey) {
		t.Fatalf("err = %v, want ErrNoSecretsKey", err)
	}
}

// storedGitHubSecret reads the sealed value off the item. No reader hands back
// the value at rest — GitHubSourceSecret opens it — so the at-rest assertion
// addresses the coordinate and the attribute name github_sources.go declares.
func storedGitHubSecret(t *testing.T, s *store.Store, source string) string {
	t.Helper()
	key, err := githubSourceKey(source)
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.GitHubSources, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("github_sources items for %q = %d, want 1", source, len(items))
	}
	return items[0].Attrs[attrGHSecret]
}

func TestGitHubSourceRemoveKeepsOtherTargets(t *testing.T) {
	s := keyedStore(t)
	for _, tc := range []struct{ source, owner, target string }{
		{"app/one", "eng", "eng/sub"},
		{"app/two", "other", "other/sub"},
	} {
		if _, err := AddGitHubSource(s, GitHubSource{Source: tc.source, OwnerFolder: tc.owner}, tc.target); err != nil {
			t.Fatal(err)
		}
	}
	if hit, err := RemoveGitHubSource(s, "app/one", "eng"); err != nil || !hit {
		t.Fatalf("remove = %v, %v", hit, err)
	}
	if _, ok, err := GitHubSourceSecret(s, "app/one"); err != nil || ok {
		t.Fatalf("removed source remains: ok=%v err=%v", ok, err)
	}
	if _, ok, err := GitHubSourceSecret(s, "app/two"); err != nil || !ok {
		t.Fatalf("other source missing: ok=%v err=%v", ok, err)
	}
	rows := routes.AllRoutes(s)
	want, err := GitHubSourceRoutes("app/two", "other/sub")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(want) {
		t.Fatalf("remaining routes = %+v, want %+v", rows, want)
	}
	for _, route := range rows {
		if !strings.HasPrefix(route.Target, "other/sub") {
			t.Errorf("unexpected route: %+v", route)
		}
	}
}

func TestGitHubSourceRemoveRefusesStaleBatch(t *testing.T) {
	s := keyedStore(t)
	ctx := context.Background()
	if _, err := AddGitHubSource(s, GitHubSource{Source: "app/one", OwnerFolder: "eng"}, "eng"); err != nil {
		t.Fatal(err)
	}
	stale := &store.WriteSet{}
	if hit, err := RemoveGitHubSourceInto(ctx, s, stale, "app/one", "eng"); err != nil || !hit {
		t.Fatalf("buffer removal = %v, %v", hit, err)
	}
	if hit, err := RemoveGitHubSource(s, "app/one", "eng"); err != nil || !hit {
		t.Fatalf("remove = %v, %v", hit, err)
	}
	if _, err := AddGitHubSource(s, GitHubSource{Source: "app/one", OwnerFolder: "other"}, "other"); err != nil {
		t.Fatal(err)
	}
	before := routes.AllRoutes(s)
	if err := s.Apply(ctx, stale); !errors.Is(err, objstore.ErrScopeMoved) {
		t.Fatalf("stale removal = %v, want scope moved", err)
	}
	sources, err := ListGitHubSources(s, "other")
	if err != nil || len(sources) != 1 || sources[0].Source != "app/one" {
		t.Fatalf("new owner's source = %+v, %v", sources, err)
	}
	if after := routes.AllRoutes(s); !reflect.DeepEqual(after, before) {
		t.Fatalf("routes changed: before %+v, after %+v", before, after)
	}
}

func TestGitHubSourceRemoveLegacyKeepsSourceAndRoutes(t *testing.T) {
	s := keyedStore(t)
	for _, tc := range []struct{ source, owner string }{{"app/one", "eng"}, {"app/two", "other"}} {
		if _, err := AddGitHubSource(s, GitHubSource{Source: tc.source, OwnerFolder: tc.owner}, tc.owner); err != nil {
			t.Fatal(err)
		}
	}
	key, err := githubSourceKey("app/one")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Obj().GuardedBatch(context.Background(), nil, []objstore.Write{{
		Op: objstore.Update, Entity: schema.GitHubSources, Key: key, Remove: []string{attrGHTargetFolder, attrGHRouteIDs},
	}}); err != nil {
		t.Fatal(err)
	}
	if hit, err := RemoveGitHubSource(s, "app/one", "eng"); err == nil || hit {
		t.Fatalf("legacy removal = %v, %v; want error", hit, err)
	}
	if _, ok, err := GitHubSourceSecret(s, "app/one"); err != nil || !ok {
		t.Fatalf("legacy source missing: %v, %v", ok, err)
	}
	if rows := routes.AllRoutes(s); len(rows) != 16 {
		t.Fatalf("routes after refused removal = %+v", rows)
	}
}

func TestGitHubSourceRemoveKeepsExistingAndReplacedRoutes(t *testing.T) {
	s := keyedStore(t)
	seeded, err := GitHubSourceRoutes("app/one", "eng")
	if err != nil {
		t.Fatal(err)
	}
	existingID, err := routes.AddRoute(s, seeded[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddGitHubSource(s, GitHubSource{Source: "app/one", OwnerFolder: "eng"}, "eng"); err != nil {
		t.Fatal(err)
	}
	var replaced core.Route
	for _, route := range routes.AllRoutes(s) {
		if route.Match == seeded[1].Match {
			replaced = route
		}
	}
	if replaced.ID == 0 {
		t.Fatal("seeded route missing")
	}
	if _, err := routes.DeleteRoute(s, replaced.ID, ""); err != nil {
		t.Fatal(err)
	}
	replacementID, err := routes.AddRoute(s, seeded[1])
	if err != nil {
		t.Fatal(err)
	}
	var edited core.Route
	for _, route := range routes.AllRoutes(s) {
		if route.Match == seeded[2].Match {
			edited = route
		}
	}
	if edited.ID == 0 {
		t.Fatal("route to edit missing")
	}
	edited.Target = "other#{jid}"
	if _, err := routes.UpdateRoute(s, edited.ID, edited, ""); err != nil {
		t.Fatal(err)
	}
	if hit, err := RemoveGitHubSource(s, "app/one", "eng"); err != nil || !hit {
		t.Fatalf("remove = %v, %v", hit, err)
	}
	rows := routes.AllRoutes(s)
	if len(rows) != 3 {
		t.Fatalf("remaining routes = %+v", rows)
	}
	ids := map[int64]bool{rows[0].ID: true, rows[1].ID: true, rows[2].ID: true}
	if !ids[existingID] || !ids[replacementID] || !ids[edited.ID] {
		t.Fatalf("remaining route IDs = %v, want %d, %d and %d", ids, existingID, replacementID, edited.ID)
	}
}

func TestGitHubSourceRemoveRejectsTargetOutsideOwner(t *testing.T) {
	s := keyedStore(t)
	if _, err := AddGitHubSource(s, GitHubSource{Source: "app/one", OwnerFolder: "eng"}, "other"); err != nil {
		t.Fatal(err)
	}
	if hit, err := RemoveGitHubSource(s, "app/one", "eng"); err == nil || hit {
		t.Fatalf("remove outside target = %v, %v; want error", hit, err)
	}
	if rows := routes.AllRoutes(s); len(rows) != 8 {
		t.Fatalf("routes after refused removal = %+v", rows)
	}
}
