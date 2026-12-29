package runed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/types"
)

const defaultMaxConcurrent = 5

// Manager owns the execution plane's run lifecycle: per-topic serialization
// (one live spawn per folder and topic; a hold or interactive run takes the
// whole folder), the global concurrency cap and the Runtime envelope
// (runed/README.md). Admission is a pure claim-or-reject decision off the DB;
// runed keeps NO internal admission queue, and a caller that cannot be
// admitted gets a retryable busy outcome and routd re-feeds it.
type Manager struct {
	db     *DB
	agent  Runtime
	hold   Runtime
	runTTL time.Duration
	// cfg + folders are what renderTurn reads: with the request they decide
	// every fact one turn delivers to its sandbox.
	cfg     *core.Config
	folders *groupfolder.Resolver

	mu         sync.Mutex
	runs       map[string]*admittedRun
	unrecorded map[string]spawnEnd
}

type spawnEnd struct {
	kind, state, outcome string
}

type admittedRun struct {
	mu          sync.Mutex
	cancel      context.CancelFunc
	runtimeDone chan struct{}
	killed      bool
}

// ManagerConfig wires the renderer, deadline and concurrent agent cap.
type ManagerConfig struct {
	RunTTL time.Duration
	// Cfg + Folders wire the turn renderer. An agent run refuses without them:
	// there is no envelope to hand a substrate.
	Cfg     *core.Config
	Folders *groupfolder.Resolver
}

// NewManager builds the run Manager.
func NewManager(db *DB, runtime Runtime, cfg ManagerConfig) *Manager {
	if cfg.RunTTL == 0 {
		cfg.RunTTL = core.RunTimeout()
	}
	return &Manager{
		db:         db,
		agent:      runtime,
		hold:       newHoldRuntime(),
		runTTL:     cfg.RunTTL,
		cfg:        cfg.Cfg,
		folders:    cfg.Folders,
		runs:       make(map[string]*admittedRun),
		unrecorded: make(map[string]spawnEnd),
	}
}

func startsContainer(kind string) bool {
	return kind != KindHold
}

func isFolderWide(kind string) bool {
	return kind == KindHold || kind == runstore.KindInteractive
}

func maxAgents(cfg *core.Config) int {
	if cfg == nil || cfg.MaxAgents <= 0 {
		return defaultMaxConcurrent
	}
	return cfg.MaxAgents
}

func (m *Manager) executor(kind string) (Runtime, error) {
	switch kind {
	case runstore.KindAgent, runstore.KindInteractive:
		return m.agent, nil
	case KindHold:
		return m.hold, nil
	}
	return nil, fmt.Errorf("runed: unknown run kind %q", kind)
}

// Run executes one agent turn as a pure claim-or-reject executor; routd owns
// all queueing. A busy folder or global cap rejects without claiming a slot.
func (m *Manager) Run(ctx context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	kind := runstore.KindAgent
	if req.Interactive {
		kind = runstore.KindInteractive
	}
	claim, out, ok, err := m.admit(ctx, req, kind)
	if err != nil || !ok {
		return out, err
	}
	return m.spawn(req, claim, kind), nil
}

// Hold claims a folder's run slot for an EXTERNAL caller and returns the
// handle immediately, leaving the slot claimed until the caller releases it
// or RunTTL expires it. It is a pause on the folder expressed as a run, not a
// second locking mechanism. Busy=true means nothing was claimed.
func (m *Manager) Hold(ctx context.Context, folder types.Folder, reason string) (runedv1.HoldOutcome, error) {
	// Reason rides on the spawn's topic so an operator looking at dashd's
	// runed page sees WHY the folder is held, with no column of its own.
	req := runedv1.RunRequest{Folder: folder, Topic: reason}
	claim, _, ok, err := m.admit(ctx, req, KindHold)
	if err != nil {
		return runedv1.HoldOutcome{}, err
	}
	if !ok {
		return runedv1.HoldOutcome{Busy: true}, nil
	}

	go m.spawn(req, claim, KindHold)
	return runedv1.HoldOutcome{RunID: claim.runID}, nil
}

// claim identifies a won run slot: what the post-claim step needs to execute.
type claim struct {
	runID     string
	sessionID string
	ctx       context.Context
	run       *admittedRun
}

// admit is the atomic claim-or-reject critical section, the ONE place a
// folder's run slot is taken, shared by Run and Hold. m.mu serializes
// check-and-claim (single-process runed). ok=false means the caller returns
// out verbatim.
func (m *Manager) admit(ctx context.Context, req runedv1.RunRequest, kind string) (c claim, out runedv1.RunOutcome, ok bool, err error) {
	folder := string(req.Folder)
	m.mu.Lock()
	m.retryEnds(ctx)

	active, err := m.db.LiveSpawnsInFolder(ctx, folder)
	if err != nil {
		m.mu.Unlock()
		return claim{}, runedv1.RunOutcome{}, false, fmt.Errorf("check active spawn: %w", err)
	}
	if slices.ContainsFunc(active, func(sp runstore.Spawn) bool {
		_, returned := m.unrecorded[sp.RunID]
		return !returned && (isFolderWide(kind) || isFolderWide(sp.Kind) || sp.Topic == req.Topic)
	}) {
		m.mu.Unlock()
		return claim{}, runedv1.RunOutcome{Busy: true}, false, nil
	}

	// The global cap is scoped to the kinds that start a container (runed/README.md):
	// a hold consumes none; its serialization is the per-folder exclusivity above.
	if startsContainer(kind) {
		activeCount, cerr := m.db.LiveAgentSpawnCount(ctx)
		if cerr != nil {
			m.mu.Unlock()
			return claim{}, runedv1.RunOutcome{}, false, fmt.Errorf("check active count: %w", cerr)
		}
		for runID, end := range m.unrecorded {
			if !startsContainer(end.kind) {
				continue
			}
			sp, serr := m.db.SpawnByRunID(ctx, runID)
			if serr != nil {
				m.mu.Unlock()
				return claim{}, runedv1.RunOutcome{}, false, fmt.Errorf("check returned run %s: %w", runID, serr)
			}
			if isLive(sp.State) {
				activeCount--
			}
		}
		if activeCount >= maxAgents(m.cfg) {
			m.mu.Unlock()
			return claim{}, runedv1.RunOutcome{Busy: true}, false, nil
		}
	}

	// Idle folder, under cap: claim the slot by creating the spawn row NOW
	// (while holding the lock) so concurrent callers see it immediately.
	c = claim{runID: "run_" + randHex(8), sessionID: req.SessionID}
	if c.sessionID == "" && kind != runstore.KindInteractive {
		c.sessionID = core.NewSessionID()
	}
	if err := m.db.CreateSpawn(ctx, runstore.Spawn{
		RunID: c.runID, Folder: folder, Topic: req.Topic, TurnID: req.TurnID,
		SessionID: c.sessionID, Kind: kind, State: "queued",
	}); err != nil {
		m.mu.Unlock()
		return claim{}, runedv1.RunOutcome{}, false, fmt.Errorf("create spawn: %w", err)
	}
	if kind == KindHold {
		ctx = context.WithoutCancel(ctx)
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.ctx, c.run = runCtx, &admittedRun{cancel: cancel}
	m.runs[c.runID] = c.run
	m.mu.Unlock()
	return c, runedv1.RunOutcome{}, true, nil
}

func (m *Manager) retryEnds(ctx context.Context) {
	for runID, end := range m.unrecorded {
		if err := m.db.EndSpawn(ctx, runID, end.state, end.outcome); err != nil {
			slog.Error("runed: EndSpawn retry failed", "run_id", runID, "err", err)
			continue
		}
		delete(m.unrecorded, runID)
	}
}

func (m *Manager) endSpawn(ctx context.Context, runID string, end spawnEnd) {
	if err := m.db.EndSpawn(ctx, runID, end.state, end.outcome); err != nil {
		slog.Error("runed: EndSpawn failed; it is retried", "run_id", runID, "err", err)
		m.mu.Lock()
		m.unrecorded[runID] = end
		m.mu.Unlock()
		time.AfterFunc(endRetryEvery, m.settleEnds)
	}
}

const endRetryEvery = 15 * time.Second

// settleEnds writes the ends that the store refused, so the row and its readers
// do not wait for the next admission. It comes back until none is left.
func (m *Manager) settleEnds() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retryEnds(context.Background())
	if len(m.unrecorded) > 0 {
		time.AfterFunc(endRetryEvery, m.settleEnds)
	}
}

// spawn runs the full execution-session envelope for one fresh spawn. The
// spawn row is already created (under the Run lock) to claim the slot.
func (m *Manager) spawn(req runedv1.RunRequest, c claim, kind string) runedv1.RunOutcome {
	ctx, run, runID, sessionID := c.ctx, c.run, c.runID, c.sessionID
	defer func() {
		run.cancel()
		m.mu.Lock()
		delete(m.runs, runID)
		m.mu.Unlock()
	}()
	folder := string(req.Folder)
	// Run and Hold admit only a kind executor knows.
	exec, _ := m.executor(kind)

	// Take the claim BEFORE anything is recorded or launched. started=false
	// means a DELETE killed this run between admit's CreateSpawn and here:
	// launching anyway would put a second container on one folder's mount
	// and open a session_log row nothing will close.
	started, err := m.db.StartSpawn(ctx, runID)
	killed := runedv1.RunOutcome{RunID: runID}
	if err != nil {
		run.mu.Lock()
		defer run.mu.Unlock()
		if run.killed {
			return killed
		}
		slog.Error("runed: StartSpawn failed — launch aborted",
			"run_id", runID, "folder", folder, "kind", kind, "err", err)
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		m.endSpawn(cleanupCtx, runID, spawnEnd{kind, "error", runedv1.OutcomeError})
		return runedv1.RunOutcome{Busy: true}
	}
	if !started {
		run.mu.Lock()
		defer run.mu.Unlock()
		if run.killed {
			return killed
		}
		slog.Warn("runed: launch aborted — run killed before start",
			"run_id", runID, "folder", folder, "kind", kind)
		return runedv1.RunOutcome{Busy: true}
	}

	// Isolated runs are one-off containers, and a non-agent kind has no agent
	// session: neither gets a session_log row.
	var logID string
	if ctx.Err() == nil && !req.Isolated && kind == runstore.KindAgent {
		var lerr error
		if logID, lerr = m.db.OpenSession(ctx, folder, sessionID); lerr != nil {
			slog.Error("runed: OpenSession failed — the run has no history row",
				"run_id", runID, "folder", folder, "err", lerr)
		}
	}

	runCtx := ctx
	ttl := m.runTTL
	if ttl > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, ttl)
		defer cancel()
	}

	// The session id the renderer must resume is the claim's, not the
	// request's: admit mints one for a fresh turn.
	req.SessionID = sessionID
	res, logins := m.execute(runCtx, exec, req, kind, runID, ttl, run)
	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)

	state := "exited"
	failed := res.Outcome == runedv1.OutcomeError
	if failed {
		state = "error"
	}
	cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelCleanup()
	run.mu.Lock()
	wasKilled := run.killed
	if wasKilled {
		killed.Logins = logins
		res = RunResult{}
	} else {
		m.endSpawn(cleanupCtx, runID, spawnEnd{kind, state, res.Outcome})
	}
	run.mu.Unlock()
	if logID != "" {
		if err := m.db.CloseSession(cleanupCtx, folder, logID, res.Outcome, res.Error, 0); err != nil {
			slog.Error("runed: CloseSession failed", "log_id", logID, "err", err)
		}
	}

	if wasKilled {
		return killed
	}
	return runedv1.RunOutcome{
		RunID: runID, Outcome: res.Outcome, Error: res.Error,
		Terminal: res.Terminal,
		TimedOut: timedOut,
		Logins:   logins,
	}
}

// execute renders this turn's envelope and hands it to the kind's executor.
// One renderer, two consumers: a substrate reads the Turn and interprets none
// of it (runed/README.md § "The port carries one rendered turn"). A kind that
// starts nothing — a hold — gets the handle and the folder, which is all its
// executor reads. logins are the staged logins the guest refreshed, by secret key.
func (m *Manager) execute(
	ctx context.Context, exec Runtime, req runedv1.RunRequest,
	kind, runID string, ttl time.Duration, run *admittedRun,
) (_ RunResult, logins map[string]string) {
	if err := ctx.Err(); err != nil {
		return runFailure(ctx, err), nil
	}
	turn := Turn{Handle: runID, Folder: string(req.Folder)}
	if startsContainer(kind) {
		if m.cfg == nil || m.folders == nil {
			// Loud and terminal: with no renderer there is no envelope, and a
			// guest started without one would run with no mounts and no prompt.
			slog.Error("runed: no turn renderer wired (ManagerConfig.Cfg/Folders) — the agent run is refused",
				"run_id", runID, "folder", req.Folder)
			return RunResult{
				Outcome: runedv1.OutcomeError, Terminal: true,
				Error: "runed: no turn renderer configured (ManagerConfig.Cfg + Folders)",
			}, nil
		}
		// A gateway instance withholds the model credential from the guest
		// (spawnSecrets), so a turn arriving with no minted key would reach no
		// model at all and read as a harness fault. Refuse before anything is
		// started: the only way here is a routd that did not mint, which is a
		// version skew or a bug, never a state to run a turn in.
		if m.cfg.ModelGatewayURL != "" && req.ModelGatewayKey == "" {
			return RunResult{
				Outcome: runedv1.OutcomeError, Terminal: true,
				Error: "model gateway configured but this run carries no virtual key; routd mints one per turn (runed/README.md)",
			}, nil
		}
		if ipcDir, err := turnIpcDir(m.folders, req); err == nil {
			defer endCodexStage(m.cfg, ipcDir)
			defer func() { logins = takeLogins(ipcDir, req.Secrets) }()
		}
		var err error
		turn, err = renderTurn(m.cfg, m.folders, req, runID, ttl)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return runFailure(ctx, ctxErr), nil
		}
		if err != nil {
			return runFailure(ctx, fmt.Errorf("render turn: %w", err)), nil
		}
	}
	run.mu.Lock()
	if err := ctx.Err(); err != nil {
		run.mu.Unlock()
		return runFailure(ctx, err), nil
	}
	runtimeDone := make(chan struct{})
	run.runtimeDone = runtimeDone
	run.mu.Unlock()
	defer close(runtimeDone)
	return exec.Run(ctx, turn), nil
}

// Kill stops a run (DELETE /v1/runs/{id}) and frees its slot; the spawn's
// recorded kind selects which executor's Kill runs (runed/README.md). Idempotent:
// killing an already-exited run is a no-op 200. A deliberate kill records
// state=killed WITHOUT outcome=error.
func (m *Manager) Kill(ctx context.Context, runID string) error {
	m.mu.Lock()
	run := m.runs[runID]
	m.mu.Unlock()
	if run != nil {
		run.mu.Lock()
		defer run.mu.Unlock()
		run.cancel()
	}
	sp, err := m.db.SpawnByRunID(ctx, runID)
	if err != nil {
		return err
	}
	if isLive(sp.State) {
		exec, err := m.executor(sp.Kind)
		if err != nil {
			return err
		}
		handle := runID
		if sp.LegacyHandle != "" {
			handle = sp.LegacyHandle
		}
		if err := exec.Kill(handle); err != nil {
			return err
		}
		if run != nil && run.runtimeDone != nil {
			select {
			case <-run.runtimeDone:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		// KillSpawn re-checks liveness on the write — a run that completed
		// normally between the read above and here keeps its terminal state.
		if kerr := m.db.KillSpawn(ctx, runID); kerr != nil {
			return kerr
		}
		m.mu.Lock()
		delete(m.unrecorded, runID)
		m.mu.Unlock()
		if run != nil {
			run.killed = true
		}
	}
	return nil
}

// StopFolder is the operator-kill path (routd's /stop): it Kills every live
// spawn of the folder, or with a turnID only the spawn that turn started.
// runID names the newest run it killed; killed=false with "" means none was
// live.
func (m *Manager) StopFolder(ctx context.Context, folder, turnID string) (runID string, killed bool, err error) {
	active, err := m.db.LiveSpawnsInFolder(ctx, folder)
	if err != nil {
		return "", false, err
	}
	for _, sp := range active {
		if turnID != "" && sp.TurnID != turnID {
			continue
		}
		m.mu.Lock()
		_, returned := m.unrecorded[sp.RunID]
		m.mu.Unlock()
		if returned {
			continue
		}
		if err := m.Kill(ctx, sp.RunID); err != nil {
			return runID, killed, err
		}
		if !killed {
			runID, killed = sp.RunID, true
		}
	}
	return runID, killed, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
