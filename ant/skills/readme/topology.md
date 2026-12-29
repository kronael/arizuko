# Place each fact where the reader needs it

| File | Question |
| --- | --- |
| `README.md` | What is this and how do I start? |
| `ARCHITECTURE.md` | Where are the parts and how does data flow? |
| `<component>/README.md` | How does this component work and how do I use it? |
| `AGENTS.md` or `CLAUDE.md` | What invariant must an editor keep? |
| `CHANGELOG.md` | What changed for a user of this version? |
| `BUGS.md` | Which measured defects and deliberate limits are open? |

Follow the repo's layout where it has one. Link from neighboring docs to
the owning section. Add a page when its question outgrows that section.
Keep an overview with links to the details. Put installation and use
instructions where a new reader can find them from the README.
