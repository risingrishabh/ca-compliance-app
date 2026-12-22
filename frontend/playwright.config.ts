import { existsSync } from 'node:fs';
import { defineConfig } from '@playwright/test';

const chromePath =
  process.env.PLAYWRIGHT_CHROME_PATH ||
  (existsSync('/usr/bin/google-chrome') ? '/usr/bin/google-chrome' : undefined);

export default defineConfig({
  testDir: './e2e',
  timeout: 45_000,
  use: {
    baseURL: process.env.E2E_BASE_URL ?? 'http://127.0.0.1:5173',
    trace: 'on-first-retry',
    launchOptions: chromePath ? { executablePath: chromePath } : undefined,
  },
});
