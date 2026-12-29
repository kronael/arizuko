---
name: release
description: >
  USE for "cut a release", "version bump", "changelog and tag" or publishing
  a version. NOT for a single fix commit (use commit).
user-invocable: true
---

# Release

1. Read release rules and version files. Fetch origin before cutting a
   release from a repo with a remote. Integrate its release base through
   `merge`, then list tags and read the full range since the previous
   one. Stop if that range is empty.
2. Run `refine` on the release range. Use the project's canonical version
   and update lockfiles or docs that consume it. Default to the next patch
   (`0.3.99` → `0.3.100`) unless the user or contract calls for minor or major. On a first
   release use the version already declared, or start at `v0.1.0`.
3. Update the changelog where the project keeps one. Group changes by what
   a user, operator or caller needs to know. Preserve breaking changes,
   schema migrations, env names and security details. For a broadcast
   blockquote, state what shipped and why it matters, then short bullets
   with the visible behavior and a link to the notes.
4. Run the package and repository release checks. Commit the version and
   changelog together through `commit`. Check local and remote tags,
   tag the verified commit, and follow the project's publication steps
   within the requested release. Keep a tag already in use intact.
