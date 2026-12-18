// Page behaviour the audit found broken: races, lost drafts, paging, recovery.
// Each case fails on the page before its fix.
import type { Page } from '@playwright/test';
import {
  test, expect, openChat, say, chatURL, newTopic, composer, sendBtn, thread, userBubbles, replies,
  stopBtn, progressLines, notices, guestToken, REPLY_TIMEOUT,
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
    const stale = { data: [{ id: 'bistro-stale', preview: 'Bistro stale', last_at: new Date().toISOString(), message_count: 1 }], has_more: false };
    await p.route('**/api/groups/bistro/topics', async (route) => { await held.open; await route.fulfill({ json: stale }); });
    await agent(p, 'bistro').click();
    await agent(p, 'main').click();
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('main');
    held.release();
    await p.waitForTimeout(800);
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('main');
    await expect(p).toHaveURL(/folder=main/);
    await expect(agent(p, 'main')).toHaveAttribute('aria-current', 'true');
    await expect(p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: 'Bistro stale' })).toHaveCount(0);
    const post = p.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/messages'));
    await say(p, 'which agent gets this');
    expect((await post).url()).toContain('/api/groups/main/messages');
  });

  test('switching agent clears the old conversation links at once', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'read60');
    await showList(p);
    const links = p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: 'earlier question 000' });
    await expect(links).toHaveCount(1);
    const held = gate();
    await p.route('**/api/groups/bistro/topics', async (route) => { await held.open; await route.continue(); });
    await agent(p, 'bistro').click();
    await expect(links).toHaveCount(0);
    held.release();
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

  test('the refused page does not claim a shared conversation', async ({ as }) => {
    const p = await as('alice');
    await p.goto(chatURL('bistro', 'x'));
    await expect(p.getByText('You do not have access to bistro.')).toBeVisible();
    await expect(p.locator('.aud')).toHaveCount(0);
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

  test('a failed first history read keeps Send off and sends nothing', async ({ as }) => {
    const p = await as('op');
    await p.route('**/api/groups/atlas/messages?**', (route) => route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"query_failed"}' }));
    let posts = 0;
    p.on('request', (r) => { if (r.method() === 'POST') posts++; });
    await p.goto(chatURL('atlas', newTopic()));
    await expect(thread(p)).toContainText('could not be loaded');
    await expect(sendBtn(p)).toBeDisabled();
    await expect(sendBtn(p)).toHaveCSS('opacity', '0.5');
    await expect(composer(p)).toBeDisabled();
    expect(posts).toBe(0);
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

  test('a late send acknowledgement does not restart a finished turn', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const held = gate();
    await p.route('**/api/groups/atlas/messages', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      const response = await route.fetch();
      await held.open;
      await route.fulfill({ response });
    });
    await say(p, 'hello');
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await p.waitForTimeout(2500);
    held.release();
    await expect(userBubbles(p)).toHaveCount(1);
    await p.waitForTimeout(800);
    await expect(stopBtn(p)).toBeHidden();
    await expect(p.locator('#waiting')).toHaveCount(0);
    await expect(p.locator('#chat')).not.toHaveAttribute('data-running', '1');
  });

  test('a follow-up sent before the turn ends gets no false "finished without a reply"', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'bistro');
    await say(p, 'hello');
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await say(p, 'and one more thing');
    await expect(replies(p)).toHaveCount(2, { timeout: REPLY_TIMEOUT });
    await p.waitForTimeout(1500);
    await expect(thread(p)).not.toContainText('finished without a reply');
    await expect(stopBtn(p)).toBeHidden();
  });

  test('an acknowledgement that lands after leaving does not leave the agent replying', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const held = gate();
    await p.route('**/api/groups/atlas/messages', async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      const response = await route.fetch();
      await held.open;
      await route.fulfill({ response });
    });
    await say(p, 'hello');
    await showList(p);
    await p.getByRole('button', { name: 'New conversation' }).click();
    await p.waitForTimeout(6000);
    held.release();
    await p.waitForTimeout(1500);
    await showList(p);
    await expect(p.getByRole('list', { name: 'Agents' }).getByRole('link', { name: /^atlas/ }).first()).not.toContainText('replying');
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
    await expect(notices(p)).toHaveCount(30);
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
    await expect(userBubbles(p).nth(1).locator('.from')).toHaveText('Op');
    await expect(p.getByText('Shared with everyone who can open this agent.')).toBeVisible();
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

test.describe('resync', () => {
  const frame = (id: string, content: string) => ({
    id, role: 'assistant', sender: '', content, html: `<p>${content}</p>`, kind: 'message', turn_id: '',
    created_at: new Date().toISOString(),
  });
  type Page = { frames: ReturnType<typeof frame>[]; more?: boolean; delay?: number };

  async function scripted(p: import('@playwright/test').Page, pages: Page[], live = '', sseGate?: Promise<void>, older?: Page) {
    let calls = 0;
    await p.route('**/api/groups/atlas/messages?**', async (route) => {
      if (older && route.request().url().includes('before=')) {
        await route.fulfill({ json: { data: older.frames, has_more: false } });
        return;
      }
      const page = pages[Math.min(calls++, pages.length - 1)];
      if (page.delay) await new Promise((r) => setTimeout(r, page.delay));
      await route.fulfill({ json: { data: page.frames, has_more: !!page.more } });
    });
    await p.route('**/me/chats/atlas/*/sse', async (route) => {
      await sseGate;
      await route.fulfill({ status: 200, headers: { 'content-type': 'text/event-stream' }, body: 'retry: 600000\n\n' + live });
    });
    await p.goto(chatURL('atlas', 'scripted'));
  }

  test('a snapshot after reconnect shows an edit to a message already drawn', async ({ as }) => {
    const p = await as('op');
    await scripted(p, [{ frames: [frame('m1', 'revision one')] }, { frames: [frame('m1', 'revision two')] }]);
    await expect(replies(p)).toHaveCount(1);
    await expect(replies(p).first()).toContainText('revision two');
  });

  test('a late snapshot does not overwrite a newer live edit', async ({ as }) => {
    const p = await as('op');
    const edit = 'event: message\ndata: ' + JSON.stringify(frame('m1', 'revision two')) + '\n\n';
    await scripted(p, [{ frames: [frame('m1', 'revision one')] }, { frames: [frame('m1', 'revision one')], delay: 800 }], edit);
    await expect(replies(p).first()).toContainText('revision');
    await p.waitForTimeout(1800);
    await expect(replies(p)).toHaveCount(1);
    await expect(replies(p).first()).toContainText('revision two');
  });

  test('a stalled snapshot does not hold live events for long', async ({ as }) => {
    const p = await as('op');
    const edit = 'event: message\ndata: ' + JSON.stringify(frame('m1', 'revision two')) + '\n\n';
    await scripted(p, [{ frames: [frame('m1', 'revision one')] }, { frames: [frame('m1', 'revision one')], delay: 9000 }], edit);
    await expect(replies(p).first()).toContainText('revision two', { timeout: 7500 });
  });

  test('a page whose oldest row is /stop is not redrawn on reconnect', async ({ as }) => {
    const p = await as('op');
    const stop = { ...frame('s0', '/stop'), role: 'user' };
    const many = Array.from({ length: 30 }, (_, i) => frame('r' + i, 'reply number ' + i + ' with a line long enough to take room'));
    const page = { frames: [stop, ...many], more: true };
    await scripted(p, [page, { ...page, delay: 1500 }]);
    await expect(replies(p)).toHaveCount(30);
    await thread(p).evaluate((n) => { n.scrollTop = 0; });
    await p.waitForTimeout(3000);
    expect(await thread(p).evaluate((n) => n.scrollTop)).toBeLessThan(60);
  });

  test('older messages that share the snapshot instant survive a resync', async ({ as }) => {
    const p = await as('op');
    const at = new Date().toISOString();
    const tied = (id: string) => ({ ...frame(id, 'tied ' + id), created_at: at });
    const held = gate();
    await scripted(p, [{ frames: [tied('t5'), tied('t6')], more: true }], '', held.open, { frames: [tied('t1'), tied('t2')] });
    await expect(replies(p)).toHaveCount(2);
    await p.getByRole('button', { name: 'Show older messages' }).click();
    await expect(replies(p)).toHaveCount(4);
    held.release();
    await p.waitForTimeout(1500);
    await expect(replies(p)).toHaveCount(4);
  });

  test('a message deleted while the stream was down leaves the page', async ({ as }) => {
    const p = await as('op');
    await scripted(p, [{ frames: [frame('m1', 'one'), frame('m2', 'two')] }, { frames: [frame('m1', 'one')] }]);
    await expect(replies(p)).toHaveCount(1);
    await expect(replies(p).first()).toContainText('one');
  });

  test('a gap longer than a page restarts the transcript and keeps older messages reachable', async ({ as }) => {
    const p = await as('op');
    const newest = Array.from({ length: 50 }, (_, i) => frame('g' + (i + 11), 'message ' + (i + 11)));
    await scripted(p, [{ frames: [frame('g0', 'message 0')] }, { frames: newest, more: true }]);
    await expect(thread(p).locator('.msg').first()).toContainText('message 11');
    await expect(thread(p).locator('.msg')).toHaveCount(50);
    await expect(p.getByRole('button', { name: 'Show older messages' })).toBeVisible();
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

  test('the audience line is not clipped', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'retry2');
    const fits = await p.locator('.aud').evaluate((n) => n.scrollWidth <= n.clientWidth && n.scrollHeight <= n.clientHeight);
    expect(fits).toBe(true);
    await expect(p.locator('.aud')).toBeVisible();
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
  test('an old guest list loses nothing when a probe fails, and probes one at a time', async ({ as }) => {
    const p = await as('guest');
    const now = Date.now();
    await p.addInitScript((t0) => {
      if (!localStorage.getItem('arz_chat_threads')) {
        const rows: [string, string][] = [
          ['history120', 'Old trip plan'], ['v1-nothing-here', 'Some other link'],
          ['leg-1', 'Leg one'], ['leg-2', 'Leg two'], ['leg-3', 'Leg three'], ['leg-4', 'Leg four'],
        ];
        localStorage.setItem('arz_chat_threads', JSON.stringify(rows.map(([topic, title], i) => ({ id: 'x' + i, title, topic, updated: t0 - i * 1000 }))));
      }
    }, now);
    let inflight = 0;
    let most = 0;
    let probes = 0;
    await p.route('**/chat/*/leg-*/messages', async (route) => {
      probes++;
      inflight++;
      most = Math.max(most, inflight);
      await new Promise((r) => setTimeout(r, 150));
      inflight--;
      await route.fulfill({ status: 429, body: 'slow down' });
    });
    await p.goto(`/chat/${guestToken()}/`);
    await expect(composer(p)).toBeEnabled();
    await showList(p);
    const list = p.getByRole('list', { name: 'Conversations' });
    await expect(list.getByRole('link', { name: 'Old trip plan' })).toBeVisible();
    await expect(list.getByRole('link', { name: 'Some other link' })).toHaveCount(0);
    for (const title of ['Leg one', 'Leg two', 'Leg three', 'Leg four']) {
      await expect(list.getByRole('link', { name: title })).toBeVisible();
    }
    expect(most).toBeLessThanOrEqual(1);
    expect(probes).toBeLessThanOrEqual(2);
    const keys = await p.evaluate(() => Object.keys(localStorage));
    expect(keys.filter((k) => k.includes(guestToken()))).toEqual([]);
  });

  test('a guest page marks no one as another person, and reads history once on open', async ({ as }) => {
    const p = await as('guest');
    let reads = 0;
    p.on('request', (r) => { if (r.method() === 'GET' && /\/chat\/[^/]+\/shared\/messages/.test(r.url())) reads++; });
    await p.goto(`/chat/${guestToken()}/?topic=shared`);
    await expect(userBubbles(p).first()).toContainText('Bob asks');
    await p.waitForTimeout(1500);
    await expect(thread(p).locator('.from')).toHaveCount(0);
    expect(reads).toBe(1);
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
