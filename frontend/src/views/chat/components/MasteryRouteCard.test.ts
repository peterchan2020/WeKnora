import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as masteryCards from '../../../utils/masteryCards.ts'
import { fixture } from '../../../test-utils/vueFixture.ts'

// The fixtures are in the service's own shape (types.MasteryPathDesign) and
// read the way the conversation reads them; one that does not parse is a
// broken test. What the conversation held before and after the design under
// test decides which design it is and what became of it.
function cardOf(
  event: Record<string, unknown>,
  around: { before?: unknown[]; after?: unknown[] } = {},
): masteryCards.MasteryRouteCard {
  const stream = [...(around.before ?? []), event, ...(around.after ?? [])]
  const parsed = masteryCards.masteryRouteCardOf(masteryCards.collectMasteryRoutes([{ agentEventStream: stream }]), event)
  assert.ok(parsed, 'the fixture is a designed route')
  return parsed
}

const module = (index: number) => ({
  id: `path-1_m${index}`, name: `Module ${index + 1}`, order: index + 1, objective: `Do thing ${index + 1}`,
  knowledge_points: [
    { id: `path-1_m${index}_kp0`, name: 'Basis', type: 'memory' },
    { id: `path-1_m${index}_kp1`, name: 'Span', type: 'concept' },
  ],
})
const design = (fields: Record<string, unknown> = {}) => ({
  type: 'tool_call', tool_call_id: 'call-1', tool_name: 'mastery_design_path', pending: false, success: true,
  arguments: { goal: 'Diagonalise a matrix' },
  tool_data: {
    display_type: 'mastery_route',
    mastery_route: {
      id: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: 'From vectors to eigenvalues.',
      status: 'draft',
      sources: [{ kind: 'knowledge_base', id: 'kb-1', label: 'Notes' }, { kind: 'attachment', label: 'notes.pdf' }],
      modules: [module(0)], unplaced_themes: ['Limits'], revision: 1,
    },
  },
  ...fields,
})
const longDesign = () => ({
  ...design(),
  tool_data: {
    display_type: 'mastery_route',
    mastery_route: {
      id: 'path-1', name: 'Long', goal: 'g', description: '', status: 'draft', sources: [],
      modules: Array.from({ length: 8 }, (_, index) => module(index)), unplaced_themes: [],
    },
  },
})
const confirmed = {
  type: 'tool_call', tool_call_id: 'confirm-1', tool_name: 'mastery_confirm_path', pending: false, success: true,
  arguments: { action: 'start', path_id: 'path-1' },
  tool_data: { mastery_confirm_path: { path_id: 'path-1', status: 'active', path_revision: 2 } },
}
const statusWith = (next: Record<string, unknown>) => ({
  type: 'tool_call', tool_call_id: 'status-1', tool_name: 'mastery_status', pending: false, success: true,
  tool_data: {
    display_type: 'mastery_status',
    mastery_status: {
      status: 'active', path_id: 'path-1', path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
      next,
      map: { counts: { mastered: 1, learning: 2, new: 9, total: 12 } },
    },
  },
})
const activeStatus = statusWith({ action: 'probe', module_name: 'Vectors', knowledge_point_name: 'Basis' })

interface Host {
  calls: Array<[string, string] | [string, string, string[]]>
  busy: vue.Ref<boolean>
}

// The chat view as far as a route's card is concerned: whether a turn is
// running, and what it does with what the learner clicks.
function host(): Host {
  const view: Host = {
    calls: [],
    busy: vue.ref(false),
  }
  return view
}

const fixtures = new WeakMap<TestContext, ReturnType<typeof fixture>>()

// `host: null` is a view that offers no host at all; `full: false` one that
// offers no way of acting.
function mount(
  t: TestContext, card: masteryCards.MasteryRouteCard, options: { host?: Host | null; full?: boolean; request?: string } = {},
) {
  const f = fixtures.get(t) ?? fixture(t)
  fixtures.set(t, f)
  const view = options.host === undefined ? host() : options.host
  const offers = options.full === false ? {} : {
    start: (id: string) => { view?.calls.push(['start', id]); return true },
    redesign: (id: string) => { view?.calls.push(['redesign', id]); return true },
    cover: (id: string, documents: string[]) => { view?.calls.push(['cover', id, documents]); return true },
    say: (text: string) => { view?.calls.push(['say', text]); return true },
    refill: (text: string) => { view?.calls.push(['refill', text]) },
  }
  const injected = options.host === null ? undefined : {
    busy: view?.busy, ...offers,
  }
  const i18n = {
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key),
      locale: vue.ref('en-US'),
    }),
  }
  return f.component(new URL('./MasteryRouteCard.vue', import.meta.url), {
    vue: {
      ...vue,
      inject: (key: unknown, fallback?: unknown) => key === masteryCards.masteryCardHostKey ? injected : fallback,
    },
    'vue-i18n': i18n,
    '@/utils/masteryCards': masteryCards,
  }, { card, request: options.request }).vm
}

test('a waiting route offers to start, to adjust and to be designed again', (t) => {
  const view = host()
  const card = mount(t, cardOf(design()), { host: view })
  assert.equal(card.superseded, false)
  assert.equal(card.locked, false)
  assert.equal(card.hiddenCount, 0)
  assert.equal(card.change, '', 'a first design changed nothing')
  assert.equal(card.current, '', 'nothing is studied on a route not yet started')
  card.start()
  card.redesign()
  card.adjust()
  assert.deepEqual(view.calls, [
    ['start', 'path-1'], ['redesign', 'path-1'], ['refill', 'agentStream.mastery.route.adjustPrefix'],
  ])
})

test('an adjusted route says what it was adjusted for; one designed again from scratch does not', (t) => {
  const before = [design()]
  const adjusted = mount(t, cardOf(design({ tool_call_id: 'call-2' }), { before }), { request: '  Fewer modules  ' })
  assert.equal(adjusted.props.card.version, 2)
  assert.equal(adjusted.change, 'Fewer modules')
  const again = mount(t, cardOf(design({ tool_call_id: 'call-2', arguments: { restart: true } }), { before }),
    { request: 'Fewer modules' })
  assert.equal(again.props.card.restart, true)
  assert.equal(again.change, '')
  assert.equal(mount(t, cardOf(design()), { request: 'A goal' }).change, '', 'the first design answers a goal, it is not a change')
})

test('a long route shows its opening and unfolds the rest', (t) => {
  const card = mount(t, cardOf(longDesign()))
  assert.equal(card.visibleModules.length, 6)
  assert.equal(card.hiddenCount, 2)
  assert.equal(card.pointCount, 16)
  card.expanded = true
  assert.equal(card.visibleModules.length, 8)
  assert.equal(card.hiddenCount, 0)
})

test('a started route says where it stands and offers progress in place of a start', (t) => {
  const view = host()
  const card = mount(t, cardOf(design(), { after: [confirmed, activeStatus] }), { host: view })
  assert.equal(card.props.card.started, true)
  assert.equal(card.current, 'Vectors · Basis')
  card.start()
  card.redesign()
  card.progress()
  card.adjust()
  assert.deepEqual(view.calls, [
    ['say', 'agentStream.mastery.route.progressQuestion'],
    ['refill', 'agentStream.mastery.route.adjustPrefix'],
  ])
  // Before its first status there is a route and nowhere on it yet.
  const fresh = mount(t, cardOf(design(), { after: [confirmed] }), { host: view })
  assert.equal(fresh.current, '')
  fresh.progress()
  assert.deepEqual(view.calls.at(-1), ['say', 'agentStream.mastery.route.progressQuestion'])
  const done = mount(t, cardOf(design(), { after: [confirmed, statusWith({ action: 'complete' })] }), { host: view })
  assert.equal(done.current, 'agentStream.mastery.complete')
})

test('a waiting route has no progress to view', (t) => {
  const view = host()
  const card = mount(t, cardOf(design()), { host: view })
  card.progress()
  assert.deepEqual(view.calls, [])
})

test('a route a later design replaced folds to one line and takes no action', (t) => {
  const view = host()
  const card = mount(t, cardOf(design(), { after: [design({ tool_call_id: 'call-2' })] }), { host: view })
  assert.equal(card.superseded, true)
  assert.equal(card.props.card.supersededBy, 2)
  assert.equal(card.oldOpen, false)
  card.start()
  card.redesign()
  card.progress()
  card.addThemes()
  assert.deepEqual(view.calls, [], 'the newest card is the one to act on')
  card.oldOpen = true
  assert.equal(card.oldOpen, true)
})

test('topics left out of the route can be asked back into it, until it is started', (t) => {
  const view = host()
  const card = mount(t, cardOf(design()), { host: view })
  assert.equal(card.list(['Limits', 'Norms']), 'Limits and Norms', 'themes are listed in the conversation\'s language')
  card.addThemes()
  assert.deepEqual(view.calls, [['say', 'agentStream.mastery.route.addThemesMessage {"themes":"Limits"}']])
  const started = mount(t, cardOf(design(), { after: [confirmed] }), { host: view })
  started.addThemes()
  assert.equal(view.calls.length, 1, 'a route being studied is adjusted in words, not by a theme at a time')
})

test('a source is named as the learner knows it, or by what it is', (t) => {
  const card = mount(t, cardOf(design()))
  const [base, upload] = card.route.sources
  assert.equal(card.sourceName(base), 'Notes')
  assert.equal(card.sourceName(upload), 'notes.pdf')
  assert.equal(card.sourceName({ kind: 'image', id: '', label: '' }), 'agentStream.mastery.route.kinds.image')
  assert.equal(card.sourceIcon('image'), 'image')
  assert.equal(card.typeLabel('concept'), 'agentStream.mastery.types.concept')
  assert.equal(card.typeLabel('unknown'), '')
})

test('a view that takes no action shows the route and nothing to click', (t) => {
  const card = mount(t, cardOf(design()), { host: null })
  assert.equal(card.host, undefined)
  assert.equal(card.locked, true)
  card.start()
  card.redesign()
  card.progress()
  card.addThemes()
  assert.equal(card.superseded, false)
})

test('while a turn runs the route waits, though the learner may still write', (t) => {
  const view = host()
  const card = mount(t, cardOf(design()), { host: view })
  view.busy.value = true
  assert.equal(card.locked, true)
  card.start()
  card.redesign()
  card.adjust()
  assert.deepEqual(view.calls, [['refill', 'agentStream.mastery.route.adjustPrefix']])
})

test('a view with no way to act sends nothing', (t) => {
  const card = mount(t, cardOf(design()), { host: host(), full: false })
  assert.equal(card.locked, false, 'the view is not busy: it simply has no start button')
  assert.equal(card.start(), false)
  assert.equal(card.redesign(), false)
  assert.equal(card.progress(), false)
  assert.equal(card.addThemes(), false)
  assert.equal(card.cover(), false)
  assert.equal(card.adjust(), undefined)
})

// A design's own report: which files the route was shown and which it left
// out, in the service's shape (types.MasteryPathDesign).
const withCoverage = (
  coverage: Record<string, unknown>, fields: { sources?: unknown[]; toolCallId?: string } = {},
) => {
  const base = design(fields.toolCallId ? { tool_call_id: fields.toolCallId } : {}) as {
    tool_data: { mastery_route: Record<string, unknown> }
  }
  return {
    ...base,
    tool_data: {
      ...base.tool_data,
      mastery_route: { ...base.tool_data.mastery_route, coverage, ...(fields.sources ? { sources: fields.sources } : {}) },
    },
  }
}
const leftOut = {
  documents: 3, covered: 1, reported: true,
  missing: [{ label: 'Notes', document: 'Lecture 2' }, { label: 'Notes', document: 'Lecture 3' }],
}

test('a route says whether it accounted for the learner\'s files, and asks for the ones it left out', (t) => {
  const view = host()
  const card = mount(t, cardOf(withCoverage(leftOut)), { host: view })
  assert.equal(card.coverage.covered, 1)
  assert.equal(card.gaps.length, 2)
  assert.equal(card.shownGaps.length, 2)
  card.cover()
  assert.deepEqual(view.calls, [['cover', 'path-1', ['Lecture 2', 'Lecture 3']]], 'the files go by their own names')

  // Every file has its place: said, and nothing to ask for.
  const covered = mount(t, cardOf(withCoverage({ documents: 3, covered: 3, reported: true, missing: [] })), { host: view })
  assert.equal(covered.coverage.documents, 3)
  assert.equal(covered.gaps.length, 0)
  assert.equal(covered.cover(), false)
  assert.equal(view.calls.length, 1)

  // A route that named no material has told nothing: no file is called missed,
  // and one the server said nothing of says nothing.
  const silent = mount(t, cardOf(withCoverage({ documents: 3, covered: 0, reported: false, missing: [] })))
  assert.equal(silent.coverage, null)
  assert.equal(mount(t, cardOf(design())).coverage, null)
})

test('files left out are asked for only from the newest route that awaits confirmation', (t) => {
  const view = host()
  assert.equal(mount(t, cardOf(withCoverage(leftOut), { after: [confirmed] }), { host: view }).cover(), false)
  const folded = withCoverage(leftOut, { toolCallId: 'call-2' })
  assert.equal(mount(t, cardOf(folded, { after: [design({ tool_call_id: 'call-3' })] }), { host: view }).cover(), false)
  const busy = mount(t, cardOf(withCoverage(leftOut)), { host: view })
  view.busy.value = true
  assert.equal(busy.cover(), false)
  assert.equal(mount(t, cardOf(withCoverage(leftOut)), { host: null }).cover(), false)
  assert.deepEqual(view.calls, [])
})

test('a long list of left-out files names the first eight and counts the rest', (t) => {
  const missing = Array.from({ length: 10 }, (_, index) => ({ label: 'Notes', document: `Lecture ${index + 1}` }))
  const card = mount(t, cardOf(withCoverage({ documents: 12, covered: 2, reported: true, missing })))
  assert.equal(card.gaps.length, 10)
  assert.equal(card.shownGaps.length, 8)
})

test('a material the design could not read is named on the card', (t) => {
  const card = mount(t, cardOf(withCoverage({}, {
    sources: [
      { kind: 'knowledge_base', id: 'kb-1', label: 'Notes' },
      { kind: 'attachment', label: 'scan.pdf', unavailable: true },
    ],
  })))
  assert.deepEqual(card.unreadable, ['scan.pdf'])
  assert.equal(mount(t, cardOf(design())).unreadable.length, 0)
})
