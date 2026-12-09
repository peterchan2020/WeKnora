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

func assessedTurn(t *testing.T, ctx context.Context, outcomes []string,
	rounds ...mockResponse,
) (*types.AgentState, *answerTrace, string) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	assessTool(engine, outcomes...)
	scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(ctx, "sess-1", "msg-1", "Light makes sugar", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	notice := mastery.AssessmentNotice(outcomes[len(outcomes)-1], types.LanguageFromContextOrDefault(ctx))
	return state, trace, notice
}

// An explanation kept for its follow-up is not graded, and the tutor's "well
// tried!" must not read as though it were: the turn's answer closes with the
// status, on screen as in the record, said once.
func TestAnAssessmentThatRecordedNothingIsSaidWithTheAnswer(t *testing.T) {
	const said = "Well tried. One point is missing: say where the light reaction happens."
	state, trace, notice := assessedTurn(t, context.Background(),
		[]string{mastery.AssessmentNeedsClarification},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.NotEmpty(t, notice)
	require.Equal(t, said+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, said+"\n\n"+notice, trace.answer(), "what the learner reads is the record")
}

// The line is the learner's language, as DeepTutor's notices are.
func TestTheAssessmentNoticeFollowsTheLearnersLanguage(t *testing.T) {
	const said = "这次先不计分。"
	ctx := context.WithValue(context.Background(), types.LanguageContextKey, "zh-CN")
	state, trace, notice := assessedTurn(t, ctx,
		[]string{mastery.AssessmentNotRecorded},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.Equal(t, "评估状态：你刚才的回答没有被记录为本学习目标的评估，学习进度未变。", notice)
	require.Equal(t, said+"\n\n"+notice, state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, trace.answer())
}

// A turn that ends on a question card carries the notice too, alone when the
// tutor said nothing beside the card: a card is an answer a notice may close.
func TestTheAssessmentNoticeRidesOnACard(t *testing.T) {
	state, trace, notice := assessedTurn(t, context.Background(),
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
	state, trace, _ := assessedTurn(t, context.Background(),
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
	state, trace, notice := assessedTurn(t, context.Background(),
		[]string{""},
		modelRound("", toolCallOf(agenttools.ToolMasteryAssess, "assess-1")),
		modelRound(said),
	)
	require.Empty(t, notice)
	require.Equal(t, said, state.FinalAnswer)
	require.Equal(t, said, trace.answer())
}
