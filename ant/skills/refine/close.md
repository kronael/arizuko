# Close a PR review

- Read the commit range against the repository's rules and `commit`.
  Update a stale PR body through `pr-draft`.
- Push fixes to the PR's head and re-read `headRefOid`. Reply to or resolve
  addressed threads through `gh-comment` after the tip includes their fixes.
- Remove only worktrees this pass created after preserving their work.

## Verdict

On the last audited SHA, use `APPROVE` if converged or
`REQUEST_CHANGES` if findings remain. Keep each finding anchored to
its file and line. If submitting is in scope, ensure `headRefOid`
matches the audited SHA, then use:

```bash
gh api repos/{owner}/{repo}/pulls/<n>/reviews \
  -f commit_id=<sha> -f event=<EVENT> -f body='🤖 <short verdict>'
```

Without `gh:write` on the folder (`$ARIZUKO_GH_WRITE` is not "1") NEVER send
`APPROVE`: report the verdict and the missing grant.

Include the details as inline comments when the verdict body cap would
hide them. On the PR author's account, use `COMMENT` with the verdict
in its text. Report the resulting review and audited SHA.
