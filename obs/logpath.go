package obs

import "strings"

// LogPath is path as a log, a span or an audit row may hold it: on the routes
// that carry a bearer token in the path, the token is a live credential.
func LogPath(path string) string {
	parts := strings.Split(path, "/")
	// A doubled leading slash is redirected by the mux, and logged as sent.
	i := 0
	for i < len(parts) && parts[i] == "" {
		i++
	}
	if i+1 >= len(parts) || parts[i+1] == "" {
		return path
	}
	switch parts[i] {
	case "chat":
		if parts[i+1] == "stream" {
			return path
		}
	case "hook", "slink", "pair", "invite":
	default:
		return path
	}
	parts[i+1] = "{token}"
	return strings.Join(parts, "/")
}
