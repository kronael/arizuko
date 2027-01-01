#!/usr/bin/env python3
"""PreToolUse hook: deny a chat reply over the Response Style ceiling in ant/CLAUDE.md,
or one that lacks what its declared `output_type` promises.

The type selects a small set of patterns the text must hold (CHECKS). A missing or
unknown type is denied with the list of types. A failed check is denied with a key, as
the ceiling is, because a pattern can miss a good reply; that key lifts the check and
leaves the ceiling. A `send` to a group folder or to `#issues` reaches no reader's chat,
so its type is not checked; the ceiling still counts it.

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
SOURCE = (re.compile(r'https?://|[\w/-]+\.\w{1,5}:\d+|~/\S|\b20\d\d-\d\d-\d\d\b|'
                     r'\b(?=[0-9a-f]*[a-f])(?=[0-9a-f]*\d)[0-9a-f]{7,40}\b|'
                     r'\b(source|according to|unverified|not checked|zdroj|podle|neověřen\w*)\b', re.IGNORECASE),
          'name its source (a link, file:line, commit, date or tool), or say "unverified" and what you checked')
WRONG = (re.compile(r'\b(wrong|incorrect|mistak\w+|not true|untrue|chyb\w*|špatn\w*|nesprávn\w*)\b', re.IGNORECASE),
         'say which earlier statement was wrong, and what is true')
PICK = (re.compile(r'\b(recommend\w*|decision|decided?|choose|doporuč\w*|rozhodn\w*)\b', re.IGNORECASE),
        'state one recommendation or the decision')
CHECKS = {'plain': (), 'factual': (SOURCE,), 'correction': (WRONG, SOURCE), 'decision': (PICK, SOURCE)}
LIFT = 3
OVERRIDE = 'override with'
TYPE_OVERRIDE = 'keep the type with'
MARK = 'Reply too long:'
TYPE_MARK = 'Reply type:'
REPLY_TOOLS = ('mcp__arizuko__reply', 'mcp__arizuko__send')
FENCE = re.compile(r'```.*?(```|\Z)', re.DOTALL)
MESSAGE = re.compile(r'<message\b([^>]*)>(.*?)</message>', re.DOTALL)
ATTR = re.compile(r'(\w+)="([^"]*)"')
KEY_LINE = r'[0-9a-f]{8}(?:\n+|$)'
KEY_LINES = re.compile(rf'(?:(?:{OVERRIDE}|{TYPE_OVERRIDE}) {KEY_LINE})*')
LENGTH_KEY = re.compile(rf'(?:{TYPE_OVERRIDE} {KEY_LINE})*{OVERRIDE} {KEY_LINE}')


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
                          and not any(mark in json.dumps(block.get('content')) for mark in (MARK, TYPE_MARK))):
                        delivered.add(block.get('tool_use_id'))
    except (OSError, TypeError, AttributeError):
        return '', []
    earlier = []
    for key, text in replies.items():
        if key not in delivered or not isinstance(text, str):
            continue
        earlier = [] if LENGTH_KEY.match(text) else earlier + [text[KEY_LINES.match(text).end():]]
    return trigger, earlier


def take_key(stamp):
    try:
        with open(stamp) as f:
            lift, typed, key = f.read().split(' ')
        os.remove(stamp)
        return key, int(lift), typed == 'typed'
    except (OSError, ValueError):
        return None, 1, False


def issue_key(stamp, lift, typed):
    key = secrets.token_hex(4)
    with open(stamp, 'w') as f:
        f.write(f'{lift} {"typed" if typed else "untyped"} {key}')
    return key


def stamp_path(session_id):
    root = os.path.join(os.path.expanduser('~'), '.claude', 'state')
    os.makedirs(root, exist_ok=True)
    return os.path.join(root, 'reply-key-' + re.sub(r'[^\w-]', '_', str(session_id or 'turn')))


def deny(reason):
    return {'hookSpecificOutput': {
        'hookEventName': 'PreToolUse',
        'permissionDecision': 'deny',
        'permissionDecisionReason': reason,
    }}


def is_chat(tool_input):
    jid = tool_input.get('chatJid')
    return not isinstance(jid, str) or not jid or ':' in jid


def verdict(data):
    tool_input = data.get('tool_input')
    text = tool_input.get('text') if isinstance(tool_input, dict) else None
    if not isinstance(text, str):
        return None
    stamp = stamp_path(data.get('session_id'))
    pending, lift, typed = take_key(stamp)
    head, _, body = text.partition('\n')
    passed = None
    if pending and head in (f'{OVERRIDE} {pending}', f'{TYPE_OVERRIDE} {pending}'):
        text = body.lstrip('\n')
        text = text[KEY_LINES.match(text).end():]
        passed = {'hookSpecificOutput': {
            'hookEventName': 'PreToolUse',
            'permissionDecision': 'allow',
            'updatedInput': {**tool_input, 'text': text},
        }}
    else:
        lift, typed = 1, False
        if m := KEY_LINES.match(text):
            if m.end() > 0:
                text = text[m.end():]
                passed = {'hookSpecificOutput': {
                    'hookEventName': 'PreToolUse',
                    'permissionDecision': 'allow',
                    'updatedInput': {**tool_input, 'text': text},
                }}
    if is_chat(tool_input):
        kind = tool_input.get('output_type')
        if kind not in CHECKS:
            return deny(f'{TYPE_MARK} output_type is {kind!r}; pass one of {", ".join(CHECKS)}. factual: a claim or a '
                        'history answer the reader relies on. correction: an earlier statement of yours was '
                        'wrong. decision: a decision report. plain: anything else.')
        missing = [] if typed else [ask for pattern, ask in CHECKS[kind] if not pattern.search(text)]
        if missing:
            try:
                key = issue_key(stamp, lift, True)
            except OSError:
                return passed
            return deny(f'{TYPE_MARK} a {kind} reply must {"; and ".join(missing)}. Rewrite it, or use the output_type '
                        f'that fits. If the text already does this, resend with this first line: {TYPE_OVERRIDE} {key}')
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
        key = issue_key(stamp, LIFT if lift == 1 else 0, typed)
    except OSError:
        return passed
    return deny(
        f'{MARK} {words} words / {lines} lines in this turn, ceiling {max_words} words / '
        f'{max_lines} lines for grade {level}, {REASONS[level]} (every reply and send of the turn '
        'counts, code fences excluded). Rewrite it shorter: send the sentence that answers and '
        'drop detail nobody asked for, keeping every fact, link and number the answer needs; '
        'or send the long part with send_file and keep a short reply. If the length is needed, '
        f'resend with this first line: {OVERRIDE} {key}')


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
