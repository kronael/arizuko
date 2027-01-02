package turn

import (
	"testing"

	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

func TestTurnStatusNoRawError(t *testing.T) {
	for _, sample := range []struct{ raw, want string }{
		{"stage /home/node: /srv/secret: no space left on device", "Server storage is full"},
		{"Guest exited with code 1: user quoted no space left on device /secret", "Agent stopped unexpectedly"},
		{"Guest timed out after 1h: token=secret", "Time limit reached"},
		{"Guest killed: out of memory (exit code 137)", "Agent ran out of memory"},
		{"arbitrary token=secret /srv/socket", "Agent could not complete the request"},
	} {
		got := turnFailureCause(runedv1.RunOutcome{Error: sample.raw}, nil)
		if got != sample.want {
			t.Fatalf("cause %q want %q", got, sample.want)
		}
	}
}
