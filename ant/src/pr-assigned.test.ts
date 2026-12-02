// An assigned pull request runs two skills: pr-assigned is the trigger, refine
// (vendored from kronael/tools) runs the audit loop and gives the verdict and
// the command that submits it. pr-assigned reads refine by path, so a renamed
// file or a moved section leaves the routine pointing at nothing, and no other
// test reads either file.

import { expect, test } from 'bun:test';
import fs from 'fs';
import path from 'path';

const SKILLS = path.join(import.meta.dir, '..', 'skills');
const read = (rel: string) => fs.readFileSync(path.join(SKILLS, rel), 'utf8');

test('pr-assigned hands the review to refine and refine carries the loop', () => {
  const trigger = read('pr-assigned/SKILL.md');
  expect(trigger).toContain('`/refine`');
  expect(trigger).toContain('`refine/converge.md`');
  expect(trigger).toContain('`refine/close.md` § Verdict');
  expect(read('refine/SKILL.md')).toContain('`converge.md`');
  expect(read('refine/SKILL.md')).toContain('`close.md`');
  expect(read('refine/converge.md')).toContain('## Rounds');
});

test('refine close.md § Verdict gives every event and the agent submit command', () => {
  const verdict = read('refine/close.md').split('## Verdict')[1] ?? '';
  for (const event of ['APPROVE', 'REQUEST_CHANGES', 'COMMENT']) {
    expect(verdict).toContain(`\`${event}\``);
  }
  expect(verdict).toMatch(/gh api repos\/\{owner\}\/\{repo\}\/pulls\/<n>\/reviews/);
  expect(verdict).toContain('commit_id=<sha>');
  expect(verdict).toContain('event=<EVENT>');
});

test('pr-assigned does not repeat the submit command', () => {
  const trigger = read('pr-assigned/SKILL.md');
  expect(trigger).not.toContain('/reviews');
  expect(trigger).not.toContain('-f event=');
});
