import { defineConfig } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

// One archive server, started fresh on a temporary directory and filled by the tests. They are the owner by
// logging in with a token, and a visitor by not doing so.
const port = process.env.ATRACE_TEST_PORT || '8190'
const baseURL = 'http://127.0.0.1:' + port
const directory = mkdtempSync(join(tmpdir(), 'atrace-browser-'))
const store = ['--db', join(directory, 'test.db'), '--blobs', join(directory, 'blobs')]
// The tokens are made before the server starts, once: the test workers read this file again and find them set.
function token(scope: string, name: string) {
  if (!process.env[name])
    process.env[name] = execFileSync('go', ['run', './cmd/atrace-server', 'token', 'create', '--scope', scope, ...store], {
      cwd: '../../server',
    })
      .toString()
      .trim()
  return process.env[name]
}
token('admin', 'ATRACE_TEST_OWNER')
token('write:*', 'ATRACE_TEST_WRITER')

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
  webServer: {
    command:
      `cd ../../server && go run ./cmd/atrace-server serve ${store.join(' ')} --core-dir ${join(directory, 'core')} ` +
      `--web-dir ../client/web/build --addr 127.0.0.1:${port}`,
    url: baseURL + '/api/site',
    reuseExistingServer: false,
    timeout: 120_000,
  },
})
