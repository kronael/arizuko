package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func Ensure(ctx context.Context, driver store.Driver) error {
	if err := driver.CreateEntity(ctx, schema.DaemonSettings); err != nil {
		return err
	}
	return audit.EnsureEntities(ctx, driver)
}

type Snapshot struct {
	Revision uint64
	values   map[string]string
}

type View struct {
	Revision uint64 `json:"revision,omitempty"`
	Service  string `json:"service"`
	Key      string `json:"key"`
	Source   string `json:"source"`
	Value    string `json:"value"`
	Help     string `json:"help"`
	Secret   bool   `json:"secret"`
}

func Read(ctx context.Context, s *store.Store, service string) (Snapshot, error) {
	if ServiceKind(service) == "" {
		return Snapshot{}, ErrUnknown
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.DaemonSettings, Partition: schema.OwnerAuthd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: service},
	})
	if err != nil {
		return Snapshot{}, errors.New("read daemon settings failed")
	}
	snapshot := Snapshot{values: map[string]string{}}
	if len(items) == 0 {
		return snapshot, nil
	}
	attrs := items[0].Attrs
	revision, err := strconv.ParseUint(attrs["revision"], 10, 64)
	if err != nil || revision == 0 {
		return Snapshot{}, errors.New("invalid settings revision")
	}
	if err := json.Unmarshal([]byte(attrs["overrides"]), &snapshot.values); err != nil || snapshot.values == nil {
		return Snapshot{}, errors.New("invalid settings override map")
	}
	snapshot.Revision = revision
	return snapshot, nil
}

func (snapshot Snapshot) View(s *store.Store, service string, def Definition, fallback string) (View, error) {
	value, stored := snapshot.values[def.Key]
	source := "not stored"
	if stored {
		source = "stored"
	} else {
		value = fallback
	}
	if def.Secret {
		if stored {
			plain, err := openSecret(s, value)
			if err != nil {
				return View{}, err
			}
			value = plain
		}
		if value != "" {
			value = "set"
		}
	}
	return View{Service: service, Key: def.Key, Source: source, Value: value, Help: def.Help, Secret: def.Secret}, nil
}

func (snapshot Snapshot) Overrides(s *store.Store, service string) (map[string]string, error) {
	values := make(map[string]string, len(snapshot.values))
	for key, value := range snapshot.values {
		def, err := Lookup(service, key)
		if err != nil {
			return nil, err
		}
		if def.Secret {
			value, err = openSecret(s, value)
			if err != nil {
				return nil, err
			}
		}
		values[key] = value
	}
	return values, nil
}

func openSecret(s *store.Store, value string) (string, error) {
	if !s.HasSecretsKey() || !strings.HasPrefix(value, store.SecretV2Prefix) {
		return "", errors.New("settings secret is not sealed with a configured key")
	}
	plain, err := s.Open(value)
	if err != nil {
		return "", errors.New("open settings secret failed")
	}
	return plain, nil
}

func Change(ctx context.Context, s *store.Store, service, key string, value *string) error {
	def, err := Lookup(service, key)
	if err != nil {
		return err
	}
	snapshot, err := Read(ctx, s, service)
	if err != nil {
		return err
	}
	action := "unset"
	if value == nil {
		if _, ok := snapshot.values[key]; !ok {
			return nil
		}
		delete(snapshot.values, key)
	} else {
		action = "set"
		candidate := *value
		if len(candidate) > MaxValueBytes || !utf8.ValidString(candidate) || strings.ContainsAny(candidate, "\x00\r\n") {
			return ErrInvalid
		}
		if def.Secret && !s.HasSecretsKey() {
			return store.ErrNoSecretsKey
		}
		if err := def.check(ctx, candidate); err != nil {
			return err
		}
		if def.Secret {
			candidate, err = s.StoreValue(candidate)
			if err != nil {
				return errors.New("seal settings secret failed")
			}
		}
		snapshot.values[key] = candidate
	}
	overrides, err := json.Marshal(snapshot.values)
	if err != nil {
		return errors.New("encode settings override map failed")
	}
	write := objstore.Write{
		Op: objstore.Put, Entity: schema.DaemonSettings,
		Key: objstore.Key{Partition: schema.OwnerAuthd, Sort: service},
		Attrs: map[string]string{
			"revision": strconv.FormatUint(snapshot.Revision+1, 10), "overrides": string(overrides),
		},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}
	if snapshot.Revision != 0 {
		write.Op = objstore.Update
		write.Cond = objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{
			{Attr: "revision", Op: objstore.Eq, Value: strconv.FormatUint(snapshot.Revision, 10)},
		}}
	}
	event := s.AuditEvent(audit.CategoryMutation, "daemon_settings:"+action, "daemon_settings", "")
	event.ParamsSummary = map[string]any{"service": service, "setting": key}
	_, auditWrite := audit.WriteFor(event)
	committed, err := s.TryWriteEntities(ctx, nil, write, auditWrite)
	if err != nil {
		return errors.New("write daemon settings failed")
	}
	if !committed {
		return ErrConflict
	}
	return nil
}
