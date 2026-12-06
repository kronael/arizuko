package schema

import (
	"time"

	"github.com/kronael/arizuko/core"
)

// sqliteDatetime is the layout `datetime('now')` writes: UTC, a space where
// RFC3339 has a T, and no zone.
const sqliteDatetime = "2006-01-02 15:04:05"

// InstantLayouts is every shape a stored instant is found in, MEASURED on all
// three live instances 2026-09-09: 20-byte RFC3339 in every column; 19-byte
// datetime('now') in acl, acl_membership, groups, network_rules and
// web_routes; 28-30 byte RFC3339Nano/core.TS in groups, route_tokens, acl and
// web_routes. Four widths in one column: 19 sorts before 20 before 28, so
// `granted_at <` ordered by width first (BUGS L97).
var InstantLayouts = []string{core.TSLayout, time.RFC3339Nano, time.RFC3339, sqliteDatetime}
