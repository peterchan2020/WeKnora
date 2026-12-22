package agent

// The question a route asks its turn for. What a replay on a real problem
// showed, on a route whose next step was `practice` after a right answer on
// the card: "Two correct in a row now — … A new situation: Ama's oranges.",
// then twice "Here it is now, same step: …" while the learner asked for the
// card — no call in any of them, and no wording of them that a reading of the
// reply catches. The route itself says the turn owes a question.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// The words the replayed tutor stopped on, each over no card.
const (
	orasNewSituation = "Two correct in a row now — the habit is holding: you isolate the " +
		"intermediate moment and let only that event touch the running total. One more and this " +
		"step is mastered. A new situation: Ama's oranges."
	orasHereItIs = "You're right — my last message ended without the question card attached. " +
		"My mistake. Here it is now, same step: the intermediate subtraction, new situation with " +
		"Ama's oranges."
)

// dueTutorEngine is a tutor's turn opened on a route whose next step is
// `practice` on an objective that waits for nothing, with the model's rounds
// scripted.
func dueTutorEngine(t *testing.T, rounds ...mockResponse) (*mockChat, *AgentEngine, *answerTrace, *int) {
	t.Helper()
	return openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "practice", NextObjective: "kp-running-total",
	}, rounds...)
}

// openingTutorEngine is a tutor's turn opened on opening — nil on a
// conversation that is on no route — with the model's rounds scripted. It
// returns beside the engine what the learner reads in the answer area, and
// the count of the questions posed.
func openingTutorEngine(t *testing.T, opening *types.MasteryTurnOpening, rounds ...mockResponse,
) (*mockChat, *AgentEngine, *answerTrace, *int) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	if opening != nil {
		opening.Snapshot = "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`
		engine.SetMasteryTurn(opening)
	}
	posed := registerQuizCounter(engine)
	return model, engine, newAnswerTrace(engine.eventBus), posed
}

// A reply that ends on a question it never posed is sent back with what the
// route asks for, and the card the model then posts ends the turn.
func TestAReplyThatPosesNoDueQuestionIsSentBack(t *testing.T) {
	const leadIn = "Same step, new situation: Ama's oranges."
	model, engine, trace, posed := dueTutorEngine(t, modelRound(orasNewSituation),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	// The instruction rides the next model call only, and is the route's own.
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"question_due"`)
	require.Contains(t, model.opts[1].RuntimeNotice, "next step is `practice`")
	require.Contains(t, model.opts[1].RuntimeNotice, "Call mastery_quiz now")
	require.Contains(t, model.opts[1].RuntimeNotice, "If what the learner wrote asks for something else")
	require.Equal(t, 1, *posed, "the question is posted once the round is sent back")

	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer(), "the words over no card leave the answer area")
	require.Equal(t, []string{orasNewSituation}, trace.progressText(), "and reach the learner as progress")
}

// The round is sent back twice, and the second sending says it is the last. A
// tutor that comes back the same way both times is not sent back again: what
// it said stands, and the learner is told where the next question is not, and
// how to have it.
func TestADueQuestionIsUrgedTwiceThenSaidToBePending(t *testing.T) {
	const third = "One more question, with a fresh situation — put your answer in the card."
	model, engine, trace, posed := dueTutorEngine(t, modelRound(orasNewSituation), modelRound(orasHereItIs),
		modelRound(third))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3, "urged twice")
	require.Zero(t, *posed)

	// The second notice leaves one thing to do: it does not offer answering something else.
	require.Contains(t, model.opts[1].RuntimeNotice, "If what the learner wrote asks for something else")
	require.Contains(t, model.opts[2].RuntimeNotice, `"type":"question_due"`)
	require.Contains(t, model.opts[2].RuntimeNotice, "this is the last round of the turn")
	require.NotContains(t, model.opts[2].RuntimeNotice, "If what the learner wrote asks for something else")

	answer := third + "\n\n" + mastery.QuestionPendingNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer(), "the line is shown once, after the reply")
	require.Equal(t, []string{orasNewSituation, orasHereItIs}, trace.progressText())
}

// A tutor that ends its reply on the line itself says it once: it copies the
// line from the turn before, where the learner read it under the same missing
// card — seen in a replay, the two lines one under the other.
func TestAPendingLineTheTutorCopiedIsNotSaidTwice(t *testing.T) {
	copied := orasHereItIs + "\n\n" + mastery.QuestionPendingNotice("en")
	model, engine, trace, _ := dueTutorEngine(t, modelRound(orasNewSituation), modelRound(orasHereItIs),
		modelRound(copied))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3)
	require.Equal(t, copied, state.FinalAnswer, "the line is the reply's last, and is not said again under it")
	require.Equal(t, copied, trace.answer())
}

// The same copy under a card the turn did post is false, and is taken off:
// seen in a replay, "… here it is now" over the question card, the line under
// it telling the learner to ask for that question.
func TestAPendingLineUnderAPostedCardIsTakenOff(t *testing.T) {
	const leadIn = "Sorry — here it is now, on a fresh situation:"
	copied := leadIn + "\n\n" + mastery.QuestionPendingNotice("en")
	model, engine, trace, posed := dueTutorEngine(t, modelRound(orasNewSituation),
		modelRound(copied, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Equal(t, 1, *posed)
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer(), "the learner reads the answer as it was settled, the line gone")
}

// A tutor that makes the call on the last round posts the question in the same
// turn: the learner is not left to ask for the card. What the run after the
// fix showed is the other outcome — the reply rewritten over no card, and the
// card only once the learner had said "continue", which posted it 17 times in
// 18.
func TestAQuestionUrgedAgainIsPostedInTheSameTurn(t *testing.T) {
	const leadIn = "One more, in a fresh situation:"
	model, engine, trace, posed := dueTutorEngine(t, modelRound(orasNewSituation), modelRound(orasHereItIs),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3)
	require.Equal(t, 1, *posed)
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer())
	require.Equal(t, []string{orasNewSituation, orasHereItIs}, trace.progressText())
	require.NotContains(t, state.FinalAnswer, mastery.QuestionPendingNotice("en"))
}

// On a step the route works by asking, a reply that announces the card is sent
// back for the route's question, not for the announcement: the notice that
// reads an announcement offers finishing without it, and this step does not.
func TestAnAnnouncedCardOnAStepWorkedByAskingIsSentBackForTheRoutesQuestion(t *testing.T) {
	const announced = "Nicely done — that is the right count.\n\nHere is the question:"
	const leadIn = "One more, in a fresh situation:"
	model, engine, trace, posed := dueTutorEngine(t, modelRound(announced),
		modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "B", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"question_due"`)
	require.NotContains(t, model.opts[1].RuntimeNotice, `"type":"card_announced"`,
		"that notice offers finishing without the question, which this step does not allow")
	require.Equal(t, 1, *posed, "the question is posted once the round is sent back")
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer())
	require.Equal(t, []string{announced}, trace.progressText())
}

// The learner's own line, in their language as the route recorded it. The
// tutor's reply is the same three times running — the repeat that ends a
// stalled turn (see maxRepeatedResponseRounds) — and the turn is still closed
// by the line: a turn that owes its question is not closed on the repeated
// words alone.
func TestAPendingQuestionIsSaidInALearnersLanguage(t *testing.T) {
	const said = "你说得对，上一条消息没有带上题卡。现在发给你："
	model, engine, trace, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "practice", NextObjective: "kp-running-total", LearnerLanguage: "zh",
	}, modelRound(said), modelRound(said), modelRound(said))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-2", "好的", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3, "urged twice")
	require.Contains(t, model.opts[2].RuntimeNotice, "this is the last round of the turn")
	answer := said + "\n\n" + mastery.QuestionPendingNotice("zh")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer())
}

// lessonOnTotal is enough of an explanation to stand as teaching (see
// mastery.TeachingFloor), and lessonAndCheck the same lesson ended on a check
// it announces and does not pose.
const lessonOnTotal = "After a loss, take it from the running total before anything else is added: " +
	"20 − 8 first, and the 5 the aunt brings is not in that total yet. Only once the running total " +
	"holds every change does the comparison start. The loss comes off however it is worded: a " +
	"refund, a spill, a friend taking some."
const lessonAndCheck = lessonOnTotal + " Let's confirm this step holds in a new situation."

// An objective a question waits for the tutor to teach is not asked before it
// is taught: a reply that teaches nothing on it is sent back for no card.
func TestAnObjectiveWaitingToBeTaughtIsNotAskedBeforehand(t *testing.T) {
	const said = "Good — that step is the first one on this route."
	model, engine, _, posed := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "teach", NextObjective: "kp-running-total", NextGate: "quantitative",
		TeachFirst: map[string]string{"kp-running-total": mastery.TeachUntouched},
	}, modelRound(said))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "nothing was taught, so no question is owed yet")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Zero(t, *posed)
	require.Equal(t, said, state.FinalAnswer)
}

// Teach, then ask. A reply that has taught the objective a question waited for
// owes the question that follows the lesson: the route's own step, whatever
// the reply calls it, and whether the step was to teach or to practise. The
// question comes on the lesson: the learner reads both (see kept_lesson.go).
func TestALessonOnAnObjectiveThatWaitedIsFollowedByItsQuestion(t *testing.T) {
	const leadIn = "The same step, in a new situation:"
	for _, opening := range []*types.MasteryTurnOpening{
		{
			NextAction: "teach", NextObjective: "kp-running-total", NextGate: "quantitative",
			TeachFirst: map[string]string{"kp-running-total": mastery.TeachUntouched},
		},
		{
			NextAction: "practice", NextObjective: "kp-running-total", NextGate: "quantitative",
			TeachFirst: map[string]string{"kp-running-total": mastery.TeachMissed},
		},
	} {
		model, engine, trace, posed := openingTutorEngine(t, opening,
			modelRound(lessonAndCheck), modelRound(leadIn, quizCall("quiz-1", "kp-running-total")))
		state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
		require.NoError(t, err)
		require.Len(t, model.calls, 2, opening.NextAction)
		require.Contains(t, model.opts[1].RuntimeNotice, `"type":"question_due"`, opening.NextAction)
		require.Contains(t, model.opts[1].RuntimeNotice, "your reply has taught that objective", opening.NextAction)
		require.Equal(t, 1, *posed, opening.NextAction)
		require.Equal(t, lessonAndCheck+"\n\n"+leadIn, trace.answer(), opening.NextAction)
		require.Equal(t, lessonAndCheck+"\n\n"+leadIn, state.FinalAnswer, opening.NextAction)
	}

	// Urged twice, the second time as the last round: a tutor that comes back
	// with another lesson and no question is not sent back again, and the
	// learner is told how to have the question.
	model, engine, trace, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "teach", NextObjective: "kp-running-total", NextGate: "quantitative",
		TeachFirst: map[string]string{"kp-running-total": mastery.TeachUntouched},
	}, modelRound(lessonAndCheck), modelRound(lessonOnTotal), modelRound(lessonOnTotal))
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3, "urged twice, and not sent back for the question again")
	require.Contains(t, model.opts[1].RuntimeNotice, "your reply has taught that objective")
	require.Contains(t, model.opts[2].RuntimeNotice, "this is the last round of the turn",
		"the lesson is kept, so the question it owes is still outstanding")
	answer := lessonOnTotal + "\n\n" + mastery.QuestionPendingNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer())
}

// A gate an assessed explanation clears is not asked by a card: on it the
// lesson may end the turn, and the explanation is asked for in the tutor's
// own words when it is.
func TestALessonOnAnAssessedObjectiveOwesNoCard(t *testing.T) {
	model, engine, _, posed := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "teach", NextObjective: "kp-compare", NextGate: "qualitative",
		TeachFirst: map[string]string{"kp-compare": mastery.TeachUntouched},
	}, modelRound(lessonOnTotal+" Now tell me in your own words how you decide."))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "an explanation is asked for in words, not on a card")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Zero(t, *posed)
	require.NotContains(t, state.FinalAnswer, mastery.QuestionPendingNotice("en"))
}

// A question put back for teaching owes no card either: the tutor was told by
// the refusal, and may end the turn on the explanation it then wrote.
func TestAQuestionPutBackForTeachingOwesNoCard(t *testing.T) {
	const lesson = "A gain event adds to the running total, and only the gain: 6 + 4 before the 2 given away."
	model, engine, _, posed := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "practice", NextObjective: "kp-running-total",
		TeachFirst: map[string]string{"kp-addition": mastery.TeachUntouched},
	}, quizRound("kp-addition"), modelRound(lesson))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Zero(t, *posed, "held back, and not posed again")
	require.Empty(t, model.opts[1].RuntimeNotice)
	require.Equal(t, lesson, state.FinalAnswer)
}

// …but the lesson that follows is asked for by its question. On a real route
// the tutor quizzed before teaching, was refused, wrote the lesson, and ended
// its turn on "the check below just asks for the same move" — over no card,
// and the learner asked for the card. The round is sent back for the question
// it owes, and the call that was held back goes through.
func TestALessonWrittenAfterAHeldBackQuestionIsFollowedByTheQuestion(t *testing.T) {
	const leadIn = "The same move, in a new situation:"
	model, engine, trace, posed := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "teach", NextObjective: "kp-running-total", NextGate: "quantitative",
		TeachFirst: map[string]string{"kp-running-total": mastery.TeachUntouched},
	}, quizRound("kp-running-total"), modelRound(lessonAndCheck),
		modelRound(leadIn, quizCall("quiz-2", "kp-running-total")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Start learning this route", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3)
	require.Empty(t, model.opts[1].RuntimeNotice, "the held-back call is told so by its own result")
	require.Contains(t, model.opts[2].RuntimeNotice, `"type":"question_due"`)
	require.Contains(t, model.opts[2].RuntimeNotice, "your reply has taught that objective")
	require.Equal(t, 1, *posed, "held back first, posted once the lesson was written")
	answer := lessonAndCheck + "\n\n" + leadIn
	require.Equal(t, answer, state.FinalAnswer, "the question comes on the lesson")
	require.Equal(t, answer, trace.answer())
}

// Only a step that is worked by asking owes a question: teaching, an assessed
// explanation, a question already waiting, a route awaiting confirmation and a
// finished route owe none — nor does a turn on a conversation that is on no
// route, whatever its reply says.
func TestOnlyAStepWorkedByAskingOwesAQuestion(t *testing.T) {
	for _, action := range []string{"teach", "assess", "answer_pending", "awaiting_confirmation", "complete", ""} {
		model, engine, trace, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
			NextAction: action, NextObjective: "kp-running-total",
		}, modelRound(orasNewSituation))
		state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
		require.NoError(t, err, action)
		require.Len(t, model.calls, 1, action)
		require.Empty(t, model.opts[0].RuntimeNotice, action)
		require.Equal(t, orasNewSituation, state.FinalAnswer, action)
		require.Equal(t, state.FinalAnswer, trace.answer(), action)
	}
	for _, action := range []string{"practice", "probe", "review"} {
		model, engine, _, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
			NextAction: action, NextObjective: "kp-running-total",
		}, modelRound(orasNewSituation), modelRound("Take your time.", quizCall("quiz-1", "kp-running-total")))
		_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
		require.NoError(t, err, action)
		require.Len(t, model.calls, 2, action)
		require.Contains(t, model.opts[1].RuntimeNotice, "next step is `"+action+"`", action)
	}

	model, engine, _, _ := openingTutorEngine(t, nil, modelRound(orasNewSituation))
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "no route, nothing asked for")
	require.Equal(t, orasNewSituation, state.FinalAnswer)
}

// What the turn's own tools report of the route outranks what it opened on:
// an assessment that clears its objective leaves the next one to teach, and a
// grade that leaves the objective below its gate leaves a question owed.
func TestTheStepAToolReportsOutranksTheOneTheTurnOpenedOn(t *testing.T) {
	assessReporting := func(engine *AgentEngine, action string) {
		engine.toolRegistry.RegisterTool(&orderedTestTool{
			BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryAssess, "", json.RawMessage(`{"type":"object"}`)),
			run: func(context.Context) *types.ToolResult {
				return &types.ToolResult{Success: true, Data: agenttools.MasteryToolData(agenttools.ToolMasteryAssess,
					map[string]any{"mastery_assess": map[string]any{"final": true, "next": map[string]any{
						"action": action, "knowledge_point_id": "kp-next",
					}}})}
			},
		})
	}
	call := toolCallOf(agenttools.ToolMasteryAssess, "assess-1")

	model, engine, _, _ := dueTutorEngine(t)
	assessReporting(engine, "teach")
	model.responses = []mockResponse{modelRound("", call), modelRound(orasNewSituation)}
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Because you add first", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2, "the next objective is one to teach: nothing is owed")
	require.Empty(t, model.opts[1].RuntimeNotice)

	model, engine, _, posed := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "assess", NextObjective: "kp-next",
	}, modelRound("", call), modelRound("Cleared. One more:", quizCall("quiz-1", "kp-next")))
	assessReporting(engine, "practice")
	_, err = engine.Execute(context.Background(), "sess-1", "msg-1", "Because you add first", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Empty(t, model.opts[1].RuntimeNotice, "the question is asked in the same breath")
	require.Equal(t, 1, *posed)
}

// An answer held while it was written, whose reply says a card is there and
// posts none, reaches the learner once: cut as any such reply is, closed with
// what became of the card, and not emitted again as it is released.
func TestAHeldReplyThatAnnouncesACardIsClosedOnce(t *testing.T) {
	const said = "Multiply first — 4 × 3 — then add the loose cans. Here it is:"
	model, engine, trace, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
		HiddenAnswers: []string{"18 cans"},
	}, modelRound(said), modelRound(said))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	answer := "Multiply first — 4 × 3 — then add the loose cans.\n\n" + mastery.CardUnavailableNotice("en")
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer(), "the answer the learner reads is closed once")
}
