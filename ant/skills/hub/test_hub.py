# pyright: basic
import subprocess
import sys
from pathlib import Path

import pytest

MAP = """\
title = "Chairs"
url = "https://example.com/chairs/"
flavour = "shopping"
assets = "/assets/"
chat = "https://t.me/a_bot"

[[aim]]
date = 2027-01-02
text = "A chair"
why = "First aim"

[[page]]
id = "chairs"
title = "Office <chairs>"
tldr = "Fit first."
text = "Fit matters [test](https://example.com/test)."

[[page.tile]]
kind = "deeper"
title = "Mesh"
why = "Cooler."
to = "mesh"

[[page.tile]]
kind = "far"
title = "Hammock"
why = "It also carries you."

[[page]]
id = "mesh"
title = "Mesh chairs"
tldr = "Cool."
image = "mesh.png"
alt = "A mesh chair"
text = "Air passes [maker](https://example.com/maker)."

[[page.tile]]
kind = "similar"
title = "Wood"
why = "Also airy."
to = "/pub/wood/"
"""


@pytest.fixture
def build(tmp_path):
    (tmp_path / 'mesh.png').write_bytes(b'png')

    def run(text):
        (tmp_path / 'map.toml').write_text(text)
        script = Path(__file__).with_name('hub.py')
        command = [sys.executable, script, tmp_path / 'map.toml', tmp_path / 'out']
        return subprocess.run(command, check=False, capture_output=True, text=True), tmp_path / 'out'

    return run


def test_pages_link_to_each_other_and_offer_the_unwritten_place(build):
    result, out = build(MAP)
    assert result.returncode == 0, result.stderr
    start = (out / 'index.html').read_text()
    assert '<h1>Office &lt;chairs&gt;</h1>' in start
    assert '<a href="https://example.com/test">[test]</a>' in start
    assert '<a class="hub-tile" href="mesh/"><img src="mesh.png"' in start
    assert '<input type="checkbox" value="Far: Hammock">' in start
    assert 'action="https://t.me/a_bot"' in start
    mesh = (out / 'mesh' / 'index.html').read_text()
    assert '<img src="../mesh.png" alt="A mesh chair">' in mesh
    assert '<a class="hub-tile" href="/pub/wood/">' in mesh
    assert (out / 'mesh.png').read_bytes() == b'png'


def test_map_shows_every_place_once_and_asks_for_the_unwritten_one(build):
    _, out = build(MAP)
    places = (out / 'map' / 'index.html').read_text()
    assert places.count('<a class="hub-place') == 4
    assert 'href="../mesh/"' in places
    assert 'https://t.me/a_bot?text=Hub%20request%3A%20Chairs%0APage%3A%20https%3A//example.com/chairs/' in places


def test_without_a_chat_nothing_asks(build):
    result, out = build(MAP.replace('chat = "https://t.me/a_bot"\n', ''))
    assert result.returncode == 0, result.stderr
    start = (out / 'index.html').read_text()
    assert '<form' not in start
    assert '<div class="hub-tile hub-new">' in start


@pytest.mark.parametrize(
    ('old', 'new', 'fault'),
    [
        ('to = "mesh"', 'to = "mash"', 'chairs: Mesh leads to an unknown page mash'),
        ('to = "mesh"\n', '', 'mesh: no tile leads here'),
        ('[test](https://example.com/test)', '', 'chairs: the text names no source'),
        ('image = "mesh.png"', 'image = "no.png"', 'mesh: no image no.png'),
        ('id = "mesh"', 'id = "chairs"', 'chairs: two pages have this id'),
        (
            '[[page.tile]]\nkind = "far"',
            '[[page.tile]]\nkind = "far"\ntitle = "Boat"\nwhy = "x"\n\n[[page.tile]]\nkind = "far"',
            'chairs: no cell left for Far',
        ),
    ],
)
def test_a_wrong_map_is_named_and_nothing_is_written(build, old, new, fault):
    assert old in MAP
    result, out = build(MAP.replace(old, new, 1))
    assert result.returncode == 1
    assert fault in result.stderr
    assert not out.exists()
