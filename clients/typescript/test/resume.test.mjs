import assert from 'node:assert/strict'
import test from 'node:test'
import { uploadResumable } from '../dist/index.js'

const blob = new Blob(['abcdefg'], { type: 'text/plain' })
const digest = 'A'.repeat(43) + '='
const checkpoint = { key: 'app/file', purpose: 'doc', contentType: blob.type, size: 7, sha256: digest, partSize: 2, partCount: 4, completed: [2, 4] }
const part = n => ({ number: n, offset: String((n - 1) * 2), size: String(n === 4 ? 1 : 2), url: 'https://storage/' + n })
const client = {
  createUpload: async () => ({ file: { key: checkpoint.key }, partSize: '2', partCount: 4, parts: [part(1)] }),
  getPartAddresses: async ({ numbers }) => ({ parts: numbers.map(part) }),
  completeUpload: async ({ key }) => ({ key }),
}
const sha256 = async () => digest

test('sparse resumes translate signed ranges and include previously uploaded bytes', async () => {
  const slices = [], bytes = [], saved = []
  const transfer = { sha256, async sendSession(slice, session, { getPartAddresses, onProgress }) {
    const [address] = await getPartAddresses([1])
    assert.equal(address.offset, 0)
    assert.equal(address.number, 1)
    slices.push([await slice.text(), address.url])
    onProgress({ partNumber: 1 })
  } }
  const file = await uploadResumable(client, transfer, blob, {
    purpose: 'doc', checkpoint, onCheckpoint: c => saved.push(c), onProgress: p => bytes.push(p.uploadedBytes),
  })
  assert.equal(file.key, checkpoint.key)
  assert.deepEqual(slices, [['ab', 'https://storage/1'], ['ef', 'https://storage/3']])
  assert.deepEqual(bytes, [3, 5, 7])
  assert.deepEqual(saved[0], checkpoint)
  assert.ok(!JSON.stringify(saved).includes('storage'))
  assert.equal(saved.at(-1).completed.length, 4)
})

test('cancel saves the last completed part without finalizing', async () => {
  const stop = new AbortController()
  let saved
  const transfer = { sha256, async sendSession(slice, session, { onProgress }) {
    assert.equal(session.parts[0].url, part(1).url)
    onProgress({ partNumber: 1 })
    stop.abort()
  } }
  await assert.rejects(uploadResumable({ ...client, completeUpload: assert.fail }, transfer, blob, {
    purpose: 'doc', signal: stop.signal, onCheckpoint: c => { saved = c },
  }), { name: 'AbortError' })
  assert.deepEqual(saved.completed, [1])
})

test('completion retries skip all transfer and address requests', async () => {
  const result = await uploadResumable({ completeUpload: client.completeUpload }, { sha256, sendSession: assert.fail }, blob, {
    purpose: 'doc', checkpoint: { ...checkpoint, completed: [1, 2, 3, 4] },
  })
  assert.equal(result.key, checkpoint.key)
})

test('invalid resume, stale file and invalid ranges fail before completion', async () => {
  for (const invalid of [{ sha256: 'old' }, { partSize: 4 }, { completed: [0] }, { purpose: 'image' }]) {
    await assert.rejects(uploadResumable({}, { sha256 }, blob, {
      purpose: 'doc', checkpoint: { ...checkpoint, ...invalid },
    }), /checkpoint|layout|completed/)
  }
  await assert.rejects(uploadResumable({ getPartAddresses: async () => ({ parts: [part(2)] }) },
    { sha256, sendSession: (_, __, opts) => opts.getPartAddresses([1]) }, blob, { purpose: 'doc', checkpoint }), /range/)
})
