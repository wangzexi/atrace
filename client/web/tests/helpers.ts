import { expect, type APIRequestContext, type Page } from '@playwright/test'

const owner = () => ({ Authorization: 'Bearer ' + process.env.ATRACE_TEST_OWNER })
const writer = () => ({ Authorization: 'Bearer ' + process.env.ATRACE_TEST_WRITER })

// Submit records as a data source does, one by one.
export async function submit(request: APIRequestContext, records: object[]) {
  for (const record of records) {
    const response = await request.post('/api/records', { data: record, headers: writer() })
    expect(response.ok(), JSON.stringify(record) + (await response.text())).toBeTruthy()
  }
}

// The owner's calls, with the token.
export const asOwner = {
  get: (request: APIRequestContext, path: string) => request.get(path, { headers: owner() }),
  patch: (request: APIRequestContext, path: string, data: object) => request.patch(path, { data, headers: owner() }),
  post: (request: APIRequestContext, path: string, data: object) => request.post(path, { data, headers: owner() }),
}

// The ref a record has in the view.
export async function refOf(request: APIRequestContext, source: string, id: string): Promise<string> {
  const response = await asOwner.get(request, `/admin/items/${source}/${id}`)
  expect(response.ok()).toBeTruthy()
  return (await response.json()).ref
}

// The page is the owner from here on: the login is kept in its cookie.
export async function logIn(page: Page) {
  const response = await page.request.post('/admin/login', { data: { token: process.env.ATRACE_TEST_OWNER } })
  expect(response.ok()).toBeTruthy()
}

// The words of a record, in the shape docs/core.md describes.
export const post = (source: string, id: string, author: string, text: string, ts: number) =>
  ({ type: 'post', source, id, author, text, title: null, url: null, files: [], ts, raw: null })
export const account = (source: string, id: string, name: string) => ({ type: 'account', source, id, name, raw: null })
export const message = (source: string, session: string, id: string, author: string, ref: string | null, text: string | null, tools: string[], ts: number) =>
  ({ type: 'message', source, id: session + '/' + id, author, session, ref, text, files: [], tools, ts, raw: null })
