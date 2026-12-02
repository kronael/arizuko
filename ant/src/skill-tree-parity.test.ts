// The p5js, excalidraw, manim, ascii-video, ascii-art and popular-web-designs
// trees live once, inside the `create` router. They also existed as top-level
// skills, and the two copies split: the top-level export-frames.js pinned
// puppeteer to the image's apt-installed chromium, the create copy did not, so
// a sketch exported through /create tried to download puppeteer's bundled
// build, which the egress allowlist (anthropic.com only, default deny)
// refuses.

import { test, expect } from 'bun:test';
import fs from 'fs';
import path from 'path';

const SKILLS = path.join(import.meta.dir, '..', 'skills');

test('the create modes have no top-level copy to drift from', () => {
  const copies = ['p5js', 'excalidraw', 'manim-video', 'ascii-video', 'ascii-art', 'popular-web-designs']
    .filter((name) => fs.existsSync(path.join(SKILLS, name)));
  expect(copies).toEqual([]);
});

test('p5js: export-frames.js pins chromium instead of downloading it', () => {
  const script = fs.readFileSync(path.join(SKILLS, 'create/art/p5js/scripts/export-frames.js'), 'utf8');
  expect(script).toContain("process.env.PUPPETEER_EXECUTABLE_PATH || '/usr/bin/chromium'");
});

test('create mode files name only tools the agent has', () => {
  const hermesOnly = /\b(write_file|skill_view|browser_vision|browser_navigate)\b/;
  const offenders: string[] = [];
  const walk = (dir: string) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.name.endsWith('.md') && hermesOnly.test(fs.readFileSync(full, 'utf8'))) {
        offenders.push(path.relative(SKILLS, full));
      }
    }
  };
  walk(path.join(SKILLS, 'create'));
  expect(offenders).toEqual([]);
});
