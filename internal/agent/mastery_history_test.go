package agent

// Repeated mastery state is sent once per request and referenced afterwards:
// the tool-result part of DeepTutor's share_mastery_history.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// statusPair is a mastery_status call and its result.
func statusPair(callID, content string) []chat.Message {
	return []chat.Message{
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID: callID, Type: "function",
			Function: chat.FunctionCall{Name: agenttools.ToolMasteryStatus, Arguments: `{}`},
		}}},
		{Role: "tool", ToolCallID: callID, Name: agenttools.ToolMasteryStatus, Content: content},
	}
}

func statusContent(field string, value any) string {
	return encodeJSONText(map[string]any{"status": "active", field: value})
}

// bigModule is a module of a path's map; eight objectives make it large enough
// to be worth a reference, two too small.
func bigModule(name string, points int) map[string]any {
	list := make([]any, 0, points)
	for i := 0; i < points; i++ {
		list = append(list, map[string]any{
			"id": name + "-" + string(rune('a'+i)), "name": "Objective of " + name,
			"type": "concept", "mastery": 0.25,
			"prerequisite_ids": []any{}, "topic_source_ids": []any{},
		})
	}
	return map[string]any{"id": "m-" + name, "name": name, "knowledge_points": list}
}

func bigStatus(modules ...map[string]any) string {
	list := make([]any, 0, len(modules))
	for _, module := range modules {
		list = append(list, module)
	}
	return statusContent("map", map[string]any{"modules": list})
}

func resultField(t *testing.T, messages []chat.Message, index int, field string) any {
	t.Helper()
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(messages[index].Content), &payload))
	return payload[field]
}

func sameValue(t *testing.T, value any, callID, pointer string) {
	t.Helper()
	require.Equal(t, map[string]any{"$mastery_same_value": map[string]any{
		"tool_call_id": callID, "pointer": pointer,
	}}, value)
}

// A status read that repeats an earlier one in full goes out as a reference
// to it; the earlier one stays whole, and is what every later one points at.
func TestShareMasteryStateReferencesARepeatedStatus(t *testing.T) {
	first := bigStatus(bigModule("alpha", 8))
	history := append([]chat.Message{{Role: "user", Content: "What is next?"}},
		statusPair("call-1", first)...)
	history = append(history, statusPair("call-2", first)...)
	history = append(history, statusPair("call-3", first)...)

	got := shareMasteryState(history)

	require.Len(t, got, len(history), "no message is added or removed")
	require.Equal(t, history[0], got[0])
	require.Equal(t, first, got[2].Content, "the first value is the anchor")
	sameValue(t, resultField(t, got, 4, "map"), "call-1", "/map")
	sameValue(t, resultField(t, got, 6, "map"), "call-1", "/map")
	for _, index := range []int{4, 6} {
		require.Equal(t, "active", resultField(t, got, index, "status"), "the rest of the read stays")
		require.Less(t, len(got[index].Content), len(first)/4)
	}

	// The history it read is as it was.
	require.Equal(t, first, history[4].Content)
	require.Equal(t, first, history[6].Content)
}

// A status that moved on still repeats most of itself: the part that is the
// same is referenced where it sits, and what is new stays whole.
func TestShareMasteryStateReferencesWhatStillRepeats(t *testing.T) {
	history := append(statusPair("call-1", bigStatus(bigModule("alpha", 8), bigModule("beta", 8))),
		statusPair("call-2", bigStatus(bigModule("alpha", 8), bigModule("beta", 8), bigModule("gamma", 8)))...)

	got := shareMasteryState(history)

	modules, ok := resultField(t, got, 3, "map").(map[string]any)["modules"].([]any)
	require.True(t, ok)
	require.Len(t, modules, 3)
	sameValue(t, modules[0], "call-1", "/map/modules/0")
	sameValue(t, modules[1], "call-1", "/map/modules/1")
	encoded, err := json.Marshal(modules[2])
	require.NoError(t, err)
	require.Contains(t, string(encoded), "Objective of gamma", "the new module is sent in full")
}

// Nothing is shared that is not a mastery_status result's repeated state.
func TestShareMasteryStateLeavesTheRestAlone(t *testing.T) {
	big := bigStatus(bigModule("alpha", 8))
	small := bigStatus(bigModule("alpha", 2))
	other := []chat.Message{
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID: "call-x", Type: "function",
			Function: chat.FunctionCall{Name: agenttools.ToolWebSearch, Arguments: `{}`},
		}}},
		{Role: "tool", ToolCallID: "call-x", Name: agenttools.ToolWebSearch, Content: big},
	}
	for _, tc := range []struct {
		name  string
		first string
		then  string
	}{
		{"too small to be worth a reference", small, small},
		{"another state altogether", big, bigStatus(bigModule("delta", 8))},
		{"a result that is not JSON", "No mastery path is active on this turn.", "No mastery path is active on this turn."},
		{"a reference already", big, `{"status":"active","map":{"$mastery_same_value":{"tool_call_id":"call-9","pointer":"/map"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := append(statusPair("call-1", tc.first), statusPair("call-2", tc.then)...)
			require.Equal(t, history, shareMasteryState(history))
		})
	}

	// A result whose call id does not name one call and one result is not one
	// to point at: providers may reuse ids in later turns.
	history := append(statusPair("call-1", big), statusPair("call-1", big)...)
	require.Equal(t, history, shareMasteryState(history))
	history = append(statusPair("call-1", big), statusPair("call-2", big)...)
	history = append(history, chat.Message{Role: "tool", ToolCallID: "call-1", Content: big})
	require.Equal(t, history, shareMasteryState(history))

	// Another tool's result is neither rewritten nor pointed at.
	history = append(other, statusPair("call-2", big)...)
	got := shareMasteryState(history)
	require.Equal(t, history, got)

	// No status read in the request: the same slice, untouched.
	only := other
	require.Equal(t, only, shareMasteryState(only))
	require.Nil(t, shareMasteryState(nil))
}

// A tutor run sends the projection and says in its system prompt how a
// reference is read; the history it keeps is not changed by either. A run
// without the tutor's status tool sends what it is given, and says nothing of
// sharing.
func TestTutorRunSendsRepeatedStateOnce(t *testing.T) {
	big := bigStatus(bigModule("alpha", 8))
	for _, tutor := range []bool{true, false} {
		model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
			{ResponseType: types.ResponseTypeAnswer, Content: "Next: alpha.", Done: true, FinishReason: "stop"},
		}}}}
		engine := newTestEngine(t, model)
		engine.toolRegistry = agenttools.NewToolRegistry()
		if tutor {
			engine.toolRegistry.RegisterTool(&orderedTestTool{
				BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryStatus, "", json.RawMessage(`{"type":"object"}`)),
			})
		}
		history := append(statusPair("call-1", big), statusPair("call-2", big)...)
		_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "What is next?", history)
		require.NoError(t, err)
		require.Len(t, model.calls, 1)
		require.Equal(t, "system", model.calls[0][0].Role)
		var results []string
		for _, msg := range model.calls[0] {
			if msg.Role == "tool" {
				results = append(results, msg.Content)
			}
		}
		require.Len(t, results, 2)
		require.Contains(t, results[0], "Objective of alpha")
		if tutor {
			require.Contains(t, results[1], masterySameValueKey)
			require.Contains(t, model.calls[0][0].Content, mastery.StateReferenceNotice,
				"whoever shares the state says how a reference is read")
			require.Equal(t, big, history[3].Content, "the run's own history is not projected")
		} else {
			require.Equal(t, big, results[1])
			require.NotContains(t, model.calls[0][0].Content, masterySameValueKey)
		}
	}
}

// A tutoring run's compaction summarizes into memory of the learner; any other
// run's, into the log of a task.
func TestTutorRunCompactsIntoLearnerMemory(t *testing.T) {
	storedTurn := func(id string, rounds int) []chat.Message {
		msgs := []chat.Message{{Role: "user", Content: "question " + id, TurnID: id}}
		for i := 0; i < rounds; i++ {
			callID := id + "-call-" + string(rune('a'+i))
			msgs = append(msgs,
				chat.Message{Role: "assistant", Content: strings.Repeat("Let me look that up. ", 20),
					TurnID: id, ToolCalls: []chat.ToolCall{{
						ID: callID, Type: "function",
						Function: chat.FunctionCall{Name: agenttools.ToolSearchKnowledge, Arguments: `{}`},
					}}},
				chat.Message{Role: "tool", ToolCallID: callID, Name: agenttools.ToolSearchKnowledge,
					TurnID: id, Content: strings.Repeat("A passage from the knowledge base. ", 40)},
			)
		}
		return append(msgs, chat.Message{Role: "assistant", Content: "answer " + id, TurnID: id})
	}
	for _, tutor := range []bool{true, false} {
		model := &mockChat{}
		for i := 0; i < 3; i++ {
			model.responses = append(model.responses, mockResponse{chunks: []types.StreamResponse{{
				ResponseType: types.ResponseTypeAnswer,
				Content:      "## Learner State\n- unsure what a limit is",
				Done:         true, FinishReason: "stop",
			}}})
		}
		engine := newTestEngine(t, model)
		engine.toolRegistry = agenttools.NewToolRegistry()
		if tutor {
			engine.toolRegistry.RegisterTool(&orderedTestTool{
				BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryStatus, "", json.RawMessage(`{"type":"object"}`)),
			})
		}
		engine.compactor = compaction.New(model, engine.tokenEstimator, compaction.Settings{
			Enabled: true, MaxContextTokens: 40000, ReserveTokens: 8000, KeepRecentTokens: 2000,
		})
		require.NotNil(t, engine.compactor)

		live := []chat.Message{{Role: "system", Content: "You are a tutor."}, {Role: "user", Content: "next"}}
		history := append([]chat.Message{live[0]}, storedTurn("turn-a", 4)...)
		history = append(history, storedTurn("turn-b", 8)...)
		history = append(history, live[1:]...)
		_, _ = engine.runCompaction(context.Background(), history, 1, compaction.ReasonThreshold)

		require.NotEmpty(t, model.calls, "history outside the keep-recent budget is summarized")
		prompt := model.calls[0][1].Content
		if tutor {
			require.Contains(t, prompt, "## Learner State")
			require.NotContains(t, prompt, "## Next Steps")
		} else {
			require.Contains(t, prompt, "## Next Steps")
			require.NotContains(t, prompt, "## Learner State")
		}
	}
}
