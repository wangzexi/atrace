import { expect, test, type APIRequestContext } from '@playwright/test'

// Synthetic records only. A feed with one Markdown post, and one long conversation with tool calls.
const at = (minutes: number) => Date.UTC(2026, 0, 1, 0, 0) + minutes * 60_000
function seed() {
  const records: object[] = [
    { type: 'account', source: 'notes', native_id: 'alex', name: 'Alex', is_self: true },
    { type: 'container', source: 'notes', native_id: 'public', kind: 'feed' },
    { type: 'entry', source: 'notes', native_id: 'p1', container_native_id: 'public', actor_native_id: 'alex', kind: 'post', ts: at(0), observed_at: at(0), text: '## Plan\n\nA **bold** line with ==mark==.' },
    { type: 'account', source: 'codex-laptop', native_id: 'user', name: 'Alex', is_self: true },
    { type: 'account', source: 'codex-laptop', native_id: 'assistant', name: 'Agent' },
    { type: 'container', source: 'codex-laptop', native_id: 's1', kind: 'session', title: 'Fix the login bug', created_at: at(10), updated_at: at(200), meta: { platform: 'Example Agent', device: 'laptop', cwd: '/Users/alex/app' } },
  ]
  let previous = ''
  const add = (id: string, actor: string, kind: string, minute: number, text: string, tools?: string[]) => {
    records.push({ type: 'entry', source: 'codex-laptop', native_id: 's1/' + id, container_native_id: 's1', actor_native_id: actor, kind, ts: at(minute), seq: minute, observed_at: at(minute), text, ref_native_id: previous || undefined, attrs: tools ? { tools } : undefined })
    previous = 's1/' + id
  }
  for (let round = 0; round < 12; round++) {
    const minute = 10 + round * 15
    add(`u${round}`, 'user', 'message', minute, round === 0 ? 'Fix the login bug' : `Next step ${round}`)
    add(`t${round}a`, 'assistant', 'event', minute + 1, '', ['bash'])
    add(`t${round}b`, 'assistant', 'event', minute + 2, '', ['bash'])
    add(`a${round}`, 'assistant', 'message', minute + 3, `Done with step ${round}. See [the file](/Users/alex/app/a.go).\n\n${'More detail on the change. '.repeat(30)}`)
  }
  return records.map((r) => JSON.stringify(r)).join('\n') + '\n'
}

// The address of the conversation's page, read from its card in the timeline.
async function conversationPath(request: APIRequestContext) {
  const page = await (await request.get('/api/entries?types=Session')).json()
  return page.entries.find((e: { post: { title: string } }) => e.post.title === 'Fix the login bug').url as string
}

test.beforeAll(async ({ request }) => {
  const response = await request.post('/v1/put', { data: seed(), headers: { 'Content-Type': 'application/x-ndjson' } })
  expect(response.ok()).toBeTruthy()
})

test('a post renders as Markdown by default', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Plan' })).toBeVisible()
  await expect(page.locator('mark', { hasText: 'mark' })).toBeVisible()
})

test('a conversation is a card with its title, and opens as a page that folds the work', async ({ page }) => {
  await page.goto('/')
  await page.getByLabel('筛选和搜索').click()
  await page.locator('.filter-panel .chip', { hasText: '会话' }).first().click()
  await page.mouse.click(5, 5)
  const card = page.locator('.chat-card', { hasText: 'Fix the login bug' })
  await expect(card).toBeVisible()
  await expect(card).not.toContainText('Example Agent')
  await card.click()
  await expect(page).toHaveURL(/\/c\d+/)
  await expect(page.locator('.chat-title')).toHaveText('Fix the login bug')
  // The conversation opens at its end: the last answer is on screen, the work before it is one folded line.
  await expect(page.getByText('Done with step 11.')).toBeVisible()
  const work = page.locator('.chat-work').last()
  await expect(work).toContainText('运行了 2 个命令')
  await work.locator('summary').click()
  await expect(work.getByText('Shell')).toBeVisible()
  await expect(work.getByText('×2')).toBeVisible()
  // A link to a file on the machine it ran on opens nothing: it is shown as text.
  await expect(page.locator('a[href^="/Users/alex"]')).toHaveCount(0)
})

test('the info card says what the data source reported', async ({ page, request }) => {
  await page.goto(await conversationPath(request))
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.getByLabel('会话信息').click()
  const card = page.locator('.chat-info')
  await expect(card).toContainText('Example Agent')
  await expect(card).toContainText('laptop')
  await expect(card).toContainText('/Users/alex/app')
})

test('clicking the title goes to the top first, then back', async ({ page, request }) => {
  await page.goto('/')
  await page.goto(await conversationPath(request))
  await expect(page.getByText('Done with step 11.')).toBeVisible()
  expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(0)
  await page.locator('.notes-title').click()
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0)
  await page.locator('.notes-title').click()
  await expect(page).toHaveURL(/\/$/)
})

test('the Markdown for AI tags the owner’s words and folds the tool calls', async ({ request }) => {
  const body = await (await request.get(`${await conversationPath(request)}.md`)).text()
  expect(body).toContain('类型: 会话')
  expect(body).toContain('平台: Example Agent')
  expect(body).toContain('位置: laptop:/Users/alex/app')
  expect(body).toContain('<user>\nFix the login bug\n</user>')
  expect(body).toContain('*调用了 2 次工具：bash*')
})

test('settings list the data sources and the renderers', async ({ page }) => {
  await page.goto('/settings/sources/')
  await expect(page.getByText('codex-laptop')).toBeVisible()
  await expect(page.getByText('notes', { exact: true })).toBeVisible()
  await page.goto('/settings/renderers/')
  await expect(page.getByText('markdown', { exact: true })).toBeVisible()
  await expect(page.getByText('兜底')).toBeVisible()
})

test('a conversation is made public from its page, and the page shows it', async ({ page, request }) => {
  await page.goto(await conversationPath(request))
  page.once('dialog', (dialog) => void dialog.accept())
  await page.getByRole('button', { name: '未公开，点击公开' }).click()
  await expect(page.getByRole('button', { name: '已公开，点击取消公开' })).toBeVisible()
  // and the page, read again, says the same
  await page.reload()
  await expect(page.getByRole('button', { name: '已公开，点击取消公开' })).toBeVisible()
})
