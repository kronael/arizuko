import { test, expect, asOperator, stubURL } from './_helpers';

// control-planes.spec — the per-daemon pages behind /dash/services/.
//
// /dash/<daemon>/ is served by the daemon itself (proxyd routes the prefix),
// not by dashd, so this suite reaches the real routd directly, with the
// identity headers proxyd would sign. routd is the one daemon the suite boots;
// the rest (runed, authd, proxyd, onbod, webd, the adapters) render the same
// shell and are covered by their own Go tests (theme.Shell, theme.Figs).
//
// What matters here is that the page is dashd's shell and not a second one:
// the rail, a way back to the hub, figures in one row, full-width tables.

function routdURL(): string {
  const u = process.env.DASHD_ROUTD_URL;
  if (!u) throw new Error('DASHD_ROUTD_URL unset — global-setup did not run');
  return u;
}

test.describe('routd control plane', () => {
  test.beforeEach(async ({ context }) => {
    await asOperator(context);
  });

  test('renders in the dash shell: rail, way back, figures, errored chats', async ({
    page,
  }) => {
    const resp = await page.goto(`${routdURL()}/dash/routd/`);
    expect(resp?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveText('routd');
    await expect(page.locator('nav.rail')).toBeVisible();
    // The way back to the hub is a link, not a bare label.
    await expect(page.locator('.crumbs a')).toHaveAttribute('href', '/dash/services/');
    // The services item is the current one on a daemon page.
    await expect(page.locator('nav.rail a[aria-current="page"]')).toHaveAttribute(
      'href',
      '/dash/services/',
    );
    const figs = await page.locator('.figs dt').allTextContents();
    expect(figs).toEqual(['Groups', 'Routes', 'Errored chats', 'Pending outbound']);
    // One row of figures, not four boxes.
    await expect(page.locator('.tile')).toHaveCount(0);
    // The seed leaves one errored chat; it has rows and a retry.
    await expect(page.locator('body')).toContainText('telegram:user/seed');
    await expect(page.locator('form[action="/dash/routd/retry"] button')).toHaveText('retry');
  });

  test('the ticker line states the tick and names an error only when there is one', async ({
    page,
  }) => {
    await page.goto(`${routdURL()}/dash/routd/`);
    const ticker = page.locator('p.dim', { hasText: 'Task ticker' });
    await expect(ticker).toContainText('last tick');
    await expect(ticker).not.toContainText(/error\s*$/i);
  });

  test('the table is full width on a desktop and the content column is the same as dashd', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${routdURL()}/dash/routd/`);
    const table = await page.locator('table').first().boundingBox();
    expect(table!.width).toBeGreaterThan(700);
    const content = await page.locator('#content').boundingBox();
    await page.goto('/dash/tasks/');
    const dashContent = await page.locator('#content').boundingBox();
    expect(content!.x).toBe(dashContent!.x);
    expect(content!.width).toBe(dashContent!.width);
  });

  test('on a phone the page does not scroll sideways and rows stack', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto(`${routdURL()}/dash/routd/`);
    const o = await page.evaluate(() => [
      document.documentElement.scrollWidth,
      document.documentElement.clientWidth,
    ]);
    expect(o[0]).toBeLessThanOrEqual(o[1]);
    await expect(page.locator('tbody tr td').first()).toHaveCSS('display', 'block');
  });

  test('the dark theme paints the same page', async ({ browser, context }) => {
    const ctx = await browser.newContext({ colorScheme: 'dark' });
    await asOperator(ctx);
    const page = await ctx.newPage();
    await page.goto(`${routdURL()}/dash/routd/`);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('nav.rail')).toBeVisible();
    await ctx.close();
  });
});

test.describe('authd control plane behind the transit guard', () => {
  test("opens with proxyd's bearer and refuses an operator without it", async ({
    context,
    page,
  }) => {
    const url = `${process.env.DASHD_AUTHD_URL}/dash/authd/`;
    await asOperator(context);
    expect((await page.goto(url))?.status()).toBe(403);

    await context.setExtraHTTPHeaders({
      'X-User-Sub': 'testadmin',
      'X-User-Groups': '["**"]',
      Authorization: `Bearer ${process.env.DASHD_TRANSIT_BEARER}`,
    });
    expect((await page.goto(url))?.status()).toBe(200);
    await expect(page.locator('h1')).toHaveText('authd');
    await expect(page.locator('nav.rail')).toBeVisible();
  });
});

// The stub stands in for the daemons dashd READS from; these pins keep its
// fixtures the shape the decoders declare.
test.describe('the stub upstream', () => {
  test('answers the proxyd route table the hub reads', async ({ request }) => {
    const rows = await (await request.get(`${stubURL()}/v1/proxyd_routes`)).json();
    expect(rows.map((r: { path: string }) => r.path)).toEqual(
      expect.arrayContaining(['/dash/', '/dash/routd/', '/dash/proxyd/']),
    );
  });
});
