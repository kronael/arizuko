// Screenshots of the chat states for the design check. Runs only when
// CHAT_SHOTS names an output directory; CHAT_SCHEME=dark gives the dark set.
// Files are <dir>/chat-<width>-<state>-<scheme>.png.
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import {
  test, expect, openChat, say, chatURL, composer, replies, progressLines, notices, stopBtn, guestToken, REPLY_TIMEOUT,
} from './fixtures';

const dir = process.env.CHAT_SHOTS;
const scheme = process.env.CHAT_SCHEME === 'dark' ? 'dark' : 'light';

test.skip(!dir, 'set CHAT_SHOTS to capture screenshots');

test('chat states', async ({ as }, info) => {
  test.setTimeout(240_000);
  mkdirSync(dir!, { recursive: true });
  const width = info.project.use.viewport!.width;
  const shot = async (p: import('@playwright/test').Page, state: string) => {
    await p.waitForTimeout(300);
    await p.screenshot({ path: join(dir!, `chat-${width}-${state}-${scheme}.png`) });
  };
  const phone = width <= 900;

  const op = await as('op');
  await op.goto(chatURL('atlas'));
  await expect(op.getByRole('list', { name: 'Agents' }).getByRole('link').first()).toBeVisible();
  await shot(op, 'home');

  await openChat(op, 'atlas/search');
  await say(op, 'long');
  await expect(replies(op).first()).toBeVisible({ timeout: REPLY_TIMEOUT });
  await expect(stopBtn(op)).toBeHidden({ timeout: 15_000 });
  await shot(op, 'done');

  await openChat(op, 'bistro');
  await say(op, 'slow please');
  await expect(progressLines(op).first()).toContainText('Looking through the files', { timeout: 30_000 });
  await shot(op, 'streaming');
  await expect(replies(op).first()).toBeVisible({ timeout: 40_000 });

  await openChat(op, 'main');
  await say(op, 'fail now');
  await expect(notices(op).first()).toBeVisible({ timeout: REPLY_TIMEOUT });
  await shot(op, 'fail');

  await openChat(op, 'atlas', 'history120');
  await expect(op.getByRole('button', { name: 'Show older messages' })).toBeVisible();
  await shot(op, 'history');

  const alice = await as('alice');
  await alice.goto(chatURL('bistro', 'x'));
  await expect(alice.getByText('You do not have access to bistro.')).toBeVisible();
  await shot(alice, 'refused');

  const guest = await as('guest');
  await guest.goto(`/chat/${guestToken()}/`);
  await expect(composer(guest)).toBeVisible();
  await say(guest, 'hello');
  await expect(replies(guest).first()).toBeVisible({ timeout: REPLY_TIMEOUT });
  await expect(stopBtn(guest)).toBeHidden({ timeout: 15_000 });
  await shot(guest, 'guest');

  if (phone) {
    await op.goto(chatURL('atlas'));
    await expect(op.getByRole('button', { name: 'New conversation' })).toBeVisible();
    await shot(op, 'list');
  }
});
