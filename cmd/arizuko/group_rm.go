package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

const groupRmUsage = "arizuko group [-i instance] rm [-f|--force] <folder>"

func parseGroupRm(args []string) (folder string, force bool, err error) {
	fs := flag.NewFlagSet("group rm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&force, "force", false, "remove rows and files without stopping runs at runed")
	fs.BoolVar(&force, "f", false, "remove rows and files without stopping runs at runed")
	if err := flexParse(fs, args); err != nil {
		return "", false, err
	}
	if fs.NArg() != 1 {
		return "", false, errors.New("want exactly one <folder>")
	}
	return fs.Arg(0), force, nil
}

func runedClient(dataDir string) (*runedv1.Client, error) {
	env, err := loadInstanceEnv(dataDir)
	if err != nil {
		return nil, fmt.Errorf("load .env: %w", err)
	}
	base := env["RUNED_URL"]
	if base == "" {
		base = "http://runed:8080"
	}
	return runedv1.NewClient(base, env["RUNED_TOKEN"], 30*time.Second), nil
}

func runGroupRm(
	ctx context.Context, s, onbod *store.Store, migrate func(context.Context) error,
	cfg *core.Config,
	client *runedv1.Client, folder string, force bool, out io.Writer,
) error {
	subtree := []string{folder}
	for _, group := range groups.AllGroups(s) {
		if group.Folder != folder && groupfolder.Contains(folder, group.Folder) {
			subtree = append(subtree, group.Folder)
		}
	}
	slices.SortFunc(subtree, func(a, b string) int { return len(b) - len(a) })
	for _, folder := range subtree {
		if !groupfolder.IsValidFolder(folder) || filepath.Clean(folder) != folder || folder == "." {
			return fmt.Errorf("invalid group folder %q", folder)
		}
	}
	instance, err := os.OpenRoot(cfg.ProjectRoot)
	if err != nil {
		return err
	}
	// Closing read-only directory handles cannot change the removal result.
	defer instance.Close() //nolint:errcheck
	type removalPath struct {
		root   *os.Root
		folder string
		path   string
	}
	var paths []removalPath
	for _, base := range []string{
		cfg.GroupsDir,
		filepath.Join(cfg.WebDir, "pub"),
		filepath.Join(cfg.WebDir, "priv"),
	} {
		relative, err := filepath.Rel(cfg.ProjectRoot, base)
		if err != nil {
			return err
		}
		root, err := instance.OpenRoot(relative)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("validate %s: %w", base, err)
		}
		// Closing read-only directory handles cannot change the removal result.
		defer root.Close() //nolint:errcheck
		resolver := groupfolder.Resolver{GroupsDir: base}
		for _, folder := range subtree {
			path, err := resolver.GroupPath(folder)
			if err != nil {
				return err
			}
			_, err = root.Stat(folder)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("validate %s: %w", path, err)
			}
			paths = append(paths, removalPath{root, folder, path})
		}
	}
	stop := func(context.Context, string) error { return nil }
	if !force {
		if err := client.Health(ctx); err != nil {
			return fmt.Errorf("cannot reach runed at %s, so a live run could outlive the group; "+
				"bring the instance up and set RUNED_URL (and RUNED_TOKEN if runed verifies bearers), "+
				"or stop the instance and pass -f/--force: %w", client.BaseURL, err)
		}
		stop = func(ctx context.Context, f string) error {
			_, err := client.StopFolder(ctx, f, "")
			return err
		}
	}
	if err := migrate(ctx); err != nil {
		return fmt.Errorf("migrate invite redemptions: %w", err)
	}
	purgeCompleted := false
	stopAfterPurge := func(ctx context.Context, folder string) error {
		purgeCompleted = true
		return stop(ctx, folder)
	}
	removed, swept, err := folders.DeleteGroupStopping(ctx, s, folder, stopAfterPurge)
	if purgeCompleted {
		inviteSwept, inviteErr := folders.PurgeFolderInvites(ctx, onbod, folder)
		swept += inviteSwept
		err = errors.Join(err, inviteErr)
	}
	if removed == 0 && swept == 0 {
		if err != nil {
			return fmt.Errorf("remove group: %w", err)
		}
		return fmt.Errorf("no group at %s", folder)
	}
	auditCLI(s, "group rm", []string{folder})
	if removed == 0 {
		_, _ = fmt.Fprintf(out, "no group at %s — swept %d orphan row(s) under it\n", folder, swept)
	} else {
		_, _ = fmt.Fprintf(out, "removed %d group(s) under %s, with %d other row(s)\n", removed, folder, swept)
	}
	if err != nil {
		return fmt.Errorf("rows removed, but: %w", err)
	}
	for _, path := range paths {
		if _, err := path.root.Lstat(path.folder); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("inspect %s: %w", path.path, err)
		}
		if err := path.root.RemoveAll(path.folder); err != nil {
			return fmt.Errorf("remove %s: %w", path.path, err)
		}
		_, _ = fmt.Fprintf(out, "removed %s\n", path.path)
	}
	return nil
}

func migrateInviteRedemptions(
	ctx context.Context, onbod *store.Store, client dynamodb.ScanAPIClient, table string,
) error {
	const marker = "invite-redemptions-v1"
	rows, err := onbod.Obj().Query(ctx, objstore.Query{
		Entity: objstore.IndexEntity, Partition: "migrations",
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: marker},
	})
	if err != nil || len(rows) != 0 {
		return err
	}
	input := &dynamodb.ScanInput{
		TableName: aws.String(table), ConsistentRead: aws.Bool(true),
		ProjectionExpression:     aws.String("#part"),
		ExpressionAttributeNames: map[string]string{"#part": "part"},
		Limit:                    aws.Int32(scanPage),
	}
	partitions := map[string]bool{}
	paginator := dynamodb.NewScanPaginator(client, input)
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Items {
			part, ok := item["part"].(*types.AttributeValueMemberS)
			if !ok || strings.TrimSpace(part.Value) == "" {
				return fmt.Errorf("invalid redemption partition")
			}
			partitions[part.Value] = true
		}
	}
	queries := make([]objstore.Query, 0, len(partitions))
	for part := range partitions {
		queries = append(queries, objstore.Query{Entity: schema.InviteRedemptions, Partition: part})
	}
	return objstore.Reindex(ctx, onbod.Obj(), marker, queries)
}
