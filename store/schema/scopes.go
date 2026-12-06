package schema

import (
	"errors"

	"github.com/kronael/arizuko/objstore"
)

// ScopeEntity holds one item per subsystem: the version marker a replace claims
// and a consistent read compares (objstore.Scope). An entity of its OWN,
// because a marker inside a resource's partition would arrive in that
// resource's ScanAll as an item it does not recognise.
const ScopeEntity = "resreg_scopes"

const scopePartition = "resreg"

// OwnerScope names the item carrying one owner's version marker. The owner is
// the unit because apply and export each operate on one subsystem, which IS an
// owner database; a finer scope would let two applies to one database
// interleave.
func OwnerScope(owner string) objstore.Scope {
	return objstore.Scope{
		Entity: ScopeEntity,
		Key:    objstore.Key{Partition: scopePartition, Sort: owner},
	}
}

var ScopedEntities = map[string]string{
	Onboarding:      OwnerOnbod,
	OnboardingGates: OwnerOnbod,
	Invites:         OwnerOnbod,

	ACL:               OwnerRoutd,
	ACLMembership:     OwnerRoutd,
	Groups:            OwnerRoutd,
	Routes:            OwnerRoutd,
	RouteTokens:       OwnerRoutd,
	ScheduledTasks:    OwnerRoutd,
	Secrets:           OwnerRoutd,
	PendingActions:    OwnerRoutd,
	NetworkRules:      OwnerRoutd,
	ProxydRoutes:      OwnerRoutd,
	WebRoutes:         OwnerRoutd,
	InstalledPackages: OwnerRoutd,
	GitHubSources:     OwnerRoutd,
	GDriveFiles:       OwnerRoutd,
}

// EntityScope answers the scope an entity's writes move, and whether it has one.
func EntityScope(entity string) (objstore.Scope, bool) {
	owner, ok := ScopedEntities[entity]
	if !ok {
		return objstore.Scope{}, false
	}
	return OwnerScope(owner), true
}

// ErrRefused is what the must-commit writers answer when a batch's condition
// did not hold. A sentinel because a caller one layer up reads it: onbod
// answers 404 on a refused gate update (BUGS L268).
var ErrRefused = errors.New("a condition did not hold, so the batch wrote nothing")
