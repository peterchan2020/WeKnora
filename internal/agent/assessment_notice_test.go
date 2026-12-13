package agent

// The turn's answer says when its last assessment recorded nothing, whatever
// the tutor wrote about it. DeepTutor's assessment notices (HKUDS/DeepTutor
// a3bbcc70, Apache-2.0): the _assessment_outcome its mastery_assess reports
// to the turn, and the notice its final_text_override puts on the answer,
// kept here on the engine's own stream — closing the answer, since an answer
// here is read as it is written.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// assessTool registers a mastery_assess whose calls report the given outcomes
// to the turn in order, the last of them for every call after; an empty
// outcome is a call that reports nothing, as one refused before any
// explanation was submitted.
func assessTool(engine *AgentEngine, outcomes ...string) *int {
	calls := 0
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryAssess, "", json.RawMessage(`{"type":"object"}`)),
		run: func(ctx context.Context) *types.ToolResult {
			outcome := outcomes[min(calls, len(outcomes)-1)]
			calls++
			exec, _ := agenttools.ToolExecFromContext(ctx)
			if exec != nil && exec.AssessmentOutcome != nil && outcome != "" {
				exec.AssessmentOutcome(outcome)
			}
			return &types.ToolResult{Success: true, Output: `{"mastery_assess":{"final":false}}`}
		},
	})
	return &calls
}

// assessedTurn is a tutor's turn — opened on opening, nil being a conversation
// on no route — that the learner opened with query and that ends with an
// assessment reporting the given outcomes. What it returns beside the turn is
// the notice the answer closed with: the outcome's line, in the learner's
// language as the engine reads it (see noticeLanguage).
func assessedTurn(t *testing.T, ctx context.Context, opening *types.MasteryTurnOpening, query string,
	outcomes []string, rounds ...mockResponse,
) (*types.AgentState, *answerTrace, string) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	if opening != nil {
		engine.SetMasteryTurn(opening)
	}
	assessTool(engine, outcomes...)
	scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(ctx, "sess-1", "msg-1", query, nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	language := mastery.WrittenIn(state.FinalAnswer)
	if written := mastery.WrittenIn(query); written != "" {
		language = written
	}
	if opening != nil && opening.LearnerLanguage != "" {
		language = opening.LearnerLanguage
	}
	return state, trace, mastery.AssessmentNotice(outcomes[len(outcomes)-1], language)
}

// An explanation kept for its follow-up is not graded, and the tutor's "well
// tried!" must not read as though it were: the turn's answer closes with the
// status, on screen as in the record, said once.
func TestAnAssessmentThatRecordedNothingIsSaidWithTheAnswer(t *testing.T) {
	const said = "Well tried. One point is missing: say where the light reaction happens."
	state, trace, notice := assessedTurn(t, context.Background(), nil, "Light makes sugar",
		[]string{mastery.AssessmentNeedsClarification},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.NotEmpty(t, notice)
	require.Equal(t, said+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, said+"\n\n"+notice, trace.answer(), "what the learner reads is the record")
}

// The line is the learner's language: as their route recorded it, else as what
// they wrote this turn says. An English learner at a Chinese interface — the
// interface the dialogues ran on — read it in Chinese, under an English
// answer.
func TestTheAssessmentNoticeFollowsTheLearnersLanguage(t *testing.T) {
	const said = "这次先不计分。"
	state, trace, notice := assessedTurn(t, context.Background(), nil, "光是怎样合成糖的？",
		[]string{mastery.AssessmentNotRecorded},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.Equal(t, "评估状态：你刚才的回答没有被记录为本学习目标的评估，学习进度未变。", notice)
	require.Equal(t, said+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, trace.answer())

	// Recorded on the route, it outranks a message too short to tell.
	chineseUI := context.WithValue(context.Background(), types.LanguageContextKey, "zh-CN")
	const english = "Not graded yet. Add the missing point: where the light reaction happens."
	state, trace, notice = assessedTurn(t, chineseUI,
		&types.MasteryTurnOpening{LearnerLanguage: "en"}, "ok",
		[]string{mastery.AssessmentNeedsClarification},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(english),
	)
	require.Equal(t, mastery.AssessmentNotice(mastery.AssessmentNeedsClarification, "en"), notice,
		"an English learner is told in English at a Chinese interface")
	require.Equal(t, english+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, trace.answer())
}

// A turn that ends on a question card carries the notice too, alone when the
// tutor said nothing beside the card: a card is an answer a notice may close.
func TestTheAssessmentNoticeRidesOnACard(t *testing.T) {
	state, trace, notice := assessedTurn(t, context.Background(), nil, "Light makes sugar",
		[]string{mastery.AssessmentNeedsClarification},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
	)
	require.NotEmpty(t, notice)
	require.Equal(t, notice, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, notice, trace.answer())
}

// A later assessment that recorded a verdict clears the notice: only the
// turn's latest assessment decides.
func TestARecordedAssessmentClearsTheNotice(t *testing.T) {
	const said = "That explanation covers it."
	state, trace, _ := assessedTurn(t, context.Background(), nil, "Light makes sugar",
		[]string{mastery.AssessmentNeedsClarification, mastery.AssessmentRecorded},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-2")),
		modelRound(said),
	)
	require.Equal(t, said, state.FinalAnswer)
	require.Equal(t, said, trace.answer())
}

// A call refused before any explanation was submitted reports nothing, and
// leaves the turn without a notice: nothing was assessed that could look
// graded.
func TestAnAssessmentThatNeverSubmittedAnythingIsNotNoticed(t *testing.T) {
	const said = "That objective is not one mastery_assess grades."
	state, trace, notice := assessedTurn(t, context.Background(), nil, "Light makes sugar",
		[]string{""},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.Empty(t, notice)
	require.Equal(t, said, state.FinalAnswer)
	require.Equal(t, said, trace.answer())
}

// An answer held while it was written reaches the learner once, notice and
// all: the notice is not sent ahead of the answer it closes.
func TestTheAssessmentNoticeOnAHeldAnswerRidesWithIt(t *testing.T) {
	const said = "Multiply first, then add the loose cans. Say what you get."
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{HiddenAnswers: []string{"18 cans"}})
	assessTool(engine, mastery.AssessmentNeedsClarification)
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Light makes sugar", nil, nil)
	require.NoError(t, err)
	notice := mastery.AssessmentNotice(mastery.AssessmentNeedsClarification, "en")
	require.Equal(t, said+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, seen.text(), "said once, the notice after the answer")
}
