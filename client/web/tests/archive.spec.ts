import { expect, test, type APIRequestContext } from '@playwright/test'
import { account, asOwner, logIn, message, post, refOf, submit } from './helpers'

// Synthetic records only. A feed with one Markdown post, and one long conversation with tool calls.
const at = (minutes: number) => Date.UTC(2026, 0, 1, 0, 0) + minutes * 60_000
async function seed(request: APIRequestContext) {
  const records: object[] = [
    account('notes', 'alex', 'Alex'),
    post('notes', 'p1', 'alex', '## Plan\n\nA **bold** line with ==mark==.', at(0)),
    account('codex-laptop', 'user', 'Alex'),
    account('codex-laptop', 'assistant', 'Agent'),
  ]
  let previous: string | null = null
  const chat = (id: string, author: string, minute: number, text: string | null, tools: string[] = []) => {
    records.push(message('codex-laptop', 's1', id, author, previous, text, tools, at(minute)))
    previous = 's1/' + id
  }
  for (let round = 0; round < 12; round++) {
    const minute = 10 + round * 15
    chat(`u${round}`, 'user', minute, round === 0 ? 'Fix the login bug' : `Next step ${round}`)
    chat(`t${round}a`, 'assistant', minute + 1, null, ['bash'])
    chat(`t${round}b`, 'assistant', minute + 2, null, ['bash'])
    chat(`a${round}`, 'assistant', minute + 3, `Done with step ${round}. See [the file](/Users/alex/app/a.go).\n\n${'More detail on the change. '.repeat(30)}`)
  }
  records.push({
    type: 'session', source: 'codex-laptop', id: 's1', title: 'Fix the login bug', head: previous,
    meta: { platform: 'Example Agent', device: 'laptop', cwd: '/Users/alex/app', environment: null }, ts: at(10), raw: null,
  })
  await submit(request, records)
  expect((await asOwner.post(request, '/admin/people', { name: 'Alex', accounts: [{ source: 'notes', id: 'alex' }, { source: 'codex-laptop', id: 'user' }] })).ok()).toBeTruthy()
  for (const [source, id] of [['notes', 'p1'], ['codex-laptop', 's1']])
    expect((await asOwner.patch(request, '/admin/items/' + (await refOf(request, source, id)), { state: 'private' })).ok()).toBeTruthy()
}

// The address of the conversation's page, read from its card in the timeline.
async function conversationPath(request: APIRequestContext) {
  return '/' + (await refOf(request, 'codex-laptop', 's1'))
}

test.beforeAll(async ({ request }) => {
  await seed(request)
})
test.beforeEach(async ({ page }) => {
  await logIn(page)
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
  const card = page.locator('.chat-card', { hasText: 'Fix the login bug' }).first()
  await expect(card).toBeVisible()
  await expect(card).not.toContainText('Example Agent')
  await card.click()
  await expect(page).toHaveURL(/\/[a-z0-9]{8}/)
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

test('the Markdown for AI tags the speakers and folds the tool calls', async ({ request }) => {
  const body = await (await asOwner.get(request, `${await conversationPath(request)}.md`)).text()
  expect(body).toContain('# Fix the login bug')
  expect(body).toContain('**Alex**：Fix the login bug')
  expect(body).toContain('*调用了 2 次工具：bash*')
  expect(body).not.toContain('Example Agent')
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
