import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture as vueFixture, flush } from '../../../test-utils/vueFixture.ts'

interface Graph {
  state: string
  stats?: { progress?: { phase: string; done: number; total: number } }
}

// The drawer over a wiki API that answers as told: a list of graph statuses,
// one per call — the last of them is answered again for as long as it is
// asked for.
async function fixture(t: TestContext, graphs: Array<Graph | Error>) {
  const calls: string[] = []
  const api = {
    listWikiDocuments: async () => ({ documents: [], total: 0, failed_total: 0 }),
    listWikiPages: async () => ({ pages: [], total: 0 }),
    retryWikiDocuments: async () => ({ requeued: 0 }),
    getWikiLearningGraphStatus: async () => {
      calls.push('status')
      const next = graphs[Math.min(calls.length - 1, graphs.length - 1)]
      if (next instanceof Error) throw next
      return next
    },
  }
  const { vm, close } = vueFixture(t).component(new URL('./WikiDocumentRecovery.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: 'en-US' }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    '@/api/wiki': api,
  }, { knowledgeBaseId: 'kb-1' })
  await flush()
  return { vm, calls, close }
}

test('the drawer reads how the learning graph stands when it opens, and keeps reading it while a build runs', async t => {
  const f = await fixture(t, [
    { state: 'building', stats: { progress: { phase: 'relations', done: 1, total: 3 } } },
    { state: 'ready' },
  ])
  try {
    // Nothing is read of the graph until the drawer is opened.
    assert.deepEqual(f.calls, [])
    f.vm.open()
    await flush()
    assert.deepEqual(f.calls, ['status'])
    assert.equal(f.vm.graph.state, 'building')
    assert.equal(f.vm.graphProgress.phase, 'relations')
    assert.equal(f.vm.graphPercent, 33)
    assert.equal(f.vm.graphError, '')

    // A build that runs says how far it has got; the drawer reads it again in
    // a few seconds.
    t.mock.timers.tick(4999)
    await flush()
    assert.equal(f.calls.length, 1)
    t.mock.timers.tick(1)
    await flush()
    assert.equal(f.calls.length, 2)
    assert.equal(f.vm.graph.state, 'ready')

    // A graph that stands is read more slowly, and not before then.
    t.mock.timers.tick(4999)
    await flush()
    assert.equal(f.calls.length, 2)
    t.mock.timers.tick(10001)
    await flush()
    assert.equal(f.calls.length, 3)

    // A drawer that is closed reads nothing more.
    f.vm.visible = false
    await flush()
    t.mock.timers.tick(60000)
    await flush()
    assert.equal(f.calls.length, 3)
  } finally { f.close() }
})

// A graph whose pages changed is waiting for the build that follows: opened
// on it, the drawer sees that build start and end without being told to.
test('a drawer opened on a stale graph sees the build that follows', async t => {
  const f = await fixture(t, [{ state: 'stale' }, { state: 'building' }, { state: 'ready' }])
  try {
    f.vm.open()
    await flush()
    assert.equal(f.vm.graph.state, 'stale')
    t.mock.timers.tick(15000)
    await flush()
    assert.equal(f.calls.length, 2)
    assert.equal(f.vm.graph.state, 'building')
    // A build is followed closely.
    t.mock.timers.tick(5000)
    await flush()
    assert.equal(f.calls.length, 3)
    assert.equal(f.vm.graph.state, 'ready')
  } finally { f.close() }
})

test('a learning graph that cannot be read says why, and is read again in a while', async t => {
  const f = await fixture(t, [new Error('the graph is away'), { state: 'ready' }])
  try {
    f.vm.open()
    await flush()
    assert.equal(f.calls.length, 1)
    assert.equal(f.vm.graph, null)
    assert.equal(f.vm.graphError, 'the graph is away')
    t.mock.timers.tick(14999)
    await flush()
    assert.equal(f.calls.length, 1)
    t.mock.timers.tick(1)
    await flush()
    assert.equal(f.calls.length, 2)
    assert.equal(f.vm.graph.state, 'ready')
    assert.equal(f.vm.graphError, '')
  } finally { f.close() }
})

test('a build with nothing to say yet is read as started, and read again in a while', async t => {
  const f = await fixture(t, [
    { state: 'building' },
    { state: 'building', stats: { progress: { phase: 'pages', done: 0, total: 0 } } },
  ])
  try {
    f.vm.open()
    await flush()
    assert.equal(f.vm.graphProgress, null)
    assert.equal(f.vm.graphPercent, 0)
    t.mock.timers.tick(5000)
    await flush()
    assert.equal(f.calls.length, 2)
    assert.equal(f.vm.graphProgress.phase, 'pages')
    assert.equal(f.vm.graphPercent, 0)
  } finally { f.close() }
})
