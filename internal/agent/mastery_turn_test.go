package agent

// What a turn on a mastery path opens with. The engine's rulings on the
// learner's card are the turn's record from its first moment, never the
// model's work; the tutor reads the path's status and the ruling in its turn
// context.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

const openingRulingID = types.MasteryToolCallIDPrefix + "grade-msg-1-q-sum"

// openingRuling is the record of an answer the engine graded before the tutor
// was asked anything.
func openingRuling() types.AgentSteps {
	return types.AgentSteps{{
		Iteration: 0,
		ToolCalls: []types.ToolCall{{
			ID:   openingRulingID,
			Name: "mastery_grade",
			Args: map[string]any{"question_id": "q-sum", "answer": "4"},
			Result: &types.ToolResult{
				Success: true,
				Output:  `{"is_correct":true}`,
				Data:    map[string]any{"mastery_grade": map[string]any{"is_correct": true}},
			},
		}},
	}}
}

func TestExecuteRecordsAndPublishesTheOpeningRuling(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{
			ResponseType: types.ResponseTypeAnswer, Content: "Right: two and two make four.",
			Done: true, FinishReason: "stop",
		},
	}}}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	var (
		timeline []string
		results  []event.AgentToolResultData
	)
	engine.eventBus.On(event.EventAgentToolCall, func(_ context.Context, evt event.Event) error {
		timeline = append(timeline, "call:"+evt.Data.(event.AgentToolCallData).ToolName)
		return nil
	})
	engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
		data := evt.Data.(event.AgentToolResultData)
		timeline = append(timeline, "result:"+data.ToolName)
		results = append(results, data)
		return nil
	})
	engine.eventBus.On(event.EventAgentTool, func(_ context.Context, evt event.Event) error {
		timeline = append(timeline, "action:"+evt.Data.(event.AgentActionData).ToolName)
		return nil
	})
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		Seed:     "[Mastery] The engine already graded this reply; do not call mastery_grade.",
		Steps:    openingRuling(),
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "4", emptyMessages())
	require.NoError(t, err)
	require.Equal(t, "Right: two and two make four.", state.FinalAnswer)

	// Published once, in the shape of any tool result, before the turn says
	// anything: the card shows its verdict at once.
	require.Equal(t, []string{"call:mastery_grade", "result:mastery_grade", "action:mastery_grade"}, timeline)
	require.Len(t, results, 1)
	require.Equal(t, openingRulingID, results[0].ToolCallID)
	require.True(t, results[0].Success)
	require.Equal(t, true, results[0].Data["mastery_grade"].(map[string]any)["is_correct"])

	// On the turn's record, first; not counted as the model's work; and kept
	// as it is through storage sanitizing, so a reload shows it again.
	require.Len(t, state.RoundSteps, 2, "the ruling, then the tutor's reply")
	require.Equal(t, openingRulingID, state.RoundSteps[0].ToolCalls[0].ID)
	require.Equal(t, 0, countTotalToolCalls(state.RoundSteps))
	stored := agenttools.SanitizeAgentStepsForStorage(state.RoundSteps)
	require.Len(t, stored[0].ToolCalls, 1)
	require.True(t, stored[0].ToolCalls[0].Result.Success)

	// The tutor reads the status and the ruling in its turn's context, and is
	// never handed the ruling as a call of its own.
	require.Len(t, model.calls, 1)
	sent := model.calls[0]
	last := sent[len(sent)-1]
	require.Equal(t, "user", last.Role)
	require.Contains(t, last.Content, `<mastery scope="this_turn">`)
	require.Contains(t, last.Content, "[Current-turn mastery_status snapshot]")
	require.Contains(t, last.Content, `"path_id":"path-1"`)
	require.Contains(t, last.Content,
		"[Mastery] The engine already graded this reply; do not call mastery_grade.")
	for _, message := range sent {
		require.NotEqual(t, "tool", message.Role, "the ruling is not a tool result the model asked for")
		require.Empty(t, message.ToolCalls, "the ruling is not a tool call the model made")
	}
}

// A turn off any mastery path opens with nothing.
func TestExecuteWithoutAMasteryTurnSaysNothingOfMastery(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "Hello.", Done: true, FinishReason: "stop"},
	}}}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	calls := 0
	engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, _ event.Event) error {
		calls++
		return nil
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "hi", emptyMessages())
	require.NoError(t, err)
	require.Zero(t, calls)
	require.Len(t, state.RoundSteps, 1)
	require.NotContains(t, model.calls[0][len(model.calls[0])-1].Content, "<mastery")
}

func TestOpeningRulingIsToldApartFromTheModelsCalls(t *testing.T) {
	require.True(t, isOpeningRuling(openingRuling()[0]))
	require.False(t, isOpeningRuling(types.AgentStep{}), "no calls, no ruling")

	// A step that mixes the engine's ruling with the model's calls is the
	// model's.
	mixed := openingRuling()[0]
	mixed.ToolCalls = append(mixed.ToolCalls, types.ToolCall{ID: "call-1", Name: "search_knowledge"})
	require.False(t, isOpeningRuling(mixed))
	require.Equal(t, 1, countTotalToolCalls([]types.AgentStep{mixed}),
		"only the model's call is work a failing round could draw on")
}

// The tools that act on what the learner wrote read the turn's own message
// from their execution context: the query the turn began with, as the learner
// wrote it — not anything a model put in the call.
func TestToolExecContextCarriesTheTurnsMessage(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.beginTurn("  the learner's own words  ", nil, &types.AgentState{})
	var got string
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryGrade, "", json.RawMessage(`{"type":"object"}`)),
		run: func(ctx context.Context) *types.ToolResult {
			meta, ok := agenttools.ToolExecFromContext(ctx)
			require.True(t, ok)
			got = meta.UserQuery
			return &types.ToolResult{Success: true}
		},
	})
	engine.executeToolCallsParallel(context.Background(), &types.ChatResponse{ToolCalls: []types.LLMToolCall{
		{ID: "a", Function: types.FunctionCall{Name: agenttools.ToolMasteryGrade, Arguments: `{"answer":"x"}`}},
	}}, &types.AgentStep{}, 0, "session", "message")
	require.Equal(t, "  the learner's own words  ", got)
}
