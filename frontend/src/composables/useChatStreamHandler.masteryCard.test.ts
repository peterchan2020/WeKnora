import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as finalContent from '../utils/finalArtifactContent.ts'
import * as history from '../utils/rag-pipeline-history.ts'
import * as timestamps from '../utils/messageTimestamp.ts'
import * as steering from '../utils/steerStreamFork.ts'
import * as hostApproval from '../views/chat/components/hostApproval.ts'
import * as thinkBlocks from '../utils/thinkBlocks.ts'
import { fixture } from '../test-utils/vueFixture.ts'

// A mastery turn ends on its card, with nothing said after it. Live, the
// engine closes an empty answer over the card and the card is shown under
// that; a history rebuild has to end the same way, and not read the empty
// message as a turn the learner stopped.

function setup(t: TestContext) {
  const f = fixture(t)
  const { useChatStreamHandler } = f.evaluate(readFileSync(new URL('./useChatStreamHandler.ts', import.meta.url), 'utf8'), {
    vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/finalArtifactContent': finalContent,
    '@/utils/rag-pipeline-history': history,
    '@/utils/messageTimestamp': timestamps,
    '@/utils/steerStreamFork': steering,
    '@/utils/assistantDataChange': f.dataChange,
    '@/utils/thinkBlocks': thinkBlocks,
    '@/views/chat/components/hostApproval': hostApproval,
  })
  const messagesList = vue.reactive<any[]>([])
  const handler = useChatStreamHandler({
    messagesList, loading: vue.ref(false), isReplying: vue.ref(false),
    currentAssistantMessageId: vue.ref(''), fullContent: vue.ref(''),
    isAgentStreamSession: () => true, scrollToBottom() {},
  })
  return { handler, messagesList }
}

// reload is the event stream a completed turn is rebuilt into.
async function reload(t: TestContext, message: Record<string, unknown>): Promise<any[]> {
  const { handler, messagesList } = setup(t)
  await handler.handleMsgList([{ id: 'm1', role: 'assistant', is_completed: true, ...message }])
  return messagesList[0].agentEventStream as any[]
}

// The stream is built in another realm, so it is read as plain text: each
// event as its type, content, done and stop reason.
function shape(events: any[]): string {
  return JSON.stringify(events.map(e => [e.type, e.content ?? '', e.done ?? false, e.reason ?? '']))
}

function call(name: string, success: boolean, data?: Record<string, unknown>) {
  return {
    id: `call-${name}`, name,
    args: { question: 'Which rate applies?' },
    result: success
      ? { success: true, output: 'The question is on the learner\'s answer card.', data }
      : { success: false, error: 'expected_answer must be one of the options' },
  }
}

const questionCard = call('mastery_quiz', true, {
  display_type: 'mastery_question',
  mastery_question: { question_id: 'q1', prompt: 'Which rate applies?' },
})

// What the last event of a stream reads as.
const emptyAnswer = JSON.stringify([['answer', '', true, '']])
const stopped = JSON.stringify([['stop', '', false, 'user_requested']])

test('a turn that ended on its question card reloads with an empty answer over it', async t => {
  const stream = await reload(t, { content: '', agent_steps: [{ iteration: 0, tool_calls: [questionCard] }] })
  assert.equal(shape(stream.slice(-1)), emptyAnswer, 'the learner did not stop this turn')
  assert.equal(stream.length, 2, 'the card, then the answer it shows under')
  assert.equal(stream[0].display_type, 'mastery_question')
})

test('a designed route ends its turn the same way', async t => {
  const stream = await reload(t, {
    content: '',
    agent_steps: [{ iteration: 0, tool_calls: [call('mastery_design_path', true, { display_type: 'mastery_route' })] }],
  })
  assert.equal(shape(stream.slice(-1)), emptyAnswer)
})

// The status a turn closes with is published after the tutor is done: the
// turn that finishes a route and then poses a question ends on that card, and
// reloads with the card to answer — not as a turn the learner stopped.
test('the status a turn closes with does not take the turn off the card it ended on', async t => {
  const closing = call('mastery_status', true, { display_type: 'mastery_status', mastery_status: { status: 'active' } })
  const { handler, messagesList } = setup(t)
  await handler.handleMsgList([
    {
      id: 'm1', role: 'assistant', is_completed: true, content: '',
      agent_steps: [
        { iteration: 0, tool_calls: [questionCard] },
        { iteration: 1, tool_calls: [closing] },
      ],
    },
    {
      id: 'm2', role: 'assistant', is_completed: true, content: '',
      agent_steps: [{ iteration: 0, tool_calls: [closing] }],
    },
  ])
  const stream = messagesList[0].agentEventStream as any[]
  assert.equal(shape(stream.slice(-1)), emptyAnswer, 'the learner did not stop this turn')
  assert.equal(stream[0].display_type, 'mastery_question')

  // A turn whose own last call was a status read ended on nothing to answer.
  const read = messagesList[1].agentEventStream as any[]
  assert.equal(shape(read.slice(-1)), stopped)
})

test('the text written before the card is still the answer', async t => {
  const answer = 'Time to check what you have learned.'
  const stream = await reload(t, { content: answer, agent_steps: [{ iteration: 0, tool_calls: [questionCard] }] })
  assert.equal(stream.filter(e => e.type === 'answer').length, 1)
  assert.equal(shape(stream.slice(-1)), JSON.stringify([['answer', answer, true, '']]))
})

test('a preamble that preceded other work stays progress, and the card ends the stream', async t => {
  const preamble = 'Let me look at where you are.'
  const stream = await reload(t, {
    content: '',
    agent_steps: [{
      iteration: 0, thought: preamble, progress: preamble,
      tool_calls: [call('search_knowledge', true), questionCard],
    }],
  })
  assert.equal(shape(stream), JSON.stringify([
    ['progress', preamble, true, ''],
    ['tool_call', '', false, ''],
    ['tool_call', '', false, ''],
    ['answer', '', true, ''],
  ]))
})

test('a card that failed to post ends nothing: an empty completed message is still a stopped turn', async t => {
  const stream = await reload(t, {
    content: '', agent_steps: [{ iteration: 0, tool_calls: [call('mastery_quiz', false)] }],
  })
  assert.equal(shape(stream.slice(-1)), stopped)
  assert.equal(stream.some(e => e.type === 'answer'), false, 'a failed call carries no card to show')
})

test('a design that carried no route is not a card a turn ended on', async t => {
  const stream = await reload(t, {
    content: '', agent_steps: [{ iteration: 0, tool_calls: [call('mastery_design_path', true)] }],
  })
  assert.equal(shape(stream.slice(-1)), stopped)
})

test('a ruling on the card is not a card a turn ended on', async t => {
  const ruling = call('mastery_grade', true, { display_type: 'mastery_grade', mastery_grade: { is_correct: true } })
  const stream = await reload(t, { content: '', agent_steps: [{ iteration: 0, tool_calls: [ruling] }] })
  assert.equal(shape(stream.slice(-1)), stopped)
})

test('a page button is not a mastery card', async t => {
  const stream = await reload(t, {
    content: '',
    agent_steps: [{ iteration: 0, tool_calls: [call('open_page', true, { display_type: 'open_page' })] }],
  })
  assert.equal(shape(stream.slice(-1)), stopped)
})

test('an unfinished message waits for its stream instead of closing an answer', async t => {
  const { handler, messagesList } = setup(t)
  await handler.handleMsgList([{
    id: 'm1', role: 'assistant', content: '', is_completed: false,
    agent_steps: [{ iteration: 0, tool_calls: [questionCard] }],
  }])
  const stream = messagesList[0].agentEventStream as any[]
  assert.equal(shape(stream), JSON.stringify([['tool_call', '', false, '']]))
})

// The opening a turn ran on — its status snapshot and the engine's rulings —
// is kept on the turn's first step for later turns to replay. It is the
// tutor's context, not something the learner watched happen.

const opening = {
  iteration: 0,
  timestamp: '2026-12-09T05:00:00Z',
  opening: { snapshot: '{"path_id":"path-1","goal":"Fractions"}', ruling: 'Graded: correct.' },
}

test('a step that holds only the opening draws nothing on the timeline', async t => {
  const answer = 'Two and two make four. Ready for the next one?'
  const stream = await reload(t, { content: answer, agent_steps: [opening] })
  assert.equal(shape(stream), JSON.stringify([['answer', answer, true, '']]))
})

test('the opening does not turn an empty completed turn into an answered one', async t => {
  const stream = await reload(t, { content: '', agent_steps: [opening] })
  assert.equal(shape(stream), stopped)
})

test('the opening on a ruling step leaves the ruling as it was', async t => {
  const ruling = call('mastery_grade', true, { display_type: 'mastery_grade', mastery_grade: { is_correct: true } })
  const stream = await reload(t, { content: '', agent_steps: [{ ...opening, tool_calls: [ruling] }] })
  assert.equal(shape(stream), JSON.stringify([['tool_call', '', false, ''], ['stop', '', false, 'user_requested']]))
})

// What a learner may read back of a tutor's turn before they have answered.
// The record keeps the model's reasoning and the words before the call that
// posed a question, for the next turn to be replayed from; a conversation
// recorded before the tutor's stream was read keeps both as they streamed, and
// the dialogues showed the answer in both. They are not rebuilt into the
// timeline; what the engine published as progress — read before it reached
// anyone — is.

const key = 'ROLLBACK the whole transaction'
const reasoning = `The key is ${key}. One option is COMMIT, which is wrong here.`
const beforeQuestion = `The answer is to ${key}. Here is your question:`

test("a tutor's reasoning is not rebuilt, by the tutor's own agent or by its work", async t => {
  const status = call('mastery_status', true, { display_type: 'mastery_status', mastery_status: { status: 'active' } })
  const cases = [
    { marks: { agent_id: 'builtin-mastery-tutor' }, calls: [] },
    // A custom agent with the tutor's tools, and a turn that read the route.
    { marks: {}, calls: [status] },
    { marks: { agent_id: 'agent-custom' }, calls: [status] },
  ]
  for (const { marks, calls } of cases) {
    await t.test(`marked by ${JSON.stringify(marks)} with ${calls.length} call(s)`, async t => {
      const stream = await reload(t, {
        content: 'A lesson.', ...marks,
        agent_steps: [{ iteration: 0, reasoning_content: reasoning, thought: 'A lesson.', tool_calls: calls }],
      })
      // The step's own words stay — a preamble before its call, the answer
      // after it; only the reasoning is left out.
      assert.equal(shape(stream), JSON.stringify([
        ...(calls.length ? [['answer', 'A lesson.', true, ''], ['tool_call', '', false, '']] : []),
        ['answer', 'A lesson.', true, ''],
      ]))
    })
  }
  // A turn with no tool and no agent named is any agent's: it is rebuilt as it was.
  await t.test('unmarked', async t => {
    const stream = await reload(t, {
      content: 'A lesson.', agent_steps: [{ iteration: 0, reasoning_content: reasoning, thought: 'A lesson.' }],
    })
    assert.equal(stream[0].type, 'thinking')
  })
})

test("another agent's reasoning is rebuilt as it was", async t => {
  const stream = await reload(t, {
    agent_id: 'agent-1', content: 'An answer.',
    agent_steps: [{ iteration: 0, reasoning_content: 'Weighing the options.', thought: 'An answer.' }],
  })
  assert.equal(shape(stream), JSON.stringify([
    ['thinking', 'Weighing the options.', true, ''], ['answer', 'An answer.', true, ''],
  ]))
})

test('the words before the call that posed a question are not rebuilt; progress is', async t => {
  const quiz = call('mastery_quiz', true, {
    display_type: 'mastery_question', mastery_question: { question_id: 'q1', prompt: 'Which undoes all of it?' },
  })
  // Recorded as it streamed: the words on the step's thought, with no progress.
  await t.test('recorded as it streamed', async t => {
    const leaked = await reload(t, {
      content: '', agent_steps: [{ iteration: 0, thought: beforeQuestion, tool_calls: [quiz] }],
    })
    assert.equal(leaked.some(e => e.type === 'answer' && String(e.content).includes(key)), false, 'the key is not read back')
    assert.equal(shape(leaked), JSON.stringify([['tool_call', '', false, ''], ['answer', '', true, '']]))
  })
  // The engine's own reading of the round: the words published as progress.
  await t.test('read by the engine', async t => {
    const progress = 'Here is your question:'
    const read = await reload(t, {
      content: '', agent_steps: [{ iteration: 0, thought: progress, progress: progress, tool_calls: [quiz] }],
    })
    assert.equal(shape(read), JSON.stringify([
      ['progress', progress, true, ''], ['tool_call', '', false, ''], ['answer', '', true, ''],
    ]))
  })
})

test("the thinking tool's thought is not rebuilt on a tutor's turn", async t => {
  const thinking = {
    id: 'think-1', name: 'thinking', args: { thought: reasoning, thought_number: 1 },
    result: { success: true, data: { display_type: 'thinking', thought: reasoning, thought_number: 1 } },
  }
  const stream = await reload(t, { agent_id: 'builtin-mastery-tutor', content: '', agent_steps: [{ iteration: 0, tool_calls: [thinking] }] })
  const shown = JSON.stringify(stream)
  assert.equal(shown.includes(key), false, 'neither what it was asked nor what it wrote')
  const tool = stream.find(e => e.type === 'tool_call')!
  assert.equal(tool.tool_data.thought_number, 1, 'the rest of the record stays')
})
