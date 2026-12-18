// Attachments: the paperclip of the signed-in page (plan step 6). The stack
// runs with MEDIA_ENABLED=true and a 1 MiB cap per file.
import {
  test, expect, openChat, say, composer, sendBtn, userBubbles, replies, noSidewaysScroll, REPLY_TIMEOUT, guestToken,
} from './fixtures';

const clip = (p: import('@playwright/test').Page) => p.getByRole('button', { name: 'Attach files' });

test('PT-file-1 a person attaches a file, sends it, and the agent receives it', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas');
  const name = 'quarterly-report-with-a-rather-extended-file-name-for-a-phone-screen.txt';
  const chooser = p.waitForEvent('filechooser');
  await clip(p).click();
  await (await chooser).setFiles({ name, mimeType: 'text/plain', buffer: Buffer.from('hello from a file') });
  await expect(p.getByRole('list', { name: 'Attached files' })).toContainText(name);
  await expect(p.getByRole('button', { name: 'Remove ' + name })).toBeVisible();
  await noSidewaysScroll(p);
  await say(p, 'please read this');
  await expect(userBubbles(p)).toHaveCount(1);
  await expect(userBubbles(p).first()).toContainText('[Document: ' + name + '] please read this');
  await expect(p.getByRole('list', { name: 'Attached files' })).toBeHidden();
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
  await expect(replies(p).first()).toContainText('File received: ' + name);
  await expect(p.getByRole('alert')).toBeHidden();
  await noSidewaysScroll(p);
});

test('PT-file-1b the paperclip and the chips are real controls on a phone', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas');
  const box = await clip(p).boundingBox();
  expect(box!.width).toBeGreaterThanOrEqual(40);
  expect(box!.height).toBeGreaterThanOrEqual(40);
  await p.locator('#picker').setInputFiles({ name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.from('A') });
  const rm = p.getByRole('button', { name: 'Remove a.txt' });
  const r = await rm.boundingBox();
  expect(r!.height).toBeGreaterThanOrEqual(32);
  await rm.click();
  await expect(p.getByRole('list', { name: 'Attached files' })).toBeHidden();
});

test('PT-file-2 a file over the cap is refused and the text and file stay', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas');
  await p.locator('#picker').setInputFiles({ name: 'big.bin', mimeType: 'application/octet-stream', buffer: Buffer.alloc(2 << 20, 1) });
  await say(p, 'this should stay');
  await expect(p.getByRole('alert')).toContainText('big.bin is larger than 1 MB');
  await expect(composer(p)).toHaveValue('this should stay');
  await expect(p.getByRole('button', { name: 'Remove big.bin' })).toBeVisible();
  await expect(userBubbles(p)).toHaveCount(0);
  await expect(sendBtn(p)).toBeEnabled();
});

test('PT-file-3 a guest has no paperclip', async ({ as }) => {
  const p = await as('guest');
  await p.goto('/chat/' + guestToken() + '/');
  await expect(composer(p)).toBeVisible();
  await expect(p.locator('#attach')).toHaveCount(0);
});
