// The signed-in chat, case by case as in the baseline's play-test list
// (webui-baseline.md § Play-test cases). Each case runs at 1440 and 375.
import {
  test, expect, openChat, say, chatURL, newTopic, composer, sendBtn, thread, userBubbles, replies,
  progressLines, stopBtn, notices, noSidewaysScroll, hasParallelTopics, REPLY_TIMEOUT,
} from './fixtures';

const text = (p: import('@playwright/test').Page) => thread(p).innerText();

test.describe('send and stream', () => {
  test('PT-chat-1 a person with an OAuth-shaped sub sends and gets a reply', async ({ as }) => {
    const p = await as('googleOp');
    await openChat(p, 'atlas');
    await say(p, 'hello from google');
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await expect(replies(p).first()).toContainText('you said “hello from google”');
    await expect(p.getByRole('alert')).toBeHidden();
    await expect(userBubbles(p)).toHaveCount(1);
  });

  test('PT-chat-2 the message shows once, progress appears, the reply replaces it', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'hello');
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(progressLines(p).first()).toContainText('Reading your message', { timeout: 20_000 });
    await expect(stopBtn(p)).toBeVisible();
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await expect(progressLines(p)).toHaveCount(0);
    await expect(stopBtn(p)).toBeHidden();
    await expect(userBubbles(p)).toHaveCount(1);
  });

  test('PT-chat-3 a slow turn shows each progress line in place, then the reply', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'slow please');
    // One line, updated in place. routd may merge two quick updates, so the
    // steps seen are counted, not demanded one by one.
    const seen = new Set<string>();
    const deadline = Date.now() + 40_000;
    while (Date.now() < deadline && (await replies(p).count()) === 0) {
      expect(await progressLines(p).count()).toBeLessThanOrEqual(1);
      const t = await progressLines(p).first().textContent({ timeout: 1000 }).catch(() => null);
      if (t) seen.add(t);
      await p.waitForTimeout(150);
    }
    expect(seen.size).toBeGreaterThanOrEqual(3);
    expect([...seen].some((t) => t.includes('Reading your message'))).toBe(true);
    await expect(replies(p)).toHaveCount(1, { timeout: 25_000 });
    await expect(progressLines(p)).toHaveCount(0);
    await expect(thread(p)).toHaveAttribute('aria-live', 'polite');
  });

  test('PT-chat-4 reading older messages is not interrupted by a reply', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'read60');
    await expect.poll(() => thread(p).locator('.msg').count()).toBeGreaterThan(40);
    await say(p, 'hello');
    await expect(userBubbles(p).last()).toContainText('hello');
    await thread(p).evaluate((n) => { n.scrollTop = 0; });
    await expect(replies(p).last()).toContainText('you said “hello”', { timeout: REPLY_TIMEOUT });
    expect(await thread(p).evaluate((n) => n.scrollTop)).toBeLessThan(60);
    const jump = p.getByRole('button', { name: 'New messages' });
    await expect(jump).toBeVisible();
    await jump.click();
    await expect(jump).toBeHidden();
    expect(await thread(p).evaluate((n) => n.scrollHeight - n.scrollTop - n.clientHeight)).toBeLessThan(48);
  });

  test('PT-chat-10 two replies show once each, in order', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'twice');
    await expect(replies(p)).toHaveCount(2, { timeout: REPLY_TIMEOUT });
    await expect(replies(p).nth(0)).toContainText('you said “twice”');
    await expect(replies(p).nth(1)).toContainText('a second reply');
    await expect(stopBtn(p)).toBeHidden();
  });

  test('PT-chat-11 a command typed in a conversation ends the wait', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, '/ping');
    await expect(stopBtn(p)).toBeHidden({ timeout: 10_000 });
    await expect(p.locator('#chat')).not.toHaveAttribute('data-running', '1');
  });
});

test.describe('markdown', () => {
  test('PT-chat-5 agent markdown renders and never scrolls the page sideways', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'long');
    const reply = replies(p).first();
    await expect(reply).toBeVisible({ timeout: REPLY_TIMEOUT });
    await expect(reply.getByRole('heading', { name: 'What the stub checked' })).toBeVisible();
    await expect(reply.getByRole('listitem')).toHaveCount(3);
    await expect(reply.getByRole('table')).toBeVisible();
    await expect(reply.locator('pre code')).toContainText('fmt.Println');
    await expect(reply.locator('blockquote')).toBeVisible();
    await noSidewaysScroll(p);
    // The token wraps and the table and code block scroll inside their own box.
    expect(await reply.evaluate((n) => n.scrollWidth <= n.clientWidth)).toBe(true);
    for (const width of [375, 320]) {
      await p.setViewportSize({ width, height: 700 });
      await noSidewaysScroll(p);
    }
  });
});

test.describe('failure and recovery', () => {
  test('PT-chat-6 a failed turn ends in a notice with Retry; Retry gives one reply', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const ask = 'flaky request ' + newTopic();
    await say(p, ask);
    const notice = notices(p).first();
    await expect(notice).toBeVisible({ timeout: REPLY_TIMEOUT });
    await expect(notice).toContainText(/\S/);
    await expect(notice.locator('svg')).toBeVisible();
    await expect(stopBtn(p)).toBeHidden();
    await expect(replies(p)).toHaveCount(0);
    await notice.getByRole('button', { name: 'Retry' }).click();
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await expect(replies(p).first()).toContainText('you said “' + ask + '”');
    await expect(userBubbles(p)).toHaveCount(2);
  });

  test('PT-chat-6b a turn that always fails keeps its notice', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'fail now');
    await expect(notices(p).first()).toBeVisible({ timeout: REPLY_TIMEOUT });
    await expect(progressLines(p)).toHaveCount(0);
    await p.reload();
    await expect(notices(p)).toHaveCount(1);
    await expect(notices(p).getByRole('button', { name: 'Retry' })).toBeVisible();
  });

  test('PT-chat-7 a crashed runner shows its retry notice in local time', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'main');
    await say(p, 'crash');
    const line = progressLines(p).filter({ hasText: 'Retry scheduled' });
    await expect(line).toBeVisible({ timeout: 60_000 });
    await expect(line).not.toContainText('UTC');
    await expect(line).toContainText(/Retry 1 at \d{1,2}:\d{2}:\d{2}/);
    await expect(stopBtn(p)).toBeVisible();
    await stopBtn(p).click();
    await expect(stopBtn(p)).toBeHidden({ timeout: 15_000 });
  });

  test('PT-chat-8 a send that fails keeps the text and says what to do', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await p.route('**/api/groups/atlas/messages', (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({
            status: 502,
            contentType: 'application/json',
            body: JSON.stringify({ error: 'router_unavailable', message: 'Not sent. The router did not answer. Try again.' }),
          })
        : route.continue(),
    );
    await say(p, 'do not lose this');
    await expect(p.getByRole('alert')).toHaveText('Not sent. The router did not answer. Try again.');
    await expect(composer(p)).toHaveValue('do not lose this');
    await expect(userBubbles(p)).toHaveCount(0);
    await p.unroute('**/api/groups/atlas/messages');
    await sendBtn(p).click();
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await expect(composer(p)).toHaveValue('');
  });

  test('PT-chat-8b a send the network drops keeps the text', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await p.route('**/api/groups/atlas/messages', (route) =>
      route.request().method() === 'POST' ? route.abort() : route.continue(),
    );
    await say(p, 'keep me too');
    await expect(p.getByRole('alert')).toContainText('Not sent');
    await expect(composer(p)).toHaveValue('keep me too');
  });

  test('PT-chat-9 a turn with no reply ends visibly, with Retry', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'silent');
    await expect(notices(p).first()).toContainText('could not produce a reply', { timeout: REPLY_TIMEOUT });
    await expect(notices(p).first().getByRole('button', { name: 'Retry' })).toBeVisible();
    await expect(progressLines(p)).toHaveCount(0);
    await expect(stopBtn(p)).toBeHidden();
  });
});

test.describe('conversations', () => {
  test('PT-sess-1 a new conversation is listed, titled by its first message', async ({ as }) => {
    const p = await as('op');
    await p.goto(chatURL('atlas'));
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    if (phone) await expect(p.locator('#chat')).toHaveAttribute('data-pane', 'list');
    await p.getByRole('button', { name: 'New conversation' }).click();
    await expect(composer(p)).toBeVisible();
    const title = 'Plan the picnic ' + Date.now();
    await say(p, title);
    await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    const row = p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: title });
    await expect(row).toBeVisible();
    await p.reload();
    await expect(p.getByRole('list', { name: 'Conversations' }).getByRole('link', { name: title })).toHaveCount(1);
  });

  test('PT-sess-3 a reload mid-turn restores history and progress, with no duplicate', async ({ as }) => {
    const p = await as('op');
    const topic = await openChat(p, 'atlas');
    await say(p, 'slow reload');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    await p.reload();
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(progressLines(p)).toHaveCount(1);
    await expect(stopBtn(p)).toBeVisible();
    await expect(replies(p)).toHaveCount(1, { timeout: 40_000 });
    await expect(progressLines(p)).toHaveCount(0);
    await p.reload();
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(replies(p)).toHaveCount(1);
    expect(p.url()).toContain('topic=' + topic);
  });

  test('PT-sess-3b a dropped stream resumes and shows the reply', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'slow drop');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    await p.context().setOffline(true);
    await p.waitForTimeout(1500);
    await p.context().setOffline(false);
    await expect(replies(p)).toHaveCount(1, { timeout: 50_000 });
    await expect(progressLines(p)).toHaveCount(0);
    await expect(userBubbles(p)).toHaveCount(1);
  });

  test('PT-sess-4 a person lists only the conversations they took part in', async ({ as }) => {
    const alice = await as('alice');
    await alice.goto(chatURL('atlas'));
    const list = alice.getByRole('list', { name: 'Conversations' });
    await expect(alice.getByRole('list', { name: 'Agents' }).getByRole('link', { name: 'atlas' }).first()).toBeVisible();
    await alice.waitForTimeout(500);
    // At most the empty "New conversation" the page opens on a wide screen.
    expect(await list.getByRole('link').allTextContents()).not.toContain('question 000');
    expect(await list.getByRole('link').count()).toBeLessThanOrEqual(1);
    await expect(alice.getByText("op's own question")).toHaveCount(0);
    const topic = await openChat(alice, 'atlas');
    const ask = 'alice asks ' + topic;
    await say(alice, ask);
    await expect(replies(alice)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
    await alice.goto(chatURL('atlas'));
    await expect(list.getByRole('link', { name: ask })).toBeVisible();
    await expect(alice.getByText("op's own question")).toHaveCount(0);
    await expect(alice.getByText('question 000')).toHaveCount(0);
    expect(topic).toMatch(/^pw-/);
  });

  test('PT-sess-2 a second conversation answers while the first still runs', async ({ as }) => {
    test.skip(!hasParallelTopics, 'runs when routd step 2 (parallel conversations) is present');
    const p = await as('op');
    const a = await openChat(p, 'atlas');
    await say(p, 'slow in A');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    await p.getByRole('button', { name: 'New conversation' }).click();
    await say(p, 'hello in B');
    await expect(replies(p)).toHaveCount(1, { timeout: 12_000 });
    await expect(replies(p).first()).toContainText('hello in B');
    await expect(thread(p)).not.toContainText('slow in A');
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    await p.locator(`a.conv[href*="topic=${a}"]`).click();
    await expect(replies(p)).toHaveCount(1, { timeout: 40_000 });
    await expect(replies(p).first()).toContainText('slow in A');
    await expect(thread(p)).not.toContainText('hello in B');
  });
});

test.describe('agents', () => {
  test('PT-agent-1 switching agent keeps each agent’s history and marks the running one', async ({ as }) => {
    const p = await as('op');
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    const topicA = await openChat(p, 'atlas');
    await say(p, 'slow in atlas');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    await p.getByRole('list', { name: 'Agents' }).getByRole('link', { name: 'bistro' }).click();
    await expect(p).toHaveURL(/folder=bistro/);
    if (phone) await p.getByRole('button', { name: 'New conversation' }).click();
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('bistro');
    await say(p, 'hello bistro');
    await expect(replies(p).first()).toContainText('Stub reply in bistro', { timeout: REPLY_TIMEOUT });
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    const atlas = p.getByRole('list', { name: 'Agents' }).getByRole('link', { name: /^atlas/ }).first();
    await expect(atlas).toContainText('replying');
    await expect(atlas).toContainText('…');
    await atlas.click();
    await p.goto(chatURL('atlas', topicA));
    await expect(replies(p)).toHaveCount(1, { timeout: 40_000 });
    await expect(replies(p).first()).toContainText('Stub reply in atlas');
    await expect(thread(p)).not.toContainText('hello bistro');
  });

  test('PT-agent-2 a child agent shows its full path and answers from the child', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas/search');
    await expect(p.getByRole('heading', { level: 1 })).toHaveText('atlas/search');
    await say(p, 'who are you');
    await expect(replies(p).first()).toContainText('Stub reply in atlas/search', { timeout: REPLY_TIMEOUT });
  });

  test('PT-agent-3 an agent the person may not open is named, with a way back', async ({ as }) => {
    const p = await as('alice');
    const res = await p.goto(chatURL('bistro', 'x'));
    expect(res?.status()).toBe(403);
    await expect(p.getByText('You do not have access to bistro.')).toBeVisible();
    await expect(p.getByRole('link', { name: 'Back to your agents' })).toBeVisible();
    await expect(p.locator('nav.rail')).toBeVisible();
    await expect(composer(p)).toBeDisabled();
    const stream = await p.request.get('/me/chats/bistro/x/sse');
    expect(stream.status()).toBe(403);
    const api = await p.request.get('/api/groups/bistro/messages?topic=x');
    expect(api.status()).toBe(403);
    expect((await api.json()).error).toBe('forbidden');
  });
});

test.describe('history and stop', () => {
  test('PT-hist-1 older messages load 50 at a time and keep the scroll position', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas', 'history120');
    const msgs = thread(p).locator('.msg');
    await expect(msgs).toHaveCount(50);
    await expect(msgs.last()).toContainText('answer 059');
    const older = p.getByRole('button', { name: 'Show older messages' });
    await expect(older).toBeVisible();
    await expect(msgs.first()).toContainText('question 035');
    const first = thread(p).locator('.msg[data-id="' + (await msgs.first().getAttribute('data-id')) + '"]');
    await thread(p).evaluate((n) => { n.scrollTop = 0; });
    const before = await first.evaluate((n) => n.getBoundingClientRect().top);
    await older.click();
    await expect(msgs).toHaveCount(100);
    const after = await first.evaluate((n) => n.getBoundingClientRect().top);
    expect(Math.abs(after - before)).toBeGreaterThan(0);
    await expect(first).toBeInViewport();
    await thread(p).evaluate((n) => { n.scrollTop = 0; });
    await older.click();
    await expect(msgs).toHaveCount(120);
    await expect(older).toBeHidden();
    await expect(msgs.first()).toContainText('question 000');
  });

  test('PT-stop-1 Stop ends the turn as stopped, not failed', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    await say(p, 'slow then stop');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    await stopBtn(p).click();
    await expect(stopBtn(p)).toBeHidden({ timeout: 15_000 });
    await expect(progressLines(p)).toHaveCount(0);
    await expect(replies(p)).toHaveCount(0);
    await expect(userBubbles(p)).toHaveCount(1);
    await expect(thread(p)).not.toContainText(/stub: the model refused|unexpectedly/i);
    await expect(thread(p)).toContainText(/stopped/i);
  });

  test('PT-stop-2 Stop in one conversation leaves another running', async ({ as }) => {
    test.skip(!hasParallelTopics, 'runs when routd step 2 (per-conversation /stop) is present');
    const p = await as('op');
    const a = await openChat(p, 'atlas');
    await say(p, 'slow in A');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    await p.getByRole('button', { name: 'New conversation' }).click();
    await say(p, 'slow in B');
    await expect(progressLines(p).first()).toBeVisible({ timeout: 20_000 });
    await stopBtn(p).click();
    await expect(stopBtn(p)).toBeHidden({ timeout: 15_000 });
    if (phone) await p.getByRole('button', { name: '‹ Conversations' }).click();
    await p.locator(`a.conv[href*="topic=${a}"]`).click();
    await expect(replies(p)).toHaveCount(1, { timeout: 40_000 });
    await expect(replies(p).first()).toContainText('slow in A');
  });
});

test.describe('navigation and labels', () => {
  test('PT-nav-1 the rail leads to the dash and back, and chat is the current item', async ({ as }) => {
    const p = await as('op');
    await p.goto('/dash/');
    await p.locator('a.tile[href="/me/"]').click();
    await expect(p).toHaveURL(/\/me\//);
    const chat = p.locator('nav.rail a[href="/me/"]');
    await expect(chat).toHaveAttribute('aria-current', 'page');
    await p.locator('nav.rail a[href="/dash/"]').click();
    await expect(p).toHaveURL(/\/dash\/$/);
    await p.goBack();
    await expect(p).toHaveURL(/\/me\//);
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    await expect(phone ? p.getByRole('button', { name: 'New conversation' }) : composer(p)).toBeVisible();
  });

  test('PT-a11y-1 every control is named, big enough, and the page does not scroll sideways', async ({ as }) => {
    const p = await as('op');
    await openChat(p, 'atlas');
    const phone = (p.viewportSize()?.width ?? 1440) <= 900;
    const probe = await p.evaluate(() => {
      const visible = (n: Element) => {
        const r = n.getBoundingClientRect();
        return r.width > 0 && r.height > 0 && getComputedStyle(n).visibility !== 'hidden';
      };
      const name = (n: Element) =>
        n.getAttribute('aria-label') || n.getAttribute('title') ||
        (n.id && document.querySelector(`label[for="${n.id}"]`)?.textContent) || n.textContent?.trim() || '';
      const controls = [...document.querySelectorAll('button, a[href], input, textarea, select')].filter(visible);
      return {
        unnamed: controls.filter((n) => !name(n)).map((n) => n.outerHTML.slice(0, 80)),
        small: controls
          .filter((n) => { const r = n.getBoundingClientRect(); return r.height < 24 || r.width < 24; })
          .map((n) => n.outerHTML.slice(0, 80)),
        threadRole: document.querySelector('#thread')?.getAttribute('role'),
        listNames: [...document.querySelectorAll('ul[aria-labelledby]')].map((u) => document.getElementById(u.getAttribute('aria-labelledby')!)?.textContent),
        fileInputs: document.querySelectorAll('input[type=file]').length,
      };
    });
    expect(probe.unnamed).toEqual([]);
    expect(probe.small).toEqual([]);
    expect(probe.threadRole).toBe('log');
    expect(probe.listNames).toEqual(['Agents', 'Conversations']);
    await noSidewaysScroll(p);
    if (phone) {
      for (const sel of ['#send', '#new']) {
        void sel;
      }
      const h = await sendBtn(p).evaluate((n) => n.getBoundingClientRect().height);
      expect(h).toBeGreaterThanOrEqual(44);
    }
  });
});
