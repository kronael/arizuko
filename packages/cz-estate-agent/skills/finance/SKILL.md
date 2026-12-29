---
name: finance
description: Calculate property financing and returns from explicit inputs. NOT for sourcing rates or financial advice.
---

# Finance

Obtain the amount, term and rate from the user or a dated source. Never assume a rate. The calculator reports arithmetic, not a loan offer.

```sh
uv run --python 3.14 --with numpy-financial python $CLAUDE_CONFIG_DIR/skills/finance/fin.py
```
