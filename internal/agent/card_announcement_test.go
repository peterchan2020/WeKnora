package agent

// A reply that says a question card is there, and posts none. What 40
// dialogues on real math problems showed: turn after turn ending on "Here it
// is:", "题来了：" — the question designed in the reasoning, no call made,
// and the learner reading an introduction over nothing.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// announcingTutorEngine is a tutor's turn on a mastery path whose card can be
// posted, with the model's rounds scripted.
func announcingTutorEngine(t *testing.T, rounds ...mockResponse) (*mockChat, *AgentEngine, *answerTrace) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
	})
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	return model, engine, newAnswerTrace(engine.eventBus)
}

// The round that only announced the card is sent back with that said, and
// the card the model then posts ends the turn, under the line it wrote.
func TestAnAnnouncedCardSendsTheReplyBack(t *testing.T) {
	const first = "Correct — that is the right count.\n\nHere it is:"
	const leadIn = "Two in a row. One more to clear this objective:"
	model, engine, trace := announcingTutorEngine(t, modelRound(first),
		modelRound(leadIn, toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	// The instruction rides the next model call only, and names the call.
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"card_announced"`)
	require.Contains(t, model.opts[1].RuntimeNotice, "call mastery_quiz now with the question you announced")
	require.NotContains(t, model.opts[1].RuntimeNotice, `"type":"quiz_undelivered"`,
		"no quiz was selected, so nothing was refused")

	for _, message := range model.calls[1] {
		require.NotContains(t, message.Content, `"type":"card_announced"`,
			"the instruction is not written into the transcript")
	}
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, 1, countTotalToolCalls(state.RoundSteps))
	require.Empty(t, trace.retractedText(), "a held round streams nothing to retract")
	require.Equal(t, []string{first}, trace.progressText(), "the announcement reaches the learner as progress")
	require.Equal(t, first, state.RoundSteps[0].Progress, "and stays on the record as what was written")
	require.Equal(t, 1, trace.closed())
}

// The round is sent back once. A tutor that still says the card is there is
// not left saying so: the announcement is taken out of the answer, which
// closes with what became of the card.
func TestAnAnnouncedCardIsSentBackOnlyOnce(t *testing.T) {
	const first = "Sorry about that. Here it is:"
	const again = "Sorry — the card didn't go out. Here it is:"
	model, engine, trace := announcingTutorEngine(t, modelRound(first), modelRound(again))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	answer := "Sorry — the card didn't go out.\n\n" + mastery.CardUnavailableNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer(), "the answer area holds the answer as it was settled")
	require.Equal(t, []string{first, again}, trace.progressText())
	require.Equal(t, again, state.RoundSteps[1].Progress, "what the tutor wrote is kept as it was")
	require.Empty(t, state.RoundSteps[1].Thought, "and is a step on the record, not the answer")
	require.Equal(t, 1, trace.closed(), "the answer the learner reads is closed once")
}

// The lesson before the announcement is the tutor's, and stays.
func TestTheLessonBeforeAnAnnouncementIsKept(t *testing.T) {
	const lesson = "The 400 is the count of photos already on the drive — multiply it by the per-photo size."
	model, engine, trace := announcingTutorEngine(t, modelRound(lesson+" Let's check it:"),
		modelRound(lesson+" Here it is:"))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2, "the offer sent the round back once")
	require.Equal(t, lesson+"\n\n"+mastery.CardUnavailableNotice("en"), state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, trace.answer())
	require.Equal(t, mastery.CardUnavailableNotice("zh"),
		mastery.CardUnavailableNotice(mastery.WrittenIn("这一步你已经很稳了。题目卡片这就发给你：")),
		"the line is in the language of the answer it closes")
}

// An offer that comes back is left to stand: nothing was said to be there,
// and cutting words the tutor meant would take a lesson with them.
func TestAnOfferedQuestionIsNotCutFromTheAnswer(t *testing.T) {
	const offered = "You've got the procedure down. Let's check it:"
	model, engine, trace := announcingTutorEngine(t, modelRound(offered), modelRound(offered))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"card_announced"`)
	require.Equal(t, offered, state.FinalAnswer)
	require.Equal(t, offered, trace.answer())
}

// Only a tutor's reply is read for it: another agent's reply is its own, and
// a tutor's lesson that announces nothing ends the turn.
func TestOnlyATutorsReplyIsReadForACard(t *testing.T) {
	model := &mockChat{responses: []mockResponse{modelRound("Here it is:")}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "a run that cannot pose a question is sent back for no card")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, "Here it is:", state.FinalAnswer)

	const lesson = "The 400 is the count of photos already on the drive: multiply it by the per-photo size."
	model, engine, _ = announcingTutorEngine(t, modelRound(lesson))
	state, err = engine.Execute(context.Background(), "sess-1", "msg-2", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "a lesson ends the turn")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, lesson, state.FinalAnswer)
}

// On a conversation that has no route, a reply that says a route's card is
// there is sent back for the call that makes one. On a route, the same words
// are a question's card.
func TestARouteAnnouncedWithNoRouteIsSentBack(t *testing.T) {
	const said = "我先看了你的尝试。现在我为你设计一条学习路线，卡片马上就到："
	model := &mockChat{responses: []mockResponse{
		modelRound(said),
		modelRound("我先看了你的尝试。现在我为你设计一条学习路线：",
			toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	posted := scriptTool(engine, agenttools.ToolMasteryDesignPath, &types.ToolResult{Success: true})

	// The learner writes Chinese: the Chinese reply beside the card is theirs to read.
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "我想掌握这类题的解法", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, "call mastery_design_path now")
	require.Equal(t, 1, *posted)
	require.Equal(t, "我先看了你的尝试。现在我为你设计一条学习路线：", state.FinalAnswer)

	model, engine, _ = announcingTutorEngine(t, modelRound(said), modelRound("好的。"))
	state, err = engine.Execute(context.Background(), "sess-1", "msg-2", "好的", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, "call mastery_quiz now",
		"on a route the card the learner is waiting for is a question's")
}

// Sent back for the call that makes a route, and back with the route only
// promised again — what a real problem's turn did: the lesson, then "I'm
// designing a learning route for you, coming right up", and nothing under it.
// The promise is taken out of the answer, the lesson stays, and the answer
// says what became of the route.
func TestARouteStillPromisedAfterTheSendBackIsNotLeftStanding(t *testing.T) {
	const lesson = "You defined x as the grape jar, and then put the banana jar's count in its place."
	const promised = lesson + " I'm designing a learning route for you based on the material you've bound, coming right up."
	model := &mockChat{responses: []mockResponse{modelRound(promised), modelRound(promised)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I want to master this problem.", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2, "sent back once, for the call that makes a route")
	require.Contains(t, model.opts[1].RuntimeNotice, "call mastery_design_path now")

	answer := lesson + "\n\n" + mastery.RouteUnavailableNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer(), "the answer area holds the answer as it was settled")
	require.Equal(t, []string{promised, promised}, trace.progressText())
	require.Equal(t, promised, state.RoundSteps[1].Progress, "what the tutor wrote is kept as it was")
	require.Equal(t, 1, trace.closed())
	require.NotContains(t, answer, "question card", "what did not go out was a route, not a question")
}

// A question the path held back for teaching owes no card — but a reply that
// then says one is coming does, and the call it is sent back for is let
// through: the gate refuses once a turn.
func TestACardAnnouncedAfterAHeldBackQuizIsSentBackAndPosted(t *testing.T) {
	const lesson = "移动小数点时，等式两边要一起移：$0.05x = 700$ 两边同除以 0.05。题来了："
	model := &mockChat{responses: []mockResponse{
		quizRound("kp-decimal"),
		modelRound(lesson),
		modelRound(lesson, quizCall("call-2", "kp-decimal")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		TeachFirst: map[string]string{"kp-decimal": mastery.TeachUntouched},
	})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *posed, "held back first, posted once the reply was sent back")
	require.Len(t, model.calls, 3)
	require.Empty(t, model.opts[1].RuntimeNotice, "the held-back call is told so by its own result")
	require.Contains(t, model.opts[2].RuntimeNotice, `"type":"card_announced"`)
	require.Equal(t, lesson, state.FinalAnswer)
	require.Equal(t, []string{lesson}, trace.progressText())
}
