---
name: commit
description: >
  USE for "commit this", commit messages or splitting verified work into commits.
  NOT for a pull request title or body (use pr-draft).
user-invocable: true
---

# Commit

1. Read `git status --short`, the diff and recent subjects. Use the repo's
   commit convention and commit-msg check. Default to `type(scope): Subject`,
   at most 72 characters. Use a body for a reason the diff cannot show.
2. Keep a fix with its test and docs. Split unrelated changes. Stage new
   files by name, then commit with `git commit -m '<subject>' -- <paths>`.
   If a path mixes your work with another person's edits, stage only your
   hunks and commit WITHOUT a path: a path commits the whole file. Check first
   that `git diff --cached` holds your hunks and nothing else.
3. Fix a failed hook and retry with checks enabled. If there is an index
   lock, identify the process using it before doing anything to the lock.
4. Check the commit's paths and remaining changes with `git show --stat`
   and `git status --short`.

Commit finished, checked work without asking. NEVER amend, stash or commit with
`-a`, NEVER skip a hook, and leave edits that are not yours alone. No
`Co-Authored-By` line unless the repository asks for one. Use `merge` for the
index of an in-progress merge.

NEVER put a token or a password in a clone URL or a remote, and NEVER print a
remote that holds one. Clone with the plain `https://` URL, then
`git remote set-url origin <plain URL>` where one has a credential in it, and
tell the operator which one to renew.
