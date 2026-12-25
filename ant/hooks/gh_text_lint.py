#!/usr/bin/env python3
"""Lint text bound for GitHub: a PR body, an issue body or a review comment.

The pr-draft, gh-issue and gh-comment skills are the rules; this is the part of
them a program can check. The `gh-text` row of ant/src/policy.ts runs it with no
arguments: it reads a PreToolUse event on stdin and denies a `gh` command whose
body fails.

    python3 gh_text_lint.py pr tmp/pr-body.md --draft tmp/pr-draft.md --title '<title>'
    python3 gh_text_lint.py issue tmp/issue-body.md
    python3 gh_text_lint.py comment tmp/comment.md

Prints `<file>:<line>: <problem>` per failure and exits 1, else `ok: ...`.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shlex
import sys
from dataclasses import dataclass
from enum import Enum


class Kind(str, Enum):
    PR = 'pr'
    ISSUE = 'issue'
    COMMENT = 'comment'


@dataclass(frozen=True)
class Problem:
    """A lint failure; `line` is 0 when it is not bound to one line."""

    line: int
    text: str


ROBOT = '\U0001f916'
TLDR = '**TL;DR:**'
SKILL = {Kind.PR: 'pr-draft', Kind.ISSUE: 'gh-issue', Kind.COMMENT: 'gh-comment'}
MAX_CHARS = {Kind.PR: 1000, Kind.ISSUE: 3000, Kind.COMMENT: 240}
MAX_LEAD = 400
MAX_TITLE = 72
SHOWN_PROBLEMS = 4
BANNED = (
    'generated with claude',
    'generated with [claude',
    'co-authored-by',
    'claude.com/claude-code',
    'claude.ai/',
    'noreply@anthropic.com',
)
MARKETING = re.compile(
    r'\b(?:robust|seamless|powerful|comprehensive|leverag\w*|streamlin\w*|excited)\b',
    re.IGNORECASE,
)
THIS_PR = re.compile(r'\bthis (?:pr|pull request)\b', re.IGNORECASE)
SIZE_HEAD = '| Feature | Source | Tests | Docs |'
SIZE_TABLE = re.compile(
    r'^ {0,3}\| *Feature *\| *Source *\| *Tests *\| *Docs *(?:\| *Data *)?\|[ \t]*\r?\n'
    r' {0,3}\|(?: *:?-+:? *\|){4,5}[ \t]*\r?\n'
    r' {0,3}\|.*\|[ \t\r]*$',
    re.MULTILINE,
)
SHORTENED = re.compile(r'\w{4,}\.\.\.\w{2,}')
ELLIPSIS = '…'

PREFIX = (
    r'(?:\w+=\S*[ \t]+)*'
    r'(?:(?:env|command|exec|timeout|sudo|nice|nohup)[ \t]+(?:\S+[ \t]+)*?)?'
    r'(?:\S*/)?'
)
REPO_OPTIONS = r'(?:[ \t]+(?:--repo[ =]|-R[ \t]*)\S+)*\s+'
GH = (
    r'(?:^|[;&|({\n!]|\$\(|\b(?:if|then|else|elif|do|while|until)\s)\s*'
    + PREFIX
    + r'(?P<gh>gh'
    + REPO_OPTIONS
)
API = GH + r"""api\b(?:[^'"\n|;&]|'[^']*'|"(?:[^"\\]|\\.)*")*(?:['"][^\s'"]*)?"""
GRAPHQL_ENDPOINT = r"""(?:https?://[^\s/'"]+)?/?graphql/?(?:\?[^\s'"]*)?"""
POSTS = (
    (re.compile(GH + r'pr' + REPO_OPTIONS + r'create\b)'), Kind.PR, True),
    (re.compile(GH + r'pr' + REPO_OPTIONS + r'edit\b)'), Kind.PR, False),
    (re.compile(GH + r'issue' + REPO_OPTIONS + r'create\b)'), Kind.ISSUE, True),
    (re.compile(GH + r'issue' + REPO_OPTIONS + r'edit\b)'), Kind.ISSUE, False),
    (re.compile(GH + r'(?:pr|issue)' + REPO_OPTIONS + r'comment\b)'), Kind.COMMENT, True),
    (re.compile(GH + r'pr' + REPO_OPTIONS + r'review\b)'), Kind.COMMENT, False),
    (re.compile(API + r'(?:/reviews|/comments|/replies)\b)'), Kind.COMMENT, False),
    (re.compile(API + r'\b(?:add|submit)PullRequestReview\b)'), Kind.COMMENT, False),
    (re.compile(API + r'\bpulls(?:/\d+)?(?![\w/]))'), Kind.PR, False),
    (re.compile(API + r'\bissues(?:/\d+)?(?![\w/]))'), Kind.ISSUE, False),
)
GRAPHQL_REVIEW = re.compile(r'\b(?:submit|add)PullRequestReview\s*\(')
HEREDOC = re.compile(r"""(?<!<)<<(?!<)-?[ \t]*((?:\w+|'[^']*'|"[^"]*"|\\.)+)[^\n]*\n""")
CONTINUATION = re.compile(r'\\\n')
MARK = '\x00'
MARKED = re.compile(f'{MARK}(\\d+){MARK}')
CD = re.compile(r'(?:^|[;&|(\n]|\b(?:then|do)\s)\s*cd\s+([^\s;&|)]+)')
QUOTED = r'(?:"((?:[^"\\]|\\.)*)"|\'([^\']*)\'|([^\s;&|)]+))'
INPUT = re.compile(r'--input[ =]' + QUOTED)
BODY_FILE = re.compile(
    r'(?:--body-file[ =]|(?:-F\s*|--field(?:\s+|=))body=@|(?<!\S)-F\s*(?!["\']?[\w\[\]-]+=))' + QUOTED
)
BODY_TEXT = re.compile(
    r'(?:--body[ =]|(?<!\S)-b\s*|(?:-[fF]\s*|--(?:raw-)?field(?:\s+|=))body=)' + QUOTED
)
TITLE = re.compile(r'(?:--title[ =]|(?<!\S)-t\s+)' + QUOTED)
CAT_FILE = re.compile(r'^\$\(\s*cat\s+' + QUOTED + r'\s*\)$')
CAT_HEREDOC = re.compile(r'^\$\(\s*cat\s*<<')
JSON_BODY = re.compile(r'"body"\s*:\s*"((?:[^"\\]|\\.)*)"')


def lint_common(kind: Kind, lines: list[str], body: str) -> list[Problem]:
    problems = []
    for n, line in enumerate(lines, 1):
        lower = line.lower()
        problems += [
            Problem(n, f'banned attribution "{b}": the only attribution is the opening "{ROBOT} "')
            for b in BANNED
            if b in lower
        ]
        if ELLIPSIS in line or SHORTENED.search(line):
            problems.append(Problem(n, 'shortened address, hash or sentence: write it in full'))
        problems += [Problem(n, f'marketing word "{m.group()}"') for m in MARKETING.finditer(line)]
    if len(body) > MAX_CHARS[kind]:
        problems.append(Problem(0, f'{len(body)} chars, cap {MAX_CHARS[kind]}: cut, or link a doc'))
    return problems


def lint_opener(lines: list[str]) -> list[Problem]:
    start = next((n for n, line in enumerate(lines, 1) if line.strip()), 1)
    has_opener = lines[start - 1].startswith(ROBOT + ' ')
    problems = [] if has_opener else [Problem(start, f'must start with "{ROBOT} "')]
    for n, line in enumerate(lines, 1):
        if line.count(ROBOT) > (1 if has_opener and n == start else 0):
            problems.append(Problem(n, f'{ROBOT} belongs at the start only'))
    return problems


def lint_pr(lines: list[str]) -> list[Problem]:
    problems = []
    first = next((line for line in lines if line.strip()), '')
    if not first.removeprefix(ROBOT + ' ').startswith(TLDR):
        problems.append(Problem(1, f'open with {TLDR} and the outcome, not a header or narrative'))
    lead = re.split(r'\n\s*\n', '\n'.join(lines).lstrip(), maxsplit=1)[0]
    if len(lead) > MAX_LEAD:
        problems.append(
            Problem(1, f'TL;DR {len(lead)} chars, cap {MAX_LEAD}: move context below the lead')
        )
    for n, line in enumerate(lines, 1):
        if THIS_PR.search(line):
            problems.append(Problem(n, '"this PR": name what the change does instead'))
    if not SIZE_TABLE.search('\n'.join(lines)):
        problems.append(Problem(0, f'no size table: add "{SIZE_HEAD}", one row per feature'))
    return problems


def lint_title(title: str) -> list[Problem]:
    problems = []
    if len(title) > MAX_TITLE:
        problems.append(Problem(0, f'title {len(title)} chars, max {MAX_TITLE}'))
    if title.count(' and ') >= 2:
        problems.append(Problem(0, 'title lists changes: name the one outcome above them'))
    return problems


def lint(kind: Kind, text: str, title: str | None = None) -> list[Problem]:
    body = text.rstrip()
    if not body:
        return [Problem(0, 'empty body')]
    lines = body.split('\n')
    problems = lint_common(kind, lines, body)
    problems += lint_opener(lines)
    if kind is Kind.PR:
        problems += lint_pr(lines)
    if title is not None:
        problems += lint_title(title)
    return problems


def mark_heredocs(command: str) -> tuple[str, list[str]]:
    """The command with each heredoc's content replaced by a marker, and the contents."""
    docs = []

    parts = []
    offset = 0
    while match := HEREDOC.search(command, offset):
        delimiter = shlex.split(match.group(1))[0]
        end = re.search(
            r'(?m)^[ \t]*' + re.escape(delimiter) + r'[ \t]*(?:\n|$)', command[match.end() :]
        )
        if not end:
            break
        body_end = match.end() + end.start()
        body = command[match.end() : body_end].removesuffix('\n')
        docs.append(body)
        parts.append(command[offset : match.end()])
        parts.append(f'{MARK}{len(docs) - 1}{MARK}\n')
        offset = body_end
    parts.append(command[offset:])
    return ''.join(parts), docs


def quoted(m: re.Match) -> str:
    """The value a QUOTED match captured, with double-quote escapes removed."""
    if m.group(1) is not None:
        return re.sub(r'\\(["\\$`])', r'\1', m.group(1))
    return m.group(2) if m.group(2) is not None else m.group(3)


def read_file(path: str, cwd: str) -> str:
    """The file's text, or an OSError saying why it cannot be the body a hook checks."""
    if re.search(r'[$`]', path):
        raise OSError(f'cannot read the body from {path}: pass a literal path')
    try:
        with open(os.path.join(cwd, path), encoding='utf-8') as fh:
            return fh.read()
    except FileNotFoundError as err:
        raise OSError(
            f'cannot read the body file {path}: {err.strerror}; write it in its own call first'
        ) from err
    except (OSError, UnicodeDecodeError) as err:
        raise OSError(f'cannot read the body file {path}: {err}') from err


def json_bodies(text: str) -> list[str]:
    try:
        return [json.loads(f'"{m}"') for m in JSON_BODY.findall(text) if m]
    except json.JSONDecodeError as err:
        raise OSError(f'cannot parse the JSON body: {err}') from err


def heredoc_in(segment: str, docs: list[str]) -> str | None:
    m = MARKED.search(segment)
    if not m:
        return None
    return docs[int(m.group(1))]


def input_json(segment: str, docs: list[str], cwd: str) -> str | None:
    """The JSON text `--input` passes, from its file or heredoc; None without it."""
    given = INPUT.search(segment)
    if not given:
        return None
    path = quoted(given)
    if path != '-':
        return read_file(path, cwd)
    doc = heredoc_in(segment, docs)
    if doc is None:
        raise OSError('--input - reads stdin the hook cannot see: pass a file or a heredoc')
    return doc


def graphql_review_bodies(segment: str, data: dict | None, cwd: str) -> list[str]:
    query = data.get('query', '') if data else ''
    bodies = []
    tokens = shlex.split(segment)
    for index, token in enumerate(tokens):
        if token in {'-f', '-F', '--field', '--raw-field'} and index + 1 < len(tokens):
            field = tokens[index + 1]
        elif token.startswith(('-fquery=', '-Fquery=')):
            field = token[2:]
        elif token.startswith(('--field=query=', '--raw-field=query=')):
            field = token.partition('=')[2]
        else:
            continue
        if field.startswith('query='):
            query = field.partition('=')[2]
            typed = token in {'-F', '--field'} or token.startswith(('-F', '--field='))
            if typed and query.startswith('@'):
                query = read_file(query[1:], cwd)
        elif data is None and re.match(r'(?:\w+\[)+body\]=', field):
            value = field.partition('=')[2]
            typed = token in {'-F', '--field'} or token.startswith(('-F', '--field='))
            bodies.append(read_file(value[1:], cwd) if typed and value.startswith('@') else value)
    if not isinstance(query, str) or not GRAPHQL_REVIEW.search(query):
        return []
    delimiters = re.sub(
        r'"""[\s\S]*?"""|"(?:[^"\\]|\\.)*"|#[^\n]*',
        lambda m: ' ' * len(m.group()),
        query,
    )
    if '"' in delimiters:
        raise OSError('cannot inspect GraphQL strings')
    for review in GRAPHQL_REVIEW.finditer(delimiters):
        depth = 1
        end = review.end()
        while end < len(delimiters) and depth:
            depth += (delimiters[end] == '(') - (delimiters[end] == ')')
            end += 1
        if depth:
            raise OSError('cannot inspect GraphQL review arguments')
        args = query[review.end() : end - 1]
        masked_args = delimiters[review.end() : end - 1]
        for field in re.finditer(r'\bbody\s*:', masked_args):
            if not args[field.end() :].lstrip().startswith('"'):
                raise OSError('cannot inspect GraphQL review body')
        bodies.extend(
            json.loads(match.group(1))
            for match in re.finditer(r'\bbody\s*:\s*("(?:[^"\\]|\\.)*")', args)
        )
    return bodies


def read_bodies(segment: str, docs: list[str], cwd: str) -> list[str]:
    """Every body text the segment posts; OSError names a body it cannot read."""
    doc = heredoc_in(segment, docs)
    given = input_json(segment, docs, cwd)
    if given is not None:
        data = json.loads(given)
        return json_bodies(given) + graphql_review_bodies(
            segment, data if isinstance(data, dict) else None, cwd
        )
    named = BODY_FILE.search(segment)
    if named:
        path = quoted(named)
        if path != '-':
            return [read_file(path, cwd)]
        if doc is None:
            raise OSError('--body-file - reads stdin the hook cannot see: pass a file or a heredoc')
        return [doc]
    inline = BODY_TEXT.search(segment)
    if not inline:
        return graphql_review_bodies(segment, None, cwd) if 'graphql' in segment else []
    text = quoted(inline)
    if CAT_HEREDOC.match(text):
        if doc is None:
            raise OSError('the body heredoc was not found: pass a file or a complete heredoc')
        return [doc]
    cat = CAT_FILE.match(text)
    if cat:
        return [read_file(quoted(cat), cwd)]
    raw = inline.group(1)
    unescaped = text if raw is None else re.sub(r'\\.', '', raw)
    if '$(' in unescaped or (raw is not None and '`' in unescaped):
        raise OSError('the body is built by a command substitution: pass a literal path')
    return [text]


def effective_cwd(code: str, cwd: str) -> str:
    for m in CD.finditer(code):
        cwd = os.path.join(cwd, m.group(1))
    return cwd


def describe(problems: list[Problem]) -> str:
    shown = '; '.join(
        f'L{p.line} {p.text}' if p.line else p.text for p in problems[:SHOWN_PROBLEMS]
    )
    more = len(problems) - SHOWN_PROBLEMS
    return shown + (f' (+{more} more)' if more > 0 else '')


def quoted_spans(code: str) -> list[tuple[int, int]]:
    return [
        m.span('quoted')
        for m in re.finditer(r"\\[\s\S]|(?P<quoted>\"(?:\\[\s\S]|[^\"\\])*\"|'[^']*')", code)
        if m.group('quoted') is not None
    ]


def find_posts(code: str) -> list[tuple[int, Kind, bool]]:
    """(position, kind, body required) per gh invocation that posts, in command order."""
    hits = {}
    spans = quoted_spans(code)
    for pattern, kind, required in POSTS:
        for m in pattern.finditer(code):
            if not any(start < m.start('gh') < end for start, end in spans):
                hits.setdefault(m.start('gh'), (kind, required))
    return [(at, *hits[at]) for at in sorted(hits)]


def segment_reason(
    segment: str,
    docs: list[str],
    cwd: str,
    kind: Kind,
    required: bool,
) -> str | None:
    try:
        bodies = read_bodies(segment, docs, cwd)
    except OSError as err:
        return str(err)
    if not bodies:
        if not required:
            return None
        return (
            f'{kind.value} body not found in the command: write it with the {SKILL[kind]} skill,'
            f' lint it, and pass --body-file <path>'
        )
    title = TITLE.search(segment)
    for body in bodies:
        problems = lint(kind, body, quoted(title) if title and kind is Kind.PR else None)
        if problems:
            return (
                f'GitHub {kind.value} text refused: {describe(problems)}. Fix it per the'
                f' {SKILL[kind]} skill: python3 "$CLAUDE_CONFIG_DIR"/hooks/gh_text_lint.py'
                f' {kind.value} <file>'
            )
    return None


def shell_substitutions(
    code: str, docs: list[str] | None = None, *, heredoc: bool = False
) -> list[tuple[int, str]]:
    substitutions = []
    index = 0
    quote = ''
    while index < len(code):
        char = code[index]
        marker = MARKED.match(code, index) if docs is not None else None
        if marker:
            line_start = code.rfind('\n', 0, index - 1) + 1
            header = HEREDOC.search(code, line_start, index)
            if header and not any(c in header.group(1) for c in '\'"\\'):
                nested = shell_substitutions(docs[int(marker.group(1))], heredoc=True)
                substitutions.extend((index, body) for _, body in nested)
            index = marker.end()
            continue
        if not heredoc and char == "'" and quote != '"':
            quote = '' if quote == "'" else "'"
        elif not heredoc and char == '"' and quote != "'":
            quote = '' if quote == '"' else '"'
        elif char == '\\' and quote != "'":
            index += 2
            continue
        elif (
            not heredoc
            and char == '#'
            and not quote
            and (index == 0 or code[index - 1] in ' \t\n;&|(')
        ):
            end = code.find('\n', index)
            index = len(code) if end < 0 else end
            continue
        elif quote != "'" and (code.startswith('$(', index) or char == '`'):
            start = index
            backtick = char == '`'
            index += 1 if backtick else 2
            body_start = index
            depth = 1
            inner_quote = ''
            while index < len(code):
                inner = code[index]
                if inner == '\\' and inner_quote != "'":
                    index += 2
                    continue
                if (
                    inner == '#'
                    and not inner_quote
                    and (index == body_start or code[index - 1] in ' \t\n;&|(')
                ):
                    newline = code.find('\n', index)
                    index = len(code) if newline < 0 else newline
                    continue
                if backtick:
                    if inner == '`':
                        break
                elif inner == "'" and inner_quote != '"':
                    inner_quote = '' if inner_quote == "'" else "'"
                elif inner == '"' and inner_quote != "'":
                    inner_quote = '' if inner_quote == '"' else '"'
                elif not inner_quote and inner == '(':
                    depth += 1
                elif not inner_quote and inner == ')':
                    depth -= 1
                    if not depth:
                        break
                index += 1
            if index >= len(code):
                raise OSError('cannot inspect an incomplete command substitution')
            substitutions.append((start, code[body_start:index]))
        index += 1
    return substitutions


def command_reason(command: str, cwd: str | None = None) -> str | None:
    """Why a gh command that posts text must not run, or None when it may: a
    body that fails the lint."""
    try:
        code, docs = mark_heredocs(command)
        code = CONTINUATION.sub('', code)
        substitutions = shell_substitutions(code, docs)
        nested_spans = [
            (at, at + len(nested) + (3 if code.startswith('$(', at) else 2))
            for at, nested in substitutions
            if code[at] in '$`'
        ]
        for at, nested in substitutions:
            expanded = MARKED.sub(lambda m: docs[int(m.group(1))], nested)
            reason = command_reason(expanded, effective_cwd(code[:at], cwd or os.getcwd()))
            if reason:
                return reason
        posts = [
            post
            for post in find_posts(code)
            if not any(start <= post[0] < end for start, end in nested_spans)
        ]
        ends = [at for at, _, _ in posts[1:]] + [len(code)]
        for (at, kind, required), end in zip(posts, ends):
            reason = segment_reason(
                code[at:end],
                docs,
                effective_cwd(code[:at], cwd or os.getcwd()),
                kind,
                required,
            )
            if reason:
                return reason
        spans = quoted_spans(code) + nested_spans
        for match in re.finditer(GH + r'api\b)', code):
            at = match.start('gh')
            if any(start < at < end for start, end in spans):
                continue
            segment = code[at:]
            if not re.search(r'\bgraphql\b', segment):
                continue
            workdir = effective_cwd(code[:at], cwd or os.getcwd())
            text = input_json(segment, docs, workdir)
            data = json.loads(text) if text is not None else None
            if graphql_review_bodies(segment, data if isinstance(data, dict) else None, workdir):
                reason = segment_reason(segment, docs, workdir, Kind.COMMENT, False)
                if reason:
                    return reason
    except Exception as err:
        return f'the GitHub text gate failed on this command ({err!r}): simplify the command'
    return None


def hook() -> int:
    data = json.load(sys.stdin)
    reason = command_reason(data['tool_input']['command'], data.get('cwd'))
    if reason:
        out = {
            'hookEventName': 'PreToolUse',
            'permissionDecision': 'deny',
            'permissionDecisionReason': reason,
        }
        print(json.dumps({'hookSpecificOutput': out}))
    return 0


def main() -> int:
    if len(sys.argv) == 1:
        return hook()
    parser = argparse.ArgumentParser(description='Lint text bound for GitHub')
    parser.add_argument('kind', choices=[k.value for k in Kind])
    parser.add_argument('file')
    parser.add_argument('--draft', help='the first version, for an informational size comparison')
    parser.add_argument('--title', help='the PR title to check beside the body')
    args = parser.parse_args()
    with open(args.file, encoding='utf-8') as fh:
        text = fh.read()
    draft = None
    if args.draft:
        with open(args.draft, encoding='utf-8') as fh:
            draft = fh.read()
    problems = lint(Kind(args.kind), text, args.title)
    for p in problems:
        where = f'{args.file}:{p.line}' if p.line else args.file
        print(f'{where}: {p.text}')
    if problems:
        print(f'fail: {len(problems)} problem(s)')
        return 1
    n = len(text.rstrip())
    draft_size = len(draft.rstrip()) if draft is not None else 0
    cut = f', draft {draft_size} -> {100 * n // draft_size}%' if draft_size else ''
    print(f'ok: {args.kind} {n} chars{cut}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
