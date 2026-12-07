import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'
import * as pathError from '../../../utils/masteryPathError.ts'
import type { MasteryPathDesign } from '../../../api/mastery-paths.ts'

const design: MasteryPathDesign = {
  id: 'path-1', name: 'Diagonalise a matrix', goal: 'Diagonalise a matrix',
  description: 'From vectors to eigenvalues.', status: 'draft', knowledge_base_id: 'kb-1', revision: 2,
  created_at: '2026-12-08T00:00:00Z', updated_at: '2026-12-08T00:00:00Z',
  unplaced_themes: ['Limits'],
  modules: [{
    id: 'path-1_m0', name: 'Vectors', order: 1, objective: 'Read a vector space',
    knowledge_points: [{ id: 'path-1_m0_kp0', name: 'Basis', type: 'memory' }],
  }],
}

function setup(t: TestContext) {
  const f = fixture(t)
  // The mastery paths API as far as the dialog is concerned.
  const api = {
    draftMasteryPath: t.mock.fn(async (body: {
      knowledge_base_id?: string; goal?: string; name?: string,
    }, _signal?: AbortSignal): Promise<{ data: MasteryPathDesign }> =>
      ({ data: { ...design, ...(body.name ? { name: body.name } : {}) } })),
    activateMasteryPath: t.mock.fn(async (_id: string): Promise<{ data: MasteryPathDesign }> =>
      ({ data: { ...design, status: 'active' } })),
    startMasterySession: t.mock.fn(async (_id: string): Promise<{ data: { id: string; title?: string } }> =>
      ({ data: { id: 'session-1', title: 'Linear algebra' } })),
  }
  const store = vue.reactive({
    rawKnowledgeBases: [] as Array<{ id: string; name: string }>,
    ensureKnowledgeBases: t.mock.fn(async () => {
      store.rawKnowledgeBases = [{ id: 'kb-1', name: 'Notes' }, { id: 'kb-2', name: 'Papers' }]
    }),
  })
  const { vm } = f.component(new URL('./MasteryPathDialog.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/stores/chatResources': { useChatResourcesStore: () => store },
    '@/api/mastery-paths': api,
    '@/utils/masteryPathError': pathError,
  }, { visible: false })
  const started: Array<{ id: string; title?: string }> = []
  const emit = vm.$.emit
  vm.$.emit = (event: string, ...args: unknown[]) => {
    if (event === 'started') started.push(args[0] as { id: string; title?: string })
    emit(event, ...args)
  }
  const fill = () => {
    vm.goal = '  Diagonalise a matrix  '
    vm.knowledgeBaseId = 'kb-1'
  }
  return { vm, api, store, started, fill }
}

test('opening the dialog brings in the knowledge bases to choose from, once', async (t) => {
  const { vm, store } = setup(t)
  vm.visible = true
  await flush()
  assert.equal(store.ensureKnowledgeBases.mock.callCount(), 1)
  assert.deepEqual(vm.knowledgeBases.map((base: { id: string }) => base.id), ['kb-1', 'kb-2'])
  assert.equal(vm.phase, 'form')
  assert.equal(vm.canGenerate, false)
  vm.visible = false
  await flush()
  vm.visible = true
  await flush()
  assert.equal(store.ensureKnowledgeBases.mock.callCount(), 1, 'a list already in hand is not fetched again')
})

test('a route is asked for with the goal and the base, reviewed, and only then studied', async (t) => {
  const { vm, api, started, fill } = setup(t)
  fill()
  assert.equal(vm.canGenerate, true)
  await vm.generate()
  assert.equal(api.draftMasteryPath.mock.callCount(), 1)
  // The body was built in the component's own realm: read it field by field.
  const body = api.draftMasteryPath.mock.calls[0].arguments[0]
  assert.equal(body.knowledge_base_id, 'kb-1')
  assert.equal(body.goal, 'Diagonalise a matrix')
  assert.equal(body.name, undefined)
  assert.equal(vm.phase, 'review')
  assert.equal(vm.design.id, 'path-1')
  assert.equal(vm.typeLabel('memory'), 'chat.mastery.types.memory')
  assert.equal(vm.typeLabel('concept'), 'chat.mastery.types.concept')
  assert.equal(vm.typeLabel('something'), 'something', 'a type this port does not know is shown as named')
  assert.equal(vm.error, '')

  await vm.confirm()
  assert.deepEqual(api.activateMasteryPath.mock.calls.map((call) => call.arguments[0]), ['path-1'])
  assert.deepEqual(api.startMasterySession.mock.calls.map((call) => call.arguments[0]), ['path-1'])
  assert.deepEqual(started, [{ id: 'session-1', title: 'Linear algebra' }])
  // What was studied is not what the next path starts from.
  assert.equal(vm.phase, 'form')
  assert.equal(vm.goal, '')
  assert.equal(vm.knowledgeBaseId, '')
})

test('nothing is asked for without a goal and a knowledge base', async (t) => {
  const { vm, api, fill } = setup(t)
  await vm.generate()
  vm.goal = 'Diagonalise a matrix'
  await vm.generate()
  assert.equal(api.draftMasteryPath.mock.callCount(), 0)
  assert.equal(vm.phase, 'form')
  fill()
  vm.knowledgeBaseId = ''
  assert.equal(vm.canGenerate, false)
})

test('a name the learner typed is the path\'s name', async (t) => {
  const { vm, api, fill } = setup(t)
  fill()
  vm.name = 'Linear algebra'
  await vm.generate()
  assert.equal(api.draftMasteryPath.mock.calls[0].arguments[0].name, 'Linear algebra')
  assert.equal(vm.design.name, 'Linear algebra')
})

test('a route no model designed is reported in the learner\'s words, and the form stays', async (t) => {
  const { vm, api, fill } = setup(t)
  api.draftMasteryPath = t.mock.fn(async (): Promise<never> => {
    throw { status: 503, message: 'no learning route could be designed' }
  })
  fill()
  await vm.generate()
  assert.equal(vm.phase, 'form')
  assert.equal(vm.error, 'chat.mastery.errors.noRoute')
  assert.equal(vm.design, null)
  assert.equal(vm.goal, '  Diagonalise a matrix  ', 'what the learner typed is theirs to change')
})

test('closing while a route is being designed gives up on it', async (t) => {
  const { vm, api, fill } = setup(t)
  let answer: () => void = () => { assert.fail('the request never left') }
  let sent: AbortSignal | undefined
  api.draftMasteryPath = t.mock.fn((_body: {
    knowledge_base_id?: string; goal?: string; name?: string,
  }, signal?: AbortSignal) => {
    sent = signal
    return new Promise<{ data: MasteryPathDesign }>((resolve) => {
      answer = () => resolve({ data: design })
    })
  })
  fill()
  const pending = vm.generate()
  assert.equal(vm.phase, 'generating')
  vm.requestClose()
  assert.equal(sent?.aborted, true)
  // The answer arrives anyway, as late as it likes.
  answer()
  await pending
  assert.equal(vm.phase, 'form')
  assert.equal(vm.design, null, 'a route that came back after the learner left is not kept')
  assert.equal(vm.error, '', 'a request the learner gave up on needs no explaining')
})

test('regenerating returns to what the learner typed', async (t) => {
  const { vm, fill } = setup(t)
  fill()
  await vm.generate()
  vm.regenerate()
  assert.equal(vm.phase, 'form')
  assert.equal(vm.design, null)
  assert.equal(vm.goal, '  Diagonalise a matrix  ')
  assert.equal(vm.knowledgeBaseId, 'kb-1')
})

test('a route that cannot be made studiable stays in review with the reason', async (t) => {
  const { vm, api, fill } = setup(t)
  api.activateMasteryPath = t.mock.fn(async (): Promise<never> => {
    throw { status: 404, message: 'mastery path not found' }
  })
  fill()
  await vm.generate()
  await vm.confirm()
  assert.equal(vm.phase, 'review')
  assert.equal(vm.design.id, 'path-1')
  assert.equal(vm.error, 'chat.mastery.errors.notFound')
  assert.equal(api.startMasterySession.mock.callCount(), 0, 'no chat is opened on a path that is not active')
})
