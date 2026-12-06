package schema

const (
	AttrTokJID          = "jid"
	AttrTokOwnerFolder  = "owner_folder"
	AttrTokTargetFolder = "target_folder"
	AttrTokKind         = "kind"
)

// The stored `kind` attribute (ROUTING.md). Route delivery resolves only
// KindRoute rows and pairing redemption only KindPair rows, so neither
// credential can be redeemed as the other.
const (
	RouteTokenKindRoute = "route"
	RouteTokenKindPair  = "pair"
)
