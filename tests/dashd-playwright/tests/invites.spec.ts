import { test, expect, asUser, asOperator } from './_helpers';

// invites.spec — /dash/invites/ list + create + revoke.
// Seed: onbod.db exists, testadmin is operator (admin on **).

test.describe('invites', () => {
  test.beforeEach(async ({ context }) => {
    await asOperator(context);
  });

  test('GET lists each invite by its ref with target, uses and a revoke', async ({
    page,
  }) => {
    await page.goto('/dash/invites/');
    await expect(page.locator('h1')).toHaveText('Invites');
    const row = page.locator('tbody tr', { hasText: 'seedinvite0001' });
    await expect(row).toContainText('inbox');
    await expect(row).toContainText('1 / 3');
    await expect(row.locator('td').nth(2)).toContainText('testadmin');
    await expect(
      row.locator('form[action="/dash/invites/seedinvite0001/revoke"] button'),
    ).toHaveText('revoke');
    // The list holds refs, never a redeemable token.
    await expect(page.locator('body')).not.toContainText('/invite/');
  });

  test('the create form labels every field and defaults to one use', async ({
    page,
  }) => {
    await page.goto('/dash/invites/');
    await expect(page.getByLabel('Target glob')).toBeVisible();
    await expect(page.getByLabel('Max uses')).toHaveValue('1');
    await expect(page.getByLabel('Expires (optional)')).toBeVisible();
  });

  // Creating an invite renders the link ONCE and returns 200 — it does not
  // redirect back to the list, because the raw bearer is shown here and nowhere
  // else. Every read surface afterwards carries only the ref. The suite tested
  // a 303-then-find-the-token flow that the page stopped doing.
  test('create renders the one-time link and a ref, and returns 200', async ({
    context,
  }) => {
    const res = await context.request.post('/dash/invites/', {
      form: { target_glob: 'inbox', max_uses: '1' },
      maxRedirects: 0,
    });
    expect(res.status(), await res.text()).toBe(200);
    const html = await res.text();
    expect(html).toContain('Invite created');
    expect(html).toContain('not shown again');
    expect(html).toMatch(/\/invite\/[0-9a-f]{16,}/);

    // The list carries refs, never the bearer.
    const raw = html.match(/\/invite\/([0-9a-f]{16,})/)![1];
    const list = await (await context.request.get('/dash/invites/')).text();
    expect(list, 'the raw token must never reach a read surface').not.toContain(
      raw,
    );

    // cleanup
    const ref = html.match(/Ref \(for revoking\): <code>([^<]+)<\/code>/)![1];
    await context.request.post(`/dash/invites/${ref}/revoke`, {
      maxRedirects: 0,
    });
  });

  test('revoke by ref → 303, and the invite is gone from the store', async ({
    context,
  }) => {
    const create = await context.request.post('/dash/invites/', {
      form: { target_glob: 'inbox', max_uses: '2' },
      maxRedirects: 0,
    });
    expect(create.status(), await create.text()).toBe(200);
    const ref = (await create.text()).match(/Ref \(for revoking\): <code>([^<]+)<\/code>/)![1];

    const revoke = await context.request.post(`/dash/invites/${ref}/revoke`, {
      maxRedirects: 0,
    });
    expect(revoke.status()).toBe(303);

    // The same ref no longer exists: a second revoke says so.
    const again = await context.request.post(`/dash/invites/${ref}/revoke`, {
      maxRedirects: 0,
    });
    expect(again.status()).toBe(404);
  });

  test('non-operator → 403', async ({ context }) => {
    await asUser(context, 'stranger');
    const r = await context.request.get('/dash/invites/');
    expect(r.status()).toBe(403);
  });

  test('unauthenticated → 401', async ({ context }) => {
    await context.setExtraHTTPHeaders({});
    const r = await context.request.get('/dash/invites/');
    expect(r.status()).toBe(401);
  });
});
