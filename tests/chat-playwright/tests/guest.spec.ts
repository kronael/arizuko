// The guest link /chat/<token>/: the same page without the rail, pinned to one agent.
import {
  test, expect, say, composer, thread, userBubbles, replies, progressLines, stopBtn,
  noSidewaysScroll, guestToken, newTopic, REPLY_TIMEOUT,
} from './fixtures';
import type { Page } from '@playwright/test';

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

type SdkTurn = { opened: string; messages: string[]; done: { status?: string } };

// One turn through the browser SDK: connect, send, stream. settle waits until
// webd knows the turn before the stream opens.
async function sdkTurn(page: Page, content: string, settle: boolean): Promise<SdkTurn> {
  await page.goto(guestURL());
  await page.addScriptTag({ url: '/assets/arizuko-client.js' });
  return page.evaluate(
    async ([token, text, topic, wait]) => {
      const slink = await (window as any).Arizuko.connect(token);
      const turn = await slink.send(text, { topic });
      const out: SdkTurn = { opened: 'ok', messages: [], done: {} };
      if (wait) {
        for (let i = 0; i < 100; i++) {
          if (await slink.status(turn.turn_id).then(() => true, () => false)) break;
          await new Promise((r) => setTimeout(r, 20));
        }
      } else {
        out.opened = await slink.status(turn.turn_id).then(() => 'ok', (e: Error) => e.message);
      }
      return new Promise<SdkTurn>((resolve) => {
        slink.stream(turn.turn_id, {
          onMessage: (f: any) => out.messages.push(f.content),
          onDone: (e: any) => { out.done = e; resolve(out); },
          onError: () => resolve(out),
        });
      });
    },
    [guestToken(), content, newTopic(), settle] as const,
  );
}

test('PT-guest-4 the turn a send returns can be read as soon as the send answers', async ({ as }) => {
  const turn = await sdkTurn(await as('guest'), 'a plain question', false);
  expect(turn.opened).toBe('ok');
});

test('PT-guest-5 the SDK stream of a turn delivers the reply before it ends', async ({ as }) => {
  const turn = await sdkTurn(await as('guest'), 'a plain question', true);
  expect(turn.done.status).toBe('success');
  expect(turn.messages.join('\n')).toContain('Stub reply');
});

test('PT-guest-6 the SDK stream of a failed turn does not end as a success', async ({ as }) => {
  const turn = await sdkTurn(await as('guest'), 'please fail', true);
  expect(turn.done.status).not.toBe('success');
});

test('PT-guest-7 a blocking send answers with the reply, not the progress line', async ({ as }) => {
  const p = await as('guest');
  const r = await p.request.post(`/chat/${guestToken()}?wait=30`, { data: { content: 'a plain question', topic: newTopic() } });
  const body = await r.json();
  expect(body.assistant?.kind).toBe('message');
  expect(body.assistant?.content).toContain('Stub reply');
});
