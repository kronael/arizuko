package runed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/docker/docker/api/types"
	docker "github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/errdefs"
	"github.com/kronael/arizuko/safefs"
)

const (
	instanceLabel = "arizuko.instance"
	runLabel      = "arizuko.run"
)

var dockerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var dockerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type gvisorRecord struct {
	Instance string
	Handle   string
	ID       string
	Creating bool
}

func (g *gvisorRuntime) recordPath(handle string) string {
	return filepath.Join(g.records, handle+".json")
}

func (g *gvisorRuntime) saveRecord(r gvisorRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(g.records, ".record-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, writeErr := file.Write(b)
	syncErr := file.Sync()
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), g.recordPath(r.Handle)); err != nil {
		return err
	}
	dir, err := os.Open(g.records)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (g *gvisorRuntime) loadRecord(handle string) (gvisorRecord, error) {
	file := g.recordPath(handle)
	b, err := safefs.ReadFile(g.records, file, 64<<10)
	if err != nil {
		return gvisorRecord{}, err
	}
	var record gvisorRecord
	if err := json.Unmarshal(b, &record); err != nil {
		return record, fmt.Errorf("%s: %w", file, err)
	}
	if record.Instance != g.instance || record.Handle != handle || (record.ID != "" && !dockerID.MatchString(record.ID)) {
		return record, fmt.Errorf("%s: unverified gVisor record identity", file)
	}
	return record, nil
}

func (g *gvisorRuntime) inspectOwned(ctx context.Context, ref, name string) (types.ContainerJSON, error) {
	item, err := g.docker.ContainerInspect(ctx, ref)
	if err != nil {
		return item, err
	}
	if item.ContainerJSONBase == nil || item.Config == nil || item.State == nil ||
		!dockerID.MatchString(item.ID) || (ref != name && item.ID != ref) ||
		item.Name != "/"+name || item.Config.Labels[instanceLabel] != g.instance || item.Config.Labels[runLabel] != name {
		return item, fmt.Errorf("docker object %q does not have the owned identity for %q", ref, name)
	}
	return item, nil
}

func (g *gvisorRuntime) reapRun(ctx context.Context, run *gvisorRun) error {
	if run.attach != nil {
		run.attach.close()
	}
	if run.persisted {
		if err := g.reap(ctx, run.record, run.relay); err != nil {
			return err
		}
		run.persisted = false
	}
	if run.finished {
		g.mu.Lock()
		if g.live[run.record.Handle] == run {
			delete(g.live, run.record.Handle)
		}
		g.mu.Unlock()
	}
	return nil
}

func (g *gvisorRuntime) reap(ctx context.Context, record gvisorRecord, relay *gvisorRelay) error {
	if relay != nil {
		relay.close()
		select {
		case <-relay.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ref := record.Handle
	if record.ID != "" {
		ref = record.ID
	}
	item, err := g.inspectOwned(ctx, ref, record.Handle)
	switch {
	case err == nil:
		if item.State.Running || item.State.Restarting || item.State.Paused {
			if err := g.docker.ContainerKill(ctx, item.ID, "KILL"); err != nil && !errdefs.IsConflict(err) && !errdefs.IsNotFound(err) {
				return err
			}
		}
		if err := g.docker.ContainerRemove(ctx, item.ID, docker.RemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
			return err
		}
		if _, err := g.docker.ContainerInspect(ctx, item.ID); !errdefs.IsNotFound(err) {
			return fmt.Errorf("docker did not confirm removal of %s: %v", item.ID, err)
		}
	case !errdefs.IsNotFound(err):
		return err
	case record.Creating && record.ID == "":
		return fmt.Errorf("unconfirmed Docker create for %q; staging retained", record.Handle)
	}
	if err := g.removeSlots(record.Handle); err != nil {
		return err
	}
	err = os.Remove(g.recordPath(record.Handle))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (g *gvisorRuntime) sweepGVisor(ctx context.Context) error {
	list, err := g.docker.ContainerList(ctx, docker.ListOptions{All: true, Filters: filters.NewArgs(
		filters.Arg("label", instanceLabel+"="+g.instance), filters.Arg("label", runLabel),
	)})
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(g.records)
	if err != nil {
		return err
	}
	found := make(map[string]gvisorRecord)
	badRecords := make(map[string]bool)
	var failed error
	for _, entry := range entries {
		name, ok := trimRecordName(entry.Name())
		if !ok {
			if filepath.Ext(entry.Name()) == ".json" || !entry.Type().IsRegular() {
				failed = errors.Join(failed, fmt.Errorf("unknown gVisor state: %s", filepath.Join(g.records, entry.Name())))
			}
			continue
		}
		record, err := g.loadRecord(name)
		if err != nil {
			failed = errors.Join(failed, err)
			badRecords[name] = true
			continue
		}
		found[name] = record
	}
	for _, entry := range list {
		name := entry.Labels[runLabel]
		if entry.Labels[instanceLabel] != g.instance || badRecords[name] || !dockerName.MatchString(name) || !dockerID.MatchString(entry.ID) {
			continue
		}
		if old, ok := found[name]; ok && old.ID != "" && old.ID != entry.ID {
			failed = errors.Join(failed, fmt.Errorf("docker label collision under %q", name))
			delete(found, name)
			badRecords[name] = true
			continue
		}
		found[name] = gvisorRecord{Instance: g.instance, Handle: name, ID: entry.ID}
	}
	for _, record := range found {
		err := g.reapWithin(ctx, record)
		if err != nil {
			slog.Error("leftover gVisor container not reaped; serving without it", "handle", record.Handle, "err", err)
			g.quarantine(record)
		}
	}
	return failed
}

// quarantine hands a container that cannot be reaped (hung docker calls, a
// half-torn-down staging tree, an unconfirmed create) to a loop that retries
// until the reap lands. The container holds a launch slot meanwhile, as a
// live turn does, and its staging mounts stay tolerated at startup.
func (g *gvisorRuntime) quarantine(record gvisorRecord) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.wedged[record.Handle] {
		return
	}
	if g.wedged == nil {
		g.wedged = make(map[string]bool)
	}
	g.wedged[record.Handle] = true
	if g.live[record.Handle] == nil {
		g.live[record.Handle] = &gvisorRun{record: record, cancel: func() {}, persisted: true, finished: true}
	}
	go g.reapLoop(record)
}

func (g *gvisorRuntime) reapLoop(record gvisorRecord) {
	for {
		time.Sleep(g.reapRetry)
		err := g.reapWithin(context.Background(), record)
		if err == nil {
			slog.Info("wedged gVisor container reaped", "handle", record.Handle)
			g.mu.Lock()
			delete(g.wedged, record.Handle)
			delete(g.live, record.Handle)
			g.mu.Unlock()
			return
		}
		slog.Warn("gVisor container still not reaped; if docker calls hang, kill the hung runsc processes of this container on the host",
			"handle", record.Handle, "id", record.ID, "err", err)
	}
}

// reapWithin gives one leftover its own budget, so a wedged container neither
// starves the others of time nor hides behind a bare context deadline.
func (g *gvisorRuntime) reapWithin(ctx context.Context, record gvisorRecord) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.reapTimeout)
	defer cancel()
	err := g.reap(ctx, record, nil)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("leftover container %q (%s) not reaped within %s: %w", record.Handle, record.ID, g.reapTimeout, err)
		}
		return fmt.Errorf("leftover container %q (%s) not reaped: %w", record.Handle, record.ID, err)
	}
	return nil
}

func trimRecordName(file string) (string, bool) {
	ext := filepath.Ext(file)
	name := file[:len(file)-len(ext)]
	return name, ext == ".json" && dockerName.MatchString(name)
}

const gvisorCleanupTimeout = 30 * time.Second
