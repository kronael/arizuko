import { defineConfig } from '@playwright/test';

// Every chat case runs at 1440 x 900 and 375 x 812. CHAT_SCHEME=dark runs the
// suite under prefers-color-scheme: dark.
const colorScheme = process.env.CHAT_SCHEME === 'dark' ? 'dark' : 'light';

export default defineConfig({
  testDir: './tests',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  globalSetup: require.resolve('./global-setup.ts'),
  globalTeardown: require.resolve('./global-teardown.ts'),
  use: { trace: 'retain-on-failure', colorScheme },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1440, height: 900 } } },
    { name: 'phone', use: { viewport: { width: 375, height: 812 }, hasTouch: true, isMobile: true } },
  ],
});
