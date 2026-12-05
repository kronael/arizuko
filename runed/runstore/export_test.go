package runstore

import "context"

type entityMaker interface {
	CreateEntity(ctx context.Context, entity string) error
}

// EnsureEntities makes runed's entities on a test handle; production prepares
// them through store.PrepareOwner (runed/db.go).
func EnsureEntities(ctx context.Context, m entityMaker) error {
	for _, entity := range Entities {
		if err := m.CreateEntity(ctx, entity); err != nil {
			return err
		}
	}
	return nil
}
