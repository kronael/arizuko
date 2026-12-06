package schema

// AttrMemAddedBy is ALWAYS written on a membership edge, empty string
// included: it is the resource's own row filter (`added_by <> 'pairing'`), and
// an ABSENT attribute answers no comparison, so an edge that left it off would
// write itself out of its own projection.
const AttrMemAddedBy = "added_by"
