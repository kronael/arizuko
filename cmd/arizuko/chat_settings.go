package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/schema"
)

func cmdChatThreadReplies(args []string) {
	args = need(args, 3, 4, "arizuko chat [-i instance] thread-replies <jid> [on|off|default]")
	mustInstanceDir(args[0])
	user := os.Getenv("USER")
	s := mustOpen(schema.OwnerRoutd).AsCLI(user)
	defer func() { _ = s.Close() }()
	if err := runChatThreadReplies(s, user, args[2:], os.Stdout); err != nil {
		die("Failed: %v", err)
	}
}

func runChatThreadReplies(s *store.Store, user string, args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 || args[0] == "" {
		return fmt.Errorf("expected <jid> [on|off|default]")
	}
	jid := args[0]
	if len(args) == 2 {
		var pref *bool
		switch args[1] {
		case "on":
			pref = new(true)
		case "off":
			pref = new(false)
		case "default":
		default:
			return fmt.Errorf("expected on|off|default")
		}
		var ws store.WriteSet
		if err := chats.SetChatThreadRepliesInto(s, &ws, jid, pref); err != nil {
			return err
		}
		_, record := audit.WriteFor(audit.Event{
			Category: audit.CategoryMutation, Action: "chats:update", Actor: "cli:" + user,
			ActorSub: user, Surface: audit.SurfaceCLI, Resource: "chats", Outcome: audit.OutcomeOK,
			ParamsSummary: map[string]any{"jid": jid, "thread_replies": pref},
		})
		if err := s.Apply(context.Background(), &ws, record); err != nil {
			return err
		}
	}
	on, err := chats.ChatThreadReplies(s, jid)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s thread replies: %t\n", jid, on)
	return err
}
