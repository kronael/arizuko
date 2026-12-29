package runed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

const (
	// maxOutputSize caps the stderr a substrate keeps for the turn log.
	maxOutputSize = 10 * 1024 * 1024 // 10MB
	// agentTerminalExit is sysexits.h EX_CONFIG, which the agent uses to say the
	// model refused for a reason a retry cannot repair — an exhausted quota or a
	// spend cap, whose reset is hours out (BUGS L175). The sandbox entrypoint reports it
	// for a handler that is invalid, missing or not executable. It stays clear
	// of the 128+ signal range.
	agentTerminalExit = 78
)

// Runtime starts one guest and stops it. ctx carries the deadline.
//
// The gVisor runtime implements this port. holdRuntime holds a slot without
// starting a guest. Runtime-specific state is private to each implementation.
type Runtime interface {
	Run(ctx context.Context, t Turn) RunResult
	// Kill stops a live guest by handle (DELETE /v1/runs/{id}). A no-op for a
	// runtime with nothing running.
	Kill(handle string) error
}

// Turn is the envelope: one sandbox, rendered. A substrate delivers every field
// and interprets none. renderTurn is the one producer (runed/README.md § "The port carries one rendered turn");
// the runtime and the fake are the only consumers.
type Turn struct {
	// Handle is what the substrate starts and kills by.
	Handle string
	// Folder is the one path the substrate resolves: the logs/ dir of the turn
	// log, the name of the egress network. A sign-in has none and keeps no log.
	Folder string
	// Mounts is the mount table's right-hand side; Container is the guest path.
	Mounts []core.Mount
	// Env is the agent's process environment. A substrate adds the proxy
	// variables (HTTP_PROXY and its five companions) because their value is
	// its own address.
	Env map[string]string
	// Stdin is the agent payload: ant/src/index.ts ContainerInput.
	Stdin []byte
	// Egress is the proxy allowlist, grants applied.
	Egress []string
}

// RunResult is the harness outcome at the turn boundary. Outcome ∈ ok|error.
type RunResult struct {
	Outcome string // ok|error
	Error   string
	// Terminal forbids automatic retry, including after a run timeout.
	Terminal bool
	// Logins are the staged logins the guest refreshed, by secret key.
	Logins map[string]string
}

// runFailure marks a preparation or control failure terminal only for an ended
// context or an explicit permanent fact. An unclassified error
// is retryable and the turn budget bounds the retries (BUGS L887).
func runFailure(ctx context.Context, err error) RunResult {
	var fact *retry.Error
	permanent := errors.As(err, &fact) && fact.Failure.Kind == "permanent"
	return RunResult{Outcome: runedv1.OutcomeError, Error: err.Error(),
		Terminal: ctx.Err() != nil || permanent}
}

// guestResult is the retry policy for confirmed agent status and deadlines.
// Each substrate proves completion and supplies its own verification error.
func guestResult(ctx context.Context, code int, elapsed time.Duration, timedOut bool, cause error, tail string) RunResult {
	if timedOut {
		text := "Guest timed out after " + elapsed.Round(time.Second).String()
		if cause != nil && cause != context.DeadlineExceeded {
			text += ": " + cause.Error()
		}
		return RunResult{Outcome: runedv1.OutcomeError, Error: text, Terminal: true}
	}
	if cause != nil {
		return runFailure(ctx, cause)
	}
	if code != 0 {
		return RunResult{Outcome: runedv1.OutcomeError,
			Error: fmt.Sprintf("Guest exited with code %d: %s", code, tail), Terminal: guestTerminalExit(code)}
	}
	return RunResult{Outcome: runedv1.OutcomeOK}
}

// guestTerminalExit reports whether the guest's exit code proves a retry cannot
// repair the turn. Only EX_CONFIG counts, from the agent or from the entrypoint
// for a handler that cannot start: Docker's reserved 125-127 are the CLI's
// invocation failures, and on this substrate those three are just exit codes
// the agent may return (runed/README.md § "How a turn ends", BUGS F73).
func guestTerminalExit(code int) bool { return code == agentTerminalExit }
