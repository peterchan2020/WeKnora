package agent

// A route is designed when the learner asks for it. The reported turn: the
// learner pressed "start" on the route they had designed again; the engine
// confirmed it as the turn opened, and the tutor then designed the route once
// more in that same turn.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// designCall is a mastery_design_path call with what the learner asked for.
func designCall(id, instructions string) types.LLMToolCall {
	args, _ := json.Marshal(map[string]any{"instructions": instructions})
	return types.LLMToolCall{ID: id, Type: "function",
		Function: types.FunctionCall{Name: agenttools.ToolMasteryDesignPath, Arguments: string(args)}}
}

// registerDesignCounter offers mastery_design_path as a call that counts the
// routes it designs.
func registerDesignCounter(engine *AgentEngine) *int {
	designed := 0
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryDesignPath, "", json.RawMessage(`{"type":"object"}`)),
		run:      func(context.Context) *types.ToolResult { designed++; return &types.ToolResult{Success: true} },
	})
	return &designed
}

// A design is held back in a turn the learner opened from a card, and goes
// through in one they opened with a message of their own; another tool is
// never held.
func TestDesignUnaskedIsHeldBack(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	designed := registerDesignCounter(engine)
	call := designCall("call-1", "请把路线改为从书的开头讲起")

	// No mastery turn at all: a design is the tutor's to make.
	require.Nil(t, engine.designUnaskedRefusal(agenttools.ToolMasteryDesignPath))
	engine.SetMasteryTurn(&types.MasteryTurnOpening{Seed: mastery.ConfirmSeed, FromCard: true})
	require.Nil(t, engine.designUnaskedRefusal(agenttools.ToolMasteryStatus))
	require.Equal(t, mastery.DesignUnaskedRefusal, engine.designUnaskedRefusal(agenttools.ToolMasteryDesignPath).Error)

	held := runQuizCall(engine, call, false)
	require.Equal(t, mastery.DesignUnaskedRefusal, held.Result.Error)
	require.False(t, held.Result.Success)
	require.Zero(t, *designed, "the route the learner just confirmed still stands")

	// The same call, in a turn the learner opened themselves.
	engine.SetMasteryTurn(&types.MasteryTurnOpening{Seed: mastery.OpeningSeed(false, false, nil)})
	let := runQuizCall(engine, call, false)
	require.True(t, let.Result.Success)
	require.Equal(t, 1, *designed)
}

// The reported turn, as the engine now runs it: the design the tutor called
// for beside a route it had just seen confirmed is put back, and the tutor
// goes on to teach.
func TestExecuteKeepsTheConfirmedRoute(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		{chunks: []types.StreamResponse{{
			ResponseType: types.ResponseTypeAnswer, ToolCalls: []types.LLMToolCall{designCall("call-1", "从文档最开头开始")},
			Done: true, FinishReason: "tool_calls",
		}}},
		textRound(lesson),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	designed := registerDesignCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: mastery.SnapshotHeader + `{"path_id":"path-1"}`,
		Seed:     mastery.ConfirmSeed, FromCard: true,
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "开始学习这条路线", emptyMessages())
	require.NoError(t, err)
	require.Zero(t, *designed, "no second route is designed over the one the learner confirmed")
	require.Equal(t, lesson, state.FinalAnswer, "the turn ends on the first objective's lesson")
	require.Len(t, model.calls, 2)

	held, told := 0, false
	for _, step := range state.RoundSteps {
		for _, call := range step.ToolCalls {
			if call.Name == agenttools.ToolMasteryDesignPath && call.Result != nil &&
				call.Result.Error == mastery.DesignUnaskedRefusal {
				held++
			}
		}
	}
	for _, message := range model.calls[1] {
		if message.Role == "tool" && message.Content != "" &&
			message.ToolCallID == "call-1" {
			told = true
		}
	}
	require.Equal(t, 1, held)
	require.True(t, told, "the tutor reads why its design came back")
}
