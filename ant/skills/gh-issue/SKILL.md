---
name: gh-issue
description: >
  Write and file a GitHub issue. USE for "file an issue", "open an issue",
  "report this bug upstream", "bug report on the repo", "gh issue create
  refused". NOT for a PR comment (use gh-comment), a PR description (use
  pr-draft) or an arizuko platform problem (use arizuko-issue).
user-invocable: true
---

# gh-issue

## 1. Target repo

Take `owner/repo` from the person; it is often not the current repo. Use
`gh repo view --json nameWithOwner --jq .nameWithOwner` only when the issue is
about this project. NEVER guess a slug: ask.

## 2. Draft

- **Title**: one short imperative sentence that names the defect, no type prefix.
- **Body**: symptom, then a minimal copy-pasteable repro, then expected and
  actual. Real evidence (status codes, exact responses, versions) over prose;
  facts, not guesses about their code. No preamble, no "This issue". Follow the
  `writing` skill.
- One problem per issue.
- ALWAYS write the body to `/home/node/tmp/issue-body.md`, opening with `🤖 `,
  the only attribution: NEVER a harness footer, `Co-Authored-By` or a claude.ai
  link.
- Cut it to the shortest text a maintainer can act on, check each claim, then
  run until it prints `ok:` (cap 3,000 chars):
  ```bash
  python3 "$CLAUDE_CONFIG_DIR"/hooks/gh_text_lint.py issue /home/node/tmp/issue-body.md
  ```

A hook runs the same lint on `gh issue create` and refuses a body that fails or
that it cannot read.

## 3. Sign-off

ALWAYS show the exact repo, title and body with `reply` and wait for the
person's yes, unless the person already asked for that post. Show them again
after an edit.

## 4. Post

```bash
gh issue create --repo <owner>/<repo> --title '<title>' \
  --body-file /home/node/tmp/issue-body.md
```

Return the URL it prints. Pass `--label` only for a label
`gh label list --repo <owner>/<repo>` has. When `gh auth status` fails, do not
post: reply with title and body and say the folder holds no GitHub token.
