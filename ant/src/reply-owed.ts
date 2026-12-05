import { checkTurn } from './mcp.js';
import { ALLOW, type ToolEvent } from './policy.js';

export function replyOwed(turnID: string, check = checkTurn) {
  return async function (event: ToolEvent) {
    if (!turnID || event.stop_hook_active) return ALLOW;
    // A background Agent holds the session open, so a later Stop runs the
    // check; a shell or Monitor does not, and its Stop may be the last.
    if (event.background_tasks?.some((t) => t.type === 'subagent')) return ALLOW;
    const { nudge } = await check(turnID);
    return nudge ? { kind: 'deny' as const, reason: nudge } : ALLOW;
  };
}
