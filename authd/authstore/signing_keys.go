package authstore

// signing_keys.go holds every read and write of the trust root: one key signs
// and verifies; a key that no longer holds the slot verifies nothing.
// `signing_keys` holds the keypairs, sorted by kid (`<unix>-<hex>`, so key
// order IS creation order). `signing_key_slot` holds ONE item, at sort key
// `active`, naming the kid that signs: a key carries no `active` attribute, so
// two active keys are not a state this store can represent. An empty slot is
// filled under an absent-item condition, so one rotation wins.

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/resreg/resources"
)

// activeSlot is the sort key of the one item that names the signing key.
const activeSlot = "active"

// ErrRotationLost is what a rotation reports when another rotation moved the
// slot first. It is a REFUSAL, not a fault: the loser must not sign.
var ErrRotationLost = errors.New("another rotation moved the active signing key first")

// StoredKey is a signing key as stored, with its parsed private key.
type StoredKey struct {
	Key    *auth.SigningKey
	Active bool
}

// SigningKeysWithMaterial reads every signing key WITH its private half. It is
// the only reader that takes priv_pem, and it feeds the in-process signer.
func (s *Store) SigningKeysWithMaterial() ([]StoredKey, error) {
	active, err := s.activeKid()
	if err != nil {
		return nil, err
	}
	items, err := s.s.Query(ctx(), objstore.Query{Entity: SigningKeys, Partition: Partition})
	if err != nil {
		return nil, err
	}
	var out []StoredKey
	for _, it := range items {
		priv, err := auth.ParseECPrivateKeyPEM(it.Attrs["priv_pem"])
		if err != nil {
			return nil, fmt.Errorf("parse key %s: %w", it.Key.Sort, err)
		}
		k := StoredKey{
			Key:    &auth.SigningKey{Kid: it.Key.Sort, Priv: priv},
			Active: it.Key.Sort == active,
		}
		out = append(out, k)
	}
	return out, nil
}

// RotateActiveKey installs k as the key holding the slot, in ONE batch. The
// slot write requires an empty slot, so the loser of a race is refused whole
// and the trust root never splits into two signers. Rotating a live key is a
// hard cut: an operator deletes the slot item and restarts the instance.
func (s *Store) RotateActiveKey(k *auth.SigningKey) error {
	privPEM, pubPEM, err := EncodeKey(k.Priv)
	if err != nil {
		return err
	}
	committed, err := s.s.GuardedBatch(ctx(), nil, []objstore.Write{
		{
			Op: objstore.Put, Entity: SigningKeys, Key: key(k.Kid),
			Attrs: map[string]string{
				"priv_pem": privPEM, "pub_pem": pubPEM, "created_at": now(),
			},
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		},
		{
			Op: objstore.Put, Entity: SigningKeySlot, Key: key(activeSlot),
			Attrs: map[string]string{"kid": k.Kid},
			Cond:  objstore.Cond{Item: objstore.ItemAbsent},
		},
	})
	if err != nil {
		return err
	}
	if !committed {
		return ErrRotationLost
	}
	return nil
}

// SigningKeyMetadata reads the non-secret attributes of every signing key. The
// PROJECTION is the security boundary: `priv_pem` and `pub_pem` are not in it
// and nothing can add them, so the private half never leaves the engine.
// Status is `active` for the key holding the slot and `retired` for every
// other key, which verifies nothing.
func (s *Store) SigningKeyMetadata() ([]resources.SigningKeysRow, error) {
	active, err := s.activeKid()
	if err != nil {
		return nil, err
	}
	items, err := s.s.Query(ctx(), objstore.Query{
		Entity: SigningKeys, Partition: Partition, Descending: true,
		Project: []string{"created_at"},
	})
	if err != nil {
		return nil, err
	}
	out := []resources.SigningKeysRow{}
	for _, it := range items {
		r := resources.SigningKeysRow{
			Kid:       it.Key.Sort,
			Alg:       "ES256",
			Active:    it.Key.Sort == active,
			CreatedAt: it.Attrs["created_at"],
			Status:    "retired",
		}
		if r.Active {
			r.Status = "active"
		}
		out = append(out, r)
	}
	return out, nil
}

// activeKid reads the kid holding the slot, empty when no key does.
func (s *Store) activeKid() (string, error) {
	it, ok, err := s.point(SigningKeySlot, activeSlot, "kid")
	if err != nil || !ok {
		return "", err
	}
	return it.Attrs["kid"], nil
}

// EncodeKey renders a private key into the two PEM attributes a signing key
// stores.
func EncodeKey(priv *ecdsa.PrivateKey) (privPEM, pubPEM string, err error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", err
	}
	privPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", "", err
	}
	pubPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	return privPEM, pubPEM, nil
}
