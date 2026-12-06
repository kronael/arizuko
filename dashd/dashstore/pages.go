package dashstore

import (
	"context"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

// InstalledPackage is one installed_packages row (see compose/README.md). Folder is empty
// for an instance-wide install and names the group a product was blended into
// otherwise; without the column the two read as the same fact and a product
// looks like it installed a sidecar.
type InstalledPackage struct {
	Folder      string
	Name        string
	Source      string
	Revision    string
	InstalledAt string
}

// InstalledPackages lists the instance's packages, instance-wide rows first.
//
// The coordinate is (folder, name) joined by schema.KeySep, and the read arrives
// in coordinate order, which IS `ORDER BY folder, name`: the separator sorts
// below every byte a folder or a package name carries, so a shorter folder
// always precedes a longer one that extends it. Instance-wide rows carry the
// empty folder and therefore come first.
func (s *Store) InstalledPackages() ([]InstalledPackage, error) {
	items, err := s.obj.Query(context.Background(), objstore.Query{
		Entity: schema.InstalledPackages, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		return nil, err
	}
	out := make([]InstalledPackage, 0, len(items))
	for _, it := range items {
		folder, name, err := groups.InstalledPackageCoord(it)
		if err != nil {
			return nil, err
		}
		out = append(out, InstalledPackage{
			Folder:      folder,
			Name:        name,
			Source:      it.Attrs[groups.AttrPkgSource],
			Revision:    it.Attrs[groups.AttrPkgRevision],
			InstalledAt: it.Attrs[groups.AttrPkgInstalledAt],
		})
	}
	return out, nil
}

// HeldApprovalFolders lists the folder of every call still waiting for a
// verdict, one entry per call — the portal banner counts the ones its caller may
// answer, and only the caller's own authorizer can decide that. The predicate
// mirrors routd's lazy expiry (applyExpiry: a held row past expires_at is
// expired, not waiting), and both timestamps are RFC3339 UTC, so string order is
// time order.
//
// A call with NO deadline waits forever, and there is exactly one way to say
// that: absent is the only null this model has, and routd leaves an empty field
// off the item (routd/pending_actions.go pendingAttrs), so a held call with no
// deadline carries no expires_at at all. The comparison itself runs in Go
// because the predicate is an OR and Where terms are conjuncts.
func (s *Store) HeldApprovalFolders(now string) ([]string, error) {
	items, err := s.obj.Query(context.Background(), objstore.Query{
		Entity: schema.PendingActions, Partition: schema.OwnerRoutd,
		Where: []objstore.Cmp{{Attr: schema.AttrPendStatus, Op: objstore.Eq, Value: "held"}},
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if exp := it.Attrs[schema.AttrPendExpiresAt]; exp == "" || exp > now {
			out = append(out, it.Attrs[schema.AttrPendGroupFolder])
		}
	}
	return out, nil
}

// MessageActivity is a folder's all-time message count and the timestamp of the
// latest one, empty when the folder has never been written to.
type MessageActivity struct {
	Count  int
	LastAt string
}

// MessageActivityByFolder returns the message count and last-active timestamp
// per folder, for the folders asked about and no others. A folder with no
// messages is absent from the map rather than present with a zero, so the
// caller can tell "never used" from "used and counted zero".
//
// Each folder costs one read of the keys of its feed: the count is the number
// of keys and the last-active instant is the newest one.
func (s *Store) MessageActivityByFolder(folders []string) (map[string]MessageActivity, error) {
	ctx := context.Background()
	out := make(map[string]MessageActivity, len(folders))
	for _, folder := range folders {
		n, lastAt, err := feeds.FolderActivity(ctx, s.st(), folder)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out[folder] = MessageActivity{Count: n, LastAt: lastAt}
		}
	}
	return out, nil
}
