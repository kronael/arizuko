package routd

import (
	"strings"

	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/routd/turn"
)

// chanResolver is routd's production turn.Channels over the channel registry. It
// caches no channel: a nil Transport pools connections already, and
// Registry.Register REPLACES the Entry value, so a cached channel would keep
// the old URL.
type chanResolver struct {
	reg           *chanreg.Registry
	disabledChans []string // SEND_DISABLED_CHANNELS jid-prefixes (the part before ':')

	// Held as a func so the resolver does not import the DB type; nil in
	// tests falls through to ForJID.
	lookupSource func(jid string) string
}

// NewChannels is the cmd entry point; lookupSource is DB.LatestSource.
func NewChannels(reg *chanreg.Registry, disabled []string, lookupSource func(string) string) turn.Channels {
	return &chanResolver{reg: reg, disabledChans: disabled, lookupSource: lookupSource}
}

func (d *chanResolver) Channel(pin, jid string) (turn.Channel, bool) {
	muted := d.disabled(jid)
	name := pin
	if name == "" && d.lookupSource != nil {
		name = d.lookupSource(jid)
	}
	entry := d.reg.Resolve(name, jid)
	if entry == nil {
		return nil, muted
	}
	return chanreg.NewHTTPChannel(entry, d.reg.Bearer()), muted
}

func (d *chanResolver) disabled(jid string) bool {
	prefix, _, _ := strings.Cut(jid, ":")
	for _, x := range d.disabledChans {
		if strings.EqualFold(x, prefix) {
			return true
		}
	}
	return false
}
