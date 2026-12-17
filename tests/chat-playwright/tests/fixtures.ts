import { test as base, expect, Page, BrowserContext } from '@playwright/test';
import { existsSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { randomUUID } from 'node:crypto';

export { expect };

export const people = {
  op: { sub: 'op', name: 'Op' },
  googleOp: { sub: 'google:op', name: 'Op' },
  alice: { sub: 'alice', name: 'Alice' },
  newbie: { sub: 'newbie', name: 'Newbie' },
} as const;
export type Person = keyof typeof people | 'guest';

// Per-conversation parallel turns and per-conversation /stop come with routd
// step 2 (routd/dispatch_topics_test.go). The cases that need it run when it
// is present.
export const hasParallelTopics = existsSync(
  join(resolve(__dirname, '..', '..', '..'), 'routd', 'dispatch_topics_test.go'),
);

export const baseURL = () => process.env.CHAT_BASE_URL!;
export const guestToken = () => process.env.CHAT_GUEST_TOKEN!;

type Fixtures = {
  as: (who: Person) => Promise<Page>;
};

export const test = base.extend<Fixtures>({
  as: async ({ browser, viewport, colorScheme, hasTouch, isMobile }, use) => {
    const contexts: BrowserContext[] = [];
    await use(async (who) => {
      const headers: Record<string, string> =
        who === 'guest' ? {} : { 'X-User-Sub': people[who].sub, 'X-User-Name': people[who].name };
      const ctx = await browser.newContext({
        baseURL: baseURL(),
        viewport,
        colorScheme,
        hasTouch,
        isMobile,
        extraHTTPHeaders: headers,
      });
      contexts.push(ctx);
      return ctx.newPage();
    });
    // Without routd step 2 the conversations of one agent run one after the
    // other, so a case ends only when its turn has.
    for (const c of contexts) {
      for (const page of c.pages()) {
        await page
          .waitForFunction(() => !document.querySelector('#chat')?.getAttribute('data-running'), null, { timeout: 60_000 })
          .catch(() => {});
      }
      await c.close();
    }
  },
});

export const newTopic = () => 'pw-' + randomUUID();

export const chatURL = (folder: string, topic?: string) =>
  `/me/?folder=${encodeURIComponent(folder)}` + (topic ? `&topic=${encodeURIComponent(topic)}` : '');

export const composer = (p: Page) => p.getByLabel('Message');
export const sendBtn = (p: Page) => p.getByRole('button', { name: 'Send', exact: true });
export const thread = (p: Page) => p.getByRole('log');
export const userBubbles = (p: Page) => thread(p).locator('.msg.user');
export const replies = (p: Page) => thread(p).locator('.msg.assistant');
export const progressLines = (p: Page) => thread(p).locator('[data-status="1"]');
export const stopBtn = (p: Page) => p.getByRole('button', { name: 'Stop' });
export const notices = (p: Page) => thread(p).locator('.notice');

export async function say(p: Page, text: string) {
  await composer(p).fill(text);
  await composer(p).press('Enter');
}

// Opens one conversation of one agent and waits until the page is ready to send.
export async function openChat(p: Page, folder: string, topic = newTopic()) {
  await p.goto(chatURL(folder, topic));
  await expect(composer(p)).toBeEnabled();
  await expect(p.locator('#chat')).toHaveAttribute('data-pane', 'conv');
  return topic;
}

// The page never scrolls sideways.
export async function noSidewaysScroll(p: Page) {
  const w = await p.evaluate(() => ({
    sw: document.documentElement.scrollWidth,
    cw: document.documentElement.clientWidth,
  }));
  expect(w.sw).toBe(w.cw);
}

export const REPLY_TIMEOUT = 45_000;
