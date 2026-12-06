package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

func cmdNetwork(args []string) {
	instance, action := args[0], verb(args, "arizuko network [-i instance] <allow|deny|list> ...")

	mustInstanceDir(instance)
	s := mustOpen(schema.OwnerRoutd)
	defer func() { _ = s.Close() }()

	switch action {
	case "allow":
		args = need(args, 4, 4, "arizuko network [-i instance] allow <folder> <target>")
		folder, target := args[2], args[3]
		if err := groups.AddNetworkRule(s, folder, target, "cli"); err != nil {
			die("Failed: add rule: %v", err)
		}
		auditCLI(s, "network allow", []string{folder, target})
		fmt.Printf("rule added: folder=%q target=%q\n", folder, target)

	case "deny":
		args = need(args, 4, 4, "arizuko network [-i instance] deny <folder> <target>")
		folder, target := args[2], args[3]
		if err := groups.RemoveNetworkRule(s, folder, target); err != nil {
			die("Failed: rm rule: %v", err)
		}
		auditCLI(s, "network deny", []string{folder, target})
		fmt.Printf("rule removed: folder=%q target=%q\n", folder, target)

	case "list":
		var rules []groups.NetworkRule
		var err error
		args = need(args, 2, 3, "arizuko network [-i instance] list [folder]")
		if len(args) == 3 {
			rules, err = groups.ListNetworkRules(s, args[2])
		} else {
			rules, err = groups.AllNetworkRules(s)
		}
		if err != nil {
			die("Failed: list: %v", err)
		}
		if len(rules) == 0 {
			fmt.Println("no rules")
			return
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "FOLDER\tTARGET\tCREATED_AT\tCREATED_BY")
		for _, r := range rules {
			folderLabel := r.Folder
			if folderLabel == "" {
				folderLabel = "(root)"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
				folderLabel, r.Target, r.CreatedAt.Format("2006-01-02"), r.CreatedBy)
		}
		_ = tw.Flush()

	case "resolve":
		args = need(args, 3, 3, "arizuko network [-i instance] resolve <folder>")
		list, err := groups.ResolveAllowlist(s, args[2])
		if err != nil {
			die("Failed: resolve: %v", err)
		}
		for _, t := range list {
			fmt.Println(t)
		}

	default:
		die("unknown network action: %s", action)
	}
}
