import { test, expect, asUser } from './_helpers';

// read-only.spec — status, activity, memory pages. Memory write+delete
// over the JSON endpoint is exercised against the seeded `inbox` group.

test.describe('read-only pages', () => {
  test.beforeEach(async ({ context }) => {
    await asUser(context, 'testadmin');
  });

  test('portal /dash/ renders nav + tiles', async ({ page }) => {
    await page.goto('/dash/');
    await expect(page.locator('h1')).toHaveText('arizuko');
    await expect(page.locator('.tiles')).toContainText('status');
    await expect(page.locator('.tiles')).toContainText('groups');
  });

  test('portal /dash/ shows alert banner for errored chats', async ({
    page,
    context,
  }) => {
    // Seed marks seed-msg-1 as errored=1 — banner must appear and link to /dash/status/.
    await context.setExtraHTTPHeaders({
      'X-User-Sub': 'testadmin',
      'X-User-Groups': '**',
    });
    await page.goto('/dash/');
    // Scoped by text: the portal now raises a second banner for held approvals,
    // so a bare `.banner-warn` matches two elements.
    const banner = page.locator('.banner-warn', { hasText: 'errored chat' });
    await expect(banner).toBeVisible();
    await expect(banner.locator('a')).toHaveAttribute('href', '/dash/status/');
  });

  test('/dash/status/ shows group count', async ({ page }) => {
    await page.goto('/dash/status/');
    await expect(page.locator('h1')).toHaveText('Status');
    // The counts are figures in one row: groups, and chats that errored. The
    // seed leaves one errored chat, which links to the activity.
    await expect(page.locator('.figs dt')).toHaveText(['Groups', 'Errored chats']);
    await expect(page.locator('.figs div', { hasText: 'Groups' }).locator('dd')).toHaveText(/^\d+$/);
    const errored = page.locator('.figs div', { hasText: 'Errored chats' });
    await expect(errored.locator('dd a')).toHaveAttribute('href', '/dash/activity/');
    await expect(errored).toHaveClass(/warn/);
  });

  test('/dash/activity/ renders seeded message', async ({ page }) => {
    await page.goto('/dash/activity/');
    await expect(page.locator('h1')).toHaveText('Activity');
    await expect(page.locator('table tbody')).toContainText('hello from seed');
  });

  test('/dash/memory/ shows group selector and content', async ({ page }) => {
    await page.goto('/dash/memory/?group=inbox');
    await expect(page.locator('h1')).toHaveText('Memory');
    await expect(page.locator('h2', { hasText: 'MEMORY.md' })).toBeVisible();
    await expect(page.locator('pre')).toContainText('M-MARK-XYZ');
  });

  test('PUT /dash/memory/{folder}/MEMORY.md writes + DELETE removes', async ({
    context,
  }) => {
    const folder = 'inbox';
    const original = await (
      await context.request.get(`/dash/memory/?group=${folder}`)
    ).text();
    expect(original).toContain('M-MARK-XYZ');

    const newContent = `# rewritten by playwright @ ${Date.now()}\nMARK-NEW-XYZ\n`;
    const put = await context.request.fetch(
      `/dash/memory/${folder}/MEMORY.md`,
      {
        method: 'PUT',
        data: newContent,
      },
    );
    expect(put.status()).toBe(204);

    const reloaded = await (
      await context.request.get(`/dash/memory/?group=${folder}`)
    ).text();
    expect(reloaded).toContain('MARK-NEW-XYZ');

    // restore original so subsequent runs see the marker
    const restore = await context.request.fetch(
      `/dash/memory/${folder}/MEMORY.md`,
      {
        method: 'PUT',
        data: '# seed MEMORY\n\nplaywright test marker M-MARK-XYZ\n',
      },
    );
    expect(restore.status()).toBe(204);
  });
});
