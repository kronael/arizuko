// Page behaviour the audit found broken: races, lost drafts, paging, recovery.
// Each case fails on the page before its fix.
import type { Page } from '@playwright/test';
import {
  test, expect, openChat, say, chatURL, newTopic, composer, sendBtn, thread, userBubbles, replies,
  stopBtn, progressLines, notices, guestToken,
} from './fixtures';

const isPhone = (p: Page) => (p.viewportSize()?.width ?? 1440) <= 900;

async function showList(p: Page) {
  if (isPhone(p) && (await p.locator('#chat').getAttribute('data-pane')) === 'conv') {
    await p.getByRole('button', { name: '‹ Conversations' }).click();
  }
}

const agent = (p: Page, name: string) => p.getByRole('list', { name: 'Agents' }).getByRole('link', { name, exact: true });

function gate() {
  let release!: () => void;
  const open = new Promise<void>((r) => { release = r; });
  return { open, release };
}

test.describe('navigation', () => {
  test('a late conversation list does not take over the page or the next send', async ({ as }) => {
    const p = await as('op');
    test.skip(isPhone(p), 'a phone shows the list after a switch; only a wide screen opens a conversation');
    await openChat(p, 'atlas');
    const held = gate();
    await p.route('**/api/groups/bistro/topics', async (route) => { await held.open; await route.continue(); });
    await agent(p, 'bistro').click();
    await agent(p, 'main').click();
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('main');
    held.release();
    await p.waitForTimeout(800);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('main');
    await expect(p).toHaveURL(/folder=main/);
    await expect(agent(p, 'main')).toHaveAttribute('aria-current', 'true');
    const post = p.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/messages'));
    await say(p, 'which agent gets this');
    expect((await post).url()).toContain('/api/groups/main/messages');
  });

  test('an unsent draft survives leaving the conversation and coming back', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'read60');
    await composer(p).fill('not sent yet');
    await showList(p);
    await p.getByRole('button', { name: 'New conversation' }).click();
    await expect(composer(p)).toHaveValue('');
    await showList(p);
    await p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: 'earlier question 000' }).click();
    await expect(composer(p)).toHaveValue('not sent yet');
  });

  test('from a refused agent, an allowed one gets a working composer', async ({ as }) => {
    const p = await as('alice');
    await p.goto(chatURL('bistro', 'x'));
    await expect(composer(p)).toBeDisabled();
    await showList(p);
    await agent(p, 'atlas').click();
    if (isPhone(p)) await p.getByRole('button', { name: 'New conversation' }).click();
    await expect(composer(p)).toBeEnabled();
    await expect(sendBtn(p)).toBeEnabled();
    await expect(p.getByText('You do not have access to bistro.')).toHaveCount(0);
  });

  test('a conversation list that fails says so and does not offer a new conversation', async ({ as }) => {
    const p = await as('op');
    await p.route('**/api/groups/atlas/topics', (route) => route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"query_failed"}' }));
    await p.goto(chatURL('atlas'));
    await expect(thread(p)).toContainText('could not be loaded');
    await expect(sendBtn(p)).toBeDisabled();
    await expect(p.locator('#subtitle')).not.toHaveText('New conversation');
    await p.unroute('**/api/groups/atlas/topics');
    await showList(p);
    await agent(p, 'atlas').click();
    if (isPhone(p)) await p.getByRole('button', { name: 'New conversation' }).click();
    await expect(composer(p)).toBeEnabled();
    await expect(sendBtn(p)).toBeEnabled();
  });

  test('the stream opens after the first history read, not beside it', async ({ as }) => {
    const p = await as('op');
    const at: Record<string, number> = {};
    await p.route('**/api/groups/atlas/messages?**', async (route) => {
      await new Promise((r) => setTimeout(r, 600));
      at.historyDone ??= Date.now();
      await route.continue();
    });
    p.on('request', (r) => { if (r.url().includes('/sse') && at.sse === undefined) at.sse = Date.now(); });
    await openChat(p, 'atlas', 'read60');
    await expect.poll(() => at.sse).toBeDefined();
    expect(at.sse).toBeGreaterThanOrEqual(at.historyDone);
  });
});

test.describe('sending', () => {
  test('a slow send is sent once and keeps the next draft', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const held = gate();
    let posts = 0;
    await p.route('**/api/groups/atlas/messages', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      posts++;
      await held.open;
      await route.continue();
    });
    await composer(p).fill('first message');
    await composer(p).press('Enter');
    await composer(p).press('Enter');
    await composer(p).fill('the next draft');
    held.release();
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(composer(p)).toHaveValue('the next draft');
    expect(posts).toBe(1);
  });

  test('Retry sends the request that failed, not the last one asked', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'retry2');
    let sent = '';
    await p.route('**/api/groups/atlas/messages', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      sent = JSON.parse(route.request().postData() ?? '{}').content;
      await route.fulfill({ status: 502, contentType: 'application/json', body: '{"message":"Not sent. The router did not answer. Try again."}' });
    });
    await notices(p).getByRole('button', { name: 'Retry' }).click();
    await expect(p.getByRole('alert')).toContainText('Not sent');
    expect(sent).toBe('First request');
  });

  test('a cross-site or non-JSON send is refused', async ({ as }) => {
    const p = await as('op');
    const body = { content: 'forged', topic: newTopic() };
    const form = await p.request.post('/api/groups/atlas/messages', { form: body });
    expect(form.status()).toBe(403);
    const plain = await p.request.post('/api/groups/atlas/messages', { data: JSON.stringify(body), headers: { 'Content-Type': 'text/plain' } });
    expect(plain.status()).toBe(403);
    const cross = await p.request.post('/api/groups/atlas/messages', { data: body, headers: { 'Sec-Fetch-Site': 'same-site' } });
    expect(cross.status()).toBe(403);
  });

  test('a topic with a slash is not accepted', async ({ as }) => {
    const p = await as('op');
    const res = await p.request.post('/api/groups/atlas/messages', { data: { content: 'x', topic: 'a/b' } });
    expect(res.status()).toBe(400);
    expect((await res.json()).error).toBe('bad_topic');
  });
});

test.describe('history', () => {
  test('old failure notices neither refetch the list nor move the paging cursor', async ({ as }) => {
    const p = await as('op');
    let lists = 0;
    p.on('request', (r) => { if (r.url().includes('/topics')) lists++; });
    await openChat(p, 'atlas', 'notices40');
    await expect(thread(p).locator('.msg')).toHaveCount(50);
    await p.waitForTimeout(1000);
    expect(lists).toBe(1);
    await expect(notices(p)).toHaveCount(0);
    await p.getByRole('button', { name: 'Show older messages' }).click();
    await expect(thread(p).locator('.msg')).toHaveCount(60);
    await expect(thread(p).locator('.msg').first()).toContainText('old question 00');
  });

  test('messages that share one instant all load', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'ties75');
    await expect(userBubbles(p)).toHaveCount(50);
    await p.getByRole('button', { name: 'Show older messages' }).click();
    await expect(userBubbles(p)).toHaveCount(75);
    const ids = await userBubbles(p).evaluateAll((ns) => ns.map((n) => (n as HTMLElement).dataset.id));
    expect(new Set(ids).size).toBe(75);
  });

  test('another person’s message carries their name, and the page says who can read', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'shared');
    await expect(userBubbles(p).first().locator('.from')).toHaveText('Bob');
    await expect(p.getByText('Everyone who can open this agent can read and answer here.')).toBeVisible();
    await openChat(p, 'atlas', 'retry2');
    await expect(userBubbles(p).first()).toContainText('First request');
    await expect(thread(p).locator('.from')).toHaveCount(0);
  });
});

test.describe('reconnect', () => {
  test('a reply that finished while the stream was down shows up when it returns', async ({ as }) => {
    const p = await as('op');
    await p.route('**/me/chats/atlas/*/sse', (route) => route.fulfill({ status: 503, body: 'busy' }));
    await openChat(p, 'atlas');
    await say(p, 'hello while offline');
    await expect(userBubbles(p)).toHaveCount(1);
    await p.waitForTimeout(6000);
    await p.unroute('**/me/chats/atlas/*/sse');
    await expect(replies(p)).toHaveCount(1, { timeout: 15_000 });
    await expect(stopBtn(p)).toBeHidden();
    await expect(progressLines(p)).toHaveCount(0);
    await expect(p.locator('#chat')).not.toHaveAttribute('data-running', '1');
  });
});

test.describe('look', () => {
  test('a phone gives the chat the whole width under the rail', async ({ as }) => {
    const p = await as('op');
    test.skip(!isPhone(p) || (p.viewportSize()?.width ?? 0) > 640, 'the rail sits on top only on a phone');
    await openChat(p, 'atlas', 'retry2');
    const box = await p.locator('.main').boundingBox();
    expect(box?.x).toBe(0);
    expect(box?.width).toBe(p.viewportSize()?.width);
  });

  test('the composer prompt is readable', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const ratio = await composer(p).evaluate((n) => {
      const parse = (c: string) => c.match(/[\d.]+/g)!.slice(0, 3).map(Number);
      const lum = (c: string) => {
        const [r, g, b] = parse(c).map((v) => { const x = v / 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; });
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
      };
      const fg = lum(getComputedStyle(n, '::placeholder').color);
      const bg = lum(getComputedStyle(n).backgroundColor);
      return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
    });
    expect(ratio).toBeGreaterThanOrEqual(4.5);
  });
});

test.describe('guest', () => {
  test('a guest list kept by the old page is adopted, and the link is not a storage key', async ({ as }) => {
    const p = await as('guest');
    await p.addInitScript(() => {
      if (!localStorage.getItem('arz_chat_threads')) {
        localStorage.setItem('arz_chat_threads', JSON.stringify([{ id: 'abc', title: 'Old trip plan', topic: 'v1-abc', updated: Date.now() }]));
      }
    });
    await p.goto(`/chat/${guestToken()}/`);
    await showList(p);
    await expect(p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: 'Old trip plan' })).toBeVisible();
    const keys = await p.evaluate(() => Object.keys(localStorage));
    expect(keys.filter((k) => k.includes(guestToken()))).toEqual([]);
  });

  test('a long guest conversation pages back past the newest hundred', async ({ as }) => {
    const p = await as('guest');
    await p.goto(`/chat/${guestToken()}/?topic=history120`);
    await expect(thread(p).locator('.msg')).toHaveCount(100);
    await p.getByRole('button', { name: 'Show older messages' }).click();
    await expect(thread(p).locator('.msg')).toHaveCount(120);
    await expect(p.getByRole('button', { name: 'Show older messages' })).toBeHidden();
  });
});
