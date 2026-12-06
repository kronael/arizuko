package schema

import (
	"fmt"
	"strings"
)

// WatcherCoord splits a sort key back into (observer, source). A key that does
// not split is a LOUD fault: it names an item nobody wrote.
func WatcherCoord(sortKey string) (observer, source string, err error) {
	observer, source, ok := strings.Cut(sortKey, KeySep)
	if !ok {
		return "", "", fmt.Errorf("group watcher %q does not split into (observer, source)",
			sortKey)
	}
	return observer, source, nil
}
