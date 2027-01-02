# pyright: basic
import importlib.util
import os
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parents[1] / "skills/digest/scripts"
CONFIG = """
bot_user = "discord:user/2"
agent_name = "agent"
[humans]
"discord:user/3" = "ana"
"""


def load_module(name):
    spec = importlib.util.spec_from_file_location(name, SCRIPTS / f"{name}.py")
    module = importlib.util.module_from_spec(spec)
    sys.modules[name] = module
    spec.loader.exec_module(module)
    return module


with tempfile.TemporaryDirectory() as directory:
    os.environ["DIGEST_CONFIG"] = os.path.join(directory, "digest.toml")
    Path(os.environ["DIGEST_CONFIG"]).write_text(CONFIG)
    load_module("config")
    gather_discord = load_module("gather_discord")


def message(mid, time):
    return (
        f'<message id="{mid}" sender="ana" sender_id="discord:user/3" '
        f'time="{time}">hi</message>'
    )


class StubMcp:
    def __init__(self, local, platform):
        self.rows = {"inspect_messages": local, "fetch_history": platform}
        self.tools = []

    def call(self, tool, **_):
        self.tools.append(tool)
        return {"messages": "".join(self.rows[tool])}


class BackfillTests(unittest.TestCase):
    window = gather_discord.Window("2026-01-02T00:00:00Z", "2026-01-03T00:00:00Z")
    inside = (
        message("1", "2026-01-02T10:00:00Z"),
        message("2", "2026-01-02T11:00:00Z"),
    )
    before = (message("0", "2026-01-01T10:00:00Z"),)

    def gather(self, signal, local, platform):
        mcp = StubMcp(local, platform)
        _, stats = gather_discord.gather_channels(
            mcp, [("discord:1/2", "#c", signal)], self.window, 1, True
        )
        return "fetch_history" in mcp.tools, stats["#c"]["human_in_window"]

    def test_channel_with_no_local_row_in_window_is_backfilled(self):
        """A medium channel whose store holds only older rows gets the platform's."""
        self.assertEqual(self.gather("medium", self.before, self.inside), (True, 2))

    def test_medium_channel_with_local_rows_is_not_backfilled(self):
        """One local row in the window is enough to leave the platform alone."""
        self.assertEqual(
            self.gather("medium", self.inside[:1], self.inside), (False, 1)
        )

    def test_high_channel_is_always_backfilled(self):
        """A high channel takes the platform's rows beside its local ones."""
        self.assertEqual(self.gather("high", self.inside[:1], self.inside), (True, 2))


if __name__ == "__main__":
    unittest.main()
