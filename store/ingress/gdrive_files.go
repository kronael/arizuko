package ingress

// gdrive_files.go holds every read and write of `gdrive_files`: one item per
// Google Drive file a folder binds, addressed by its file id.
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd). googd reads the partition
// each sweep and polls exactly the files it names. The item holds no secret, so
// no keyring is involved. `created_at` is core.TS at 30 bytes, the width
// resreg's entity path stamps (BUGS L97).

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

const (
	attrGDCreatedAt = "created_at"
)

var gdriveFileIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// GDriveFile is one Drive file bound to a folder (googd/README.md).
// TargetFolder is where its comments are routed; OwnerFolder bounds who may
// revoke it.
type GDriveFile struct {
	FileID       string
	OwnerFolder  string
	TargetFolder string
	CreatedAt    time.Time
}

// CheckGDriveFileID reports why id cannot name a bound file.
func CheckGDriveFileID(id string) error {
	if !gdriveFileIDRE.MatchString(id) {
		return fmt.Errorf("file id must be [A-Za-z0-9_-]+, got %q", id)
	}
	return nil
}

func gdriveFileKey(fileID string) (objstore.Key, error) {
	if fileID == "" {
		return objstore.Key{}, errors.New("gdrive file carries no file id, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: fileID}, nil
}

func gdriveFileFrom(it objstore.Item) GDriveFile {
	f := GDriveFile{
		FileID:       it.Key.Sort,
		OwnerFolder:  it.Attrs[schema.AttrGDOwnerFolder],
		TargetFolder: it.Attrs[schema.AttrGDTargetFolder],
	}
	f.CreatedAt, _ = time.Parse(core.TSLayout, it.Attrs[attrGDCreatedAt])
	return f
}

func gdriveFileItem(ctx context.Context, s *store.Store, fileID string) (objstore.Item, bool, error) {
	k, err := gdriveFileKey(fileID)
	if err != nil {
		return objstore.Item{}, false, err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.GDriveFiles, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: k.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("read gdrive file %q: %w", fileID, err)
	}
	if len(items) == 0 {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

// ReadGDriveFile reads one binding by its file ID.
func ReadGDriveFile(ctx context.Context, s *store.Store, fileID string) (GDriveFile, bool, error) {
	it, exists, err := gdriveFileItem(ctx, s, fileID)
	if err != nil || !exists {
		return GDriveFile{}, exists, err
	}
	return gdriveFileFrom(it), true, nil
}

// GDriveFileRoutes renders the route rows a binding seeds. Human posts
// (verb message, or mention) trigger a turn; every other event observes.
//
// The file id is spliced in LITERALLY, so a row matches the one file the
// operator bound and no other. An id outside gdriveFileIDRE is refused, which
// is what keeps a `*` out of the id position: a wildcard there lets an
// instruction injected into a comment reach every file the service account can
// read (BUGS L417 is that hole on GitHub). The `*` after `/c/` covers one
// comment id and never crosses `/`.
func GDriveFileRoutes(fileID, folder string) ([]core.Route, error) {
	if err := CheckGDriveFileID(fileID); err != nil {
		return nil, err
	}
	if folder == "" {
		return nil, errors.New("folder required")
	}
	file := "gdrive:" + fileID
	observe := folder + "?observe"
	return []core.Route{
		{Seq: 10, Match: "chat_jid=" + file + "/c/* verb=message", Target: folder},
		{Seq: 10, Match: "chat_jid=" + file + "/c/* verb=mention", Target: folder},
		{Seq: 100, Match: "chat_jid=" + file + "/c/*", Target: observe},
		{Seq: 100, Match: "chat_jid=" + file, Target: observe},
	}, nil
}

var ErrGDriveFileExists = errors.New("gdrive file already bound")

// AddGDriveFileInto buffers the file item and its route rows on the caller's
// write set. The file item is the one write that may refuse (refused is
// ErrGDriveFileExists' place); the seeded rules are Merges that tolerate a rule
// already there. Every route id is minted before anything is buffered
// (mintRouteIDs).
func AddGDriveFileInto(ctx context.Context, s *store.Store, ws *store.WriteSet, f GDriveFile, refused error) error {
	if f.OwnerFolder == "" || f.TargetFolder == "" {
		return errors.New("owner_folder and target_folder required")
	}
	rows, err := GDriveFileRoutes(f.FileID, f.TargetFolder)
	if err != nil {
		return err
	}
	ids, err := routes.MintRouteIDs(ctx, s, len(rows))
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].ID = ids[i]
	}
	ts := f.CreatedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	key, err := gdriveFileKey(f.FileID)
	if err != nil {
		return err
	}
	if err := ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Put, Entity: schema.GDriveFiles, Key: key,
		Attrs: map[string]string{
			schema.AttrGDOwnerFolder:  f.OwnerFolder,
			schema.AttrGDTargetFolder: f.TargetFolder,
			attrGDCreatedAt:           core.TS(ts),
		},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}); err != nil {
		return err
	}
	for _, r := range rows {
		w, werr := routes.RouteCreateWrite(r, "", "")
		if werr != nil {
			return werr
		}
		ws.Add(w)
	}
	return nil
}

// RemoveGDriveFileInto buffers the deletion of the file owned by ownerFolder and
// of the route rows its binding seeded, rendered for the folder the BINDING
// names. A cross-folder id matches zero rows, and the answer comes from the
// READ; every write is unconditional, so the batch cannot refuse.
func RemoveGDriveFileInto(ctx context.Context, s *store.Store, ws *store.WriteSet, fileID, ownerFolder string) (bool, error) {
	it, ok, err := gdriveFileItem(ctx, s, fileID)
	if err != nil {
		return false, err
	}
	if !ok || it.Attrs[schema.AttrGDOwnerFolder] != ownerFolder {
		return false, nil
	}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.GDriveFiles, Key: it.Key})
	rows, err := GDriveFileRoutes(fileID, it.Attrs[schema.AttrGDTargetFolder])
	if err != nil {
		return false, err
	}
	if err := deleteRoutesMatchingInto(ctx, s, ws, rows); err != nil {
		return false, err
	}
	return true, nil
}

func gdriveFileEvent(s *store.Store, action, fileID, owner string) audit.Event {
	return s.AuditEvent(audit.CategoryChannel, action, "gdrive_files/"+fileID, owner)
}

// AddGDriveFile binds a file and the rules that route it (the CLI path), in ONE
// batch with the row that records them: a file is never reachable by fewer
// rules than it asked for.
func AddGDriveFile(s *store.Store, f GDriveFile) error {
	ctx := context.Background()
	ws := &store.WriteSet{}
	if err := AddGDriveFileInto(ctx, s, ws, f, fmt.Errorf("%w: %s", ErrGDriveFileExists, f.FileID)); err != nil {
		return err
	}
	_, rec := audit.WriteFor(gdriveFileEvent(s, "gdrive_file.register", f.FileID, f.OwnerFolder))
	return s.Apply(ctx, ws, rec)
}

// RemoveGDriveFile unbinds a file and the rules that routed it, in ONE batch
// with the row that records it.
func RemoveGDriveFile(s *store.Store, fileID, ownerFolder string) (bool, error) {
	ctx := context.Background()
	ws := &store.WriteSet{}
	hit, err := RemoveGDriveFileInto(ctx, s, ws, fileID, ownerFolder)
	if err != nil || !hit {
		return hit, err
	}
	_, rec := audit.WriteFor(gdriveFileEvent(s, "gdrive_file.revoke", fileID, ownerFolder))
	if err := s.Apply(ctx, ws, rec); err != nil {
		return true, err
	}
	return true, nil
}

// ListGDriveFiles returns the files owned by ownerFolder; "" lists all.
func ListGDriveFiles(s *store.Store, ownerFolder string) ([]GDriveFile, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.GDriveFiles, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		return nil, fmt.Errorf("read gdrive files: %w", err)
	}
	var out []GDriveFile
	for _, it := range items {
		if ownerFolder != "" && it.Attrs[schema.AttrGDOwnerFolder] != ownerFolder {
			continue
		}
		out = append(out, gdriveFileFrom(it))
	}
	return out, nil
}
