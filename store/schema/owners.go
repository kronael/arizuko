package schema

// Owner names: the daemons that own a set of tables on the instance's store
// server. dynstore.Prefix puts the name in front of every entity, so
// `routd.acl` is routd's and no other daemon's.
const (
	OwnerAuthd = "authd"
	OwnerOnbod = "onbod"
	OwnerRoutd = "routd"
	OwnerRuned = "runed"
)
