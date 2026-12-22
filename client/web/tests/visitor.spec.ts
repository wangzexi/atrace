import { expect, test } from '@playwright/test'
import { account, asOwner, message, post, refOf, submit } from './helpers'

// A visitor is whoever has not logged in. The owner publishes with the token; the visitor shows what was
// published and nothing else.
const at = (minutes: number) => Date.UTC(2026, 0, 2, 0, 0) + minutes * 60_000

test('a visitor reads what was published, in the same page, and nothing else', async ({ page, request }) => {
  await submit(request, [
    account('notes', 'alex', 'Alex'),
    post('notes', 'v-open', 'alex', 'An open note', at(0)),
    post('notes', 'v-shut', 'alex', 'A shut note', at(1)),
    account('agent-desk', 'user', 'Alex'),
    account('agent-desk', 'assistant', 'Agent'),
    message('agent-desk', 'visitor-session', 'vq', 'user', null, 'What is the plan?', [], at(5)),
    message('agent-desk', 'visitor-session', 'va', 'assistant', 'visitor-session/vq', 'The plan is short.', [], at(6)),
    {
      type: 'session', source: 'agent-desk', id: 'visitor-session', title: 'Shared chat', head: 'visitor-session/va',
      meta: { platform: 'Example Agent', device: 'desk-machine', cwd: '/home/alex/secret-project', environment: null }, ts: at(5), raw: null,
    },
  ])
  // the first person is the public timeline: the accounts of this test join them
  const people = (await (await asOwner.get(request, '/admin/people')).json()).people as { id: number; name: string; accounts: { source: string; id: string }[] }[]
  const first = people[0]
  const accounts = [...first.accounts.map(({ source, id }) => ({ source, id })), { source: 'agent-desk', id: 'user' }]
  expect((await request.put('/admin/people/' + first.id, { data: { name: first.name, accounts }, headers: { Authorization: 'Bearer ' + process.env.ATRACE_TEST_OWNER } })).ok()).toBeTruthy()
  const open = await refOf(request, 'notes', 'v-open')
  const chat = await refOf(request, 'agent-desk', 'visitor-session')
  await refOf(request, 'notes', 'v-shut')
  for (const ref of [open, chat]) expect((await asOwner.patch(request, '/admin/items/' + ref, { state: 'public' })).ok()).toBeTruthy()
  const markdown = await request.get('/' + chat + '.md')
  expect(markdown.ok()).toBeTruthy()
  expect(await markdown.text()).toContain('What is the plan?')

  const refused: string[] = []
  page.on('response', (response) => {
    if (response.status() === 401) refused.push(response.url())
  })

  await page.goto('/')
  await expect(page.getByText('An open note')).toBeVisible()
  await expect(page.getByText('A shut note')).toHaveCount(0)

  // opening a page is one request for the entry, with everything the page needs
  const reads: string[] = []
  page.on('request', (request) => {
    const { pathname } = new URL(request.url())
    if (pathname.startsWith('/api/items')) reads.push(pathname)
  })
  await page.goto('/' + chat)
  await expect(page.getByText('What is the plan?')).toBeVisible()
  await expect(page.getByText('The plan is short.')).toBeVisible()
  expect(reads).toEqual(['/api/items/' + chat])
  // nothing for the owner: no info card, no switch for making it public
  await expect(page.getByLabel('会话信息')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /公开/ })).toHaveCount(0)
  const text = await page.locator('body').innerText()
  for (const secret of ['desk-machine', 'secret-project', 'Example Agent']) expect(text).not.toContain(secret)

  // an address nobody has been given opens nothing
  await page.goto('/zzzzzzzz')
  await expect(page.getByText('What is the plan?')).toHaveCount(0)
  expect(refused).toEqual([])
})
