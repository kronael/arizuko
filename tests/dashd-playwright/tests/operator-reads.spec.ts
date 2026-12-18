import { test, expect, asUser, asOperator } from './_helpers';

// operator-reads.spec — the four operator-only read surfaces that had no
// coverage: audit, usage, packages.
//
// They share one shape (operator gate → render from routd.db) so they share a
// file; each still asserts its own content, not merely a 200.

test.describe('operator read surfaces', () => {
  test.beforeEach(async ({ context }) => {
    await asOperator(context);
  });

  test('/dash/audit/ renders the log with its columns', async ({ page }) => {
    const resp = await page.goto('/dash/audit/');
    expect(resp?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveText('Audit');
    const body = page.locator('body');
    const heads = await page.locator('thead th').allTextContents();
    expect(heads).toEqual([
      'Time',
      'Category',
      'Action',
      'Actor',
      'Folder',
      'Outcome',
      'Resource',
      'Details',
    ]);
    await expect(body).toContainText('group.create');
    // Source, surface and params sit behind one disclosure, so the table fits.
    const more = page
      .locator('tbody tr', { hasText: 'group.create' })
      .first()
      .locator('details');
    await expect(more.locator('dd').first()).toBeHidden();
    await more.locator('summary').click();
    await expect(more).toContainText('product=assistant');
    await expect(more).toContainText('dash');
  });

  test('/dash/audit/ filters are labelled and narrow the log', async ({ page }) => {
    await page.goto('/dash/audit/');
    await expect(page.getByLabel('Category')).toBeVisible();
    await expect(page.getByLabel('Actor')).toBeVisible();
    await expect(page.getByLabel('Folder')).toBeVisible();
    await page.getByLabel('Actor').fill('nobody-at-all');
    await page.getByRole('button', { name: 'filter' }).click();
    await expect(page).toHaveURL(/actor=nobody-at-all/);
    await expect(page.getByLabel('Actor')).toHaveValue('nobody-at-all');
  });

  test('/dash/usage/ renders the per-group and volume sections', async ({
    page,
  }) => {
    const resp = await page.goto('/dash/usage/');
    expect(resp?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveText('Usage');
    await expect(page.locator('body')).toContainText('Per-group');
    await expect(page.locator('body')).toContainText('7-day volume');
  });

  test('/dash/packages/ renders the installed-package table', async ({
    page,
  }) => {
    const resp = await page.goto('/dash/packages/');
    expect(resp?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveText('Packages');
    const body = page.locator('body');
    // The folder column is load-bearing: instance-wide and blended-into-a-group
    // are different facts and must not read as the same one.
    await expect(body).toContainText('folder');
    await expect(body).toContainText('revision');
  });

  for (const path of ['/dash/audit/', '/dash/usage/', '/dash/packages/']) {
    test(`${path} is operator-only`, async ({ context }) => {
      await asUser(context, 'github:regular');
      expect((await context.request.get(path)).status()).toBe(403);
    });

    test(`${path} rejects the unauthenticated`, async ({ context }) => {
      await context.setExtraHTTPHeaders({});
      expect((await context.request.get(path)).status()).toBe(401);
    });
  }
});
