package routd

import "github.com/kronael/arizuko/store/groups"

// network.go is routd's read face onto `network_rules`. The reads live in
// store/groups/network.go: a second reader here would be a second spelling of a
// format store owns, and the two would disagree about what a folder inherits.

// NetworkRule is one explicit egress allowlist row. JSON tags match the shape
// network_list's `own` array returns to the agent.
type NetworkRule struct {
	Folder    string `json:"folder"`
	Target    string `json:"target"`
	CreatedBy string `json:"created_by,omitempty"`
}

// ListNetworkRules returns the explicit rules for folder only (not the resolved
// ancestry — use ResolveAllowlist for the inherited set), in target order.
func (d *DB) ListNetworkRules(folder string) ([]NetworkRule, error) {
	rules, err := groups.ListNetworkRules(d.Store, folder)
	if err != nil {
		return nil, err
	}
	out := make([]NetworkRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, NetworkRule{Folder: r.Folder, Target: r.Target, CreatedBy: r.CreatedBy})
	}
	return out, nil
}
