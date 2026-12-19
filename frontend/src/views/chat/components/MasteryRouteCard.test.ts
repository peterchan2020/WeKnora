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
const statusWith = (
  next: Record<string, unknown>,
  map: Record<string, unknown> = { counts: { mastered: 1, learning: 2, new: 9, total: 12 } },
) => ({
  type: 'tool_call', tool_call_id: 'status-1', tool_name: 'mastery_status', pending: false, success: true,
  tool_data: {
    display_type: 'mastery_status',
    mastery_status: {
      status: 'active', path_id: 'path-1', path_name: 'Linear algebra', goal: 'Diagonalise a matrix',
      next, map,
    },
  },
})
const activeStatus = statusWith({ action: 'probe', module_name: 'Vectors', knowledge_point_name: 'Basis' })

// A route cut from a knowledge base's learning graph, in the service's shape:
// three stages, the second holding two modules that stand on the same ground.
// The service writes a module's layer from the second up — the first is the
// ground floor, and carries none.
const graphModule = (index: number, layer: number, slug: string, title: string, needs: string[] = []) => ({
  id: `path-1_m${index}`, name: title, order: index, objective: `Do ${title}`, ...(layer ? { layer } : {}),
  pages: [{ slug, title }],
  knowledge_points: [
    { id: `path-1_m${index}_kp0`, name: `${title} idea`, type: 'concept',
      page: { slug, title, idea: `${title} idea` }, ...(needs.length ? { prerequisites: needs } : {}) },
  ],
})
const graphDesign = (fields: Record<string, unknown> = {}) => ({
  ...design(),
  tool_data: {
    display_type: 'mastery_route',
    mastery_route: {
      id: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: '', status: 'draft',
      sources: [{ kind: 'knowledge_base', id: 'kb-1', label: 'Notes' }], unplaced_themes: [], revision: 1,
      modules: [
        graphModule(0, 0, 'algebra-0', 'Vector spaces'),
        graphModule(1, 1, 'algebra-2', 'Basis', ['path-1_m0_kp0']),
        graphModule(2, 1, 'algebra-3', 'Coordinates'),
        graphModule(3, 2, 'algebra-4', 'Eigenvalues', ['path-1_m1_kp0']),
      ],
      learning: {
        targets: [{ slug: 'algebra-4', title: 'Eigenvalues' }],
        layers: { 'algebra-0': 0, 'algebra-2': 1, 'algebra-3': 1, 'algebra-4': 2 },
        relations: [
          { source: 'algebra-2', target: 'algebra-0', rationale: 'A basis is a set of vectors in a space' },
          { source: 'algebra-4', target: 'algebra-2', rationale: 'Eigenvalues are of a linear map' },
          { source: 'algebra-4', target: 'algebra-3', rationale: '' },
        ],
        omitted: [{ slug: 'algebra-9', title: 'Dimension' }],
      },
      ...fields,
    },
  },
})

interface Host {
  calls: Array<[string, string] | [string, string, string[]] | [string, string, string]>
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
    continueRoute: (id: string) => { view?.calls.push(['continueRoute', id]); return true },
    openPage: (id: string, slug: string) => { view?.calls.push(['openPage', id, slug]) },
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
  // The card's own button put the prefix in the composer: the request is what
  // followed it. (The fixture's `t` answers a key with itself, so the prefix
  // is the key.)
  const prefix = 'agentStream.mastery.route.adjustPrefix'
  const prefixed = mount(t, cardOf(design({ tool_call_id: 'call-2' }), { before }), { request: `  ${prefix}Fewer modules  ` })
  assert.equal(prefixed.change, 'Fewer modules')
  assert.equal(mount(t, cardOf(design({ tool_call_id: 'call-2' }), { before }), { request: ` ${prefix} ` }).change, '',
    'a prefix with nothing after it asks nothing')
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

test('a finished route says so on its pill as in its foot, and still shows its progress', (t) => {
  const view = host()
  // What the turn that finished the route closed with.
  const whole = statusWith({ action: 'complete' }, { counts: { mastered: 12, learning: 0, new: 0, total: 12 }, complete: true })
  const done = mount(t, cardOf(design(), { after: [confirmed, whole] }), { host: view })
  assert.equal(done.finished, true)
  assert.equal(done.pill, 'agentStream.mastery.route.complete')
  assert.equal(done.current, 'agentStream.mastery.complete')
  done.progress()
  done.adjust()
  assert.deepEqual(view.calls, [
    ['say', 'agentStream.mastery.route.progressQuestion'],
    ['refill', 'agentStream.mastery.route.adjustPrefix'],
  ])

  // In progress before any status, and after one that goes on.
  assert.equal(mount(t, cardOf(design(), { after: [confirmed] }), { host: view }).pill, 'agentStream.mastery.route.active')
  const going = mount(t, cardOf(design(), { after: [confirmed, activeStatus] }), { host: view })
  assert.equal(going.finished, false)
  assert.equal(going.pill, 'agentStream.mastery.route.active')
  // A route not started is not finished, whatever a status would say.
  assert.equal(mount(t, cardOf(design())).pill, 'agentStream.mastery.route.awaiting')
  assert.equal(mount(t, cardOf(design(), { after: [whole] })).finished, false)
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

// A route designed to go on from path-1, in the service's shape
// (types.MasteryContinuation): the learner asked to skip what that covers.
const goingOn = (callId: string, name = 'Linear algebra, continued') => {
  const base = design({
    tool_call_id: callId, arguments: { action: 'continue', continue_route: true, path_id: 'path-1' },
  }) as { tool_data: { mastery_route: Record<string, unknown> } }
  return {
    ...base,
    tool_data: {
      ...base.tool_data,
      mastery_route: {
        ...base.tool_data.mastery_route, id: 'path-2', name,
        continuation: { from_path_id: 'path-1', from_name: 'Linear algebra', covered_pages: 6 },
      },
    },
  }
}

test('a route offers to go on from where it ends, waiting or being studied', (t) => {
  const view = host()
  const waiting = mount(t, cardOf(design()), { host: view })
  assert.equal(waiting.goOn(), true)
  assert.deepEqual(view.calls, [['continueRoute', 'path-1']])
  const studied = mount(t, cardOf(design(), { after: [confirmed, activeStatus] }), { host: view })
  assert.equal(studied.goOn(), true)
  assert.deepEqual(view.calls.at(-1), ['continueRoute', 'path-1'])
})

test('a route that goes on from another says so: it is a route of its own, and the one before it stands', (t) => {
  const next = goingOn('call-2')
  const card = mount(t, cardOf(next, { before: [design()] }), { host: host(), request: 'Skip these' })
  assert.deepEqual({ ...card.continuation }, { fromPathId: 'path-1', fromName: 'Linear algebra', coveredPages: 6 })
  assert.equal(card.change, '', 'it is not an adjusted version of the route before it')
  assert.equal(card.superseded, false)

  // The route before it was not replaced: it folds to a line that says what follows it,
  // and — the conversation being on the route after it — takes no action.
  const view = host()
  const stood = mount(t, cardOf(design(), { after: [next] }), { host: view })
  assert.equal(stood.superseded, false)
  assert.equal(stood.followed, true)
  assert.equal(stood.foldedLine,
    'agentStream.mastery.route.continued {"name":"Linear algebra","next":"Linear algebra, continued"}')
  stood.goOn()
  stood.start()
  stood.redesign()
  assert.deepEqual(view.calls, [])
  stood.oldOpen = true
  assert.equal(stood.oldOpen, true, 'what the route covered can still be read')
  // A route replaced is said so, as before, whoever goes on from whatever.
  assert.equal(mount(t, cardOf(design(), { after: [design({ tool_call_id: 'call-2' })] })).foldedLine,
    'agentStream.mastery.route.superseded {"version":1,"by":2}')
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
  card.goOn()
  card.adjust()
  assert.deepEqual(view.calls, [['refill', 'agentStream.mastery.route.adjustPrefix']])
})

test('a view with no way to act sends nothing', (t) => {
  const card = mount(t, cardOf(design()), { host: host(), full: false })
  assert.equal(card.locked, false, 'the view is not busy: it simply has no start button')
  assert.equal(card.start(), false)
  assert.equal(card.redesign(), false)
  assert.equal(card.goOn(), false)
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

test('a route cut from a learning graph climbs in stages, names its pages and opens them in the wiki', (t) => {
  const view = host()
  const card = mount(t, cardOf(graphDesign()), { host: view })
  assert.equal(card.layered, true)
  // A stage is named where it begins: two modules on the same ground share one.
  assert.deepEqual(card.shownModules.map((entry: any) => [entry.index, entry.stage, entry.module.name]), [
    [0, 1, 'Vector spaces'], [1, 2, 'Basis'], [2, 0, 'Coordinates'], [3, 3, 'Eigenvalues'],
  ])
  assert.deepEqual(card.targets.map((page: any) => page.title), ['Eigenvalues'])
  card.openPage('algebra-2')
  assert.deepEqual(view.calls, [['openPage', 'kb-1', 'algebra-2']], 'a page opens in the wiki of its knowledge base')
  // What a page needs first, as the graph said why.
  assert.equal(card.pageTip('algebra-2'),
    'agentStream.mastery.route.needsFirst {"pages":"Vector spaces","reason":"A basis is a set of vectors in a space"}')
  assert.equal(card.pageTip('algebra-4'),
    'agentStream.mastery.route.needsFirst {"pages":"Basis and Coordinates","reason":""}', 'two needs, no single reason')
  assert.equal(card.pageTip('algebra-0'), '', 'the ground floor needs nothing')
  // What an objective needs first, by the objectives the card names — and that
  // it opens its page, where there is a wiki to open one in.
  assert.equal(card.pointTip(card.route.modules[1].knowledgePoints[0]),
    'agentStream.mastery.route.prerequisites {"points":"Vector spaces idea"} · agentStream.mastery.route.opensPage')
  assert.equal(card.pointTip(card.route.modules[0].knowledgePoints[0]), 'agentStream.mastery.route.opensPage')
  const bare = mount(t, cardOf(graphDesign()), { host: null })
  assert.equal(bare.pointTip(bare.route.modules[1].knowledgePoints[0]),
    'agentStream.mastery.route.prerequisites {"points":"Vector spaces idea"}')
  assert.equal(bare.pointTip(bare.route.modules[0].knowledgePoints[0]), '')
  assert.equal(card.pageTitle('algebra-9'), 'Dimension', 'a page left out is still named')
  assert.equal(card.pageTitle('elsewhere'), 'elsewhere', 'a page the card never titled is named by its slug')
})

test('a route folded for length names its stages within what it shows', (t) => {
  // Every module here opens a stage of its own: the stages are counted as the
  // route climbs them, one after another.
  const modules = Array.from({ length: 8 }, (_, index) => graphModule(index, index % 2, `p-${index}`, `Page ${index}`))
  const card = mount(t, cardOf(graphDesign({ modules })))
  assert.deepEqual(card.shownModules.map((entry: any) => entry.stage), [1, 2, 3, 4, 5, 6])
  card.expanded = true
  assert.deepEqual(card.shownModules.map((entry: any) => entry.stage), [1, 2, 3, 4, 5, 6, 7, 8])
})

test('a route planned by milestones folds inside its milestones, so the whole split stays in view', (t) => {
  // Three milestones of four series: folded, each keeps two.
  const names = ['Starting', 'Toolchain', 'The system']
  const modules = names.flatMap((stage, ground) => Array.from({ length: 4 }, (_, series) => ({
    ...graphModule(ground * 4 + series, ground, `p-${ground}-${series}`, `Page ${ground}-${series}`), stage,
  })))
  const card = mount(t, cardOf(graphDesign({ modules })))
  assert.deepEqual(card.shownModules.map((entry: any) => [entry.stage, entry.milestone]), [
    [1, 'Starting'], [0, ''], [2, 'Toolchain'], [0, ''], [3, 'The system'], [0, ''],
  ])
  assert.equal(card.hiddenCount, 6)
  card.expanded = true
  assert.equal(card.hiddenCount, 0)
  assert.deepEqual(card.shownModules.map((entry: any) => entry.stage), [1, 0, 0, 0, 2, 0, 0, 0, 3, 0, 0, 0])
  // However many milestones there are, each keeps at least its first series.
  const many = Array.from({ length: 8 }, (_, ground) => ({
    ...graphModule(ground, ground, `p-${ground}`, `Page ${ground}`), stage: `Stage ${ground}`,
  }))
  const wide = mount(t, cardOf(graphDesign({ modules: many })))
  assert.deepEqual(wide.shownModules.map((entry: any) => entry.milestone),
    ['Stage 0', 'Stage 1', 'Stage 2', 'Stage 3', 'Stage 4', 'Stage 5', 'Stage 6', 'Stage 7'])
  assert.equal(wide.hiddenCount, 0)
})

test('a route that left pages out before its first still opens on the first stage', (t) => {
  // The route had no room for the ground the graph puts under its first page:
  // its stages are counted from where it starts, not from the graph's floor.
  const modules = [
    graphModule(0, 6, 'p-6', 'Coordinates'), graphModule(1, 7, 'p-7', 'Linear maps'),
    graphModule(2, 7, 'p-8', 'Kernel and image'), graphModule(3, 8, 'p-9', 'Rank'),
  ]
  const card = mount(t, cardOf(graphDesign({ modules })))
  assert.deepEqual(card.shownModules.map((entry: any) => entry.stage), [1, 2, 0, 3])
})

test('a route planned by milestones names each milestone where its series begin', (t) => {
  // A large route is split into milestones first; every series of a milestone
  // stands on its ground, and is named as the milestone's.
  const names = ['The toolchain', 'Building', 'Ports']
  const modules = names.flatMap((stage, ground) => [0, 1].map((series) => ({
    ...graphModule(ground * 2 + series, ground, `p-${ground}-${series}`, `Page ${ground}-${series}`),
    stage, stage_goal: `Can use ${stage}`,
  })))
  const card = mount(t, cardOf(graphDesign({ modules })))
  assert.deepEqual(card.shownModules.map((entry: any) => [entry.stage, entry.milestone]), [
    [1, 'The toolchain'], [0, ''], [2, 'Building'], [0, ''], [3, 'Ports'], [0, ''],
  ])
  // A milestone is said by its name and by what it is done by.
  assert.equal(card.stageLabel(card.shownModules[0]),
    'agentStream.mastery.route.milestone {"n":1,"name":"The toolchain"} · Can use The toolchain')
  // A milestone that says nothing of what it is done by is named, and no more.
  const bare = mount(t, cardOf(graphDesign({ modules: [{ ...graphModule(0, 0, 'p-0', 'Shell'), stage: 'Start' }] })))
  assert.equal(bare.stageLabel(bare.shownModules[0]),
    'agentStream.mastery.route.milestone {"n":1,"name":"Start"}')
  // A stage with no milestone behind it is said by its number, as it always was.
  const plain = mount(t, cardOf(graphDesign()))
  assert.equal(plain.stageLabel(plain.shownModules[0]), 'agentStream.mastery.route.layer {"n":1}')
  // A milestone that begins on the ground of the one before still opens a stage.
  const same = [
    { ...graphModule(0, 0, 'p-0', 'Vectors'), stage: 'Start' },
    { ...graphModule(1, 0, 'p-1', 'Maps'), stage: 'Go on' },
  ]
  assert.deepEqual(mount(t, cardOf(graphDesign({ modules: same }))).shownModules
    .map((entry: any) => [entry.stage, entry.milestone]), [[1, 'Start'], [2, 'Go on']])
})

test('a page opens only where there is a wiki to open it in, and a way to', (t) => {
  assert.equal(mount(t, cardOf(graphDesign()), { host: null }).canOpen, false)
  assert.equal(mount(t, cardOf(graphDesign()), { host: host(), full: false }).canOpen, false)
  // A route designed from uploads alone teaches no wiki page.
  const uploads = mount(t, cardOf(graphDesign({ sources: [{ kind: 'attachment', label: 'notes.pdf' }] })), { host: host() })
  assert.equal(uploads.canOpen, false)
  uploads.openPage('algebra-2')
})

test('a route a model designed has no stages, no destination pages and nothing said of a graph', (t) => {
  const card = mount(t, cardOf(design()), { host: host() })
  assert.equal(card.layered, false)
  assert.deepEqual(card.shownModules.map((entry: any) => entry.stage), [0])
  assert.equal(card.targets.length, 0)
  assert.equal(card.graphNote, '')
})

test('what became of the learning graph is said on the card, when it bore on the route', (t) => {
  assert.equal(mount(t, cardOf(graphDesign({ learning_graph: 'pending' }))).graphNote,
    'agentStream.mastery.route.graphPending')
  assert.equal(mount(t, cardOf(graphDesign({ learning_graph: 'stale' }))).graphNote,
    'agentStream.mastery.route.graphStale')
  assert.equal(mount(t, cardOf(graphDesign())).graphNote, '', 'a graph up to date with the pages is not mentioned')
})

// A route that classifies its objectives, in the service's shape: the engine
// writes an objective's requirement only where it is not mastery.
const asking = (requirement?: string) => ({ id: 'path-1_m0_kp0', name: 'Basis', type: 'concept', ...(requirement ? { requirement } : {}) })
const classified = (knowledgePoints: unknown[]) => ({
  ...design(),
  tool_data: {
    display_type: 'mastery_route',
    mastery_route: {
      id: 'path-1', name: 'Linear algebra', goal: 'Diagonalise a matrix', description: '', status: 'draft',
      sources: [], unplaced_themes: [], revision: 1,
      modules: [{ id: 'path-1_m0', name: 'Vectors', order: 1, objective: 'Read a vector space', knowledge_points: knowledgePoints }],
    },
  },
})

test('a route that classifies its objectives says what each asks, and counts them', (t) => {
  const points: any[] = [
    asking(),
    asking('understand'),
    { ...asking('familiar'), id: 'path-1_m0_kp2', name: 'How the book is organised' },
    { ...asking('none'), id: 'path-1_m0_kp3', name: 'Acknowledgements', type: 'memory' },
  ]
  const card = mount(t, cardOf(classified(points)))
  const [core, understood, overview, leftOut] = card.route.modules[0].knowledgePoints
  assert.equal(card.requirementLabel(understood.requirement), 'agentStream.mastery.requirements.understand')
  // (The component runs in a context of its own, so its arrays are copied
  // before they are compared.)
  const tallyOf = (card: any) => Array.from(card.tally, (entry: any) => [entry.requirement, entry.count])
  assert.equal(card.requirementLabel('master'), 'agentStream.mastery.requirements.master')
  assert.deepEqual(tallyOf(card), [['master', 1], ['understand', 1], ['familiar', 1], ['none', 1]])
  assert.equal(card.pointTip(overview), 'agentStream.mastery.requirements.hints.familiar',
    'what an objective asks is said where the pointer rests')
  assert.equal(card.pointTip(leftOut), 'agentStream.mastery.requirements.hints.none')
  // A type is a gate only where the objective is examined: one only to be
  // taught, or not required at all, is none however its type is read.
  assert.equal(card.isGate(core), true)
  assert.equal(card.isGate(understood), true)
  assert.equal(card.isGate(overview), false)
  assert.equal(card.isGate(leftOut), false)

  // Only the requirements there are, are counted.
  const twoLevels = mount(t, cardOf(classified([asking(), asking('understand'), asking('understand')])))
  assert.deepEqual(tallyOf(twoLevels), [['master', 1], ['understand', 2]])

  // A route designed before objectives were classified asks mastery of all of
  // them, and has nothing to say of it.
  const plain = mount(t, cardOf(design()))
  assert.equal(plain.tally.length, 0)
  assert.equal(plain.pointTip(plain.route.modules[0].knowledgePoints[1]), '')
  assert.equal(plain.isGate(plain.route.modules[0].knowledgePoints[1]), true)
})

test('a route that stepped back to a prerequisite says which and why', (t) => {
  const back = statusWith({
    action: 'practice', module_name: 'Basis', knowledge_point_name: 'Basis idea',
    unblocks: { id: 'path-1_m3_kp0', name: 'Eigenvalues idea' },
  })
  const card = mount(t, cardOf(graphDesign(), { after: [confirmed, back] }), { host: host() })
  assert.equal(card.current, 'Basis · Basis idea')
  assert.equal(card.stepBack,
    'agentStream.mastery.route.stepBack {"where":"Basis · Basis idea","aim":"Eigenvalues idea"}')
  assert.equal(mount(t, cardOf(graphDesign(), { after: [confirmed, activeStatus] }), { host: host() }).stepBack, '',
    'a route that goes on as usual says nothing of stepping back')
  assert.equal(mount(t, cardOf(graphDesign(), { after: [] }), { host: host() }).stepBack, '',
    'nothing is studied on a route not yet started')
})
