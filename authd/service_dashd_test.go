package main

import (
	"slices"
	"testing"
)

// Every daemon that presents AUTHD_SERVICE_KEY needs a serviceGrants entry;
// without one it is minted with EMPTY scope and its calls 403 silently. That has
// shipped five times (BUGS F15a). This pins the invariant for the whole map, so
// the sixth occurrence fails here instead of in production.
func TestEveryServiceGrantIsNonEmpty(t *testing.T) {
	if len(serviceGrants) == 0 {
		t.Fatal("serviceGrants is empty — no principal could authenticate")
	}
	for principal, scopes := range serviceGrants {
		if len(scopes) == 0 {
			t.Errorf("%s has an empty grant — its calls will 403 with no error at the call site", principal)
		}
	}
}

// routd's `/stop` command calls runed's POST /v1/runs/stop with the token routd
// exchanges here, and runed demands runs:kill on that route. Without the scope
// the stop is a 403 and the chat is told "No active turn for this chat." for a
// turn that keeps running.
func TestServiceRoutdMayStopARun(t *testing.T) {
	if g := serviceGrants["service:routd"]; !slices.Contains(g, "runs:kill") {
		t.Errorf("service:routd grant %v lacks runs:kill — /stop cannot stop a run", g)
	}
}

// dashd's grant is pinned two ways, and the second is the stronger:
//
//   - By NAME, so a scope that is silently dropped fails here rather than as a
//     403 on the page it powered.
//   - By COUNT, so a TWELFTH scope of ANY name — including one nobody thought to
//     blacklist — fails before it ships. This bound has caught nine additions and
//     forced each to state its case.
//
// dead_letters:write rests on being NARROWER than a scope already blacklisted
// here: messages:write composes any inbound; dead_letters:write moves one
// already-composed, already-failed row back to 'pending'. Reusing messages:*
// would have smuggled "speak as a channel" past this list.
func TestServiceDashdIsScopedToWhatItProxiesAndReads(t *testing.T) {
	g := serviceGrants["service:dashd"]
	if len(g) == 0 {
		t.Fatal("service:dashd has no grant — /dash/runed/'s kill button 403s")
	}
	want := []string{
		"runs:kill", "routes:read", "routes:write", "audit:read",
		"pending_actions:read", "pending_actions:write",
		"dead_letters:read", "dead_letters:write",
		"turn_control:read", "turn_control:write",
		// Added 2026-09-04 for the dashd read path (BUGS L142). Both READ-ONLY and
		// both replacing a direct routd.db read the pages already did, so the
		// grant narrows dashd's reach rather than widening it. The ceiling below
		// still bites: a third addition fails this test until someone justifies
		// it the same way.
		"tasks:read", "messages:read",
		// acl:read is the grants page's read of GET /v1/acl, read-only and
		// accepted only on the root token (routd aclRESTGate).
		"acl:read",
		// identity:read lists the logins of the caller on /dash/profile/ and lets the
		// grants form name a sub that is not canonical. Read-only.
		"identity:read",
		"daemon_settings:read", "daemon_settings:write",
		// logins:run starts a vendor CLI's sign-in at runed. It is not runs:run:
		// the sandbox runs no agent, prompt or folder.
		"logins:run",
	}
	for _, needed := range want {
		if !slices.Contains(g, needed) {
			t.Errorf("service:dashd grant missing %q, got %v", needed, g)
		}
	}
	if len(g) != len(want) {
		t.Errorf("service:dashd holds %d scopes %v, want exactly %v — the operator UI "+
			"proxies and reads; every scope beyond these needs the sign-off routes:write got",
			len(g), g, want)
	}
	for _, tooWide := range []string{
		"*", "runs:run", "messages:write", "grants:read", "secrets:read",
	} {
		if slices.Contains(g, tooWide) {
			t.Errorf("service:dashd holds %q — the operator UI proxies and reads, "+
				"it does not originate work", tooWide)
		}
	}
}
