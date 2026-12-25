---
name: gh-comment
description: >
  Post inline review comments on a GitHub PR, reply to and resolve review
  threads. USE for "post review findings on the PR", "comment on the PR",
  "reply to the review thread", "resolve the thread", pending review conflict,
  a line outside the diff, re-review request. NOT for a PR description (use
  pr-draft) or an issue (use gh-issue).
user-invocable: false
---

# gh-comment

A hook lints the body a `gh` call posts and refuses one that fails or that it
cannot read.

## Setup

```bash
gh auth status
REPO=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
git fetch origin
# <PR>, when not given: the open PR whose head is an ancestor of HEAD
gh pr list --limit 200 --json number,headRefOid --jq '.[] | "\(.number) \(.headRefOid)"' |
  while read -r n oid; do git merge-base --is-ancestor "$oid" HEAD 2>/dev/null && echo "$n"; done
HEAD_SHA=$(gh pr view <PR> --json headRefOid --jq .headRefOid)
headRefName=$(gh pr view <PR> --json headRefName --jq .headRefName)
gh pr diff <PR> --name-only
```

`gh` reads `GH_TOKEN` or `GITHUB_TOKEN`; with neither, report that the folder
holds no GitHub token. More than one matching PR: ask which.

## Clear the pending review

GitHub allows one pending review per user per PR. Clear it before you post:

```bash
PENDING=$(gh api repos/$REPO/pulls/<PR>/reviews --jq '.[] | select(.state=="PENDING") | .id')
[ -n "$PENDING" ] && gh api repos/$REPO/pulls/<PR>/reviews/$PENDING --method DELETE
```

A pending review takes no new comment (`POST .../reviews/<id>/comments` is
404): delete it, post the whole `comments[]` again and report the new review id
and comment count.

## Sign-off

ALWAYS show the exact text of each comment, reply or re-review request with
`reply` and wait for the person's yes, unless the person already asked for that
post. Post only what they confirmed.

## Comment body

Max 240 chars with the `🤖 ` prefix. A finding that does not fit is two
findings.

1. Draft the finding with its evidence.
2. Cut it to one line that names the defect, plus one optional line with the
   fix; apply the `humanize` skill.
3. Check it against the draft (a file:line, the failing input, the re-raise
   clause survived) and the source, write it to a file and run until it prints
   `ok:`:
   ```bash
   python3 "$CLAUDE_CONFIG_DIR"/hooks/gh_text_lint.py comment <file>
   ```

- ALWAYS open with `🤖 `, then 🔴 (blocker), 🟡 (important, not merge-blocking)
  or `nit:` (style), never a mix
- Lead with the defect: "Overflows at `u64::MAX`", NOT "I noticed this could
  potentially..."
- NEVER restate the code or the diff, and NEVER hedge: state the failure or
  drop the finding
- A fix line only when not obvious, as code or an imperative
- Rationale, repro and alternatives go in the chat, NEVER in the comment
- Re-raising a resolved thread: say so in the first clause
- NEVER a harness footer, `Co-Authored-By` or a claude.ai link

```
🤖 🔴 Charges `sold_qty`, the RETAINED piece, so it liquidates the wrong account.
Fix: use the sale leg here.
```

## Batch inline post

One call per review, every comment in `comments[]`, NEVER one call each. NEVER
include `event`: the review stays PENDING.

```bash
gh api repos/$REPO/pulls/<PR>/reviews --method POST --input - <<'JSON'
{
  "commit_id": "<HEAD_SHA>",
  "comments": [
    {"path": "src/file.ts", "line": 46, "side": "RIGHT", "body": "🤖 <finding>"}
  ]
}
JSON
```

`line` must fall inside a diff hunk (the `@@` ranges of `gh pr diff <PR>`);
`side` is `RIGHT` for added or context lines, `LEFT` for deleted ones. ALWAYS
report the review `html_url` and the comment count.

## Submit

ALWAYS submit only when the person or your instruction file asks, with
`POST repos/$REPO/pulls/<PR>/reviews/<id>/events`, `--input -` and the heredoc
`{"event":"COMMENT","body":""}`, NEVER `gh pr review`. A `refine` verdict names
its own event (`refine/close.md` § Verdict). Approving needs `gh:write` on the
folder: without it NEVER approve by `gh pr review` or `gh api`, report it.

## Line outside the diff

```bash
gh pr comment <PR> --body "🤖 <finding with file:line>"
```

## Fetch threads

Only GraphQL gives the thread id and its resolution state:

```bash
gh api graphql -f query='
  query($owner:String!,$name:String!,$pr:Int!,$after:String){
    repository(owner:$owner,name:$name){
      pullRequest(number:$pr){
        reviewThreads(first:100,after:$after){
          pageInfo{ hasNextPage endCursor }
          nodes{
            id
            isResolved
            comments(first:1){ nodes{ id databaseId path line author{login} body } }
          }
        }
      }
    }
  }' -f owner="${REPO%/*}" -f name="${REPO#*/}" -F pr=<PR>
```

Page with `after` past 100 threads. A bot author is `coderabbitai` or a login
ending `[bot]`.

## Reply to a thread

REST keeps the reply inside the thread. `<databaseId>` is the first comment's
`databaseId`, NOT the GraphQL `id` (mixing them is 404):

```bash
gh api repos/$REPO/pulls/<PR>/comments/<databaseId>/replies -f body="🤖 <reply>"
```

A reply states the disposition: won't-fix (cite the invariant or `BUGS.md`
entry), deferred, or refuted (say why). A fixed thread gets NO reply.

## Resolve a thread

By the thread's GraphQL `id`:

```bash
gh api graphql -f query='mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{id isResolved}}}' -f id=<thread_id>
```

ALWAYS reply before you resolve a thread that was not fixed. A bot's thread
resolves once replied; a person's stays open for them. ALWAYS resolve a fixed
thread without a reply, only after the fix is on the PR's head: push
`<fix-sha>:refs/heads/<headRefName>`, read `headRefOid` again and check
`git merge-base --is-ancestor <fix-sha> <headRefOid>`. NEVER resolve a thread
this pass did not address.

## Re-review request

After the push, ONE comment names the round's most important fix (verb and
object, at most four words) and asks for a re-review:

```bash
gh pr comment <PR> --body "🤖 @<reviewer> <verb + object>. Please re-review."
```
