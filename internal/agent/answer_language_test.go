package agent

// The tutor answers in the language the learner writes in. In the dialogues
// that showed it, a learner writing in English on a Chinese interface was
// taught and quizzed in Chinese for whole sessions: 57% of the tutor's turns,
// and 34 of its 122 question cards.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// The reply a tutor gave, in Chinese, to a learner who writes in English.
const repliedInChinese = "你把两个量的单位弄混了：10 美分是 0.1 美元，不是 10 美元。" +
	"乘上 80 张以后是 8 美元，而不是 800 美元。这个错误一路传到了最后的答案。"
const repliedInEnglish = "The units slipped: ten cents is $0.10, not $10, so eighty of them are $8."

// englishLearnerTutor is a tutor's turn on a route whose learner writes in
// English, with the model's rounds scripted.
func englishLearnerTutor(t *testing.T, rounds ...mockResponse) (*mockChat, *AgentEngine, *answerTrace) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`, LearnerLanguage: "en",
	})
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	return model, engine, newAnswerTrace(engine.eventBus)
}

// The round is sent back with the learner's language said, and the reply the
// model writes in it ends the turn.
func TestAReplyInAnotherLanguageIsSentBack(t *testing.T) {
	model, engine, trace := englishLearnerTutor(t, modelRound(repliedInChinese), modelRound(repliedInEnglish))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"reply_language"`)
	require.Contains(t, model.opts[1].RuntimeNotice, "Your reply is written in Chinese, and the learner writes in English")
	require.NotContains(t, model.opts[1].RuntimeNotice, `"type":"card_announced"`)
	for _, message := range model.calls[1] {
		require.NotContains(t, message.Content, `"type":"reply_language"`,
			"the instruction is not written into the transcript")
	}
	require.Equal(t, repliedInEnglish, state.FinalAnswer)
	require.Equal(t, []string{repliedInChinese}, trace.retractedText())
	require.Equal(t, repliedInChinese, state.RoundSteps[0].Progress)
}

// Sent back once: a tutor that goes on in the other language is let to
// answer, as the turn cannot be left with nothing.
func TestAReplyIsSentBackForItsLanguageOnlyOnce(t *testing.T) {
	const again = "这一步的关键是先把两个量换成同一种单位，再相减。"
	model, engine, trace := englishLearnerTutor(t, modelRound(repliedInChinese), modelRound(again))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Equal(t, again, state.FinalAnswer)
	require.Equal(t, again, trace.answer())
}

// A reply in the learner's language is not sent back, whatever it quotes.
func TestAReplyInTheLearnersLanguageStands(t *testing.T) {
	const quoted = "The rule is to convert first.\n\n> 十美分是 0.1 美元，不是 10 美元。\n\n" +
		"So eighty of them are $8."
	model, engine, _ := englishLearnerTutor(t, modelRound(quoted))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1)
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, quoted, state.FinalAnswer)
}

// The learner's language is read off what they just wrote, before the
// route's record of their goal; a run with nothing to say it by is never
// sent back for it.
func TestTheLearnersLanguageIsReadOffTheirWords(t *testing.T) {
	model, engine, _ := englishLearnerTutor(t, modelRound(repliedInEnglish))
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1",
		"I still do not see why the cents matter here. Can you show me the first line again?", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1)

	// A message too short to tell leaves the route's word: English.
	model, engine, _ = englishLearnerTutor(t, modelRound(repliedInChinese), modelRound(repliedInEnglish))
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)

	// Nothing recorded and nothing to read: the reply stands.
	model = &mockChat{responses: []mockResponse{modelRound(repliedInChinese)}}
	engine = newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	state, err := engine.Execute(context.Background(), "sess-1", "msg-3", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "no language to hold the reply to")
	require.Equal(t, repliedInChinese, state.FinalAnswer)
}

// The turn is told whose language it teaches in, once, beside its status.
func TestTheTurnIsToldTheLearnersLanguage(t *testing.T) {
	turn := &types.MasteryTurnOpening{Snapshot: "status", LearnerLanguage: "en"}
	block := buildRuntimeContextBlock("sess-1", nil, nil, nil, nil, "", turn)
	require.Contains(t, block, "<learner_language>The learner writes in English")
	require.Contains(t, block, "<status_snapshot>")

	turn.LearnerLanguage = "zh"
	require.Contains(t, buildRuntimeContextBlock("sess-1", nil, nil, nil, nil, "", turn),
		"<learner_language>The learner writes in Chinese")

	turn.LearnerLanguage = ""
	require.NotContains(t, buildRuntimeContextBlock("sess-1", nil, nil, nil, nil, "", turn), "<learner_language>")
}

// questionCall is a mastery_quiz call whose question and options say what
// they are given.
func questionCall(id, question string, options ...string) types.LLMToolCall {
	list := make([]map[string]any, 0, len(options))
	for _, option := range options {
		list = append(list, map[string]any{"label": "A", "body": option})
	}
	args, _ := json.Marshal(map[string]any{
		"knowledge_point_id": "kp-units", "question": question, "options": list, "expected_answer": "x",
	})
	return types.LLMToolCall{ID: id, Type: "function",
		Function: types.FunctionCall{Name: agenttools.ToolMasteryQuiz, Arguments: string(args)}}
}

// A question written in the other language is put back, with what to do said;
// the one written again in the learner's is posed. A tutor that will not is
// let to quiz on the next ask, and nothing is held when no language is known.
func TestAQuestionInAnotherLanguageIsHeldBack(t *testing.T) {
	const inChinese = "把 10 美分换成美元，应该得到下面哪一个？"
	const inEnglish = "Ten cents written in dollars is which of these?"
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{LearnerLanguage: "en"})

	held := runQuizCall(engine, questionCall("call-1", inChinese, "0.1 美元", "10 美元"), false)
	require.False(t, held.Result.Success)
	require.True(t, strings.HasPrefix(held.Result.Error, "The question was NOT posed: it is written in Chinese"))
	require.Contains(t, held.Result.Error, "call mastery_quiz again")
	require.Zero(t, *posed, "the question never reached the card")

	let := runQuizCall(engine, questionCall("call-2", inEnglish, "$0.10", "$10"), false)
	require.True(t, let.Result.Success, "a question in the learner's language is posed")
	require.Equal(t, 1, *posed)

	// Once a turn: a tutor that goes on in the other language is let to quiz.
	stubborn := runQuizCall(engine, questionCall("call-3", inChinese, "0.1 美元", "10 美元"), false)
	require.True(t, stubborn.Result.Success)
	require.Equal(t, 2, *posed)

	// The open card shown again poses nothing new.
	shown := questionCall("call-4", inChinese, "0.1 美元", "10 美元")
	shown.Function.Arguments = `{"pending_action":"resume","resume_question_id":"q-1"}`
	require.True(t, runQuizCall(engine, shown, false).Result.Success)

	// A short stem and a question too brief to tell are not held.
	engine.progress.quizLanguageRefused = false
	require.True(t, runQuizCall(engine, questionCall("call-5", "penny 是多少？", "1 分", "10 分"), false).Result.Success)

	// No language known: nothing to hold a question to.
	require.Nil(t, newTestEngine(t, &mockChat{}).quizLanguageRefusal(agenttools.ToolMasteryQuiz,
		map[string]any{"question": inChinese}))
	require.Nil(t, engine.quizLanguageRefusal("read_document", map[string]any{"question": inChinese}))
}

// What the turn opens with carries the learner's language off the route.
func TestTheOpeningCarriesTheLearnersLanguage(t *testing.T) {
	_, engine, _ := englishLearnerTutor(t, modelRound(repliedInEnglish), modelRound(repliedInChinese))
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "en", engine.learnerLanguage())
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2",
		"请再用中文给我讲一遍这一步，好吗？我刚才没有看明白单位为什么要换。", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "zh", engine.learnerLanguage(), "what the learner just wrote comes first")
}
