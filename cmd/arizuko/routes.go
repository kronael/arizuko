package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/kronael/arizuko/compose"
	"github.com/kronael/arizuko/proxycfg"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/schema"
)

// syncProxydRoutes writes the route table this generate run decided on into
// routd.db. It is the delivery half of `arizuko generate`: proxyd_routes is the
// only place a route persists, and this is the only writer that carries a
// release's routes to an existing instance.
//
// Before this, compose emitted the same list as `PROXYD_ROUTES_JSON` and proxyd
// seeded it ONCE — once the table had a row the env var was ignored forever, so
// seven routes arizuko shipped (/invite/, /pair/, /me, /me/, /panel/,
// /dash/onbod/, /dash/timed/) never reached krons and the instance looked
// healthy the whole time (BUGS L45).
//
// Fatal on failure. A generate that renders the compose file but silently skips
// the route table is exactly the failure this replaces.
func syncProxydRoutes(dataDir string, routes []compose.ProxydRoute) {
	rdb := mustOpenRoutd()
	defer func() { _ = rdb.Close() }()
	// AsCLI attributes the write to the invoking operator: generate has no
	// X-User-* header to learn a sub from, same as grant/secret.
	st := store.NewOver(rdb.Obj()).AsCLI(os.Getenv("USER"))

	rows := make([]ingress.ProxydRoute, 0, len(routes))
	for _, r := range routes {
		rows = append(rows, ingress.ProxydRoute{
			Path:            r.Path,
			Backend:         r.Backend,
			Auth:            r.Auth,
			GatedBy:         r.GatedBy,
			PreserveHeaders: r.PreserveHeaders,
			StripPrefix:     r.StripPrefix,
			RedirectTo:      r.RedirectTo,
			Owner:           r.Owner,
		})
	}
	written, kept, err := ingress.SyncProxydRoutes(st, rows)
	if err != nil {
		die("Failed: write proxyd routes: %v", err)
	}
	removed, err := ingress.RemoveRetiredProxydRoutes(st)
	if err != nil {
		die("Failed: remove retired proxyd routes: %v", err)
	}
	fmt.Printf("proxyd routes: %d written, %d operator-owned left alone, %d retired removed\n", written, kept, removed)
}

// cmdProxyConfig renders the instance's proxyd_routes rows as a Caddyfile
// (proxycfg/README.md). It PRINTS rather than installs: proxyd is the running
// proxy, so which proxy fronts an instance is the operator's decision and a
// renderer that wrote into a live proxy's config dir would take it for them.
//
// --forward-auth names the endpoint that answers with the transit proof
// (proxyd's /auth/forward). Unset, every authenticated route renders as a 503
// with the reason — see proxycfg.
func cmdProxyConfig(args []string) {
	fs := flag.NewFlagSet("proxy-config", flag.ContinueOnError)
	var opts proxycfg.Options
	fs.StringVar(&opts.Listen, "listen", ":8080", "listen address")
	fs.StringVar(&opts.ForwardAuth, "forward-auth", "", "transit-proof endpoint host:port")
	if err := flexParse(fs, args); err != nil || fs.NArg() != 1 {
		usage(err, "arizuko proxy-config [-i instance] [--listen :8080] [--forward-auth host:port]")
	}
	mustInstanceDir(fs.Arg(0))
	st := mustOpen(schema.OwnerRoutd)
	defer func() { _ = st.Close() }()
	rows, err := ingress.AllProxydRoutes(st)
	if err != nil {
		die("Failed: read proxyd_routes: %v", err)
	}
	out, err := proxycfg.Caddyfile(rows, opts)
	if err != nil {
		die("Failed: %v", err)
	}
	fmt.Print(out)
}
