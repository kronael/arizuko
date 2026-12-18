import { test } from './_helpers';
import { asOperator, asUser } from './_helpers';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';

// shots.spec — before/after screenshots of every dash page, at 1440 and 375 px,
// light and dark. Off unless SHOTS_DIR names a directory:
//
//   SHOTS_DIR=/path/refine-shots SHOTS_TAG=before npx playwright test shots
//
// Files are <SHOTS_TAG>-<page>-<width>-<theme>-<who>.png.

const dir = process.env.SHOTS_DIR;
// PAGES is built at load: DASHD_ROUTD_URL is set by global-setup before workers start.
const tag = process.env.SHOTS_TAG ?? 'after';

const PAGES: Array<[string, string]> = [
  ['hub', '/dash/'],
  ['status', '/dash/status/'],
  ['tasks', '/dash/tasks/'],
  ['activity', '/dash/activity/'],
  ['groups', '/dash/groups/'],
  ['group-settings', '/dash/groups/inbox/settings'],
  ['group-new', '/dash/groups/new'],
  ['grants', '/dash/groups/inbox/grants'],
  ['tools', '/dash/groups/inbox/tools'],
  ['tokens', '/dash/tokens/inbox/'],
  ['routes', '/dash/routes/'],
  ['memory', '/dash/memory/'],
  ['profile', '/dash/profile/'],
  ['connections', '/dash/me/connections'],
  ['services', '/dash/services/'],
  ['packages', '/dash/packages/'],
  ['invites', '/dash/invites/'],
  ['approvals', '/dash/approvals/'],
  ['usage', '/dash/usage/'],
  ['engagement', '/dash/engagement/'],
  ['turn-control', '/dash/turn-control/'],
  ['github', '/dash/github_sources/'],
  ['audit', '/dash/audit/'],
  // routd serves its own page; the other daemons are not booted here.
  ['routd', `${process.env.DASHD_ROUTD_URL ?? ''}/dash/routd/`],
];

test.describe('screenshots', () => {
  test.skip(!dir, 'SHOTS_DIR unset');
  test.setTimeout(300_000);

  for (const [width, height] of [
    [1440, 900],
    [375, 812],
  ]) {
    for (const scheme of ['light', 'dark'] as const) {
      test(`${width} ${scheme}`, async ({ browser }) => {
        mkdirSync(dir!, { recursive: true });
        const ctx = await browser.newContext({
          viewport: { width, height },
          colorScheme: scheme,
        });
        await asOperator(ctx);
        const page = await ctx.newPage();
        for (const [name, path] of PAGES) {
          await page.goto(path);
          await page.screenshot({
            path: join(dir!, `${tag}-${name}-${width}-${scheme}-op.png`),
          });
        }
        if (scheme === 'light') {
          await asUser(ctx, 'testuser');
          for (const [name, path] of PAGES.slice(0, 1)) {
            await page.goto(path);
            await page.screenshot({
              path: join(dir!, `${tag}-${name}-${width}-${scheme}-user.png`),
            });
          }
        }
        await ctx.close();
      });
    }
  }
});
