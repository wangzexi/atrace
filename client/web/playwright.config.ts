import { defineConfig } from '@playwright/test'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

// The archive server is started fresh on a temporary database, without authentication, and filled by the tests.
const port = process.env.ATRACE_TEST_PORT || '8190'
const baseURL = 'http://127.0.0.1:' + port
// The same database again, read as a visitor: no --dev-no-auth, so nobody is the owner.
const visitorPort = String(Number(port) + 1)
const directory = mkdtempSync(join(tmpdir(), 'atrace-browser-'))
export default defineConfig({
  testDir: './tests',
  workers: 1,
  retries: 0,
  outputDir: join(directory, 'results'),
  reporter: [['list']],
  use: {
    baseURL,
    browserName: 'chromium',
    // The system Chrome is used when set: ATRACE_TEST_CHANNEL=chrome. CI installs the bundled Chromium instead.
    channel: process.env.ATRACE_TEST_CHANNEL || undefined,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  webServer: [
    {
      command:
        `cd ../../server && go run ./cmd/atrace-server serve --db ${join(directory, 'test.db')} ` +
        `--blobs ${join(directory, 'blobs')} --web-dir ../client/web/build --addr 127.0.0.1:${port} --dev-no-auth`,
      url: baseURL + '/',
      reuseExistingServer: false,
      timeout: 120_000,
    },
    {
      command:
        `sleep 8 && cd ../../server && go run ./cmd/atrace-server serve --db ${join(directory, 'test.db')} ` +
        `--blobs ${join(directory, 'blobs')} --web-dir ../client/web/build --addr 127.0.0.1:${visitorPort}`,
      url: 'http://127.0.0.1:' + visitorPort + '/',
      reuseExistingServer: false,
      timeout: 120_000,
    },
  ],
})
