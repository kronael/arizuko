package schema

// SecretUseIDWidth is the width of one use's id, which is the sort key:
// core.TS's thirty bytes, a separator, and eight hex digits.
const SecretUseIDWidth = TsWidth + 1 + SecretUseSuffixHex

// SecretUseSuffixHex is how many hex digits separate two uses that share an
// instant. A turn resolves several keys in a loop (routd/mcp.go), so two
// items in one nanosecond is the ordinary case; a Put that refuses rather than
// overwrites makes a genuine collision loud instead of a lost row.
const SecretUseSuffixHex = 8

// SecretScopeFolder is the `scope_kind` of a folder-scoped secret, as a plain
// string because folder_scope.go holds a key fragment, not a typed scope.
const SecretScopeFolder = "folder"
