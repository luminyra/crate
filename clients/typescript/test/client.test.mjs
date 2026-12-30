import assert from 'node:assert/strict'
import test from 'node:test'
import { CrateClient, HttpError } from '@luminyra/crate'

const baseUrl = 'https://gateway.test/api/'
function recording(...responses) {
  const calls = []
  const fetch = async (url, init) => {
    calls.push({ url, ...init })
    return responses.shift() ?? Response.json({})
  }
  return { options: { baseUrl, fetch, accessToken: 'current' }, calls }
}

test('only the reviewed user methods are exposed', () => {
  assert.equal(Object.getOwnPropertyNames(CrateClient.prototype).length - 1, 6)
})

test('binds the HTTP path, body, credentials and abort signal', async () => {
  const { options, calls } = recording()
  const controller = new AbortController()
  const { signal } = controller
  const client = new CrateClient(options)
  await client.getPartAddresses({ key: 'app/id', numbers: [1] }, signal)
  assert.equal(calls[0].method, 'POST')
  assert.equal(calls[0].url, baseUrl + 'v1/files/app/id:partAddresses')
  assert.deepEqual(calls[0].body && JSON.parse(calls[0].body), { numbers: [1] })
  assert.equal(calls[0].headers.get('Authorization'), 'Bearer current')
  assert.equal(calls[0].credentials, 'omit')
  assert.equal(calls[0].redirect, 'error')
  for (const key of ['app', 'app/..', 'app/a/b']) assert.throws(() => client.deleteFile({ key }), TypeError)

  let sent
  const stuck = new CrateClient({ ...options, fetch: (_, init) => new Promise((_, reject) => {
    sent = init.signal
    sent.addEventListener('abort', () => reject(sent.reason))
    controller.abort()
  }) })
  await assert.rejects(stuck.getPartAddresses({ key: 'app/id', numbers: [1] }, signal), { name: 'AbortError' })
  assert.ok(sent.aborted)
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new CrateClient({ ...options, accessToken }).getPartAddresses({ key: 'app/id', numbers: [1] }), TypeError)
  }
  await assert.rejects(new CrateClient({ ...options, accessToken: 'user' }).getPartAddresses({ key: 'app/id', numbers: [1] }),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})
