package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

type Store struct {
	obj objstore.Store

	secretKeys [][32]byte

	auditSub     string
	auditSurface string

	release func() error
}

// AsUser returns a shallow copy of s whose audited writers attribute their
// audit_log rows to sub over the REST surface.
func (s *Store) AsUser(sub string) *Store {
	cp := *s
	cp.auditSub = sub
	cp.auditSurface = audit.SurfaceREST
	return &cp
}

// AsCLI is AsUser for the `arizuko` binary: the operator is the invoking OS
// user and the surface is "cli", the actor form LogCLIAudit writes.
func (s *Store) AsCLI(osUser string) *Store {
	cp := *s
	cp.auditSub = osUser
	cp.auditSurface = audit.SurfaceCLI
	return &cp
}

func (s *Store) AuditEvent(category, action, resource, folder string) audit.Event {
	ev := audit.Event{
		Category: category,
		Action:   action,
		Resource: resource,
		Folder:   folder,
		Outcome:  audit.OutcomeOK,
	}
	switch {
	case s.auditSub == "":
		ev.Actor, ev.Surface = "system", audit.SurfaceGateway
	case s.auditSurface == audit.SurfaceCLI:
		ev.Actor, ev.ActorSub, ev.Surface = "cli:"+s.auditSub, s.auditSub, audit.SurfaceCLI
	default:
		ev.Actor, ev.ActorSub, ev.Surface = "user:"+s.auditSub, s.auditSub, audit.SurfaceREST
	}
	return ev
}

// SetSecretKeys derives a 32-byte AES key from each raw value via SHA-256.
// raws[0] seals; the rest are decrypt-only. No raws leaves storeValue refusing
// every write (BUGS S2).
func (s *Store) SetSecretKeys(raws ...[]byte) {
	keys := make([][32]byte, 0, len(raws))
	for _, r := range raws {
		keys = append(keys, sha256.Sum256(r))
	}
	s.secretKeys = keys
}

// OpenMem hands ONE test its own private namespace with BOTH owners' entities
// made in it. Close drops the namespace.
func OpenMem() (*Store, error) {
	s, _, err := OpenMemRaw()
	return s, err
}

// OpenMemRaw is OpenMem that also answers the namespace's handle beneath the
// state indexes Obj adds, for a test that injects a fault below them.
func OpenMemRaw() (*Store, objstore.Store, error) {
	h, release, err := TestNamespace()
	if err != nil {
		return nil, nil, err
	}
	ctx := context.Background()
	for _, owner := range []string{schema.OwnerRoutd, schema.OwnerOnbod} {
		err = PrepareOwner(ctx, h, owner)
		if err == nil && owner == schema.OwnerRoutd {
			err = markACLWildcard(ctx, h)
		}
		if err != nil {
			if rerr := release(); rerr != nil {
				return nil, nil, fmt.Errorf("%w (and dropping the namespace: %v)", err, rerr)
			}
			return nil, nil, err
		}
	}
	return &Store{obj: h, release: release}, h, nil
}

// Close drops the namespace OpenMem reserved; a store over a caller-owned
// handle holds none, so every daemon's `defer Close` stays correct.
func (s *Store) Close() error {
	if s.release != nil {
		return s.release()
	}
	return nil
}

// NewOver wraps a handle the caller owns.
func NewOver(obj objstore.Store) *Store {
	return &Store{obj: obj}
}

// Obj is this database through objstore's two primitives (store/README.md).
func (s *Store) Obj() objstore.Store { return objstore.WithIndexes(s.obj, schema.StateIndexes{}) }

func Btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SecretV2Prefix marks an AES-256-GCM value: "v2:" + base64(nonce||ciphertext)
// (SECURITY.md § "SECRETS_KEY seals every row"). A value without it is legacy plaintext from before BUGS S2: the
// read path opens it, no write path creates one.
const SecretV2Prefix = "v2:"

// seal encrypts plaintext under the active key (secretKeys[0]). Only valid when
// the keyring is non-empty.
func (s *Store) seal(plaintext string) (string, error) {
	gcm, err := s.gcm(s.secretKeys[0])
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return SecretV2Prefix + base64.StdEncoding.EncodeToString(ct), nil
}

// Open decrypts a "v2:" value, trying each keyring key so a value sealed under
// a retired key still reads. Legacy plaintext is returned as-is.
func (s *Store) Open(stored string) (string, error) {
	if len(s.secretKeys) == 0 || !strings.HasPrefix(stored, SecretV2Prefix) {
		return stored, nil
	}
	raw, err := base64.StdEncoding.DecodeString(stored[len(SecretV2Prefix):])
	if err != nil {
		return "", err
	}
	for _, key := range s.secretKeys {
		gcm, err := s.gcm(key)
		if err != nil {
			return "", err
		}
		if len(raw) < gcm.NonceSize() {
			return "", errors.New("secret ciphertext too short")
		}
		if pt, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil); err == nil {
			return string(pt), nil
		}
	}
	return "", errors.New("secret decrypt failed: no configured key authenticates this value")
}

func (s *Store) gcm(key [32]byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// ErrNoSecretsKey reports that the caller tried to write a secret before an
// operator configured SECRETS_KEY.
var ErrNoSecretsKey = errors.New("SECRETS_KEY is not configured: refusing to write a secret in plaintext")

// HasSecretsKey reports whether an operator configured SECRETS_KEY, so a
// write can seal.
func (s *Store) HasSecretsKey() bool { return len(s.secretKeys) > 0 }

// StoreValue returns the at-rest form of plaintext; every write path calls it.
// It MUST NOT return the plaintext on an empty keyring: that fallback persisted
// every secret readable on disk while healthchecks stayed green (BUGS S2).
func (s *Store) StoreValue(plaintext string) (string, error) {
	if len(s.secretKeys) == 0 {
		return "", ErrNoSecretsKey
	}
	return s.seal(plaintext)
}
