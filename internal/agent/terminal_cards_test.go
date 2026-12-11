package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

// Posing a mastery question ends the turn like offering page buttons does:
// the reply text is the answer, the card renders under it, and a failed
// registration lets the next round fix the call. No suspend/wait involved.

func masteryQuizCall() types.LLMToolCall {
	return types.LLMToolCall{ID: "t1", Function: types.FunctionCall{Name: agenttools.ToolMasteryQuiz}}
}

func TestAnswersWithTerminalCardsRecognizesMasteryQuiz(t *testing.T) {
	response := &types.ChatResponse{
		Content:      "Question time: which rate applies?",
		FinishReason: "tool_calls",
		ToolCalls:    []types.LLMToolCall{masteryQuizCall()},
	}
	require.True(t, answersWithTerminalCards(response))
}

func TestAnswersWithTerminalCardsStillRecognizesPageButtons(t *testing.T) {
	response := &types.ChatResponse{
		Content:      "Here is what I built.",
		FinishReason: "tool_calls",
		ToolCalls: []types.LLMToolCall{
			{ID: "t1", Function: types.FunctionCall{Name: agenttools.ToolOpenPage}},
		},
	}
	require.True(t, answersWithTerminalCards(response))
}

func TestAnswersWithTerminalCardsRejectsMixedToolCalls(t *testing.T) {
	response := &types.ChatResponse{
		Content:      "Let me look things up and quiz you.",
		FinishReason: "tool_calls",
		ToolCalls: []types.LLMToolCall{
			masteryQuizCall(),
			{ID: "t2", Function: types.FunctionCall{Name: agenttools.ToolSearchKnowledge}},
		},
	}
	require.False(t, answersWithTerminalCards(response))
}

func TestAnswersWithTerminalCardsRequiresAnswerText(t *testing.T) {
	response := &types.ChatResponse{
		FinishReason: "tool_calls",
		ToolCalls:    []types.LLMToolCall{masteryQuizCall()},
	}
	require.False(t, answersWithTerminalCards(response))
}

func TestAnswersWithTerminalCardsRejectsLengthTruncation(t *testing.T) {
	response := &types.ChatResponse{
		Content:      "Truncated question…",
		FinishReason: "length",
		ToolCalls:    []types.LLMToolCall{masteryQuizCall()},
	}
	require.False(t, answersWithTerminalCards(response))
}

// The tool-call hint chip renders arguments for most tools; a mastery quiz
// call must never show them, since any value could be the answer key. It is
// named like the tutor's other tools, which have none to hide.
func TestFormatToolHintHidesMasteryQuizArguments(t *testing.T) {
	require.Equal(t, "出题", formatToolHint(agenttools.ToolMasteryQuiz,
		map[string]any{"question": "Which rate applies?", "expected_answer": "12.5%"}))
	require.Equal(t, `判分("B")`, formatToolHint(agenttools.ToolMasteryGrade, map[string]any{"answer": "B"}))
}

// A quiz call cut off at the completion-token cap is refused, but it is still
// recorded — with the provider's raw argument text, which holds the
// half-emitted answer key. Every published copy of that record is already
// redacted: the action event subscribers receive, and the stored step.
func TestRefusedMasteryQuizCallKeepsTheAnswerKeyServerSide(t *testing.T) {
	engine, tool := newEngineWithTool(t, agenttools.ToolMasteryQuiz)
	var actions []event.AgentActionData
	engine.eventBus.On(event.EventAgentTool, func(_ context.Context, evt event.Event) error {
		actions = append(actions, evt.Data.(event.AgentActionData))
		return nil
	})

	step := &types.AgentStep{}
	engine.executeToolCalls(context.Background(), &types.ChatResponse{
		FinishReason: "length",
		ToolCalls: []types.LLMToolCall{{
			ID: "call-1",
			Function: types.FunctionCall{
				Name:      agenttools.ToolMasteryQuiz,
				Arguments: `{"question":"Which rate applies?","expected_answer":"12.5%`,
			},
		}},
	}, step, 0, "sess-1", "msg-1")

	require.Equal(t, 0, tool.calls, "a truncated call must never reach the tool")
	require.Len(t, actions, 1)
	require.NotContains(t, fmt.Sprint(actions[0].ToolInput), "12.5%",
		"the action event must not carry the key to other subscribers")

	stored := agenttools.SanitizeAgentStepsForStorage([]types.AgentStep{*step})[0].ToolCalls[0]
	require.False(t, stored.Result.Success)
	require.NotContains(t, fmt.Sprint(stored.Args), "12.5%")
	require.NotContains(t, stored.Args, "_raw")
}

// The stream callback publishes the model's arguments as they arrive, before
// any tool runs. Subscribers such as IM and skill transcripts store what they
// receive, so the answer key is removed at the source rather than left to
// each of them.
func TestStreamedMasteryQuizArgumentsAreRedactedAtTheSource(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeToolCall, Data: map[string]interface{}{
			"tool_call_id": "call-1",
			"tool_name":    agenttools.ToolMasteryQuiz,
			"arguments": map[string]interface{}{
				"question":        "Which rate applies?",
				"expected_answer": "12.5%",
				"explanation":     "because 0.125 is the rate",
			},
		}},
		{ResponseType: types.ResponseTypeAnswer, Content: "Which rate applies?", Done: true, FinishReason: "stop"},
	}}}}
	engine := newTestEngine(t, model)
	var calls []event.AgentToolCallData
	engine.eventBus.On(event.EventAgentToolCall, func(_ context.Context, evt event.Event) error {
		calls = append(calls, evt.Data.(event.AgentToolCallData))
		return nil
	})

	_, err := engine.streamThinkingToEventBus(context.Background(),
		emptyMessages(), emptyTools(), 0, "sess-1")
	require.NoError(t, err)

	require.NotEmpty(t, calls, "a streamed tool call is published to the bus")
	for _, call := range calls {
		require.Equal(t, "Which rate applies?", call.Arguments["question"])
		require.NotContains(t, call.Arguments, "expected_answer")
		require.NotContains(t, call.Arguments, "explanation")
	}
}
