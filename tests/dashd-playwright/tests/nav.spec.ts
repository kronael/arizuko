import { test, expect, asUser, asOperator } from './_helpers';

// nav.spec — the way in.
//
// Every other spec navigates by typing a URL, so the suite proved the PAGES
// worked while proving nothing about whether an operator can reach them. The
// top nav is built from `dashNavFor`, which reads X-User-Groups DIRECTLY —
// unlike page access, which falls back to an ACL read. A suite that sent only
// X-User-Sub therefore rendered every operator link hidden, and "there is no
// link to click" was invisible to it.

// Mirrors theme.NavLinks — keep in sync with it, not the reverse. `h1` is the
// page's own title where it differs from the rail label.
type Link = { href: string; label: string; h1?: string };
const SCOPED: Link[] = [
  { href: '/dash/', label: 'arizuko' },
  { href: '/dash/status/', label: 'status' },
  { href: '/dash/tasks/', label: 'tasks' },
  { href: '/dash/activity/', label: 'activity' },
  { href: '/dash/groups/', label: 'groups' },
  { href: '/dash/routes/', label: 'routes' },
  { href: '/dash/github_sources/', label: 'GitHub sources' },
  { href: '/dash/approvals/', label: 'approvals' },
  { href: '/dash/memory/', label: 'memory' },
];
const OPERATOR: Link[] = [
  { href: '/dash/services/', label: 'services' },
  { href: '/dash/packages/', label: 'packages' },
  { href: '/dash/invites/', label: 'invites' },
  { href: '/dash/audit/', label: 'audit' },
  { href: '/dash/usage/', label: 'usage' },
  { href: '/dash/engagement/', label: 'engagement' },
  { href: '/dash/turn-control/', label: 'waiting turns', h1: 'Waiting turns' },
];

test.describe('top nav', () => {
  test('operator sees every nav link', async ({
    page,
    context,
  }) => {
    await asOperator(context);
    await page.goto('/dash/');
    for (const l of [...SCOPED, ...OPERATOR]) {
      await expect(
        page.locator(`nav a[href="${l.href}"]`),
        `nav link ${l.label}`,
      ).toHaveCount(1);
    }
  });

  test('every operator nav link actually opens its page', async ({
    page,
    context,
  }) => {
    await asOperator(context);
    for (const l of OPERATOR) {
      const resp = await page.goto(l.href);
      expect(resp?.status(), `${l.href} status`).toBe(200);
      // Heading case is the page's own (Services vs services) — the nav label
      // is the link text, not a promise about the h1.
      await expect(page.locator('h1'), `${l.href} heading`).toHaveText(
        new RegExp(`^${l.h1 ?? l.label}$`, 'i'),
      );
    }
  });

  test('every scoped nav link opens its page', async ({ page, context }) => {
    await asOperator(context);
    for (const l of SCOPED) {
      const resp = await page.goto(l.href);
      expect(resp?.status(), `${l.href} status`).toBe(200);
    }
  });

  test('a non-operator gets the scoped links and none of the operator ones', async ({
    page,
    context,
  }) => {
    await asUser(context, 'testuser', ['inbox']);
    await page.goto('/dash/');
    for (const l of SCOPED) {
      await expect(
        page.locator(`nav a[href="${l.href}"]`),
        `nav link ${l.label}`,
      ).toHaveCount(1);
    }
    for (const l of OPERATOR) {
      await expect(
        page.locator(`nav a[href="${l.href}"]`),
        `hidden link ${l.label}`,
      ).toHaveCount(0);
    }
  });

  test('the chat rail link leaves dashd for the chat page', async ({
    page,
    context,
  }) => {
    await asOperator(context);
    await page.goto('/dash/');
    const chat = page.locator('nav a[href="/me/"]');
    await expect(chat).toHaveCount(1);
    await expect(chat).toHaveAttribute('hx-boost', 'false');
    await expect(page.locator('a.tile[href="/me/"]')).toHaveCount(1);
  });

  test('the portal banner links to the held approvals', async ({
    page,
    context,
  }) => {
    await asOperator(context);
    await page.goto('/dash/');
    // The seed leaves one held pending_action, so the nudge must be there.
    const banner = page.locator('a[href="/dash/approvals/"]', {
      hasText: 'held for your approval',
    });
    await expect(banner).toHaveCount(1);
    await banner.click();
    await expect(page.locator('h1')).toHaveText('Approvals');
  });

  test('the portal tiles all resolve', async ({ page, context }) => {
    await asOperator(context);
    await page.goto('/dash/');
    const tiles = page.locator('a.tile');
    const n = await tiles.count();
    expect(n).toBeGreaterThan(0);
    const hrefs: string[] = [];
    for (let i = 0; i < n; i++)
      hrefs.push((await tiles.nth(i).getAttribute('href')) ?? '');
    for (const href of hrefs) {
      if (!href.startsWith('/dash/')) continue; // /me/ is webd's, not dashd's
      const r = await context.request.get(href, { maxRedirects: 0 });
      expect([200, 303], `${href} status`).toContain(r.status());
    }
  });

  test('the hub offers exactly the pages the rail offers the caller, plus profile', async ({
    page,
    context,
  }) => {
    for (const who of ['operator', 'scoped'] as const) {
      if (who === 'operator') await asOperator(context);
      else await asUser(context, 'testuser', ['inbox']);
      await page.goto('/dash/');
      const rail = await page
        .locator('nav a')
        .evaluateAll((as) => as.map((a) => a.getAttribute('href')));
      const tiles = await page
        .locator('a.tile')
        .evaluateAll((as) => as.map((a) => a.getAttribute('href')));
      const want = [...rail.filter((h) => h !== '/dash/'), '/dash/profile/'].sort();
      expect(tiles.sort(), `${who}: tiles against rail`).toEqual(
        [...new Set(want)].sort(),
      );
    }
  });

  test('the hub says whose dashboard it is: operator or the person', async ({
    page,
    context,
  }) => {
    await asOperator(context);
    await page.goto('/dash/');
    await expect(page.locator('p.dim').first()).toContainText('operator dashboard');
    await asUser(context, 'testuser', ['inbox']);
    await page.goto('/dash/');
    await expect(page.locator('p.dim').first()).toContainText('your dashboard');
    await expect(page.locator('p.dim').first()).not.toContainText('operator');
    await expect(page.locator('a.tile[href="/dash/packages/"]')).toHaveCount(0);
  });

  test('a refusal page leads back to the dashboard', async ({ page, context }) => {
    await asUser(context, 'testuser', ['inbox']);
    const r = await page.goto('/dash/services/');
    expect(r?.status()).toBe(403);
    await expect(page.locator('body')).toContainText(/operator/i);
    await page.getByRole('link', { name: 'Back to the dashboard' }).click();
    await expect(page).toHaveURL(/\/dash\/$/);
  });
});
