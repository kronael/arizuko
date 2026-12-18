package main

// GET /dash/audit/ — the operator audit log, FEDERATED across the daemons that own one
// (dashd/README.md, BUGS F29).
//
// audit_log is per-daemon by design: each daemon owns its own store and its own
// audit table, and correlation across them is the turn_id. This page fans out to
// each owner's GET /v1/audit and merges. It opens no other daemon's audit table:
// dashd reaches routd's and onbod's stores and nobody else's.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/theme"
)

// auditFanoutTimeout bounds the whole fan-out, not one call: every source in
// auditSources is asked in turn under this one deadline, and onbod makes a
// fourth when it is deployed. It is a page an operator opens while something is
// already going wrong, so a dead daemon must cost a banner, not a hung
// dashboard.
const auditFanoutTimeout = 10 * time.Second

// auditPageSize is the rendered window. Each source is asked for one more than
// this so a full page can tell "exactly 50" from "more behind it".
const auditPageSize = 50

// auditSource is one federated origin: the daemon's name (rendered, and the
// key in the composite cursor) and its base URL.
type auditSource struct {
	name string
	url  string
}

// auditSources lists the daemons that own an audit_log and publish it. Order is the
// tie-break when two rows share a created_at, so it is fixed rather than a map walk — a
// page that reshuffles equal-timestamp rows between reloads reads as data changing
// under the operator.
//
// onbod joins only when its store is present, because unlike the other three it is an
// OPTIONAL compose profile. A daemon that was never deployed is not a source that
// failed, and listing it anyway would pin a permanent red banner on every instance
// without onboarding.
func (d *dash) auditSources() []auditSource {
	src := []auditSource{
		{"routd", d.routdURL},
		{"runed", d.runedURL},
		{"authd", d.authdURL},
	}
	if d.onbodStore() != nil {
		src = append(src, auditSource{"onbod", d.onbodURL})
	}
	return src
}

// auditRow is one merged row: the wire record plus which daemon served it.
type auditRow struct {
	audit.Row
	Source string
}

// handleAudit renders the federated log, newest first, operator-only.
func (d *dash) handleAudit(w http.ResponseWriter, r *http.Request) {
	if !d.requireOperator(w, r) {
		return
	}
	pageTopFor(w, r, "Audit")

	q := r.URL.Query()
	f := auditFilters{
		cat:    strings.TrimSpace(q.Get("cat")),
		actor:  strings.TrimSpace(q.Get("actor")),
		folder: strings.TrimSpace(q.Get("folder")),
	}
	cursors := parseAuditCursor(q.Get("before"))

	_, _ = fmt.Fprint(w, d.auditFilterForm(f))

	ctx, cancel := context.WithTimeout(r.Context(), auditFanoutTimeout)
	defer cancel()

	var merged []auditRow
	var failures []string
	for _, src := range d.auditSources() {
		if src.url == "" {
			failures = append(failures, src.name+": no URL configured")
			continue
		}
		rows, err := d.auditFetch(ctx, src, f, cursors[src.name])
		if err != nil {
			// Loud and visible: a source that cannot be read is NOT an empty
			// source. Rendering the survivors silently would tell an operator
			// "nothing happened in runed" when the truth is "runed did not
			// answer" — the worst possible lie for an audit page.
			slog.Warn("audit page: source failed", "source", src.name, "err", err)
			failures = append(failures, src.name+": "+err.Error())
			continue
		}
		for _, row := range rows {
			merged = append(merged, auditRow{Row: row, Source: src.name})
		}
	}
	for _, msg := range failures {
		_, _ = fmt.Fprint(w, htmlBanner("err", "audit source unavailable — "+msg))
	}

	// Newest first across all sources. created_at is an ISO-8601 UTC string
	// with millisecond precision, so lexical order IS chronological order; the
	// source name then the id break ties so the sort is total and stable.
	sort.Slice(merged, func(i, j int) bool {
		a, b := merged[i], merged[j]
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt > b.CreatedAt
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.ID > b.ID
	})

	more := len(merged) > auditPageSize
	if more {
		merged = merged[:auditPageSize]
	}

	tableRows := make([][]string, 0, len(merged))
	for _, row := range merged {
		outcomeCell := fmt.Sprintf(`<span class="%s">%s</span>`, outcomeClass(row.Outcome), esc(row.Outcome))
		if row.ErrorMsg != "" {
			outcomeCell = fmt.Sprintf(`<abbr title="%s">%s</abbr>`, esc(row.ErrorMsg), outcomeCell)
		}
		tableRows = append(tableRows, []string{
			theme.AbbrTS(row.CreatedAt),
			esc(row.Category),
			esc(row.Action),
			esc(theme.OrDash(row.Actor)),
			esc(theme.OrDash(row.Folder)),
			outcomeCell,
			`<code>` + esc(theme.OrDash(row.Resource)) + `</code>`,
			auditDetails(row),
		})
	}

	_, _ = fmt.Fprint(w, htmlTable(
		[]string{"Time", "Category", "Action", "Actor", "Folder", "Outcome", "Resource", "Details"},
		tableRows))

	if more {
		_, _ = fmt.Fprintf(w, `<p><a class="btn" href="%s">older &rarr;</a></p>`,
			esc(auditOlderHref(nextAuditCursor(cursors, merged), f)))
	}

	pageClose(w, r)
}

// auditDetails folds the columns an operator reads only when chasing one row —
// the daemon that wrote it, the surface it came through and its parameters —
// under one disclosure, so the table fits the page.
func auditDetails(row auditRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<details><summary>more</summary><dl><dt>Source</dt><dd>%s</dd><dt>Surface</dt><dd>%s</dd>`,
		esc(theme.OrDash(row.Source)), esc(theme.OrDash(row.Surface)))
	if row.ParamsSummary != "" {
		fmt.Fprintf(&b, `<dt>Params</dt><dd><code>%s</code></dd>`, esc(row.ParamsSummary))
	}
	b.WriteString(`</dl></details>`)
	return b.String()
}

// auditFilters are the operator's filter-form values, carried through the
// fan-out and back into the pagination link.
type auditFilters struct {
	cat    string
	actor  string
	folder string
}

// auditFetch reads one source's GET /v1/audit with the service:dashd bearer, which is
// the WHOLE authorization: each daemon gates /v1/audit on audit:read, which only
// service:dashd holds. dashd does not forward X-User-* here — the operator check
// already happened at the top of this handler and no audit daemon consults a forwarded
// header. The two gates in series are requireOperator (human) and audit:read (transit).
func (d *dash) auditFetch(ctx context.Context, src auditSource, f auditFilters, before string) ([]audit.Row, error) {
	v := url.Values{}
	// One more than the page: the merge needs to know a source had more behind
	// it even when another source supplied every rendered row.
	v.Set("limit", strconv.Itoa(auditPageSize+1))
	if f.cat != "" {
		v.Set("category", f.cat)
	}
	if f.actor != "" {
		v.Set("actor", f.actor)
	}
	if f.folder != "" {
		v.Set("folder", f.folder)
	}
	if before != "" {
		v.Set("before_id", before)
	}

	var rows []audit.Row
	err := d.readUpstream(ctx, src.name, src.url, "/v1/audit?"+v.Encode(), &rows)
	var refused *upstreamStatus
	if errors.As(err, &refused) {
		return nil, fmt.Errorf("%s %d: %s", src.name, refused.status, upstreamMessage(refused.body))
	}
	return rows, err
}

// parseAuditCursor decodes `routd:<id>,runed:<id>` into per-source row ids. The cursor
// is COMPOSITE because an id is unique within one daemon's log and not across them: one
// value cannot page four independent sources, and paginating on created_at alone
// silently drops rows sharing an instant across sources. A pair whose id is not one is
// skipped, which reads as "start that source from the newest row" rather than failing
// the page on a hand-edited URL.
//
// Cut takes the FIRST colon, so the id keeps the ones inside its own timestamp.
func parseAuditCursor(raw string) map[string]string {
	out := map[string]string{}
	for part := range strings.SplitSeq(raw, ",") {
		name, id, ok := strings.Cut(strings.TrimSpace(part), ":")
		// An empty name (":9") parses as a valid pair and would ride into the
		// NEXT cursor as a phantom source that matches no daemon, growing the
		// link on every page turn.
		if !ok || name == "" || len(id) != audit.IDWidth {
			continue
		}
		out[name] = id
	}
	return out
}

// nextAuditCursor advances each source to the OLDEST row it actually
// contributed to the rendered page. A source that contributed none keeps its
// previous cursor: it was outbid on this page, not exhausted, and resetting it
// would replay its newest rows forever.
func nextAuditCursor(prev map[string]string, rendered []auditRow) string {
	next := map[string]string{}
	for k, v := range prev {
		next[k] = v
	}
	for _, row := range rendered {
		if cur, ok := next[row.Source]; !ok || row.ID < cur {
			next[row.Source] = row.ID
		}
	}
	names := make([]string, 0, len(next))
	for name := range next {
		names = append(names, name)
	}
	slices.Sort(names) // stable link text across reloads
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+":"+next[name])
	}
	return strings.Join(parts, ",")
}

// auditFilterForm renders the inline GET filter form. The category dropdown is
// audit.AllCategories, the closed enum: the vocabulary is fixed, and asking
// every daemon for its distinct values would be a round-trip each to answer a
// question the constant already answers.
func (d *dash) auditFilterForm(f auditFilters) string {
	var opts strings.Builder
	opts.WriteString(`<option value="">all categories</option>`)
	for _, c := range audit.AllCategories {
		sel := ""
		if c == f.cat {
			sel = ` selected`
		}
		fmt.Fprintf(&opts, `<option value="%s"%s>%s</option>`, esc(c), sel, esc(c))
	}
	return fmt.Sprintf(
		`<form method="get" action="/dash/audit/" class="filter-row">`+
			`<select name="cat" aria-label="Category">%s</select>`+
			`<input name="actor" placeholder="actor" aria-label="Actor" value="%s">`+
			`<input name="folder" placeholder="folder" aria-label="Folder" value="%s">`+
			`<button class="btn" type="submit">filter</button>`+
			`</form>`,
		opts.String(), esc(f.actor), esc(f.folder))
}

// auditOlderHref builds the "older" pagination link, carrying the filters and
// the composite cursor.
func auditOlderHref(cursor string, f auditFilters) string {
	v := url.Values{}
	v.Set("before", cursor)
	if f.cat != "" {
		v.Set("cat", f.cat)
	}
	if f.actor != "" {
		v.Set("actor", f.actor)
	}
	if f.folder != "" {
		v.Set("folder", f.folder)
	}
	return "/dash/audit/?" + v.Encode()
}

// outcomeClass maps an audit outcome to its status CSS class. "ok" is green;
// anything else (error/denied) is red.
func outcomeClass(outcome string) string {
	if outcome == "ok" {
		return "status-ok"
	}
	return "status-err"
}
