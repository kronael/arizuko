// Package substrate declares what an execution substrate can do — one value per
// substrate, in the substrate's own package. A substrate that cannot deliver its
// declaration refuses to start; a feature that quietly does not happen is the
// failure this package ends (substrate/README.md).
//
// Every Profile field is a bool or an enum and the declaration carries no runtime configuration: a
// field holding a folder, a grant or an allowlist could carry policy, and
// policy belongs to arizuko, never to the substrate (substrate/README.md).
package substrate

import "fmt"

// Backend names the mechanism that runs a workload.
type Backend string

const (
	KVM    Backend = "kvm"
	GVisor Backend = "gvisor"
)

const SelectionEnv = "RUNED_SUBSTRATE"

// ParseSelection accepts one static per-instance setting.
func ParseSelection(value string, present bool) (Backend, error) {
	switch {
	case !present, value == "qemu":
		return KVM, nil
	case value == "gvisor":
		return GVisor, nil
	default:
		return "", fmt.Errorf("%s=%q: expected qemu or gvisor", SelectionEnv, value)
	}
}

// Persistence says where a workload's writes survive it.
type Persistence string

const (
	// MountedHome: the home directory is a host path bound into the
	// workload. Writes land on the host as they happen; the workload's own
	// filesystem is discarded at exit.
	MountedHome Persistence = "mounted_home"
)

// Enforcement is the granularity at which outbound traffic is filtered.
type Enforcement string

const (
	// EgressDomain: host names are matched at CONNECT and the resolved
	// address is checked before the dial.
	EgressDomain Enforcement = "domain"
)

// Profile is one substrate's declaration.
type Profile struct {
	Backend     Backend     `json:"backend"`
	Persistence Persistence `json:"persistence"`
	Egress      Enforcement `json:"egress"`
}
