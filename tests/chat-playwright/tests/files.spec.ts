// Attachments: the paperclip of the signed-in page (plan step 6). The stack
// runs with MEDIA_ENABLED=true and a 1 MiB cap per file.
import {
  test, expect, openChat, say, composer, sendBtn, userBubbles, replies, notices, noSidewaysScroll, REPLY_TIMEOUT, guestToken, newTopic,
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
  await p.reload();
  await expect(composer(p)).toBeEnabled();
  const own = '[Document: ' + name + '] please read this';
  await expect(userBubbles(p)).toHaveCount(1);
  await expect(userBubbles(p).first()).toHaveText(own);
  await expect(p.locator('#subtitle')).toContainText('[Document: quarterly-report');
  await expect(p.locator('#subtitle')).not.toContainText('<attachment');
  await expect(p.locator('#convs')).not.toContainText('<attachment');
  await expect(p.locator('#chat')).not.toContainText('<attachment');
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

test('PT-file-2 a file over the cap is refused when it is picked, before any upload', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas');
  let posted = false;
  p.on('request', (r) => { if (r.method() === 'POST') posted = true; });
  await composer(p).fill('this should stay');
  await p.locator('#picker').setInputFiles({ name: 'big.bin', mimeType: 'application/octet-stream', buffer: Buffer.alloc(2 << 20, 1) });
  await expect(p.getByRole('alert')).toContainText('big.bin is larger than 1 MB');
  await expect(composer(p)).toHaveValue('this should stay');
  await expect(p.getByRole('button', { name: 'Remove big.bin' })).toHaveCount(0);
  await expect(sendBtn(p)).toBeEnabled();
  expect(posted).toBe(false);
});

test('PT-file-4 a file-only send titles the conversation with the file name', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas');
  await p.locator('#picker').setInputFiles({ name: 'only.txt', mimeType: 'text/plain', buffer: Buffer.from('x') });
  await composer(p).press('Enter');
  await expect(userBubbles(p)).toHaveCount(1);
  await expect(p.locator('#subtitle')).toHaveText('[Document: only.txt]');
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
});

test('PT-file-5 Retry resends the words only, not the files staged since', async ({ as }) => {
  const p = await as('op');
  await openChat(p, 'atlas', newTopic());
  await p.locator('#picker').setInputFiles({ name: 'first.txt', mimeType: 'text/plain', buffer: Buffer.from('1') });
  await say(p, 'flaky request ' + newTopic());
  await expect(notices(p).first()).toBeVisible({ timeout: REPLY_TIMEOUT });
  await p.reload();
  await expect(notices(p).first()).toBeVisible();
  await p.locator('#picker').setInputFiles({ name: 'staged.txt', mimeType: 'text/plain', buffer: Buffer.from('2') });
  const sent = p.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/messages'));
  await notices(p).first().getByRole('button', { name: 'Retry' }).click();
  expect((await sent).headers()['content-type']).toContain('application/json');
  await expect(p.getByRole('button', { name: 'Remove staged.txt' })).toBeVisible();
  await expect(replies(p)).toHaveCount(1, { timeout: REPLY_TIMEOUT });
  await expect(p.locator('#chat')).not.toContainText('<attachment');
});

test('PT-file-3 a guest has no paperclip', async ({ as }) => {
  const p = await as('guest');
  await p.goto('/chat/' + guestToken() + '/');
  await expect(composer(p)).toBeVisible();
  await expect(p.locator('#attach')).toHaveCount(0);
});
