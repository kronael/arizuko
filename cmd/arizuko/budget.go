package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

// cmdBudget manages per-folder and per-user cost caps. Spec 11/19-cost-caps, routd/README.md.
//
// The cap is arizuko's policy and lives in ROUTD.DB
// (`groups.cost_cap_cents_per_day` / `user_profiles.cost_cap_cents_per_day`);
// routd's reconcileCaps pushes it to the model gateway, which meters the
// spend and refuses the request itself. The verb goes through *routd.DB so it
// writes the exact rows reconcileCaps reads; opening the frozen messages.db here made
// `budget set` a silent no-op (BUGS.md Q1).
//
// Spend is NOT reported here. It belongs to the gateway, and reaching it needs
// the master key this CLI deliberately does not hold — the metered surfaces are
// the dashboard and routd's GET /v1/cost/summary.
func cmdBudget(args []string) {
	instance, action := args[0], verb(args, "arizuko budget [-i instance] <set|show> ...")

	// mustInstanceDir also puts that instance's environment into this process,
	// which is what names the store the CLI then writes to.
	mustInstanceDir(instance)
	s := routd.OpenOver(mustOpen(schema.OwnerRoutd).Obj())
	defer func() { _ = s.Close() }()

	switch action {
	case "set":
		scope, target, daily, err := parseBudgetSet(args[2:])
		if err != nil {
			usage(err, "arizuko budget [-i instance] set <folder|user> <name|sub> --daily|-d N")
		}
		if err := runBudgetSet(s, scope, target, daily, os.Stdout); err != nil {
			die("Failed: %v", err)
		}
	case "show":
		args = need(args, 4, 4, "arizuko budget [-i instance] show <folder|user> <name|sub>")
		if err := runBudgetShow(s, args[2], args[3], os.Stdout); err != nil {
			die("Failed: %v", err)
		}
	default:
		die("unknown budget action: %s", action)
	}
}

// parseBudgetSet parses `budget set` args via flexParse so --daily (-d) works in
// any position relative to the <scope> <target> positionals. It requires EXACTLY
// two positionals AND a daily value >= 0 (the cap is mandatory; 0 disables) —
// missing/extra positionals or an unset --daily error rather than silently
// dropping a misplaced flag.
func parseBudgetSet(args []string) (scope, target string, daily int, err error) {
	fs := flag.NewFlagSet("budget set", flag.ContinueOnError)
	fs.IntVar(&daily, "daily", -1, "daily cap in cents (0 = uncapped)")
	fs.IntVar(&daily, "d", -1, "daily cap in cents (0 = uncapped)")
	if err = flexParse(fs, args); err != nil {
		return "", "", 0, err
	}
	if fs.NArg() != 2 {
		return "", "", 0, fmt.Errorf("expected <folder|user> <name|sub>")
	}
	if daily < 0 {
		return "", "", 0, fmt.Errorf("--daily N required (cents; 0 disables)")
	}
	return fs.Arg(0), fs.Arg(1), daily, nil
}

func runBudgetSet(s *routd.DB, scope, target string, daily int, w io.Writer) error {
	switch scope {
	case "folder":
		if err := groups.SetFolderCap(s.Store, target, daily); err != nil {
			return err
		}
	case "user":
		if err := acl.SetUserCap(s.Store, target, daily); err != nil {
			return err
		}
	default:
		return fmt.Errorf("scope must be 'folder' or 'user', got %q", scope)
	}
	if daily == 0 {
		_, _ = fmt.Fprintf(w, "OK: cap removed for %s %s (uncapped)\n", scope, target)
	} else {
		_, _ = fmt.Fprintf(w, "OK: %s %s capped at %d cents/day\n", scope, target, daily)
	}
	return nil
}

func runBudgetShow(s *routd.DB, scope, target string, w io.Writer) error {
	var cap int
	var err error
	switch scope {
	case "folder":
		cap, err = groups.FolderCap(s.Store, target)
	case "user":
		cap, err = acl.UserCap(s.Store, target)
	default:
		return fmt.Errorf("scope must be 'folder' or 'user', got %q", scope)
	}
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "scope\t%s\n", scope)
	_, _ = fmt.Fprintf(tw, "target\t%s\n", target)
	_, _ = fmt.Fprintf(tw, "cap\t%s\n", formatCap(cap))
	_, _ = fmt.Fprintf(tw, "spend\tmetered by the model gateway — see the dashboard usage page\n")
	return tw.Flush()
}

func formatCap(cents int) string {
	if cents == 0 {
		return "uncapped"
	}
	return fmt.Sprintf("%d cents/day", cents)
}
