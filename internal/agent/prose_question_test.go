package agent

// A question the tutor asks in the prose of its reply. The turn selected no
// mastery_quiz, so nothing sends it back for a card it never asked for — but
// the learner is left reading a stem with nothing under it to answer. What
// was reported: a model that designed a question in its reasoning, wrote the
// line that introduces it, and stopped.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// proseQuestion is the reply that was reported: an acknowledgement, then a
// stem asking for a pick among options that never came.
const proseQuestion = "跳过没关系，那道题不要了。同一节换一个角度来确认。\n\n" +
	"题干里的三个需求都要用到 Structure 一节的划分，请选一个三项都对应正确的一组。"

// proseTutorEngine is a tutor's turn on a mastery path, with the model's
// rounds scripted.
func proseTutorEngine(t *testing.T, rounds ...mockResponse) (*mockChat, *AgentEngine, *answerTrace) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
	})
	return model, engine, newAnswerTrace(engine.eventBus)
}

// The round that asked in prose is sent back with that said, and what the
// tutor wrote first stays on the record as progress, not as the answer.
func TestAQuestionAskedInProseIsSentBack(t *testing.T) {
	const lesson = "这一项只需了解：Structure 一节把本书分成五个部分，第 1 章就属于 Part I，" +
		"它讲的是安装须知和这本书自己的说明。"
	model, engine, trace := proseTutorEngine(t, modelRound(proseQuestion), modelRound(lesson))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	// The instruction rides the next model call only, as runtime context, and
	// says what a question has to go through.
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"question_in_prose"`)
	require.Contains(t, model.opts[1].RuntimeNotice, "A question reaches the learner only through mastery_quiz")
	require.NotContains(t, model.opts[1].RuntimeNotice, `"type":"quiz_undelivered"`,
		"no quiz was selected, so nothing was refused")

	for _, message := range model.calls[1] {
		require.NotContains(t, message.Content, `"type":"question_in_prose"`,
			"the instruction is not written into the transcript")
	}
	require.Equal(t, lesson, state.FinalAnswer)
	require.Equal(t, []string{proseQuestion}, trace.retractedText())
	require.Equal(t, proseQuestion, state.RoundSteps[0].Progress)
	require.Equal(t, lesson, trace.answer(), "only the lesson is left in the answer area")
}

// Sent back, the tutor poses the question through its card after all: the
// turn ends on the card, under the line it wrote to introduce it.
func TestAQuestionAskedInProseIsPostedOnItsCardOnceSentBack(t *testing.T) {
	const leadIn = "再确认一遍分部分与职责的对应关系："
	model, engine, _ := proseTutorEngine(t, modelRound(proseQuestion),
		modelRound(leadIn, toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")))
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"question_in_prose"`)
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, 1, countTotalToolCalls(state.RoundSteps))
	require.Equal(t, agenttools.ToolMasteryQuiz, state.RoundSteps[1].ToolCalls[0].Name)
}

// The round is sent back once: a tutor that goes on asking in prose is let to
// answer, as the turn cannot be left with nothing.
func TestAQuestionAskedInProseIsSentBackOnlyOnce(t *testing.T) {
	const again = "换一个问法。下列哪一项说法是正确的？"
	model, engine, _ := proseTutorEngine(t, modelRound(proseQuestion), modelRound(again))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)
	require.Equal(t, again, state.FinalAnswer)
}

// Only a turn on a mastery path is read for it: another agent's reply is its
// own, and a tutor's reply that asks no choice question ends the turn.
func TestOnlyAMasteryTurnIsReadForAQuestionInProse(t *testing.T) {
	model := &mockChat{responses: []mockResponse{modelRound(proseQuestion)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "a turn on no mastery path is sent back for no question")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, proseQuestion, state.FinalAnswer)

	const lesson = "这一项只需了解：Structure 一节把本书分成五个部分，第 1 章属于 Part I。"
	model, engine, _ = proseTutorEngine(t, modelRound(lesson))

	state, err = engine.Execute(context.Background(), "sess-1", "msg-2", "继续", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "a lesson ends the turn")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, lesson, state.FinalAnswer)
}
