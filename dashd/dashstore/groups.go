package dashstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
)

// ErrGrantAdmin says the creator's admin grant could not be rendered: nobody
// would be able to open the folder. ErrFolderExists says the folder was
// already someone's. Every other failure reports as a plain failed create,
// because the operator's next move is the same either way.
var (
	ErrGrantAdmin   = errors.New("grant admin")
	ErrFolderExists = errors.New("folder already exists")
)

// CreateGroupWithAdmin creates the group (container.CreateGroup) with the
// creator's admin grant and the audit row that records the act in the same
// batch.
//
// The grant and the audit row belong with the row. A group row with no admin
// grant is a folder nobody can open, and an audit row that outlived a refused
// create would record a folder nobody got.
//
// A folder that is already there is refused rather than taken over: the groups
// write is the ONLY guarded one in the batch, so a refusal names exactly that,
// and the operator racing another creator is told so instead of being granted
// admin on somebody else's world.
func (s *Store) CreateGroupWithAdmin(ctx context.Context, cfg *core.Config, folder, product, admin string, ev audit.Event) error {
	grant, err := acl.AdminGrantWrite(admin, folder, "dashd")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrGrantAdmin, err)
	}
	_, rec := audit.WriteFor(ev)
	created, err := container.CreateGroup(ctx, s.st(), cfg,
		core.Group{Folder: folder, AddedAt: time.Now(), Product: product}, "", grant, rec)
	if errors.Is(err, container.ErrGroupSetup) {
		return err
	}
	if err != nil {
		return fmt.Errorf("insert group: %w", err)
	}
	if !created {
		return fmt.Errorf("%w: %s", ErrFolderExists, folder)
	}
	return nil
}
