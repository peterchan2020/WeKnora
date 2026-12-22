package handler

// A tutor's turn as the learner reads it back: without the model's reasoning,
// and without the words that stood before the call that posed a question —
// on the copy handed to the client, never on what is stored.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func tutorSteps() types.AgentSteps {
	return types.AgentSteps{
		{Iteration: 0, Opening: &types.TurnOpening{Snapshot: "s"}, Thought: "Let me look.", ReasoningContent: "reasoning"},
		{Iteration: 1, Thought: "The key is ROLLBACK.", ReasoningContent: "the key is ROLLBACK", ToolCalls: []types.ToolCall{
			{ID: "quiz-1", Name: "mastery_quiz", Args: map[string]any{"question": "q"},
				Result: &types.ToolResult{Success: true, Data: map[string]any{"display_type": "mastery_question"}}},
		}},
		{Iteration: 2, Thought: "A lesson.", ReasoningContent: "more", ToolCalls: []types.ToolCall{
			{ID: "think-1", Name: "thinking", Args: map[string]any{"thought": "the key", "thought_number": 1},
				Result: &types.ToolResult{Success: true, Data: map[string]any{"thought": "the key", "thought_number": 1}}},
			{ID: "search-1", Name: "knowledge_search", Args: map[string]any{"query": "x"},
				Result: &types.ToolResult{Success: true, Data: map[string]any{"results": []any{}}}},
		}},
	}
}

// The tutor's reasoning and the words before its question are left out of the
// copy; its lesson, its other tools and the opening it keeps stay.
func TestATutorsTurnIsHandedOverWithoutItsReasoning(t *testing.T) {
	stored := tutorSteps()
	message := &types.Message{Role: "assistant", AgentID: types.BuiltinMasteryTutorID, AgentSteps: stored}

	projectLearnerMessages([]*types.Message{message})

	shown := message.AgentSteps
	require.Len(t, shown, 3)
	require.Equal(t, "Let me look.", shown[0].Thought, "words that state no key stay")
	require.NotNil(t, shown[0].Opening, "the opening is the next turn's to replay from")
	require.Empty(t, shown[1].Thought, "the words before the call that posed the question are left out")
	require.Equal(t, "q", shown[1].ToolCalls[0].Args["question"], "the call itself stays")
	require.Equal(t, "A lesson.", shown[2].Thought, "a lesson is the turn's to read")
	for _, step := range shown {
		require.Empty(t, step.ReasoningContent, "the model's reasoning is never the learner's")
	}
	require.NotContains(t, shown[2].ToolCalls[0].Args, "thought")
	require.NotContains(t, shown[2].ToolCalls[0].Result.Data, "thought")
	require.Equal(t, 1, shown[2].ToolCalls[0].Result.Data["thought_number"], "the rest of the record stays")
	require.Equal(t, map[string]any{"query": "x"}, shown[2].ToolCalls[1].Args, "another tool is shown as it was")

	// What is stored is as it was: the next turn replays the turn from it.
	require.Equal(t, "reasoning", stored[0].ReasoningContent)
	require.Equal(t, "The key is ROLLBACK.", stored[1].Thought)
	require.Equal(t, "the key", stored[2].ToolCalls[0].Result.Data["thought"])
}

// A custom agent with the tutor's tools is known by its work; an agent that
// poses no question, and the learner's own messages, are handed over as they
// are.
func TestOnlyATutorsTurnIsProjected(t *testing.T) {
	custom := &types.Message{Role: "assistant", AgentID: "agent-9", AgentSteps: types.AgentSteps{
		{Thought: "w", ReasoningContent: "r", ToolCalls: []types.ToolCall{
			{ID: "status-1", Name: "mastery_status", Result: &types.ToolResult{Success: true}},
		}},
	}}
	plain := &types.Message{Role: "assistant", AgentID: "agent-1", AgentSteps: types.AgentSteps{
		{Thought: "w", ReasoningContent: "r", ToolCalls: []types.ToolCall{
			{ID: "search-1", Name: "knowledge_search", Result: &types.ToolResult{Success: true}},
		}},
	}}
	learner := &types.Message{Role: "user", AgentID: types.BuiltinMasteryTutorID, Content: "why?",
		AgentSteps: types.AgentSteps{{ReasoningContent: "r"}}}
	empty := &types.Message{Role: "assistant", AgentID: types.BuiltinMasteryTutorID}

	projectLearnerMessages([]*types.Message{nil, custom, plain, learner, empty})

	require.Empty(t, custom.AgentSteps[0].ReasoningContent, "the tutor's tools make it the tutor's turn")
	require.Equal(t, "w", custom.AgentSteps[0].Thought, "no question was posed here")
	require.Equal(t, "r", plain.AgentSteps[0].ReasoningContent, "another agent's turn is its own")
	require.Equal(t, "r", learner.AgentSteps[0].ReasoningContent, "a user message is not a turn of the tutor's")
	require.Empty(t, empty.AgentSteps)
}
