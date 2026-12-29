---
name: support
description: >
  USE for "is X flagged?", "what is the value?", "last 10 epochs",
  "verify this", or "show me the source". NOT for an explainer (use find).
user-invocable: true
argument-hint: "<question, optional — defaults to the latest user message>"
---

# Answer a question about a record

1. Resolve the exact entity ID, time range and field. For a correction or
   follow-up on the same entity, retrieve the previous source and claim.
2. Open the canonical source from memory or `find`. Read the record with
   that ID and field. For a range, enumerate it and give the count checked.
3. Use the recorded outcome when it exists. If you derive an outcome,
   label the derivation and name its inputs. Before sending, check the
   claimed value is on the same record as the ID. A grep match elsewhere
   in the file proves neither.
4. If the field is absent, check the schema and source again. Report the
   result under the manual's rigor rule. Put a new reusable fact through
   `find` and a correction about a person through `users`.
