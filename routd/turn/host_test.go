package turn

import (
	"time"

	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/turns"
)

// processFunc is a Host that only processes: it serves no channels and stops
// and retries nothing.
type processFunc func(string) error

func (f processFunc) Channels() Channels                            { return nil }
func (f processFunc) ProcessMessages(key string) error              { return f(key) }
func (f processFunc) StopModelProbe(turns.TurnContext) error        { return nil }
func (f processFunc) RetryOutbound(time.Time, feeds.PendingMessage) {}

func setProcess(e *Engine, fn func(string) error) { e.SetHost(processFunc(fn)) }
