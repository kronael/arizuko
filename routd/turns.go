package routd

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/obs"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

// The turn's outbound lifecycle: explicit delivery tools and progress updates.

// deliverNudge is the one nudge text, shared by Stop hooks and turn submission.
const deliverNudge = "[deliver] You were addressed and delivered nothing. Call reply now (a like counts)."

func (s *Server) turnDelivered(tc turns.TurnContext) (bool, error) {
	target := turn.ReturnTarget(tc, tc.ChatJID)
	if messages.TurnHasBotReply(s.db.Store, target, tc.TurnID) {
		return true, nil
	}
	if tj := discordThreadJID(target, tc.Topic); tj != "" && messages.TurnHasBotReply(s.db.Store, tj, tc.TurnID) {
		return true, nil
	}
	return audit.HasSuccessfulTurnAction(context.Background(), s.db.Obj(), tc.TurnID, tc.Folder, tc.StartedAt,
		"message.like", "message.dislike", "message.edit", "message.delete", "message.pin", "message.unpin")
}

// discordThreadJID is the thread's own JID for a Discord turn whose topic is a
// thread id: discd places a thread under its parent channel's JID with the
// thread id as topic, while the agent replies to `discord:<guild>/<thread>`
// (discd/bot.go chatAndTopic). Empty for any other turn.
func discordThreadJID(jid, topic string) string {
	guild, _, ok := strings.Cut(jid, "/")
	if !ok || topic == "" || !strings.HasPrefix(guild, "discord:") {
		return ""
	}
	return guild + "/" + topic
}

// gateway is the model gateway's client, or nil when the instance is not
// metered. The Loop owns it because the mint brackets a dispatch; one
// declaration, so no surface decides differently whether this instance is
// metered.
func (s *Server) gateway() *modelGateway {
	if s.loop == nil {
		return nil
	}
	return s.loop.gateway
}

// recordTurnResultAttempt decides whether a successful submission may close the turn
// before recording it. A nudge holds the same turn open for one continuation.
func (s *Server) recordTurnResultAttempt(turnID, attempt string, req apiv1.TurnResult) (ipc.TurnAck, error) {
	unlock := turn.Lock(turnID)
	defer unlock()
	tc, ok := turns.TurnContextOf(s.db.Store, turnID)
	if !ok {
		return ipc.TurnAck{}, fmt.Errorf("no turn context for turn_id")
	}
	if turn.CallbackClosed(tc) || (attempt != "" && tc.AttemptID != attempt) {
		return ipc.TurnAck{}, fmt.Errorf("turn attempt is closed")
	}
	if req.ProviderFailure != nil {
		if req.Status != "error" {
			return ipc.TurnAck{}, fmt.Errorf("provider failure requires an error result")
		}
		reset, _ := time.Parse(time.RFC3339Nano, req.ProviderFailure.ResetAt)
		if s.loop == nil {
			return ipc.TurnAck{}, fmt.Errorf("turn controller unavailable")
		}
		if err := s.loop.q.Refuse(tc, req.ProviderFailure.Reason, reset); err != nil {
			return ipc.TurnAck{}, err
		}
		s.loop.q.PauseProgress(turn.ReturnTarget(tc, tc.ChatJID), tc.Topic)
		if err := s.loop.q.PublishOwedStatusLocked(tc); err != nil {
			return ipc.TurnAck{}, err
		}
		return ipc.TurnAck{OK: true}, nil
	}
	if s.db.TurnResultRecorded(tc.Folder, turnID) {
		return ipc.TurnAck{OK: true}, nil
	}
	var delivered bool
	continuing := s.loop != nil && (req.TimedOut || req.Checkpoint && req.Status == "success")
	if req.Status == "success" && !continuing {
		var err error
		delivered, err = s.turnDelivered(tc)
		if err != nil {
			return ipc.TurnAck{}, err
		}
	}
	end := turn.EndDone
	if req.Status == "error" && !continuing {
		end = turn.EndFailed
	}
	var notice *turn.Status
	if req.Status == "refused" {
		slog.Warn("agent turn refused", "folder", tc.Folder, "turn_id", turnID, "err", req.Error)
		notice = &turn.Status{Phase: "final", Cause: "The model refused this request (provider safety filter)"}
		end = turn.EndFailed
	}
	if req.Status == "budget" {
		slog.Warn("agent turn stopped by spent budget", "folder", tc.Folder, "turn_id", turnID, "err", req.Error)
		notice = &turn.Status{Phase: "final", Cause: "Budget reached for today"}
		end = turn.EndFailed
	}
	if req.Status == "success" && !continuing {
		if req.TimedOut {
			notice = &turn.Status{Phase: "timeout"}
			end = turn.EndFailed
		} else if !delivered {
			check, err := s.checkTurn(tc)
			if err != nil {
				return ipc.TurnAck{}, err
			}
			if check.Nudge != "" {
				return ipc.TurnAck{OK: true, Nudge: check.Nudge}, nil
			}
			if check.Owed {
				notice = &turn.Status{Phase: "silent"}
				end = turn.EndFailed
			} else {
				slog.Info("turn completed deliberately silent", "folder", tc.Folder, "turn_id", turnID)
			}
		}
	}
	if end == turn.EndFailed && notice == nil {
		notice = &turn.Status{Phase: "final", Cause: "Agent could not complete the request"}
	}
	if notice != nil {
		if err := s.turnEngine().ApplyStatus(s.channels, tc, turn.ReturnTarget(tc, tc.ChatJID), *notice); err != nil {
			return ipc.TurnAck{}, err
		}
	}
	status, failure := req.Status, req.Error
	if continuing {
		status, failure = "checkpoint", ""
	}
	if notice != nil {
		status, failure = "error", turn.RenderStatus(*notice)
	}
	usage, err := turnUsage(tc.Folder, turnID, req.Harness, s.gateway() != nil, req.Models)
	if err != nil {
		return ipc.TurnAck{}, err
	}
	rows, err := usageRows(usage)
	if err != nil {
		return ipc.TurnAck{}, err
	}
	first, err := turns.RecordTurnResult(s.db.Store, tc.Folder, turnID, req.SessionID, status, failure, usage)
	if err != nil {
		return ipc.TurnAck{}, err
	}
	if first {
		if req.TimedOut {
			slog.Warn("agent turn timed out", "folder", tc.Folder, "turn_id", turnID)
		}
		if tc.Nudged > 0 {
			outcome := "silent"
			if delivered {
				outcome = "delivered"
			}
			obs.RecordNudgedTurn(tc.Folder, outcome)
		}

		// Isolated turns never replace the chat's session lineage (BUGS L54).
		if req.SessionID != "" && !strings.HasPrefix(tc.Trigger, core.IsolatedSenderPrefix) {
			if err := chats.SetSession(s.db.Store, tc.Folder, tc.Topic, req.SessionID); err != nil {
				slog.Error("recordTurnResult: SetSession failed; next turn in this topic loses session continuity", "folder", tc.Folder, "turn_id", turnID, "err", err)
			}
		}
		logTurnUsage(rows)
		if !continuing {
			s.turnEngine().FinishTurnLocked(s.channels, turnID, end)
		}
		if s.loop != nil {
			s.loop.publishRoundDone(tc.ChatJID, turnID, status, failure)
		}
	}
	return ipc.TurnAck{OK: true}, nil
}
