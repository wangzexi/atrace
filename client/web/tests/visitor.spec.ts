import { expect, test } from '@playwright/test'

// The visitor is the same database read without being the owner. The owner server publishes; the visitor
// server (the next port) shows what was published and nothing else.
const owner = 'http://127.0.0.1:' + (process.env.ATRACE_TEST_PORT || '8190')
const visitor = 'http://127.0.0.1:' + String(Number(process.env.ATRACE_TEST_PORT || '8190') + 1)
const at = (minutes: number) => Date.UTC(2026, 0, 2, 0, 0) + minutes * 60_000

const records = [
  { type: 'account', source: 'notes', native_id: 'alex', name: 'Alex', is_self: true },
  { type: 'container', source: 'notes', native_id: 'public', kind: 'feed' },
  {
    type: 'entry',
    source: 'notes',
    native_id: 'v-open',
    container_native_id: 'public',
    actor_native_id: 'alex',
    kind: 'post',
    ts: at(0),
    observed_at: at(0),
    text: 'An open note',
  },
  {
    type: 'entry',
    source: 'notes',
    native_id: 'v-shut',
    container_native_id: 'public',
    actor_native_id: 'alex',
    kind: 'post',
    ts: at(1),
    observed_at: at(1),
    text: 'A shut note',
  },
  { type: 'account', source: 'agent-desk', native_id: 'user', name: 'Alex', is_self: true },
  { type: 'account', source: 'agent-desk', native_id: 'assistant', name: 'Agent' },
  {
    type: 'container',
    source: 'agent-desk',
    native_id: 'visitor-session',
    kind: 'session',
    title: 'Shared chat',
    created_at: at(5),
    updated_at: at(8),
    meta: { platform: 'Example Agent', device: 'desk-machine', cwd: '/home/alex/secret-project' },
  },
  {
    type: 'entry',
    source: 'agent-desk',
    native_id: 'vq',
    container_native_id: 'visitor-session',
    actor_native_id: 'user',
    kind: 'message',
    ts: at(5),
    seq: 1,
    observed_at: at(5),
    text: 'What is the plan?',
  },
  {
    type: 'entry',
    source: 'agent-desk',
    native_id: 'va',
    container_native_id: 'visitor-session',
    actor_native_id: 'assistant',
    kind: 'message',
    ts: at(6),
    seq: 2,
    observed_at: at(6),
    text: 'The plan is short.',
    ref_native_id: 'vq',
  },
]

test('a visitor reads what was published, in the same page, and nothing else', async ({
  page,
  request,
}) => {
  const put = await request.post(owner + '/v1/put', {
    data: records.map((r) => JSON.stringify(r)).join('\n') + '\n',
    headers: { 'Content-Type': 'application/x-ndjson' },
  })
  expect(put.ok()).toBeTruthy()
  const posts = (await (await request.get(owner + '/api/entries?types=Create')).json()).entries as {
    ref: string
    post: { content: string }
  }[]
  const open = posts.find((p) => p.post.content === 'An open note')!
  const chats = (await (await request.get(owner + '/api/entries?types=Session')).json()).entries as {
    ref: string
    url: string
    post: { title: string }
  }[]
  const chat = chats.find((c) => c.post.title === 'Shared chat')!
  expect(
    (await request.patch(owner + '/admin/entry/' + open.ref, { data: { public: true } })).ok(),
  ).toBeTruthy()
  const shared = await request.patch(owner + '/admin/entry/' + chat.url.slice(1), {
    data: { public: true },
  })
  expect(shared.ok()).toBeTruthy()
  // the address a visitor is given: the one it was made public under, not its number in the archive
  const address = (await shared.json()).ref as string
  expect(address).toMatch(/^[A-Za-z0-9]{8}$/)
  const ownerSession = await (await request.get(owner + '/api/entry?ref=' + address)).json()
  const visitorSession = await (await request.get(visitor + '/api/entry?ref=' + address)).json()
  expect(ownerSession.url).toBe('/' + address)
  expect(visitorSession.url).toBe(ownerSession.url)
  for (const origin of [owner, visitor]) {
    const markdown = await request.get(origin + '/' + address + '.md')
    expect(markdown.ok()).toBeTruthy()
    expect(await markdown.text()).toContain('类型: 会话')
  }

  const refused: string[] = []
  page.on('response', (response) => {
    if (response.status() === 401) refused.push(response.url())
  })

  await page.goto(visitor + '/')
  await expect(page.getByText('An open note')).toBeVisible()
  await expect(page.getByText('A shut note')).toHaveCount(0)

  // opening a page is one request for the entry, with everything the page needs
  const reads: string[] = []
  page.on('request', (request) => {
    const { pathname } = new URL(request.url())
    if (pathname.startsWith('/api/entry') || pathname.startsWith('/api/conversations')) reads.push(pathname)
  })
  await page.goto(visitor + '/' + address)
  await expect(page.getByText('What is the plan?')).toBeVisible()
  await expect(page.getByText('The plan is short.')).toBeVisible()
  expect(reads).toEqual(['/api/entry'])
  // nothing for the owner: no info card, no switch for making it public
  await expect(page.getByLabel('会话信息')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /公开/ })).toHaveCount(0)
  const text = await page.locator('body').innerText()
  for (const secret of ['desk-machine', 'secret-project', 'visitor-session', 'agent-desk'])
    expect(text).not.toContain(secret)

  // the number it has in the archive opens nothing
  await page.goto(visitor + chat.url)
  await expect(page.getByText('What is the plan?')).toHaveCount(0)
  // a conversation that was not published is not there
  await page.goto(visitor + '/c99')
  await expect(page.getByText('What is the plan?')).toHaveCount(0)
  expect(refused).toEqual([])
})
