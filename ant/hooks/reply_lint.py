#!/usr/bin/env python3
"""PreToolUse hook: deny a chat reply over the Response Style ceiling in ant/CLAUDE.md.

The ceiling follows the message the turn answers (specs/9/65-graded-replies.md): a
short question, an explicit ask for detail, or anything else, which includes a turn
with no human message (cron, GitHub event). It counts every delivered `reply` and
`send` text of the turn plus the outgoing one, code fences removed. Over it the call
is denied with the measured counts and the grade, so the agent rewrites it shorter;
after DENIALS denials in one turn the next try goes through, because a long reply is
sometimes right. The trigger, the earlier replies and the denial count are read from
the turn's transcript; the hook keeps no state. A `send_file` caption is not counted:
the file is where long content goes. It always exits 0 (exit 2 would block the call).
"""

import html
import json
import re
import sys

CEILINGS = {'short': (200, 2), 'normal': (500, 6), 'asked': (1500, 20)}
SHORT_WORDS = 15
REASONS = {
    'short': f'a question of {SHORT_WORDS} words or fewer',
    'normal': 'a message that is not a short question or an ask for detail',
    'asked': 'an explicit ask for detail',
}
ASKED = re.compile(r'\b(explain|why|how does|details?|deep dive|report|breakdown|'
                   r'compare|research|write|draft|vysvětli|proč|podrobn\w*|rozbor|napiš)\b', re.IGNORECASE)
DENIALS = 2
MARK = 'Reply too long:'
REPLY_TOOLS = ('mcp__arizuko__reply', 'mcp__arizuko__send')
FENCE = re.compile(r'```.*?(```|\Z)', re.DOTALL)
MESSAGE = re.compile(r'<message\b([^>]*)>(.*?)</message>', re.DOTALL)
ATTR = re.compile(r'(\w+)="([^"]*)"')


def measure(text):
    prose = FENCE.sub('', text).strip()
    return len(prose), len([line for line in prose.splitlines() if line.strip()])


def is_human(attrs):
    sender = attrs.get('sender_id') or attrs.get('sender', '')
    return (attrs.get('bot') != 'true' and attrs.get('platform') != 'github'
            and not sender.startswith(('timed', 'system')))


def trigger_of(prompt):
    texts = []
    for raw, body in MESSAGE.findall(prompt):
        if is_human({key: value for key, value in ATTR.findall(raw)}):
            texts.append(html.unescape(body))
    return '\n'.join(texts)


def grade(trigger):
    if not trigger.strip():
        return 'normal'
    if ASKED.search(trigger):
        return 'asked'
    if len(trigger.split()) <= SHORT_WORDS:
        return 'short'
    return 'normal'


def read_turn(path):
    trigger = ''
    replies = {}
    delivered = set()
    seen = 0
    try:
        with open(path) as f:
            for line in f:
                try:
                    entry = json.loads(line)
                except ValueError:
                    continue
                content = (entry.get('message') or {}).get('content')
                if entry.get('type') == 'user' and isinstance(content, str):
                    trigger = trigger_of(content)
                    replies = {}
                    delivered = set()
                    seen = 0
                    continue
                if MARK in line:
                    seen += 1
                if not isinstance(content, list):
                    continue
                for block in content:
                    if not isinstance(block, dict):
                        continue
                    if block.get('type') == 'tool_use' and block.get('name') in REPLY_TOOLS:
                        replies[block.get('id')] = (block.get('input') or {}).get('text')
                    elif (block.get('type') == 'tool_result' and not block.get('is_error')
                          and MARK not in json.dumps(block.get('content'))):
                        delivered.add(block.get('tool_use_id'))
    except (OSError, TypeError):
        return '', [], 0
    earlier = [text for key, text in replies.items() if key in delivered and isinstance(text, str)]
    return trigger, earlier, seen


def verdict(data):
    text = (data.get('tool_input') or {}).get('text')
    if not isinstance(text, str):
        return None
    trigger, earlier, seen = read_turn(data.get('transcript_path') or '')
    counts = [measure(reply) for reply in earlier + [text]]
    chars = sum(n for n, _ in counts)
    lines = sum(n for _, n in counts)
    level = grade(trigger)
    max_chars, max_lines = CEILINGS[level]
    if chars <= max_chars and lines <= max_lines:
        return None
    if seen >= DENIALS:
        return None
    return (
        f'{MARK} {chars} chars / {lines} lines in this turn, ceiling {max_chars} chars / '
        f'{max_lines} lines for grade {level}, {REASONS[level]} (every reply and send of the turn '
        'counts, code fences excluded). Rewrite it shorter: send the sentence that answers and '
        'drop detail nobody asked for, keeping every fact, link and number the answer needs; '
        'or send the long part with send_file and keep a short reply. '
        f'Denial {seen + 1} of {DENIALS}: if the length is needed, the try after the last denial goes through.'
    )


def main():
    try:
        data = json.load(sys.stdin)
        reason = verdict(data) if isinstance(data, dict) else None
    except Exception:  # noqa: BLE001 - any failure must allow the call
        return
    if reason:
        print(json.dumps({'hookSpecificOutput': {
            'hookEventName': 'PreToolUse',
            'permissionDecision': 'deny',
            'permissionDecisionReason': reason,
        }}))


if __name__ == '__main__':
    main()
