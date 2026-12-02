// An assigned pull request runs two skills: pr-assigned is the trigger and
// submits the review, refine runs the audit loop and names the verdict. Each
// reads the other by path, so a renamed file or a dropped event leaves the
// routine pointing at nothing, and no other test reads either file.

import { expect, test } from 'bun:test';
import fs from 'fs';
import path from 'path';

const SKILLS = path.join(import.meta.dir, '..', 'skills');
const read = (rel: string) => fs.readFileSync(path.join(SKILLS, rel), 'utf8');

test('pr-assigned hands the review to refine and refine carries the loop', () => {
  expect(read('pr-assigned/SKILL.md')).toContain('`/refine`');
  expect(read('pr-assigned/SKILL.md')).toContain('`refine/converge.md`');
  expect(read('refine/SKILL.md')).toContain('`converge.md`');
});

test('pr-assigned submits every event the refine verdict names', () => {
  const submit = read('pr-assigned/SKILL.md');
  const verdict = read('refine/converge.md').split('## Verdict')[1] ?? '';
  for (const event of ['APPROVE', 'REQUEST_CHANGES']) {
    expect(verdict).toContain(`\`${event}\``);
    expect(submit).toContain(`-f event=${event}`);
  }
  expect(submit).toContain('-f event=COMMENT');
  expect(submit).toContain('commit_id=');
});
