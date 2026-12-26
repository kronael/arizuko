package chanlib

// dash.go is THE adapter dashboard (chanlib/README.md), implemented once and mounted
// by every Go adapter through NewAdapterMux: one renderer with per-adapter
// deltas, never ten copies of a shared grammar — every fact the page shows is
// already a parameter of NewAdapterMux. The TypeScript adapter (whapd)
// re-implements the contract in its own source, which is why chanlib/README.md
// writes it down rather than leaving it implied by this file.

import (
	"fmt"
	"html"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/theme"
)

// DashSection is one per-adapter delta panel (chanlib/README.md): an adapter with
// state the others do not have contributes a section rather than a second
// page. Rows are label/value pairs, because giving adapters HTML would let ten
// pages drift into ten layouts; an adapter that needs more extends this type.
type DashSection struct {
	Title string
	Rows  [][2]string
}

// DashSectioner is the OPTIONAL interface an adapter implements to add delta
// sections; an adapter that does not gets the shared page and nothing else.
type DashSectioner interface {
	DashSections() []DashSection
}

// handleAdapterDash renders the single adapter page chanlib/README.md states: overview,
// connection, stream health, capabilities, then any per-adapter deltas. ks is
// injected because AuthdKeys is built once from the process env, so a test
// cannot swap it.
func handleAdapterDash(name string, prefixes []string, bot BotHandler,
	isConnected func() bool, lastInboundAt func() int64, ks *auth.KeySet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		last := lastInboundAt()
		renderAdapterDash(w, r, name, prefixes, bot, currentAdapterStatus(name, bot, isConnected(), last), last,
			strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/dash/"), "/"), ks)
	}
}

func renderAdapterDash(w http.ResponseWriter, r *http.Request, name string, prefixes []string,
	bot BotHandler, status string, last int64, service string, ks *auth.KeySet) {
	if !auth.RequireOperator(w, r, ks, name) {
		return
	}
	var b strings.Builder
	b.WriteString(theme.Crumb(name))
	fmt.Fprintf(&b, `<h1>%s</h1>`, html.EscapeString(name))
	b.WriteString(adapterOverviewStatus(prefixes, status, last))
	if settings.ServiceKind(service) != "" {
		fmt.Fprintf(&b, `<p><a href="/dash/settings/%s/">Settings</a></p>`, html.EscapeString(service))
	}
	b.WriteString(capStrip(bot))
	if ds, ok := bot.(DashSectioner); ok {
		for _, sec := range ds.DashSections() {
			b.WriteString(renderSection(sec))
		}
	}
	_, _ = fmt.Fprint(w, theme.Shell(r, name, "/dash/services/", true, template.HTML(b.String())))
}

func adapterOverviewStatus(prefixes []string, status string, last int64) string {
	var b strings.Builder
	inbound := "never"
	if last > 0 {
		inbound = time.Unix(last, 0).UTC().Format(time.RFC3339)
	}
	b.WriteString(theme.Figs(
		theme.Fig{Label: "status", N: status, Warn: status == "stale", Err: !healthyAdapterStatus(status) && status != "stale"},
		theme.Fig{Label: "last inbound", N: inbound}))
	if len(prefixes) > 0 {
		fmt.Fprintf(&b, `<p>JID prefixes: <code>%s</code></p>`, html.EscapeString(strings.Join(prefixes, ", ")))
	}
	return b.String()
}

// capStrip renders which verbs this adapter really implements, PROBED rather
// than declared: a cap list read from config is a claim, and isStubVerb is the
// same check CapImplReport uses to catch drift.
func capStrip(bot BotHandler) string {
	if bot == nil {
		return ""
	}
	names := make([]string, 0, len(gatedVerbProbes))
	for cap := range gatedVerbProbes {
		names = append(names, cap)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString(`<h2>Capabilities</h2><p class="dim">Probed from the verb, not read from config.</p><p>`)
	for _, cap := range names {
		cls := "dim"
		if !isStubVerb(bot, gatedVerbProbes[cap]) {
			cls = "ok"
		}
		fmt.Fprintf(&b, `<span class="%s">%s</span> `, cls, html.EscapeString(cap))
	}
	b.WriteString(`</p>`)
	return b.String()
}

// renderSection renders one delta panel. An empty section still renders its
// title with a clean-state line: omitting the panel would look identical to
// the adapter not having the feature.
func renderSection(sec DashSection) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<h2>%s</h2>`, html.EscapeString(sec.Title))
	if len(sec.Rows) == 0 {
		return b.String() + `<p class="dim">Nothing to show.</p>`
	}
	b.WriteString(`<table><tbody>`)
	for _, row := range sec.Rows {
		fmt.Fprintf(&b, `<tr><td>%s</td><td><code>%s</code></td></tr>`,
			html.EscapeString(row[0]), html.EscapeString(row[1]))
	}
	b.WriteString(`</tbody></table>`)
	return b.String()
}
