"""Builds the pages of a hub from its map file: one page per concept and the map of all of them."""

import argparse
import html
import math
import os
import re
import shutil
import sys
import tomllib
from dataclasses import dataclass, field
from datetime import date
from enum import StrEnum
from pathlib import Path
from string import Template
from urllib.parse import quote

TILE_WIDTH = 104
MAP_WIDTH = 340


class Kind(StrEnum):
    BROADER = 'broader'
    DEEPER = 'deeper'
    SIMILAR = 'similar'
    WITH = 'with'
    FAR = 'far'
    PICK = 'pick'


LABELS = {
    Kind.BROADER: 'Broader',
    Kind.DEEPER: 'Deeper',
    Kind.SIMILAR: 'Similar',
    Kind.WITH: 'Goes with',
    Kind.FAR: 'Far',
    Kind.PICK: 'Also',
}
CELLS = {
    Kind.BROADER: [1],
    Kind.DEEPER: [7, 8, 6],
    Kind.SIMILAR: [3, 5],
    Kind.WITH: [6, 2],
    Kind.FAR: [0],
    Kind.PICK: [2, 6, 8],
}


@dataclass(frozen=True)
class Tile:
    kind: Kind
    title: str
    why: str
    to: str = ''
    image: str = ''


@dataclass(frozen=True)
class Page:
    id: str
    title: str
    tldr: str
    text: str
    image: str = ''
    alt: str = ''
    tiles: list[Tile] = field(default_factory=list[Tile])


@dataclass(frozen=True)
class Aim:
    date: date
    text: str
    why: str


@dataclass(frozen=True)
class Hub:
    title: str
    url: str
    flavour: str
    assets: str
    aims: list[Aim]
    pages: list[Page]
    chat: str = ''
    meta: dict[str, str] = field(default_factory=dict[str, str])


@dataclass
class Place:
    title: str
    href: str
    image: str
    is_written: bool
    height: int
    x: float = 0
    y: float = 0


@dataclass(frozen=True)
class Line:
    start: str
    end: str
    kind: Kind


def read_hub(path: Path) -> Hub:
    data = tomllib.loads(path.read_text())
    pages = [
        Page(**page, tiles=[Tile(**tile | {'kind': Kind(tile['kind'])}) for tile in tiles])
        for page in data.pop('page')
        for tiles in [page.pop('tile', [])]
    ]
    aims = [Aim(**aim) for aim in data.pop('aim')]
    return Hub(**data, aims=aims, pages=pages)


def place_tiles(tiles: list[Tile]) -> dict[int, Tile]:
    cells: dict[int, Tile] = {}
    for tile in sorted(tiles, key=lambda tile: list(Kind).index(tile.kind)):
        cell = next((cell for cell in CELLS[tile.kind] if cell not in cells), None)
        if cell is None:
            raise ValueError(f'no cell left for {LABELS[tile.kind]}: {tile.title}')
        cells[cell] = tile
    return cells


def find_faults(hub: Hub, folder: Path) -> list[str]:
    ids = [page.id for page in hub.pages]
    faults = [f'{id}: two pages have this id' for id in sorted(set(ids)) if ids.count(id) > 1]
    for page in hub.pages:
        if not re.fullmatch(r'[a-z0-9-]+', page.id) or page.id == 'map':
            faults.append(f'{page.id}: an id is lowercase letters, digits and hyphens, and not "map"')
        if '](http' not in page.text:
            faults.append(f'{page.id}: the text names no source')
        for image in [page.image] + [tile.image for tile in page.tiles]:
            if image and not (folder / image).is_file():
                faults.append(f'{page.id}: no image {image}')
        if page.image and not page.alt:
            faults.append(f'{page.id}: the image has no alt text')
        for tile in page.tiles:
            if tile.to and '/' not in tile.to and tile.to not in ids:
                faults.append(f'{page.id}: {tile.title} leads to an unknown page {tile.to}')
        try:
            place_tiles(page.tiles)
        except ValueError as error:
            faults.append(f'{page.id}: {error}')
    reached = [ids[0]]
    for id in reached:
        reached += [
            tile.to
            for page in hub.pages
            if page.id == id
            for tile in page.tiles
            if tile.to in ids and tile.to not in reached
        ]
    faults += [f'{id}: no tile leads here' for id in ids if id not in reached]
    return faults


def to_request(hub: Hub, page: Page, tile: Tile) -> str:
    return f'Hub request: {hub.title}\nPage: {to_url(hub, page)}\nExplore: {LABELS[tile.kind]}: {tile.title}'


def to_url(hub: Hub, page: Page) -> str:
    return hub.url if page is hub.pages[0] else f'{hub.url}{page.id}/'


def to_href(hub: Hub, id: str, root: str) -> str:
    if id == hub.pages[0].id:
        return root or './'
    return f'{root}{id}/'


def render_text(text: str) -> str:
    paragraphs = [html.escape(part.strip()) for part in text.strip().split('\n\n')]
    linked = [re.sub(r'\[([^\]]+)\]\(([^)\s]+)\)', r'<a href="\2">[\1]</a>', part) for part in paragraphs]
    return '\n'.join(f'<p>{part}</p>' for part in linked)


def render_image(image: str, alt: str, root: str) -> str:
    if not image:
        return ''
    return f'<img src="{root}{html.escape(image)}" alt="{html.escape(alt)}">'


def render_tile(hub: Hub, tile: Tile, root: str) -> str:
    target = next((page for page in hub.pages if page.id == tile.to), None)
    image = render_image(tile.image or (target.image if target else ''), '', root)
    body = (
        f'{image}<small>{LABELS[tile.kind]}</small><b>{html.escape(tile.title)}</b><span>{html.escape(tile.why)}</span>'
    )
    if target:
        return f'<a class="hub-tile" href="{to_href(hub, target.id, root)}">{body}</a>'
    if tile.to:
        return f'<a class="hub-tile" href="{html.escape(tile.to)}">{body}</a>'
    if not hub.chat:
        return f'<div class="hub-tile hub-new">{body}</div>'
    value = html.escape(f'{LABELS[tile.kind]}: {tile.title}')
    return f'<label class="hub-tile hub-new"><input type="checkbox" value="{value}">{body}</label>'


def render_compass(hub: Hub, page: Page, root: str) -> str:
    cells = place_tiles(page.tiles)
    rows: list[str] = []
    for cell in range(9):
        if cell == 4:
            rows.append(f'<div class="hub-here"><small>You are here</small><b>{html.escape(page.title)}</b></div>')
        elif cell in cells:
            rows.append(render_tile(hub, cells[cell], root))
        else:
            rows.append('<i></i>')
    return '\n'.join(rows)


def read_places(hub: Hub) -> tuple[dict[str, Place], list[Line]]:
    places = {
        page.id: Place(page.title, to_href(hub, page.id, '../'), page.image, True, 92 if page.image else 56)
        for page in hub.pages
    }
    lines: list[Line] = []
    for page in hub.pages:
        for tile in page.tiles:
            key = tile.to or tile.title
            if key not in places:
                ask = f'{hub.chat}?text={quote(to_request(hub, page, tile))}' if hub.chat else ''
                places[key] = Place(tile.title, tile.to or ask, tile.image, bool(tile.to), 92 if tile.image else 56)
            if not any({line.start, line.end} == {page.id, key} for line in lines):
                lines.append(Line(page.id, key, tile.kind))
    return places, lines


def is_apart(one: Place, two: Place) -> bool:
    return abs(one.x - two.x) >= TILE_WIDTH + 12 or abs(one.y - two.y) >= (one.height + two.height) / 2 + 22


def set_positions(places: dict[str, Place], lines: list[Line]) -> float:
    boxes = list(places.values())
    for i, place in enumerate(boxes):
        place.x = MAP_WIDTH / 2 + 30 * math.sqrt(i) * math.cos(i * 2.4)
        place.y = 30 * math.sqrt(i) * math.sin(i * 2.4)
    for step in range(600):
        heat = 1 - step / 600
        for i, one in enumerate(boxes):
            for two in boxes[:i]:
                dx, dy = one.x - two.x, one.y - two.y
                push = 900 * heat / (dx * dx + dy * dy + 100)
                one.x, one.y = one.x + push * dx, one.y + push * dy
                two.x, two.y = two.x - push * dx, two.y - push * dy
        for line in lines:
            start, end = places[line.start], places[line.end]
            dx, dy = end.x - start.x, end.y - start.y
            pull = 0.1 * heat * (1 - 110 / (math.hypot(dx, dy) + 1))
            start.x, start.y = start.x + pull * dx, start.y + pull * dy
            end.x, end.y = end.x - pull * dx, end.y - pull * dy
        for place in boxes:
            place.x = min(max(place.x, TILE_WIDTH / 2), MAP_WIDTH - TILE_WIDTH / 2)
    boxes.sort(key=lambda place: place.y)
    for i, place in enumerate(boxes):
        place.y = place.height / 2
        while not all(is_apart(place, other) for other in boxes[:i]):
            place.y += 2
    return max(place.y + place.height / 2 for place in boxes)


def render_map(hub: Hub) -> str:
    places, lines = read_places(hub)
    height = set_positions(places, lines)
    strokes = ''.join(
        f'<line x1="{places[line.start].x:.0f}" y1="{places[line.start].y:.0f}"'
        f' x2="{places[line.end].x:.0f}" y2="{places[line.end].y:.0f}"'
        f'{" stroke-dasharray='3 5'" if line.kind is Kind.FAR else ""}/>'
        for line in lines
    )
    rows = [
        f'<svg viewBox="0 0 {MAP_WIDTH} {height:.0f}" preserveAspectRatio="none" aria-hidden="true">{strokes}</svg>'
    ]
    for place in places.values():
        tag = 'a' if place.href else 'div'
        href = f' href="{html.escape(place.href)}"' if place.href else ''
        rows.append(
            f'<{tag} class="hub-place{"" if place.is_written else " hub-new"}"{href}'
            f' style="left:{100 * place.x / MAP_WIDTH:.1f}%;top:{place.y:.0f}px;height:{place.height}px">'
            f'{render_image(place.image, "", "../")}<b>{html.escape(place.title)}</b></{tag}>'
        )
    return f'<div class="hub-map" style="height:{height:.0f}px">{"".join(rows)}</div>'


def render_ask(hub: Hub, page: Page) -> str:
    if not hub.chat:
        return ''
    opening = html.escape(f'Hub request: {hub.title}\nPage: {to_url(hub, page)}')
    return (
        f'<form id="ask" action="{html.escape(hub.chat)}" target="_blank" data-opening="{opening}">'
        '<input type="hidden" name="text">'
        '<label for="words">Tick the dashed tiles you want, or write what you look for</label>'
        '<textarea id="words" rows="3"></textarea>'
        '<button>Send</button> <output></output></form>'
    )


def write_hub(hub: Hub, folder: Path, out: Path) -> None:
    template = Template((Path(__file__).parent / 'page.html').read_text())
    meta = ''.join(
        f'<meta name="{html.escape(name)}" content="{html.escape(value)}">\n' for name, value in hub.meta.items()
    )
    for page in hub.pages:
        root = '' if page is hub.pages[0] else '../'
        path = out / 'index.html' if page is hub.pages[0] else out / page.id / 'index.html'
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(
            template.substitute(
                meta=meta,
                assets=hub.assets,
                title=html.escape(page.title),
                back=f'<a href="{root}map/" class="back-btn">map</a>',
                tldr=html.escape(page.tldr),
                body=f'{render_image(page.image, page.alt, root)}\n{render_text(page.text)}\n'
                f'<nav class="hub-compass" aria-label="Where next">\n{render_compass(hub, page, root)}\n</nav>\n'
                f'{render_ask(hub, page)}',
            )
        )
        for image in [page.image] + [tile.image for tile in page.tiles]:
            if image:
                (out / image).parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(folder / image, out / image)
    (out / 'map').mkdir(parents=True, exist_ok=True)
    (out / 'map' / 'index.html').write_text(
        template.substitute(
            meta=meta,
            assets=hub.assets,
            title=html.escape(f'Map: {hub.title}'),
            back='<a href="../" class="back-btn">start</a>',
            tldr='Every place so far. Dashed places are not written yet: tap one to ask for it.',
            body=render_map(hub),
        )
    )


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('map', type=Path, help='the map file, map.toml')
    parser.add_argument('out', type=Path, help='the folder the pages go to')
    args = parser.parse_args()
    hub = read_hub(args.map)
    folder = args.map.parent
    faults = find_faults(hub, folder)
    if faults:
        print('\n'.join(faults), file=sys.stderr)
        return 1
    write_hub(hub, folder, args.out)
    print(f'{len(hub.pages)} pages and the map: {os.fspath(args.out)}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
