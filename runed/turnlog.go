package runed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kronael/arizuko/safefs"
)

type turnMemory struct {
	label string
	kib   int64
	unit  string
}

type turnDiagnostics struct {
	duration        time.Duration
	code            int
	timedOut        bool
	confirmed       bool
	unconfirmedExit string
	memory          []turnMemory
	stderr          string
}

// writeLog drops one turn's record beside the group's other logs: what was
// mounted, how the guest exited, and its stderr. The operator reads it after a
// failure, so an error or LOG_LEVEL=debug gets the whole envelope and a clean
// turn gets the summary.
func writeLog(groups, path string, t Turn, d turnDiagnostics) {
	// A turn with NO exit frame is an error however innocent its code looks. The
	// guest's own code is the only word on how the agent ended, and when the frame
	// is missing `code` is the launcher's status — which was 0 while the agent had exited 1,
	// so this file recorded a clean turn with no stderr for the one failure that
	// needed reading (BUGS `L375`).
	isErr := d.code != 0 || d.timedOut || !d.confirmed
	lvl := os.Getenv("LOG_LEVEL")
	verbose := lvl == "debug" || lvl == "trace"

	suffix := ""
	if d.timedOut {
		suffix = " (TIMEOUT)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== Container Run Log%s ===\n", suffix)
	fmt.Fprintf(&b, "Timestamp: %s\nGroup: %s\nContainer: %s\nDuration: %s\nExit Code: %d",
		time.Now().Format(time.RFC3339), t.Folder, t.Handle, d.duration, d.code)
	if !d.confirmed {
		fmt.Fprintf(&b, " (%s)", d.unconfirmedExit)
	}
	b.WriteByte('\n')
	for _, sample := range d.memory {
		if sample.kib > 0 && sample.unit == "KiB" {
			fmt.Fprintf(&b, "%s: %d KiB\n", sample.label, sample.kib)
		} else if sample.kib > 0 {
			fmt.Fprintf(&b, "%s: %d MiB\n", sample.label, (sample.kib+512)/1024)
		} else {
			fmt.Fprintf(&b, "%s: unknown\n", sample.label)
		}
	}

	b.WriteString("\n=== Mounts ===\n")
	for _, m := range t.Mounts {
		ro := ""
		if m.RO {
			ro = " (ro)"
		}
		if verbose || isErr {
			fmt.Fprintf(&b, "%s -> %s%s\n", m.Host, m.Container, ro)
		} else {
			fmt.Fprintf(&b, "%s%s\n", m.Container, ro)
		}
	}

	frame, ferr := scrubbedPayload(t.Stdin)
	if verbose || isErr {
		fmt.Fprintf(&b, "\n=== Input ===\n")
		if ferr != nil {
			fmt.Fprintf(&b, "<payload not readable as JSON: %v>", ferr)
		} else {
			ij, _ := json.MarshalIndent(frame, "", "  ")
			b.Write(ij)
		}
		fmt.Fprintf(&b, "\n\n=== Stderr ===\n%s\n", d.stderr)
	} else {
		prompt, _ := frame["prompt"].(string)
		sid, _ := frame["sessionId"].(string)
		if sid == "" {
			sid = "new"
		}
		fmt.Fprintf(&b, "\n=== Input Summary ===\nPrompt length: %d chars\nSession ID: %s\n",
			len(prompt), sid)
	}

	if err := safefs.MkdirAll(groups, filepath.Dir(path), 0o755, -1); err != nil {
		slog.Warn("turn log directory", "logFile", path, "err", err)
		return
	}
	if err := safefs.WriteFile(groups, path, []byte(b.String()), 0o644); err != nil {
		slog.Warn("turn log not written", "logFile", path, "err", err)
		return
	}
	slog.Debug("container log written", "logFile", path, "verbose", verbose)
}

// scrubbedPayload decodes the guest's stdin frame with its secrets removed, so
// the turn log can name what was sent without writing model credentials to
// disk. A frame it cannot decode yields the error and NO bytes: the raw frame
// carries the secrets this drops.
func scrubbedPayload(stdin []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(stdin, &m); err != nil {
		return nil, err
	}
	delete(m, "secrets")
	return m, nil
}

// failureReason picks the error routd records out of an agent's output. ant
// writes the reason on the LAST line it prints, after its startup lines, so the
// reason is that line. A long one keeps its first 200 bytes, which name the
// cause, and is marked where it is cut (BUGS L407).
func failureReason(out string) string {
	out = strings.TrimSpace(out)
	line := strings.TrimSpace(out[strings.LastIndexByte(out, '\n')+1:])
	if len(line) <= 200 {
		return line
	}
	n := 200
	for !utf8.RuneStart(line[n]) {
		n--
	}
	return line[:n] + "…"
}

// lineBuffer collects the guest's log lines for the turn log, bounded the way the
// Docker substrate bounded its stderr.
//
// Past the bound it COUNTS instead of writing, and says so at the end. A log that
// stops at 10 MB and says nothing reads as a guest that stopped talking, which is
// the same silence BUGS `L375` cost a day to: the turn that produces 10 MB of
// stderr is the one being read, so the reader must be told the tail is missing
// (BUGS `L385`).
type lineBuffer struct {
	mu       sync.Mutex
	b        strings.Builder
	dropped  int
	tail     string
	pending  []byte
	overflow bool
}

func (l *lineBuffer) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.appendLine(line, false)
}

func (l *lineBuffer) appendLine(line string, overflow bool) {
	if reason := failureReason(line); reason != "" {
		l.tail = reason
	}
	if overflow || l.dropped != 0 || len(line)+1 > maxOutputSize-l.b.Len() {
		l.dropped++
		return
	}
	l.b.WriteString(line)
	l.b.WriteByte('\n')
}

func (l *lineBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i >= 0 && len(l.pending) == 0 && !l.overflow {
			l.appendLine(string(p[:i]), false)
			p = p[i+1:]
			continue
		}
		end := len(p)
		if i >= 0 {
			end = i
		}
		// An over-limit line can still contribute its diagnostic prefix.
		limit := max(200+utf8.UTFMax, maxOutputSize-l.b.Len())
		if l.dropped != 0 {
			limit = 200 + utf8.UTFMax
		}
		take := min(end, max(0, limit-len(l.pending)))
		l.pending = append(l.pending, p[:take]...)
		l.overflow = l.overflow || take != end
		if i < 0 {
			break
		}
		l.appendLine(string(l.pending), l.overflow)
		l.pending = l.pending[:0]
		l.overflow = false
		p = p[i+1:]
	}
	return n, nil
}

func (l *lineBuffer) reason() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if pending := failureReason(string(l.pending)); pending != "" {
		return pending
	}
	return l.tail
}

func (l *lineBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	body, dropped := l.b.String(), l.dropped
	if len(l.pending) > 0 || l.overflow {
		if dropped > 0 || l.overflow || len(l.pending) > maxOutputSize-l.b.Len() {
			dropped++
		} else {
			body += string(l.pending)
		}
	}
	if dropped == 0 {
		return body
	}
	return fmt.Sprintf("%s... %d more line(s) dropped: the guest's log passed the %d MB cap\n",
		body, dropped, maxOutputSize/(1024*1024))
}

func openConsoleLog(groups, path string) (*os.File, error) {
	if err := safefs.MkdirAll(groups, filepath.Dir(path), 0o755, -1); err != nil {
		return nil, err
	}
	return safefs.OpenFile(groups, path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
}
