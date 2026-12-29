package secrets

// secrets.go holds every read and write of `secrets`: one item per sealed
// value, addressed by (scope_kind, scope_id, key).
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd); a second spelling selects
// nothing, silently. The scope leads the coordinate, so one scope's secrets are
// a begins_with; `key` is the last field, so that read IS `ORDER BY key`.
//
// `value` and the four surrogate-OAuth attributes are written only here and
// are absent from the resource's RowType: a manifest that carried them would
// carry a live credential. Every upsert is a MERGE, because a Put would erase
// the OAuth state beside the blob. `created_at` is core.TS at 30 bytes, the
// width resreg's entity path stamps (BUGS L97).

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a secret item carries. The three coordinate fields are NOT
// among them: storing the coordinate twice is two facts that can disagree. The
// last four are the surrogate-OAuth half (store/README.md), written only by
// secrets_oauth.go; a pasted PAT carries none of them.
const (
	attrSecValue      = "value"
	attrSecCreatedAt  = "created_at"
	attrSecProvider   = "provider"
	attrSecRefreshVal = "refresh_val"
	attrSecExpiresAt  = "expires_at"
	attrSecScopeList  = "scope_list"
)

// secretKey is the coordinate of one secret. A value carrying the separator is
// REFUSED: two secrets would address one item. resreg/entity.go sortKeyFor
// makes the same refusal over the same three fields.
func secretKey(scope SecretScope, scopeID, key string) (objstore.Key, error) {
	return schema.RoutdKey("secret", "scope_kind,scope_id,key", string(scope), scopeID, key)
}

// secretScopePrefix is the leading fragment every one-scope read selects on.
// The trailing separator keeps folder `a` from reaching folder `ab`.
func secretScopePrefix(scope SecretScope, scopeID string) string {
	return string(scope) + schema.KeySep + scopeID + schema.KeySep
}

// secretKeyOf reads the `key` back out of one item's coordinate. A coordinate
// that does not split into three is a LOUD fault: a resolution reading it would
// hand a container the wrong credential.
func secretKeyOf(it objstore.Item) (string, error) {
	parts := strings.Split(it.Key.Sort, schema.KeySep)
	if len(parts) != 3 {
		return "", fmt.Errorf("secret item %q splits into %d parts and its coordinate "+
			"(scope_kind,scope_id,key) has 3", it.Key.Sort, len(parts))
	}
	return parts[2], nil
}

// secretsIn reads ONE scope's secrets, in key order.
func secretsIn(ctx context.Context, s *store.Store, scope SecretScope, scopeID string) ([]objstore.Item, error) {
	items, err := secretsWithPrefix(ctx, s, secretScopePrefix(scope, scopeID))
	if err != nil {
		return nil, fmt.Errorf("%s/%s: %w", scope, scopeID, err)
	}
	return items, nil
}

func secretsWithPrefix(ctx context.Context, s *store.Store, prefix string) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Secrets, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.PrefixKey, Value: prefix},
	})
	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}
	return items, nil
}

// secretUpsert renders the Merge a metadata upsert is (the file header says
// why not a Put).
func secretUpsert(scope SecretScope, scopeID, key string,
	owned map[string]string) (objstore.Write, error) {
	k, err := secretKey(scope, scopeID, key)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{Op: objstore.Merge, Entity: schema.Secrets, Key: k, Attrs: owned}, nil
}

// putSecret writes one upsert.
func putSecret(ctx context.Context, s *store.Store, scope SecretScope, scopeID, key string,
	owned map[string]string) error {
	w, err := secretUpsert(scope, scopeID, key, owned)
	if err != nil {
		return err
	}
	return s.WriteEntities(ctx, nil, w)
}

// sealedAttrs is what a pasted secret owns: the blob and the instant it landed.
func sealedAttrs(s *store.Store, value string) (map[string]string, error) {
	stored, err := s.StoreValue(value)
	if err != nil {
		return nil, err
	}
	return map[string]string{attrSecValue: stored, attrSecCreatedAt: core.NowTS()}, nil
}

// secretDelete renders the write that removes one secret. The ItemPresent
// condition is what turns a missing item into ErrSecretNotFound.
func secretDelete(scope SecretScope, scopeID, key string) (objstore.Write, error) {
	k, err := secretKey(scope, scopeID, key)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Delete, Entity: schema.Secrets, Key: k,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	}, nil
}

// deleteSecret removes one secret and reports ErrSecretNotFound when there was
// none, with `also` riding the same batch.
func deleteSecret(ctx context.Context, s *store.Store, scope SecretScope, scopeID, key string,
	also ...objstore.Write) error {
	w, err := secretDelete(scope, scopeID, key)
	if err != nil {
		return err
	}
	gone, err := s.TryWriteEntities(ctx, nil, append([]objstore.Write{w}, also...)...)
	if err != nil {
		return err
	}
	if !gone {
		return ErrSecretNotFound
	}
	return nil
}

// SecretScope is the kind of scope a secret is bound to: a folder path glob
// or an auth user sub (SECURITY.md).
type SecretScope string

const (
	ScopeFolder SecretScope = schema.SecretScopeFolder
	ScopeUser   SecretScope = "user"

	// ScopeMissing is AUDIT-ONLY: it never names a stored row; it is the third
	// `secret_use_log` scope_kind (SECURITY.md).
	ScopeMissing SecretScope = "missing"

	// rootFolder is the catch-all parent FolderSecretsResolved walks to last.
	rootFolder = "root"
)

var ErrSecretNotFound = errors.New("secret not found")

// EnvProfileKeys are the AI model credential names that belong to users only,
// never folders; folder rows are rejected here so the rule is enforced once.
var EnvProfileKeys = map[string]struct{}{
	"ANTHROPIC_API_KEY": {},
	// claude reads CLAUDE_CODE_OAUTH_TOKEN; pi reads ANTHROPIC_OAUTH_TOKEN. A
	// name absent from this map never reaches a container.
	"CLAUDE_CODE_OAUTH_TOKEN": {},
	"ANTHROPIC_OAUTH_TOKEN":   {},
	"OPENAI_API_KEY":          {},
	"CODEX_API_KEY":           {},
}

// SharedShellKeys are `.env` credentials a channel daemon uses that a
// `shell:env:<KEY>` grant also hands to the agent's shell, so the daemon and the
// CLI hold one value. A user or folder row of the same name is ignored.
var SharedShellKeys = []string{"GITHUB_TOKEN"}

var secretKeyRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// ValidSecretKey accepts uppercase ENV-style identifiers only, the one rule the
// CLI and dashd's /dash/me pages both apply.
func ValidSecretKey(key string) bool { return secretKeyRE.MatchString(key) }

type Secret struct {
	ScopeKind SecretScope
	ScopeID   string
	Key       string
	Value     string
	CreatedAt time.Time
}

func validateScope(scope SecretScope, scopeID, key string) error {
	if scope != ScopeFolder && scope != ScopeUser {
		return fmt.Errorf("invalid scope_kind: %q", scope)
	}
	if scopeID == "" {
		return errors.New("scope_id required")
	}
	if key == "" {
		return errors.New("key required")
	}
	if scope == ScopeFolder {
		if IsModelKey(key) {
			return fmt.Errorf("%s: env-profile key must be scope_kind=user (set via /dash/me/env)", key)
		}
	}
	return nil
}

// SetSecret seals one secret and records the act, in ONE batch (store/README.md).
func SetSecret(s *store.Store, scope SecretScope, scopeID, key, value string) error {
	if err := validateScope(scope, scopeID, key); err != nil {
		return err
	}
	owned, err := sealedAttrs(s, value)
	if err != nil {
		return err
	}
	w, err := secretUpsert(scope, scopeID, key, owned)
	if err != nil {
		return err
	}
	folder := ""
	if scope == ScopeFolder {
		folder = scopeID
	}
	// The row MUST NOT carry the value.
	ev := s.AuditEvent(audit.CategorySecret, "secret.set",
		fmt.Sprintf("secrets/%s/%s/%s", scope, scopeID, key), folder)
	ev.Scope = string(scope)
	ev.ParamsSummary = map[string]any{"encrypted": s.HasSecretsKey()}
	_, rec := audit.WriteFor(ev)
	return s.WriteEntities(context.Background(), nil, w, rec)
}

// PutSecretRow is the audit-free twin of SetSecret, for the FS-mounted writers
// (dashd, the CLI). Same at-rest encoding.
func PutSecretRow(s *store.Store, scope SecretScope, scopeID, key, value string) error {
	if err := validateScope(scope, scopeID, key); err != nil {
		return err
	}
	owned, err := sealedAttrs(s, value)
	if err != nil {
		return err
	}
	return putSecret(context.Background(), s, scope, scopeID, key, owned)
}

// DeleteSecretRow is the audit-free twin of DeleteSecret. ErrSecretNotFound
// lets the HTTP layer 404.
func DeleteSecretRow(s *store.Store, scope SecretScope, scopeID, key string) error {
	if err := validateScope(scope, scopeID, key); err != nil {
		return err
	}
	return deleteSecret(context.Background(), s, scope, scopeID, key)
}

func GetSecret(s *store.Store, scope SecretScope, scopeID, key string) (Secret, error) {
	if err := validateScope(scope, scopeID, key); err != nil {
		return Secret{}, err
	}
	k, err := secretKey(scope, scopeID, key)
	if err != nil {
		return Secret{}, err
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Secrets, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: k.Sort},
	})
	if err != nil {
		return Secret{}, fmt.Errorf("read secret %s/%s/%s: %w", scope, scopeID, key, err)
	}
	if len(items) == 0 {
		return Secret{}, ErrSecretNotFound
	}
	value, err := s.Open(items[0].Attrs[attrSecValue])
	if err != nil {
		return Secret{}, err
	}
	t, _ := time.Parse(core.TSLayout, items[0].Attrs[attrSecCreatedAt])
	return Secret{ScopeKind: scope, ScopeID: scopeID, Key: key, Value: value, CreatedAt: t}, nil
}

// ListSecrets returns one scope's secrets, decrypted, in key order.
func ListSecrets(s *store.Store, scope SecretScope, scopeID string) ([]Secret, error) {
	if scope != ScopeFolder && scope != ScopeUser {
		return nil, fmt.Errorf("invalid scope_kind: %q", scope)
	}
	if scopeID == "" {
		return nil, errors.New("scope_id required")
	}
	items, err := secretsIn(context.Background(), s, scope, scopeID)
	if err != nil {
		return nil, err
	}
	var out []Secret
	for _, it := range items {
		key, err := secretKeyOf(it)
		if err != nil {
			return nil, err
		}
		value, err := s.Open(it.Attrs[attrSecValue])
		if err != nil {
			return nil, err
		}
		t, _ := time.Parse(core.TSLayout, it.Attrs[attrSecCreatedAt])
		out = append(out, Secret{ScopeKind: scope, ScopeID: scopeID, Key: key, Value: value, CreatedAt: t})
	}
	return out, nil
}

// SecretKeyRow names one stored secret WITHOUT its value.
type SecretKeyRow struct {
	Key       string
	CreatedAt string
}

// SecretKeysIn lists the key names one scope holds, in key order. `value` is
// not in the projection, so the blob is never read or decrypted: authority the
// pages asking this question have no use for.
func SecretKeysIn(s *store.Store, scope SecretScope, scopeID string) ([]SecretKeyRow, error) {
	if scope != ScopeFolder && scope != ScopeUser {
		return nil, fmt.Errorf("invalid scope_kind: %q", scope)
	}
	if scopeID == "" {
		return nil, errors.New("scope_id required")
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Secrets, Partition: schema.OwnerRoutd,
		Key:     objstore.KeyPredicate{Op: objstore.PrefixKey, Value: secretScopePrefix(scope, scopeID)},
		Project: []string{attrSecCreatedAt},
	})
	if err != nil {
		return nil, fmt.Errorf("read the secret keys of %s/%s: %w", scope, scopeID, err)
	}
	out := make([]SecretKeyRow, 0, len(items))
	for _, it := range items {
		key, err := secretKeyOf(it)
		if err != nil {
			return nil, err
		}
		out = append(out, SecretKeyRow{Key: key, CreatedAt: it.Attrs[attrSecCreatedAt]})
	}
	return out, nil
}

// DeleteSecret removes one secret and records the act, in ONE batch.
func DeleteSecret(s *store.Store, scope SecretScope, scopeID, key string) error {
	if err := validateScope(scope, scopeID, key); err != nil {
		return err
	}
	folder := ""
	if scope == ScopeFolder {
		folder = scopeID
	}
	ev := s.AuditEvent(audit.CategorySecret, "secret.delete",
		fmt.Sprintf("secrets/%s/%s/%s", scope, scopeID, key), folder)
	ev.Scope = string(scope)
	_, rec := audit.WriteFor(ev)
	return deleteSecret(context.Background(), s, scope, scopeID, key, rec)
}

// plaintextSecrets reads every item whose blob is NOT sealed: a partition read
// and a filter, because no index answers a prefix test on attribute text.
func plaintextSecrets(ctx context.Context, s *store.Store) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Secrets, Partition: schema.OwnerRoutd})
	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}
	out := make([]objstore.Item, 0, len(items))
	for _, it := range items {
		if !strings.HasPrefix(it.Attrs[attrSecValue], store.SecretV2Prefix) {
			out = append(out, it)
		}
	}
	return out, nil
}

// CountPlaintextSecrets counts the legacy rows EncryptPlaintextSecrets would
// seal; it backs `arizuko secret seal-legacy --dry-run`.
func CountPlaintextSecrets(ctx context.Context, s *store.Store) (int, error) {
	items, err := plaintextSecrets(ctx, s)
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

// EncryptPlaintextSecrets seals every legacy-plaintext row in place (SECURITY.md)
// and returns how many it sealed. Idempotent, chunked, never deletes. It
// refuses without a key rather than reporting zero: a silent zero hid that it
// ran nowhere until 2026-08-15 (BUGS L16).
func EncryptPlaintextSecrets(ctx context.Context, s *store.Store) (int, error) {
	if !s.HasSecretsKey() {
		return 0, store.ErrNoSecretsKey
	}
	pending, err := plaintextSecrets(ctx, s)
	if err != nil {
		return 0, err
	}
	writes := make([]objstore.Write, 0, len(pending))
	for _, it := range pending {
		sealed, err := s.StoreValue(it.Attrs[attrSecValue])
		if err != nil {
			return 0, err
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: schema.Secrets, Key: it.Key,
			Attrs: map[string]string{attrSecValue: sealed},
		})
	}
	if len(writes) == 0 {
		return 0, nil
	}
	return s.ApplyInChunks(ctx, "seal legacy secrets", writes)
}

// ArchiveSecretRow is one row of the archive's routd.secrets.yaml document
// (cmd/arizuko/README.md): SecretsRow's shape plus Value, which travels exactly as stored,
// never decrypted.
type ArchiveSecretRow struct {
	ScopeKind string `yaml:"scope_kind"`
	ScopeID   string `yaml:"scope_id"`
	Key       string `yaml:"key"`
	Value     string `yaml:"value"`
	CreatedAt string `yaml:"created_at,omitempty"`
}

// ExportSecretRows reads every secrets row, blob included, for the archive. It
// does NOT decrypt (cmd/arizuko/README.md: SECRETS_KEY never enters the archive). The
// coordinate order IS `ORDER BY scope_kind, scope_id, key`.
func ExportSecretRows(ctx context.Context, s *store.Store) ([]ArchiveSecretRow, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Secrets, Partition: schema.OwnerRoutd})
	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}
	out := make([]ArchiveSecretRow, 0, len(items))
	for _, it := range items {
		parts := strings.Split(it.Key.Sort, schema.KeySep)
		if len(parts) != 3 {
			return nil, fmt.Errorf("secret item %q splits into %d parts and its coordinate "+
				"(scope_kind,scope_id,key) has 3", it.Key.Sort, len(parts))
		}
		out = append(out, ArchiveSecretRow{
			ScopeKind: parts[0],
			ScopeID:   parts[1],
			Key:       parts[2],
			Value:     it.Attrs[attrSecValue],
			CreatedAt: it.Attrs[attrSecCreatedAt],
		})
	}
	return out, nil
}

// ValidateAndImportSecrets validates EVERY row's blob against the keyring
// BEFORE writing any, then upserts: never delete+insert, because one DB can
// hold blobs sealed under different retired keys (SkipApplyRebuild). The first
// failure refuses the whole batch, naming the key and not the value. The
// archive's own created_at is kept.
func ValidateAndImportSecrets(ctx context.Context, s *store.Store, rows []ArchiveSecretRow) (int, error) {
	for _, r := range rows {
		if _, err := s.Open(r.Value); err != nil {
			return 0, fmt.Errorf("secret %s/%s/%s: %w", r.ScopeKind, r.ScopeID, r.Key, err)
		}
	}
	for _, r := range rows {
		owned := map[string]string{attrSecValue: r.Value}
		schema.SetAttr(owned, attrSecCreatedAt, r.CreatedAt)
		if err := putSecret(ctx, s, SecretScope(r.ScopeKind), r.ScopeID, r.Key, owned); err != nil {
			return 0, fmt.Errorf("secret %s/%s/%s: %w", r.ScopeKind, r.ScopeID, r.Key, err)
		}
	}
	return len(rows), nil
}

// FolderAncestors returns folder paths for resolution, deepest first, ending
// with "root".
func FolderAncestors(folder string) []string {
	folder = strings.Trim(folder, "/")
	if folder == "" || folder == rootFolder {
		return []string{rootFolder}
	}
	parts := strings.Split(folder, "/")
	out := make([]string, 0, len(parts)+1)
	for i := len(parts); i > 0; i-- {
		out = append(out, strings.Join(parts[:i], "/"))
	}
	out = append(out, rootFolder)
	return out
}

// FolderSecretsResolved walks `folder` up to the "root" catch-all and returns
// key=value, deepest wins. One read per ancestor: a whole-partition read would
// examine every user's credentials to answer about one folder.
func FolderSecretsResolved(s *store.Store, folder string) (map[string]string, error) {
	ctx := context.Background()
	paths := FolderAncestors(folder)
	out := map[string]string{}
	// paths is deep→shallow, so the FIRST answer for a key is the deepest.
	for _, p := range paths {
		items, err := secretsIn(ctx, s, ScopeFolder, p)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			key, err := secretKeyOf(it)
			if err != nil {
				return nil, err
			}
			if _, seen := out[key]; seen {
				continue
			}
			plain, err := s.Open(it.Attrs[attrSecValue])
			if err != nil {
				return nil, err
			}
			out[key] = plain
		}
	}
	return out, nil
}

// FolderSecretsResolvedForUser overlays the caller's user-scoped secrets on
// FolderSecretsResolved: a user's own key WINS (the BYOA override). Empty
// userSub returns the folder set unchanged. The second return names the scope
// each key came from; it is the ONLY point where that provenance exists, so
// the secret.read audit row takes it from here (SECURITY.md).
func FolderSecretsResolvedForUser(s *store.Store, folder, userSub string) (map[string]string, map[string]SecretScope, error) {
	out, err := FolderSecretsResolved(s, folder)
	if err != nil {
		return nil, nil, err
	}
	scopes := make(map[string]SecretScope, len(out))
	for k := range out {
		scopes[k] = ScopeFolder
	}
	if userSub == "" {
		return out, scopes, nil
	}
	items, err := secretsIn(context.Background(), s, ScopeUser, userSub)
	if err != nil {
		return nil, nil, err
	}
	for _, it := range items {
		key, err := secretKeyOf(it)
		if err != nil {
			return nil, nil, err
		}
		plain, err := s.Open(it.Attrs[attrSecValue])
		if err != nil {
			return nil, nil, err
		}
		out[key] = plain
		scopes[key] = ScopeUser
	}
	return out, scopes, nil
}
