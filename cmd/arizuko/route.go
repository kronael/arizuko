package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// cmdRoute manages the route table (operator-only). Routes live in routd.db,
// so it reuses mustOpenACL's opener. Writes go through the AUDITED AddRoute /
// DeleteRoute: routd.db HAS had audit_log since routd migration 0016, so the
// route and its audit row commit together, matching what the same mutation
// already records through dashd and MCP. AsCLI attributes the row to the
// invoking operator — the CLI has no X-User-* header to learn a sub from.
func cmdRoute(args []string) {
	instance, action := args[0], verb(args, "arizuko route [-i instance] <list|add|rm> ...")

	mustInstanceDir(instance)
	s := mustOpen(schema.OwnerRoutd).AsCLI(os.Getenv("USER"))
	defer func() { _ = s.Close() }()

	switch action {
	case "list":
		need(args, 2, 2, "arizuko route [-i instance] list")
		if err := runRouteList(s, os.Stdout); err != nil {
			die("Failed: %v", err)
		}
	case "add":
		seq, match, target, err := parseRouteAdd(args[2:])
		if err != nil {
			usage(err, "arizuko route [-i instance] add <match> <target> [--seq N]")
		}
		if err := runRouteAdd(s, seq, match, target, os.Stdout); err != nil {
			die("Failed: %v", err)
		}
	case "rm":
		args = need(args, 3, 3, "arizuko route [-i instance] rm <id>")
		id, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			die("Failed: invalid id %q", args[2])
		}
		if err := runRouteRm(s, id, os.Stdout); err != nil {
			die("Failed: %v", err)
		}
	default:
		die("unknown route action: %s", action)
	}
}

// parseRouteAdd parses `route add` args via flexParse so --seq works in any
// position (before, between, or after the match/target positionals) with a -s
// short alias. It requires EXACTLY two positionals — extra or missing ones
// error rather than silently dropping a misplaced --seq (the std-flag footgun).
func parseRouteAdd(args []string) (seq int, match, target string, err error) {
	fs := flag.NewFlagSet("route add", flag.ContinueOnError)
	fs.IntVar(&seq, "seq", 0, "match priority (lower wins)")
	fs.IntVar(&seq, "s", 0, "match priority (lower wins)")
	if err = flexParse(fs, args); err != nil {
		return 0, "", "", err
	}
	if fs.NArg() != 2 {
		return 0, "", "", fmt.Errorf("expected <match> <target>")
	}
	return seq, fs.Arg(0), fs.Arg(1), nil
}

func runRouteList(s *store.Store, w io.Writer) error {
	routes, err := routes.RouteTable(s)
	if err != nil {
		return err
	}
	if len(routes) == 0 {
		_, _ = fmt.Fprintln(w, "no routes")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tSEQ\tMATCH\tTARGET")
	for _, r := range routes {
		match := r.Match
		if match == "" {
			match = "*" // empty match = catch-all; render so it's not blank
		}
		_, _ = fmt.Fprintf(tw, "%d\t%d\t%s\t%s\n", r.ID, r.Seq, match, r.Target)
	}
	return tw.Flush()
}

// runRouteAdd inserts a route. "*" and "" both mean catch-all; the router
// represents catch-all as an empty Match (store/routes/routes.go ListRoutes), so a
// literal "*" is normalized to "" to match how the matcher reads it.
func runRouteAdd(s *store.Store, seq int, match, target string, w io.Writer) error {
	if target == "" {
		return fmt.Errorf("target required")
	}
	if match == "*" {
		match = ""
	}
	id, err := routes.AddRoute(s, core.Route{Seq: seq, Match: match, Target: target})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "added route %d\n", id)
	return nil
}

// runRouteRm removes one rule and names the ROW it removed, not the handle the
// operator typed. `route rm 37` printing "removed route 37" is what let BUGS
// `L364` run: 37 was still in the table and another rule was gone. The read also
// puts an ambiguous id's refusal before the write.
func runRouteRm(s *store.Store, id int64, w io.Writer) error {
	r, ok, err := routes.RouteByID(s, id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no route %d", id)
	}
	n, err := routes.DeleteRoute(s, id, "")
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no route %d", id)
	}
	match := r.Match
	if match == "" {
		match = "*"
	}
	_, _ = fmt.Fprintf(w, "removed route %d: seq=%d %s <- %s\n", id, r.Seq, r.Target, match)
	return nil
}
