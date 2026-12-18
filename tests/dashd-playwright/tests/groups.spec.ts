import { test, expect, asUser } from './_helpers';

// groups.spec — list, create, settings save, delete. Each test uses a
// distinct folder name so reruns + parallel ordering stay isolated.

test.describe('groups', () => {
  test.beforeEach(async ({ context }) => {
    await asUser(context, 'testadmin');
  });

  test('list renders the seeded inbox', async ({ page }) => {
    await page.goto('/dash/groups/');
    await expect(page.locator('h1')).toHaveText('Groups');
    await expect(
      page.locator('details summary', { hasText: 'inbox' }),
    ).toHaveCount(1);
  });

  test('a group URL opens that group expanded, the others closed', async ({
    page,
  }) => {
    await page.goto('/dash/groups/inbox');
    await expect(page.locator('details#g-inbox')).toHaveAttribute('open', '');
    await expect(page.locator('details:not(#g-inbox)[open]')).toHaveCount(0);
  });

  test('a group with no counted messages shows a dash, not a zero', async ({
    page,
  }) => {
    await page.goto('/dash/groups/');
    await expect(page.locator('details#g-main summary')).toContainText('— msgs');
    await expect(page.locator('details#g-main summary')).not.toContainText('0 msgs');
  });

  test('create new group via form, appears in list', async ({ page }) => {
    const folder = `pwgrp-${Date.now()}`;
    await page.goto('/dash/groups/new');
    await page.locator('input[name="folder"]').fill(folder);
    await page.locator('select[name="product"]').selectOption('assistant');
    await Promise.all([
      page.waitForURL('**/dash/groups/'),
      page.locator('button[type="submit"]', { hasText: 'create' }).click(),
    ]);
    await expect(page.locator('body')).toContainText(folder);
  });

  test('settings page renders form for seeded group', async ({ page }) => {
    await page.goto('/dash/groups/inbox/settings');
    await expect(page.locator('h1')).toContainText('Settings');
    await expect(
      page.locator('input[name="observe_window_messages"]'),
    ).toBeVisible();
    await expect(
      page.locator('input[name="observe_window_chars"]'),
    ).toBeVisible();
  });

  test('settings: checkboxes sit left of their label on one line, fields have plain labels', async ({
    page,
  }) => {
    await page.goto('/dash/groups/inbox/settings');
    for (const name of ['harness_default', 'open']) {
      const box = page.locator(`input[type="checkbox"][name="${name}"]`);
      const label = page.locator('label', { has: box });
      const b = (await box.boundingBox())!;
      const l = (await label.boundingBox())!;
      const textStart = await label.evaluate((el) => {
        const r = document.createRange();
        const t = [...el.childNodes].find((n) => n.nodeType === 3 && n.textContent!.trim())!;
        r.selectNodeContents(t);
        return r.getBoundingClientRect();
      });
      expect(b.x, `${name} sits at the label's left edge`).toBeLessThan(textStart.x);
      expect(Math.abs(b.y + b.height / 2 - (textStart.y + textStart.height / 2)), `${name} on the text's line`).toBeLessThan(10);
      expect(l.height, `${name} label is one block`).toBeLessThan(60);
    }
    await expect(page.locator('body')).toContainText('Characters per observation');
    await expect(page.locator('body')).not.toContainText('observe_window_chars');
    await expect(page.locator('label', { hasText: 'Use instance defaults' })).toBeVisible();
  });

  test('settings: the delete section only describes the host command', async ({ page }) => {
    await page.goto('/dash/groups/inbox/settings');
    await expect(page.locator('form[action$="/delete"]')).toHaveCount(0);
  });

  test('settings save persists across reload', async ({ page, context }) => {
    // create a dedicated group so we don't trample inbox
    const folder = `pwset-${Date.now()}`;
    const create = await context.request.post('/dash/groups/new', {
      form: { folder, product: 'assistant' },
      maxRedirects: 0,
    });
    expect(create.status()).toBe(303);

    await page.goto(`/dash/groups/${folder}/settings`);
    const winMsgs = page.locator('input[name="observe_window_messages"]');
    await winMsgs.fill('17');
    const owChars = page.locator('input[name="observe_window_chars"]');
    await owChars.fill('1234');
    await Promise.all([
      page.waitForURL(`**/dash/groups/${folder}/settings`),
      page.locator('button[type="submit"]', { hasText: 'save' }).click(),
    ]);
    await expect(winMsgs).toHaveValue('17');
    await expect(owChars).toHaveValue('1234');

    // reload + re-assert
    await page.reload();
    await expect(
      page.locator('input[name="observe_window_messages"]'),
    ).toHaveValue('17');
    await expect(
      page.locator('input[name="observe_window_chars"]'),
    ).toHaveValue('1234');
  });

  test('the dashboard does not delete: it prints the host command and a POST changes nothing', async ({
    page,
    context,
  }) => {
    const folder = `pwdel-${Date.now()}`;
    const create = await context.request.post('/dash/groups/new', {
      form: { folder, product: 'assistant' },
      maxRedirects: 0,
    });
    expect(create.status()).toBe(303);

    await page.goto(`/dash/groups/${folder}/settings`);
    await page.locator('summary', { hasText: 'Delete this group' }).click();
    await expect(page.locator('pre code')).toContainText(`group -i`);
    await expect(page.locator('pre code')).toContainText(`rm ${folder}`);
    await expect(page.locator('button', { hasText: /delete/i })).toHaveCount(0);

    const post = await context.request.post(`/dash/groups/${folder}/delete`, {
      maxRedirects: 0,
    });
    expect(post.status()).toBe(409);
    await page.goto('/dash/groups/');
    await expect(page.locator(`details#g-${folder}`)).toHaveCount(1);
  });
});
