import { test, expect, asOperator, asUser } from './_helpers';
import type { Page } from '@playwright/test';

// layout.spec — what every dash page must satisfy at phone width, in both
// themes, and the contrast of the colours it paints. These are the baseline's
// reflow (WCAG 1.4.10), contrast (1.4.3) and control (2.4.7) checks made
// permanent, so a page added later cannot regress them unseen.

const PAGES = [
  '/dash/',
  '/dash/status/',
  '/dash/tasks/',
  '/dash/activity/',
  '/dash/groups/',
  '/dash/groups/inbox/settings',
  '/dash/groups/new',
  '/dash/groups/inbox/grants',
  '/dash/groups/inbox/tools',
  '/dash/tokens/inbox/',
  '/dash/routes/',
  '/dash/memory/',
  '/dash/profile/',
  '/dash/me/connections',
  '/dash/services/',
  '/dash/packages/',
  '/dash/invites/',
  '/dash/approvals/',
  '/dash/usage/',
  '/dash/engagement/',
  '/dash/turn-control/',
  '/dash/github_sources/',
  '/dash/audit/',
];

async function overflow(page: Page) {
  return page.evaluate(() => ({
    scroll: document.documentElement.scrollWidth,
    client: document.documentElement.clientWidth,
    wide: [...document.querySelectorAll('body *')]
      .filter((e) => e.getBoundingClientRect().right > document.documentElement.clientWidth + 1)
      .slice(0, 3)
      .map((e) => e.tagName + '.' + e.className),
  }));
}

test.describe('phone layout', () => {
  test.beforeEach(async ({ context }) => {
    await asOperator(context);
  });

  for (const width of [375, 320]) {
    test(`no page scrolls sideways at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 812 });
      const bad: string[] = [];
      for (const path of PAGES) {
        await page.goto(path);
        const o = await overflow(page);
        if (o.scroll > o.client) bad.push(`${path}: ${o.scroll} > ${o.client} (${o.wide.join(', ')})`);
      }
      expect(bad, 'pages wider than the phone').toEqual([]);
    });
  }

  test('tables stack their cells and each cell names its column', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto('/dash/tasks/');
    const row = page.locator('tbody tr').first();
    await expect(row.locator('td').first()).toHaveCSS('display', 'block');
    await expect(page.locator('table')).not.toHaveCSS('overflow-x', 'auto');
    const labels = await row.locator('td[data-label]').evaluateAll((tds) => tds.map((t) => t.getAttribute('data-label')));
    expect(labels).toEqual(expect.arrayContaining(['ID', 'Group', 'Prompt', 'Cron', 'Status']));
    // The header row is not painted: its text lives on the cells.
    const head = await page.locator('thead').boundingBox();
    expect(head!.width).toBeLessThanOrEqual(1);
  });

  test('at desktop width a table keeps its header row and columns', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/dash/tasks/');
    await expect(page.locator('thead th').first()).toBeVisible();
    await expect(page.locator('tbody tr').first().locator('td').first()).toHaveCSS('display', 'table-cell');
  });

  test('the rail becomes a top row and stays reachable', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto('/dash/');
    const nav = await page.locator('nav.rail').boundingBox();
    expect(nav!.y).toBe(0);
    expect(nav!.height).toBeLessThan(60);
    await expect(page.locator('nav.rail a[aria-current="page"]')).toHaveAttribute('href', '/dash/');
  });
});

// Effective colours of an element's text and the first opaque background above it.
async function contrast(page: Page, selector: string): Promise<number> {
  return page.locator(selector).first().evaluate((el) => {
    // getComputedStyle answers rgb()/rgba() or, for a colour-mix, color(srgb r g b / a).
    const parse = (c: string) => {
      const srgb = c.match(/color\(srgb ([^)]+)\)/);
      if (srgb) {
        const [r, g, b, a = '1'] = srgb[1].split(/[ /]+/).filter(Boolean);
        return [+r * 255, +g * 255, +b * 255, +a];
      }
      const m = c.match(/rgba?\(([^)]+)\)/)!;
      const [r, g, b, a = '1'] = m[1].split(/[ ,/]+/).filter(Boolean);
      return [+r, +g, +b, +a];
    };
    const lum = ([r, g, b]: number[]) => {
      const f = (v: number) => {
        v /= 255;
        return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
      };
      return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
    };
    const fg = parse(getComputedStyle(el).color);
    let node: Element | null = el;
    let bg = [255, 255, 255, 1];
    while (node) {
      const c = parse(getComputedStyle(node).backgroundColor);
      if (c[3] > 0.99) {
        bg = c;
        break;
      }
      node = node.parentElement;
    }
    const [a, b] = [lum(fg), lum(bg)].sort((x, y) => y - x);
    return (a + 0.05) / (b + 0.05);
  });
}

for (const scheme of ['light', 'dark'] as const) {
  test.describe(`contrast, ${scheme} theme`, () => {
    test.use({ colorScheme: scheme });
    test.beforeEach(async ({ context }) => {
      await asOperator(context);
    });

    test('buttons, banners and muted text read at 4.5:1', async ({ page }) => {
      const checks: Array<[string, string]> = [
        ['/dash/tasks/', 'form button[type="submit"]'],
        ['/dash/', '.banner-warn'],
        ['/dash/', '.tile p'],
        ['/dash/approvals/?msg=approved', '.banner-ok'],
        ['/dash/approvals/?err=boom', '.banner-err'],
        ['/dash/tasks/', 'p.dim'],
        ['/dash/status/', '.figs dt'],
      ];
      const low: string[] = [];
      for (const [path, sel] of checks) {
        await page.goto(path);
        const r = await contrast(page, sel);
        if (r < 4.5) low.push(`${path} ${sel}: ${r.toFixed(2)}:1`);
      }
      expect(low).toEqual([]);
    });
  });
}

test.describe('controls', () => {
  test('a rail link takes keyboard focus and shows it', async ({ page, context }) => {
    await asOperator(context);
    await page.goto('/dash/');
    await page.keyboard.press('Tab');
    const focus = await page.evaluate(() => {
      const e = document.activeElement as HTMLElement;
      const s = getComputedStyle(e);
      return { tag: e.tagName, href: e.getAttribute('href'), outline: s.outlineStyle, width: parseFloat(s.outlineWidth) };
    });
    expect(focus.tag).toBe('A');
    expect(focus.outline).not.toBe('none');
    expect(focus.width).toBeGreaterThan(0);
  });

  test('every form field on the dash forms has a name a screen reader can read', async ({ page, context }) => {
    await asOperator(context);
    const bad: string[] = [];
    for (const path of ['/dash/audit/', '/dash/tasks/', '/dash/routes/', '/dash/groups/new', '/dash/groups/inbox/settings', '/dash/github_sources/']) {
      await page.goto(path);
      const unnamed = await page.evaluate(() =>
        [...document.querySelectorAll('input:not([type=hidden]), select, textarea')]
          .filter((e) => {
            const el = e as HTMLInputElement;
            return !el.labels?.length && !el.getAttribute('aria-label') && !el.getAttribute('aria-labelledby') && !el.getAttribute('title');
          })
          .map((e) => (e as HTMLInputElement).name || e.tagName),
      );
      if (unnamed.length) bad.push(`${path}: ${unnamed.join(', ')}`);
    }
    expect(bad).toEqual([]);
  });

  test('a non-operator hub has no operator tile and a person-level subtitle', async ({ page, context }) => {
    await asUser(context, 'testuser', ['inbox']);
    await page.goto('/dash/');
    await expect(page.locator('a.tile[href="/dash/audit/"]')).toHaveCount(0);
    await expect(page.locator('p.dim').first()).toContainText('your dashboard');
    await expect(page.locator('p.dim').first()).not.toContainText('operator');
  });

  test('the phone rail scrolls the current item into view', async ({ page, context }) => {
    await asOperator(context);
    await page.setViewportSize({ width: 375, height: 812 });
    await page.goto('/dash/audit/');
    const current = await page.locator('nav.rail a[aria-current="page"]').boundingBox();
    expect(current!.x).toBeGreaterThanOrEqual(0);
    expect(current!.x + current!.width).toBeLessThanOrEqual(375);
  });
});
