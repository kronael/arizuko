package routd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/githubapp"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/retry"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

// turnMCP is the per-turn binding the in-process fns close over: the
// turn_context routd stores, narrowed to what the MCP fns read.
type turnMCP struct {
	attempt  string
	folder   string
	topic    string
	chatJID  string
	turnID   string
	trigger  string
	elevated bool // operator /root turn: the socket authorizes every call
	returnTo string
}

// putAgentMessage is the one write by which an agent turn starts another turn:
// `send` to a group and `inject_message`. The row is one hop further from a
// person than the turn's furthest input, read from the turn's saved input so a
// retry or a restart counts the same; a row that reaches messages.MaxHops is
// refused (BUGS L807). The one exception is an answer to the folder whose send
// started the turn.
func (s *Server) putAgentMessage(t turnMCP, m core.Message) error {
	hops := 0
	if t.turnID != "" {
		tc, ok := turns.TurnContextOf(s.db.Store, t.turnID)
		if !ok {
			return fmt.Errorf("no turn context for turn %q", t.turnID)
		}
		inputs, err := turns.DeferredMessages(context.Background(), s.db.Store, tc.InputKeys)
		if err != nil {
			return err
		}
		for _, in := range inputs {
			hops = max(hops, in.Hops)
		}
	}
	// only PostGroupReply writes a row at the limit with no origin
	answer := m.Hops == messages.MaxHops && m.ForwardedFrom == "" && m.ChatJID == t.returnTo
	if !answer || hops >= messages.MaxHops {
		m.Hops = hops + 1
		if m.Hops >= messages.MaxHops {
			return fmt.Errorf("refused: a turn started from this one would be %d agent hops from a person, and the limit is %d; answer with send to the platform chat that the request names", m.Hops, messages.MaxHops)
		}
	}
	if err := s.db.PutMessage(m); err != nil {
		return err
	}
	s.loop.Enqueue(m.ChatJID)
	return nil
}

// buildRoutdFns wires the write-side agent tools to routd's turn.Channels;
// execution-plane tools stay nil and ipc.ServeMCP registers only the non-nil.
func (s *Server) buildRoutdFns(t turnMCP) ipc.RoutdFns {
	requireTurn := func(turnID string) error {
		if turnID != t.turnID {
			return fmt.Errorf("turn_id does not match this socket")
		}
		if t.attempt != "" {
			tc, ok := turns.TurnContextOf(s.db.Store, turnID)
			if !ok || tc.AttemptID != t.attempt || turn.CallbackClosed(tc) {
				return fmt.Errorf("turn attempt is closed")
			}
		}
		return nil
	}
	return ipc.RoutdFns{
		AcceptURLBase:        s.webHost,
		WebHost:              s.webHost,
		HostingDomain:        s.hostingDomain,
		VhostAliases:         s.vhostAliases,
		EngagementTTL:        s.engagementT,
		GroupsDir:            s.groupsDir,
		Audit:                s.audit,
		FetchPlatformHistory: s.fetchPlatformHistory,
		SendMessage: func(jid, text, msgID, title string) (string, string, error) {
			return s.mcpDeliver(t.turnID, t.folder, jid, text, "", msgID, title, false)
		},
		QueueIssueNotice: s.db.QueueIssueNotice,
		SendReply: func(jid, text, replyTo, msgID, title string) (string, string, error) {
			return s.mcpDeliver(t.turnID, t.folder, jid, text, replyTo, msgID, title, true)
		},
		SendDocument: func(jid, path, filename, caption, replyTo, _, msgID, title string) (string, string, error) {
			return s.mcpAppendDoc(t.turnID, t.folder, jid, path, filename, caption, replyTo, "", msgID, title)
		},
		SendAlbum: func(jid string, items []chanlib.AlbumItem, replyTo, msgID, title string) ([]string, string, error) {
			return s.mcpAppendAlbum(t.turnID, t.folder, jid, items, replyTo, msgID, title)
		},
		SendVoice: func(jid, text, voice, folder, _, title string) (string, string, error) {
			return s.mcpSendVoice(t.turnID, jid, text, voice, folder, "", title)
		},
		Like: func(jid, target, reaction string) error {
			return s.socialTool(t, "message.like", jid, target, reactionParams(reaction),
				func(ch turn.Channel) error { return ch.Like(context.Background(), jid, target, reaction) })
		},
		Dislike: func(jid, target string) error {
			return s.socialTool(t, "message.dislike", jid, target, nil,
				func(ch turn.Channel) error { return ch.Dislike(context.Background(), jid, target) })
		},
		Delete: func(jid, target string) error {
			return s.socialTool(t, "message.delete", jid, target, nil,
				func(ch turn.Channel) error {
					return ch.Delete(context.Background(), jid, target, s.threadOf(jid, target))
				})
		},
		Edit: func(jid, target, content string) error {
			return s.socialTool(t, "message.edit", jid, target, nil,
				func(ch turn.Channel) error {
					return ch.Edit(context.Background(), jid, target, content, s.threadOf(jid, target))
				})
		},
		Pin: func(jid, target string) error {
			return s.socialTool(t, "message.pin", jid, target, nil,
				func(ch turn.Channel) error { return ch.Pin(context.Background(), jid, target) })
		},
		Unpin: func(jid, target string, all bool) error {
			return s.socialTool(t, "message.unpin", jid, target, unpinParams(all),
				func(ch turn.Channel) error { return ch.Unpin(context.Background(), jid, target, all) })
		},
		Post: func(jid, content string, media []string) (string, error) {
			return s.turnEngine().SendOutbound(t.folder, func() (string, error) {
				return turn.SendOn(s.channels, "", jid, func(ch turn.Channel) (string, error) {
					return ch.Post(context.Background(), jid, content, media)
				})
			})
		},
		Forward: func(src, target, comment string) (string, error) {
			return s.turnEngine().SendOutbound(t.folder, func() (string, error) {
				ch, err := turn.ChannelOf(s.channels, target)
				if err != nil {
					return "", err
				}
				return ch.Forward(context.Background(), src, target, comment)
			})
		},
		Quote: func(jid, src, comment string) (string, error) {
			return s.turnEngine().SendOutbound(t.folder, func() (string, error) {
				ch, err := turn.ChannelOf(s.channels, jid)
				if err != nil {
					return "", err
				}
				return ch.Quote(context.Background(), jid, src, comment)
			})
		},
		PaneSetPrompts: func(jid string, p []core.PanePrompt) error {
			ch, err := turn.ChannelOf(s.channels, jid)
			if err != nil {
				return err
			}
			return ch.SetSuggestions(context.Background(), jid, p)
		},
		PaneSetTitle: func(jid, title string) error {
			ch, err := turn.ChannelOf(s.channels, jid)
			if err != nil {
				return err
			}
			return ch.SetName(context.Background(), jid, title)
		},
		ClearSession: func(folder string) { _ = chats.DeleteSession(s.db.Store, folder, t.topic) },
		ForkTopic: func(folder, parent, child string, force bool) error {
			childUUID := core.NewSessionID()
			if err := chats.ForkTopic(s.db.Store, folder, parent, child, childUUID, force); err != nil {
				return err
			}
			// The child gets the parent's tail — the transcript, else its ambient
			// window. loop is nil in pure REST tests.
			if s.loop != nil {
				s.loop.inheritParentSession(folder, parent, child, childUUID)
			}
			return nil
		},
		SetGroupOpen: func(folder string, open bool) error { return groups.SetGroupOpen(s.db.Store, folder, open) },
		SetGroupObserveWindow: func(folder string, msgs, chars int) error {
			return groups.SetGroupObserveWindow(s.db.Store, folder, msgs, chars)
		},
		GroupObserveWindow: func(folder string) (int, int, error) { return groups.GroupObserveWindow(s.db.Store, folder) },
		AddGroupWatcher:    func(observer, source string) error { return groups.AddGroupWatcher(s.db.Store, observer, source) },
		RemoveGroupWatcher: func(observer, source string) error { return groups.RemoveGroupWatcher(s.db.Store, observer, source) },
		InjectMessage: func(jid, content, senderName string) (string, error) {
			// The sender is the turn's attested one, never an agent argument: it
			// authorizes /approve and the other chat commands (BUGS L431).
			sender := t.trigger
			if sender == "" {
				sender = "system"
			}
			id := "in-" + randHex(8)
			err := s.putAgentMessage(t, core.Message{
				ID: id, ChatJID: jid, Sender: sender, Name: senderName,
				Content: content, Timestamp: time.Now().UTC(), Verb: "message",
			})
			return id, err
		},
		SubmitTurn: func(folder string, result ipc.TurnResult) (ipc.TurnAck, error) {
			if err := requireTurn(result.TurnID); err != nil {
				return ipc.TurnAck{}, err
			}
			return s.mcpSubmitTurnAttempt(result, t.attempt)
		},
		SubmitStatus: func(_ string, status ipc.TurnStatus) (ipc.TurnStatusAck, error) {
			if err := requireTurn(status.TurnID); err != nil {
				return ipc.TurnStatusAck{}, err
			}
			return s.submitStatus(status)
		},
		CreateInvite: func(targetGlob, chatJID string, maxUses int, expiresAt *time.Time) (ipc.InviteInfo, error) {
			oc := s.onbodClient()
			if oc == nil {
				return ipc.InviteInfo{}, fmt.Errorf("invites unavailable: onbod not wired (ONBOD_URL unset)")
			}
			if _, err := auth.CheckGrant(s.db.Store, turnGranter(t), auth.Ask{}, auth.Mutation{Row: acl.InviteGrantRow(targetGlob)}); err != nil {
				return ipc.InviteInfo{}, err
			}
			issuedBySub := "agent:" + t.folder
			if t.elevated {
				issuedBySub = t.trigger
			}
			// A waiting chat belongs to no folder yet, so no folder's grant covers it.
			if chatJID != "" && !t.elevated {
				return ipc.InviteInfo{}, fmt.Errorf("an invite to a waiting chat needs a /root turn")
			}
			if chatJID != "" {
				return oc.InviteOnboarding(chatJID, targetGlob, issuedBySub, expiresAt)
			}
			return oc.CreateInvite(targetGlob, issuedBySub, maxUses, expiresAt)
		},
		ListInvites: func(issuedBy string) ([]ipc.InviteInfo, error) {
			oc := s.onbodClient()
			if oc == nil {
				return nil, fmt.Errorf("invites unavailable: onbod not wired (ONBOD_URL unset)")
			}
			// An elevated turn mints under the person, and holds every grant:
			// it reads the whole list.
			if t.elevated {
				issuedBy = ""
			}
			return oc.ListInvites(issuedBy)
		},
		RevokeInvite: func(ref string) error {
			oc := s.onbodClient()
			if oc == nil {
				return fmt.Errorf("invites unavailable: onbod not wired (ONBOD_URL unset)")
			}
			// onbod's DELETE is ref-only, so confirm the ref is among THIS
			// folder's invites: an agent must not revoke another folder's. An
			// elevated turn revokes any.
			if t.elevated {
				return oc.RevokeInviteByRef(ref)
			}
			owned, err := oc.ListInvites("agent:" + t.folder)
			if err != nil {
				return err
			}
			found := false
			for _, inv := range owned {
				if inv.Ref == ref {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("invite not found or not owned by this folder")
			}
			return oc.RevokeInviteByRef(ref)
		},
	}
}

// onbodClient reaches the onbod federation handle; nil → onbod not wired.
func (s *Server) onbodClient() OnbodClient {
	if s.loop == nil {
		return nil
	}
	return s.loop.onbod
}

func groupRouteMatch(jid string) string {
	return "platform=" + core.JidPlatform(jid) + " room=" + core.JidRoom(jid)
}

// registerGroup creates the group when the folder is new (container.CreateGroup:
// the row, its default tasks and its directory) and adds a default route for
// the platform and room of the jid. Registering a folder that exists adds the
// route only: a registration carries no container_config, so creating over the
// row would wipe the operator's Mounts (BUGS L656). A failed route insert
// deletes the row, tasks and member edge this call wrote, never anything under the folder.
func (s *Server) registerGroup(jid string, g core.Group) error {
	cfg := &core.Config{GroupsDir: s.groupsDir, WebDir: s.webDir}
	created, err := container.CreateGroup(context.Background(), s.db.Store, cfg, g, "")
	if err != nil {
		return err
	}
	match := groupRouteMatch(jid)
	if _, err := routes.PutRouteRow(s.db.Store, core.Route{Seq: 0, Match: match, Target: g.Folder}); err != nil {
		if created {
			// A rollback that ALSO fails leaves the orphan this rollback exists
			// to prevent, and the next register sees the folder as existing; the
			// caller gets both facts (BUGS L343).
			if rerr := groups.DeleteCreatedGroup(s.db.Store, g.Folder); rerr != nil {
				return fmt.Errorf("add route for %s: %w; the group row is still there: %w",
					g.Folder, err, rerr)
			}
		}
		return fmt.Errorf("add route for %s: %w", g.Folder, err)
	}
	return nil
}

// mcpDeliver is the in-process reply/send: it ONLY delivers. The ipc tool
// layer's recordOutbound persists the row, threads and bumps engagement, so
// this must NOT, or the row double-persists. turn.ReturnTarget redirects a delegated
// turn to the origin; threaded marks the REPLY verb. It returns the thread root
// because the ipc layer writes the row and cannot see it — without it an MCP
// reply that rooted a thread recorded no thread (BUGS L166).
func (s *Server) mcpDeliver(turnID, folder, jid, text, replyTo, msgID, title string, threaded bool) (string, string, error) {
	if s.channels == nil {
		return "", "", nil
	}
	topic, threadRoot := "", ""
	if tc, ok := turns.TurnContextOf(s.db.Store, turnID); threaded && ok {
		place, err := turn.PlaceDelivery(s.db.Store, tc, jid, "", true)
		if err != nil {
			return "", "", err
		}
		jid, topic, threadRoot = place.JID, place.ThreadID, place.ThreadRoot
		if err := s.refuseForeignRename(tc, jid, topic, replyTo, title); err != nil {
			return "", "", err
		}
		// A turn on the channel root that quotes a message of a platform thread
		// answers inside that thread.
		if tc.Topic == "" && replyTo != "" && replyTo != tc.TriggerMsgID && (jid == tc.ChatJID || jid == turn.ReturnTarget(tc, tc.ChatJID)) {
			if quoted := s.db.TopicByID(jid, replyTo); quoted != "" && !strings.HasPrefix(quoted, "#") {
				topic, threadRoot = quoted, ""
			}
		}
		if jid != tc.ChatJID && jid != turn.ReturnTarget(tc, tc.ChatJID) && replyTo != "" {
			topic = s.db.TopicByID(jid, replyTo)
			if topic == "" {
				on, err := chats.ChatThreadReplies(s.db.Store, jid)
				if err != nil {
					return "", "", fmt.Errorf("%w: chat thread preference could not be read: %v", chanlib.ErrPermanent, err)
				}
				if on {
					threadRoot = strings.TrimPrefix(replyTo, jid+"/")
				}
			}
		}
	}
	pid, err := s.turnEngine().SendOutbound(folder, func() (string, error) {
		return turn.SendText(s.channels, jid, text, replyTo, topic, threadRoot, msgID, title)
	})
	if err != nil {
		slog.Warn("mcp deliver failed", "turn_id", turnID, "jid", jid, "err", err)
	}
	if topic != "" {
		return pid, topic, err
	}
	return pid, threadRoot, err
}

// refuseForeignRename refuses a title on a delivery that lands in the turn's own
// thread while it quotes a message not known to be in it: the title would rename
// that thread.
func (s *Server) refuseForeignRename(tc turns.TurnContext, jid, topic, replyTo, title string) error {
	if tc.Topic == "" || topic != tc.Topic || strings.TrimSpace(title) == "" || replyTo == "" {
		return nil
	}
	bare := func(id string) string { return strings.TrimPrefix(id, jid+"/") }
	quoted := bare(core.PlatformMsgID(replyTo))
	if quoted == "" || quoted == topic {
		return nil
	}
	if m, found := messages.MessageByID(s.db.Store, jid, replyTo); found && (bare(m.PlatformID) == topic || bare(m.Topic) == topic) {
		return nil
	}
	return fmt.Errorf("%w: reply lands in bound thread %s and title would rename it; drop title to reply there",
		chanlib.ErrPermanent, topic)
}

// mcpAppendDoc is the in-process send_file: deliver-only (recordOutbound
// persists the row, keyed on the platform id so a later human reply
// re-promotes). An empty threadID falls back to the turn's topic.
func (s *Server) mcpAppendDoc(turnID, folder, jid, path, name, caption, replyTo, threadID, msgID, title string) (string, string, error) {
	if s.channels == nil {
		return "", "", nil
	}
	place, err := s.placeFile(turnID, jid, threadID, replyTo, title)
	if err != nil {
		return "", "", err
	}
	pid, err := s.turnEngine().SendOutbound(folder, func() (string, error) {
		return turn.SendOn(s.channels, "", place.JID, func(ch turn.Channel) (string, error) {
			return ch.SendFile(place.JID, path, name, caption, replyTo, place.ThreadID, msgID, place.ThreadRoot, title)
		})
	})
	if err != nil {
		slog.Warn("mcp deliver document failed", "turn_id", turnID, "jid", jid, "err", err)
	}
	return pid, place.Topic(), err
}

func (s *Server) placeFile(turnID, jid, threadID, replyTo, title string) (turn.DeliveryPlace, error) {
	place := turn.DeliveryPlace{JID: jid, ThreadID: threadID}
	if tc, ok := turns.TurnContextOf(s.db.Store, turnID); ok {
		var err error
		place, err = turn.PlaceDelivery(s.db.Store, tc, jid, threadID, true)
		if err != nil {
			return place, err
		}
		if err := s.refuseForeignRename(tc, place.JID, place.ThreadID, replyTo, title); err != nil {
			return place, err
		}
	}
	return place, ipc.CheckPlatform(place.JID)
}

func (s *Server) mcpAppendAlbum(turnID, folder, jid string, items []chanlib.AlbumItem, replyTo, msgID, title string) ([]string, string, error) {
	if s.channels == nil {
		return nil, "", nil
	}
	place, err := s.placeFile(turnID, jid, "", replyTo, title)
	if err != nil {
		return nil, "", err
	}
	var ids []string
	_, err = s.turnEngine().SendOutbound(folder, func() (string, error) {
		return turn.SendOn(s.channels, "", place.JID, func(ch turn.Channel) (string, error) {
			var err error
			ids, err = ch.SendAlbum(place.JID, items, replyTo, place.ThreadID, msgID, place.ThreadRoot, title)
			return "", err
		})
	})
	if err != nil {
		slog.Warn("mcp deliver album failed", "turn_id", turnID, "jid", jid, "err", err)
	}
	return ids, place.Topic(), err
}

// mcpSendVoice is the in-process send_voice: synthesize via TTS (tts.go) and
// deliver as a voice note. Deliver-only, and a delegated turn is redirected to
// its origin, as in mcpDeliver.
func (s *Server) mcpSendVoice(turnID, jid, text, voice, folder, threadID, title string) (string, string, error) {
	place := turn.DeliveryPlace{JID: jid, ThreadID: threadID}
	if tc, ok := turns.TurnContextOf(s.db.Store, turnID); ok {
		var err error
		place, err = turn.PlaceDelivery(s.db.Store, tc, jid, threadID, false)
		if err != nil {
			return "", "", err
		}
	}
	if err := ipc.CheckPlatform(place.JID); err != nil {
		return "", "", err
	}
	pid, err := s.turnEngine().SendOutbound(folder, func() (string, error) {
		return s.sendVoice(place.JID, text, voice, folder, place.ThreadID, place.ThreadRoot, title)
	})
	if err != nil {
		slog.Warn("mcp send voice failed", "turn_id", turnID, "jid", jid, "err", err)
	}
	return pid, place.Topic(), err
}

func (s *Server) mcpSubmitTurnAttempt(t ipc.TurnResult, attempt string) (ipc.TurnAck, error) {
	req := apiv1.TurnResult{
		TurnID: t.TurnID, SessionID: t.SessionID, Status: t.Status,
		Error: t.Error, TimedOut: t.TimedOut, Checkpoint: t.Checkpoint, ProviderFailure: t.ProviderFailure,
		Harness: t.Harness, Models: t.Models, Command: t.Command,
	}
	return s.recordTurnResultAttempt(t.TurnID, attempt, req)
}

// submitStatus hands a mid-turn declaration to the progress renderer
// without ending the turn. Serialized per turn_id like the other turn writes;
// a closed turn is a no-op.
func (s *Server) submitStatus(status ipc.TurnStatus) (ipc.TurnStatusAck, error) {
	unlock := turn.Lock(status.TurnID)
	defer unlock()
	tc, ok := turns.TurnContextOf(s.db.Store, status.TurnID)
	if !ok {
		return ipc.TurnStatusAck{}, fmt.Errorf("no turn context for turn_id")
	}
	if turn.CallbackClosed(tc) || !schema.IsActiveTurnState(tc.State) {
		return ipc.TurnStatusAck{}, nil
	}
	if status.SessionID != "" {
		var err error
		if core.IsIsolatedSender(tc.Trigger) {
			err = turns.SetTurnSessionID(s.db.Store, tc.TurnID, status.SessionID)
		} else {
			err = chats.SetSession(s.db.Store, tc.Folder, tc.Topic, status.SessionID)
		}
		if err != nil {
			return ipc.TurnStatusAck{}, err
		}
	}
	return s.turnEngine().SubmitProgress(s.channels, tc, status)
}

// fetchPlatformHistory backs the fetch_history MCP tool: proxy to the owning
// adapter, else source:"cache"/"cache-only" from the local DB. The rows are
// rendered, never stored: `messages` is the inbound log the worker
// dispatches from, and a platform row there is a user message with no bot flag
// — sloth fed 630 of its own posts back to its agent as <observed>.
func (s *Server) fetchPlatformHistory(jid string, before time.Time, limit int) (ipc.PlatformHistory, error) {
	fallback := func(source string) (ipc.PlatformHistory, error) {
		msgs, err := s.db.MessagesBefore(jid, beforeStr(before), limit)
		if err != nil {
			return ipc.PlatformHistory{}, err
		}
		return ipc.PlatformHistory{Source: source, Messages: msgs}, nil
	}
	if s.channels == nil {
		return fallback("cache-only")
	}
	ch, err := turn.ChannelOf(s.channels, jid)
	var raw []byte
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		raw, err = ch.FetchHistory(ctx, jid, before, limit)
		cancel()
	}
	if err != nil {
		slog.Warn("fetch_history: adapter failed, falling back to cache", "jid", jid, "err", err)
		return fallback("cache")
	}
	var resp chanlib.HistoryResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fallback("cache")
	}
	out := ipc.PlatformHistory{Source: resp.Source, Cap: resp.Cap}
	for _, m := range resp.Messages {
		out.Messages = append(out.Messages, core.Message{
			ID: m.ID, ChatJID: m.ChatJID, Sender: m.Sender, Name: m.SenderName, Content: m.Content,
			Timestamp: time.Unix(m.Timestamp, 0).UTC(), ReplyToID: m.ReplyTo,
		})
	}
	return out, nil
}

// beforeStr renders an ipc time bound as the stored-timestamp string routd's
// read methods expect; a zero time is the empty string (no bound → now).
func beforeStr(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return core.TS(t)
}

// followsTopic reports whether a delivery into topic opens its window: the
// delivery started the thread, folder already holds it, or no person started it.
func (s *Server) followsTopic(tc turns.TurnContext, jid, topic, folder string) bool {
	if jid == tc.ChatJID && tc.Topic == "" && topic == turn.TriggerThread(tc) {
		return true
	}
	if held, ok := s.db.Engaged(jid, topic); ok && held == folder {
		return true
	}
	starter, ok := messages.ThreadStarter(s.db.Store, jid, topic)
	return !ok || starter.BotMsg
}

func isSilentScheduledTurn(st *store.Store, t turnMCP) bool {
	if !core.IsScheduledSender(t.trigger) {
		return false
	}
	tc, _ := turns.TurnContextOf(st, t.turnID)
	task, ok := tasks.GetTask(st, turn.ScheduledTask(tc))
	return ok && tasks.CompactionLens(task.Prompt) != ""
}

// buildStoreFns wires the read/manage agent tools to routd.DB. Read tools whose
// state lives elsewhere federate over HTTP (identity → authd, session_log →
// runed); graceful-absent → empty.
func (s *Server) buildStoreFns(t turnMCP) ipc.StoreFns {
	return ipc.StoreFns{
		SilentTurn: isSilentScheduledTurn(s.db.Store, t),
		// An elevated /root turn is the operator acting directly — holding their
		// own call for their own approval is a deadlock (template/web/pub/arizuko/reference/grants.html).
		CheckHold: s.holdGate(t),
		// The task write tools live on the scheduled_tasks resreg seam (resreg/README.md).
		ListTasks: func(folder string, isRoot bool) []core.Task { return tasks.ListTasks(s.db.Store, folder, isRoot) },
		GetTask:   func(id string) (core.Task, bool) { return tasks.GetTask(s.db.Store, id) },
		TaskRunLogs: func(taskID string, limit int) []tasks.TaskRunLog {
			return tasks.ReadTaskRunLogs(s.db.Store, taskID, limit)
		},
		GetSession:        func(folder, topic string) (string, bool) { return chats.GetSession(s.db.Store, folder, topic) },
		RecentSessions:    s.recentSessions,
		GetIdentityForSub: s.resolveIdentity,
		// The route CRUD tools live on the routes resreg seam. The read is
		// scoped and propagates the error: unscoped let inspect see other
		// groups' routes and hid a DB error as an empty list (BUGS A3).
		ListRoutes: func(folder string, isRoot bool) ([]core.Route, error) {
			return routes.ListRoutes(s.db.Store, folder, isRoot)
		},
		DefaultFolderForJID: func(jid string) string { return routes.DefaultFolderForJID(s.db.Store, jid) },
		RouteTokenTarget:    s.db.RouteTokenTarget,
		JIDRoutedToFolder: func(jid, folder string) bool {
			if folder == t.folder && jid != "" && jid == turn.DiscordThreadJID(t.chatJID, t.topic) {
				jid = t.chatJID
			}
			if t.chatJID != "" && jid == t.chatJID && folder == t.folder {
				return true
			}
			return s.db.JIDRoutableToFolder(jid, folder)
		},
		JIDRoutableToFolder: func(jid, folder string) bool {
			// An @name runs a turn in a group that no route of the chat names. It
			// answers the chat that called it, inside one world only.
			if jid != "" && jid == t.chatJID && folder == t.folder && turn.SameWorld(folder, routes.DefaultFolderForJID(s.db.Store, jid)) {
				return true
			}
			return s.db.JIDRoutableToFolder(jid, folder)
		},
		MessagesBefore: func(jid string, before time.Time, limit int) ([]core.Message, error) {
			return s.db.MessagesBefore(jid, beforeStr(before), limit)
		},
		MessagesByThread: func(jid, topic string, before time.Time, limit int) ([]core.Message, error) {
			return s.db.MessagesByThread(jid, topic, beforeStr(before), limit)
		},
		FindMessages: s.db.FindMessages,
		ErroredChats: func(folder string, isRoot bool) []ipc.ErroredChat {
			rows, err := s.db.ErroredChats(folder, isRoot)
			if err != nil {
				return nil
			}
			return rows
		},
		PutMessage: func(m core.Message) error { return s.putAgentMessage(t, m) },
		PutOutbound: func(m core.Message, status string) error {
			return feeds.PutOutbound(context.Background(), s.db.Store, m, status)
		},
		PutOutboundFailure: func(m core.Message, failure retry.Failure) (retry.Decision, error) {
			return feeds.PutOutboundFailure(context.Background(), s.db.Store, m, failure)
		},
		GetLastReplyID: func(jid, topic string) string { return chats.LastReplyID(s.db.Store, jid, topic) },
		SetLastReply: func(jid, topic, replyID, folder string) error {
			return chats.SetLastReply(s.db.Store, jid, topic, replyID, folder)
		},
		SetEngagement: func(jid, topic, folder string, until time.Time) error {
			if err := chats.BumpEngagement(s.db.Store, jid, topic, folder, until); err != nil {
				return err
			}
			if topic != "" || !until.IsZero() {
				return nil
			}
			return chats.DisengageThreads(context.Background(), s.db.Store, jid, folder)
		},
		BumpEngagement: func(jid, topic, folder string, until time.Time) error {
			tc, _ := turns.TurnContextOf(s.db.Store, t.turnID)
			// a topic that is the chat's own jid is the whole chat, so a
			// top-level delivery lands in it
			if topic == "" && tc.Topic == jid {
				topic = jid
			}
			if topic != "" && !s.followsTopic(tc, jid, topic, folder) {
				return nil
			}
			return chats.RenewEngagement(s.db.Store, chats.EngagementTurn{
				TurnID: t.turnID, StartedAt: tc.StartedAt, Trigger: tc.Trigger, ChatJID: tc.ChatJID, Topic: tc.Topic,
			}, jid, topic, folder, until)
		},
		EngagedFolder:        func(jid, topic string) string { f, _ := s.db.Engaged(jid, topic); return f },
		CurrentTriggerSender: t.trigger,
		Elevated:             t.elevated,
		CurrentTopic:         t.topic,
		CurrentReturnTo:      t.returnTo,
		CurrentTurnID:        t.turnID,
		// ResolveConnectorSecrets narrows to the connector's declared secrets=
		// list, so CallConnectorTool both injects them AND scrubs their values
		// from the result (a nil resolver leaves it unscrubbed).
		Connectors: s.connectors,
		ExtTools:   s.extTools,
		// The trigger sender resolves the triggering user's BYOA secrets, not
		// folder scope only.
		ResolveConnectorSecrets: func(folder, tool string, required []string) (map[string]string, error) {
			derived, err := s.derivedConnectorSecrets(t, required)
			if err != nil {
				return nil, err
			}
			required = userConnectorSecrets(required)
			callerSub := turnCallerSub(t.trigger)
			res, scopes, err := s.db.ConnectorSecrets(folder, callerSub, required)
			// secret.read audit row (SECURITY.md): one per resolved key — THAT a
			// broker secret was read, never the value. A log failure must not fail
			// the tool call.
			status := "ok"
			if err != nil {
				status = "err"
			}
			st := s.db.Store
			for _, k := range required {
				scope := scopes[k]
				if scope == "" {
					scope = secrets.ScopeMissing
				}
				if lerr := secrets.LogSecretUse(st, secrets.SecretUseRow{
					SpawnID: t.turnID, CallerSub: callerSub, Folder: folder,
					Tool: tool, Key: k, Scope: string(scope), Status: status,
				}); lerr != nil {
					slog.Warn("secret.read audit write failed", "key", k, "err", lerr)
				}
			}
			if err != nil {
				return nil, err
			}
			for key, value := range derived {
				res[key] = value
			}
			return res, err
		},
		// The reactive half of SECURITY.md: called at most once, only on a 401.
		// No secret.read row — see RefreshConnectorSecrets.
		RefreshConnectorSecrets: func(folder, _ string, required []string) (map[string]string, error) {
			derived, err := s.derivedConnectorSecrets(t, required)
			if err != nil {
				return nil, err
			}
			res, err := s.db.RefreshConnectorSecrets(folder, turnCallerSub(t.trigger), userConnectorSecrets(required))
			if err != nil {
				return nil, err
			}
			for key, value := range derived {
				res[key] = value
			}
			return res, err
		},
		// Authorize is the per-call row-ACL check (magnitude + containment in
		// one); elevated turns allow-all (turnAuthorize). The hand-authored gates
		// pass the ACTUAL target as the scope so a delegated row scoped to a
		// subtree bounds containment.
		Authorize: s.turnAuthorize(t),
		// Visible is the tools/list view: a tool shows iff the turn holds it
		// (turnVisible).
		Visible: s.turnVisible(t),
		// audit/README.md: every hand-authored mutation and authz denial lands
		// one audit_log row in routd.db, carrying the turn this socket serves;
		// left nil, the agent MCP surface was the one path /dash/audit/ could
		// not see (BUGS F70).
		LogIPCAudit: func(folder, sub, tool, params, outcome string) error {
			return s.db.LogIPCAudit(t.turnID, folder, sub, tool, params, outcome)
		},
	}
}

func newGitHubApp() (*githubapp.Client, error) {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GITHUB_APP_PRIVATE_KEY"))
	if err != nil {
		return nil, fmt.Errorf("invalid base64 github app private key")
	}
	return githubapp.New(os.Getenv("GITHUB_APP_ID"), string(key),
		core.EnvOr("GITHUB_API_URL", "https://api.github.com"), nil)
}

func userConnectorSecrets(required []string) []string {
	return slices.DeleteFunc(slices.Clone(required), func(key string) bool {
		return key == ipc.GitHubInstallationToken
	})
}

func (s *Server) derivedConnectorSecrets(t turnMCP, required []string) (map[string]string, error) {
	if !slices.Contains(required, ipc.GitHubInstallationToken) {
		return nil, nil
	}
	j, ok := chanlib.ParseGitHubJID(t.chatJID)
	if !ok || j.Repo == "" {
		return nil, fmt.Errorf("derived github credential requires a turn repository")
	}
	sources, err := ingress.ListGitHubSources(s.db.Store, "")
	if err != nil {
		return nil, err
	}
	kind, err := githubapp.ResolveSource(sources, j.Owner, j.Repo)
	if (err != nil || kind != ingress.GitHubSourceApp) && s.githubApp != nil {
		s.githubApp.Invalidate(j.Owner, j.Repo)
	}
	if err != nil {
		return nil, err
	}
	if kind != ingress.GitHubSourceApp {
		return nil, fmt.Errorf("turn repository does not use a github app source")
	}
	if s.githubAppErr != nil {
		return nil, s.githubAppErr
	}
	token, err := s.githubApp.Token(context.Background(), j.Owner, j.Repo)
	if err != nil {
		return nil, err
	}
	return map[string]string{ipc.GitHubInstallationToken: token}, nil
}

// ServeTurnMCP binds the per-turn agent MCP socket in-process; expectedUID
// gates peers. No grant bundle is computed (5/33-paths-roles): authz is auth.Authorize on
// the acl rows, visibility auth.EffectiveActions over the same rows; both
// elevate under /root.
func (s *Server) ServeTurnMCP(t turnMCP, ipcDir string) (func(), error) {
	authorize := s.turnAuthorize(t)
	callerID := turnIdentity(t.folder, t.elevated)
	// routd binds the socket BEFORE runed spawns the container, and ServeMCP
	// never mkdirs, so the turn's ipc dir is created here.
	if err := os.MkdirAll(ipcDir, 0o755); err != nil {
		return nil, err
	}
	sockPath := groupfolder.IpcSocket(ipcDir)
	expectedUID := 1000
	if uid := os.Getuid(); uid > 0 && uid != 1000 {
		expectedUID = uid
	}
	// callerSub is the socket's own principal, folder:<path> — the audit actor
	// and the resreg Caller; its non-emptiness switches ipc's row-based authz
	// on. It is NOT an authorization input: the gate's principals come from
	// turnAuthorize (route + attested sender).
	callerSub := acl.FolderPrincipal(t.folder)
	storeFns := s.buildStoreFns(t)
	visible := storeFns.Visible
	// resreg/README.md: one postBuild seam per resreg-mounted resource; ServeMCP
	// applies them all.
	webRoutes := s.webRoutesPostBuild(t.folder, callerSub, authorize, visible)
	networkRules := s.networkRulesPostBuild(t.folder, callerSub, authorize, visible)
	scheduledTasks := s.scheduledTasksPostBuild(t.folder, callerSub, authorize, visible, callerID)
	routes := s.routesPostBuild(t.folder, callerSub, authorize, visible)
	acl := s.aclPostBuild(t.folder, callerSub, authorize, visible, t)
	routeTokens := s.routeTokensPostBuild(t.folder, callerSub, authorize, visible)
	githubSources := s.githubSourcesPostBuild(t.folder, callerSub, authorize, visible)
	gdriveFiles := s.gdriveFilesPostBuild(t.folder, callerSub, authorize, visible)
	groups := s.groupsPostBuild(t.folder, callerSub, authorize, visible, callerID)
	membership := s.membershipPostBuild(t.folder, callerSub, visible, t)
	packages := s.installedPackagesPostBuild(t.folder, callerSub, authorize, visible)
	auditTools := s.auditPostBuild(t.folder, callerSub, authorize, visible)
	deadLetters := s.deadLettersPostBuild(t.folder, callerSub, authorize, visible)
	turnControl := s.turnControlPostBuild(t.folder, callerSub, authorize, visible)
	turnUsage := s.turnUsagePostBuild(t.folder, callerSub, authorize, visible)
	chats := s.chatsPostBuild(t.folder, callerSub, authorize, visible)
	return ipc.ServeMCP(sockPath, s.buildRoutdFns(t), storeFns, t.folder, callerID.IsRoot, expectedUID, callerSub, webRoutes, networkRules, scheduledTasks, routes, acl, routeTokens, githubSources, gdriveFiles, groups, membership, packages, auditTools, deadLetters, chats, turnControl, turnUsage)
}
