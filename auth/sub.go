package auth

import "strings"

// BareSub is the principal of a verified subject: a JWT names a person
// `user:<sub>`, and every stored principal, chat sender and pairing names them
// `<sub>`. A service keeps its `service:` prefix, as its rows and grants do.
func BareSub(sub string) string { return strings.TrimPrefix(sub, "user:") }
