// The guest link /chat/<token>/: the same page without the rail, pinned to one agent.
import {
  test, expect, say, composer, thread, userBubbles, replies, progressLines, stopBtn,
  noSidewaysScroll, guestToken, REPLY_TIMEOUT,
} from './fixtures';

const guestURL = () => `/chat/${guestToken()}/`;

test('PT-guest-1 the guest sees the chat at once, without a click, and can send', async ({ as }) => {
  const p = await as('guest');
  await p.goto(guestURL());
  await expect(composer(p)).toBeVisible();
  await expect(p.locator('#chat')).toHaveAttribute('data-mode', 'guest');
  await expect(p.locator('nav.rail')).toHaveCount(0);
  await expect(p.getByRole('heading', { level: 1 })).toHaveText('atlas');
  await expect(p.getByRole('list', { name: 'Agents' })).toHaveCount(0);
  await say(p, 'hello from a guest');
  await expect(userBubbles(p)).toHaveCount(1);
  await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
  await expect(replies(p).first()).toContainText('you said “hello from a guest”');
  await expect(progressLines(p)).toHaveCount(0);
  await expect(stopBtn(p)).toBeHidden();
  await noSidewaysScroll(p);
});

test('PT-guest-1b a guest reload keeps the conversation and lists it', async ({ as }) => {
  const p = await as('guest');
  await p.goto(guestURL());
  const words = 'remember this one ' + Date.now();
  await say(p, words);
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
  await p.reload();
  await expect(userBubbles(p)).toHaveCount(1);
  await expect(replies(p)).toHaveCount(1);
  const phone = (p.viewportSize()?.width ?? 1440) <= 900;
  if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
  await expect(p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: words })).toBeVisible();
});

test('PT-guest-1c a guest failed turn ends in a notice with Retry', async ({ as }) => {
  const p = await as('guest');
  await p.goto(guestURL());
  await say(p, 'flaky guest ' + Date.now());
  const notice = thread(p).locator('.notice').first();
  await expect(notice).toBeVisible({ timeout: REPLY_TIMEOUT });
  await notice.getByRole('button', { name: 'Retry' }).click();
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
});

test('PT-guest-2 every control is reachable by keyboard, named, and big enough', async ({ as }) => {
  const p = await as('guest');
  await p.goto(guestURL());
  await expect(composer(p)).toBeVisible();
  const probe = await p.evaluate(() => {
    const visible = (n: Element) => {
      const r = n.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    };
    const name = (n: Element) =>
      n.getAttribute('aria-label') || (n.id && document.querySelector(`label[for="${n.id}"]`)?.textContent) || n.textContent?.trim() || '';
    const controls = [...document.querySelectorAll('button, a[href], input, textarea')].filter(visible);
    return {
      unnamed: controls.filter((n) => !name(n)).map((n) => n.outerHTML.slice(0, 80)),
      small: controls.filter((n) => { const r = n.getBoundingClientRect(); return r.height < 24 || r.width < 24; }).map((n) => n.outerHTML.slice(0, 80)),
      tabbable: controls.filter((n) => (n as HTMLElement).tabIndex >= 0).length,
      all: controls.length,
    };
  });
  expect(probe.unnamed).toEqual([]);
  expect(probe.small).toEqual([]);
  expect(probe.tabbable).toBe(probe.all);
  // Tab reaches the composer and then Send.
  await p.locator('body').press('Tab');
  const reached = new Set<string>();
  // the link lists every guest conversation, so the list comes before the composer
  for (let i = 0; i < 80; i++) {
    reached.add(await p.evaluate(() => document.activeElement?.id || document.activeElement?.tagName || ''));
    await p.keyboard.press('Tab');
  }
  expect(reached.has('msg')).toBe(true);
  expect(reached.has('send')).toBe(true);
});

test('PT-guest-3 a bad link says so in plain words', async ({ as }) => {
  const p = await as('guest');
  const res = await p.goto('/chat/not-a-real-token/');
  expect(res?.status()).toBe(404);
  await expect(p.getByText('This chat link is not valid')).toBeVisible();
  await expect(p.locator('#chat')).toHaveCount(0);
});
