#!/usr/bin/env python3
"""PreToolUse hook: deny a chat reply over the Response Style ceiling in ant/CLAUDE.md.

The ceiling follows the message the turn answers (specs/9/65-graded-replies.md): a
short question, an explicit ask for detail, or anything else, which includes a turn
with no human message (cron, GitHub event). It counts every delivered `reply` and
`send` text of the turn plus the outgoing one, code fences removed. Over it the call
is denied with the measured words and lines, the grade and a one-time key, so the
agent rewrites it shorter or, because a long reply is sometimes right, resends it with
`override with <key>` as the first line. The hook removes that line from the delivered
text. The first key lifts the ceiling LIFT times; a resend over that gets a second key
with no ceiling. A reply delivered under a key closes the count: later replies of the
turn count from zero. The trigger and the earlier replies are read from the turn's
transcript; the key is a per-session stamp under ~/.claude/state, spent by the next
call. A `send_file` caption is not counted: the file is where long content goes. It
always exits 0 (exit 2 would block the call).
"""

import html
import json
import os
import re
import secrets
import sys

CEILINGS = {'short': (30, 2), 'normal': (80, 6), 'asked': (300, 20)}
SHORT_WORDS = 15
REASONS = {
    'short': f'a question of {SHORT_WORDS} words or fewer',
    'normal': 'a message that is not a short question or an ask for detail',
    'asked': 'an explicit ask for detail',
}
ASKED = re.compile(r'\b(explain|why|how does|details?|deep dive|report|breakdown|'
                   r'compare|research|write|draft|vysvětli|proč|podrobn\w*|rozbor|napiš)\b', re.IGNORECASE)
LIFT = 3
OVERRIDE = 'override with'
MARK = 'Reply too long:'
REPLY_TOOLS = ('mcp__arizuko__reply', 'mcp__arizuko__send')
FENCE = re.compile(r'```.*?(```|\Z)', re.DOTALL)
MESSAGE = re.compile(r'<message\b([^>]*)>(.*?)</message>', re.DOTALL)
ATTR = re.compile(r'(\w+)="([^"]*)"')
KEY_LINES = re.compile(rf'(?:{OVERRIDE} [0-9a-f]{{8}}(?:\n+|$))*')


def measure(text):
    prose = FENCE.sub('', text)
    return len(prose.split()), len([line for line in prose.splitlines() if line.strip()])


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
                    continue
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
    except (OSError, TypeError, AttributeError):
        return '', []
    earlier = []
    for key, text in replies.items():
        if key not in delivered or not isinstance(text, str):
            continue
        earlier = [] if KEY_LINES.match(text).end() else earlier + [text]
    return trigger, earlier


def take_key(stamp):
    try:
        with open(stamp) as f:
            lift, _, key = f.read().partition(' ')
        os.remove(stamp)
        return key, int(lift)
    except (OSError, ValueError):
        return None, 1


def issue_key(stamp, lift):
    key = secrets.token_hex(4)
    with open(stamp, 'w') as f:
        f.write(f'{lift} {key}')
    return key


def stamp_path(session_id):
    root = os.path.join(os.path.expanduser('~'), '.claude', 'state')
    os.makedirs(root, exist_ok=True)
    return os.path.join(root, 'reply-key-' + re.sub(r'[^\w-]', '_', str(session_id or 'turn')))


def verdict(data):
    tool_input = data.get('tool_input')
    text = tool_input.get('text') if isinstance(tool_input, dict) else None
    if not isinstance(text, str):
        return None
    stamp = stamp_path(data.get('session_id'))
    pending, lift = take_key(stamp)
    head, _, body = text.partition('\n')
    passed = None
    if pending and head == f'{OVERRIDE} {pending}':
        text = body.lstrip('\n')
        text = text[KEY_LINES.match(text).end():]
        passed = {'hookSpecificOutput': {
            'hookEventName': 'PreToolUse',
            'permissionDecision': 'allow',
            'updatedInput': {**tool_input, 'text': text},
        }}
    else:
        lift = 1
    if not lift:
        return passed
    trigger, earlier = read_turn(data.get('transcript_path') or '')
    counts = [measure(reply) for reply in earlier + [text]]
    words = sum(n for n, _ in counts)
    lines = sum(n for _, n in counts)
    level = grade(trigger)
    max_words, max_lines = (n * lift for n in CEILINGS[level])
    if words <= max_words and lines <= max_lines:
        return passed
    try:
        key = issue_key(stamp, 0 if passed else LIFT)
    except OSError:
        return passed
    return {'hookSpecificOutput': {
        'hookEventName': 'PreToolUse',
        'permissionDecision': 'deny',
        'permissionDecisionReason': (
            f'{MARK} {words} words / {lines} lines in this turn, ceiling {max_words} words / '
            f'{max_lines} lines for grade {level}, {REASONS[level]} (every reply and send of the turn '
            'counts, code fences excluded). Rewrite it shorter: send the sentence that answers and '
            'drop detail nobody asked for, keeping every fact, link and number the answer needs; '
            'or send the long part with send_file and keep a short reply. If the length is needed, '
            f'resend with this first line: {OVERRIDE} {key}'
        ),
    }}


def main():
    try:
        data = json.load(sys.stdin)
        out = verdict(data) if isinstance(data, dict) else None
    except Exception:  # noqa: BLE001 - any failure must allow the call
        return
    if out:
        print(json.dumps(out))


if __name__ == '__main__':
    main()
