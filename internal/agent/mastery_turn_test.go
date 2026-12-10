package agent

// What a turn on a mastery path opens with. The engine's rulings on the
// learner's card are the turn's record from its first moment, never the
// model's work; the tutor reads the path's status and the ruling in its turn
// context.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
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

// closingStatus is the record of a route's status as a turn leaves it whole.
func closingStatus() types.AgentStep {
	return types.AgentStep{ToolCalls: []types.ToolCall{{
		ID:   types.MasteryToolCallIDPrefix + "status-msg-1",
		Name: "mastery_status",
		Result: &types.ToolResult{
			Success: true,
			Output:  `{"status":"active","map":{"complete":true}}`,
			Data:    map[string]any{"mastery_status": map[string]any{"status": "active"}},
		},
	}}}
}

// tutorCalling is a tutor that calls one tool, then says final.
func tutorCalling(tool, final string) *mockChat {
	return &mockChat{responses: []mockResponse{
		{chunks: []types.StreamResponse{{
			ResponseType: types.ResponseTypeAnswer,
			ToolCalls: []types.LLMToolCall{{ID: "call-1", Type: "function",
				Function: types.FunctionCall{Name: tool, Arguments: `{}`}}},
			Done: true, FinishReason: "tool_calls",
		}}},
		{chunks: []types.StreamResponse{{
			ResponseType: types.ResponseTypeAnswer, Content: final, Done: true, FinishReason: "stop",
		}}},
	}}
}

// registerMasteryTestTool offers the named mastery tool as a call that succeeds.
func registerMasteryTestTool(t *testing.T, engine *AgentEngine, name string) {
	t.Helper()
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(name, "", json.RawMessage(`{"type":"object"}`)),
		run:      func(context.Context) *types.ToolResult { return &types.ToolResult{Success: true} },
	})
}

// The turn that finishes the route closes with the route's status: read once
// the tutor is done, kept with the turn after everything the tutor said, and
// published as the status tool's result — the engine's own record, never a
// call the model made.
func TestExecuteClosesWithTheRoutesStatus(t *testing.T) {
	model := tutorCalling("mastery_assess", "Every objective is yours now.")
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_assess")
	var timeline []string
	for _, kind := range []event.EventType{event.EventAgentToolCall, event.EventAgentToolResult, event.EventAgentComplete} {
		engine.eventBus.On(kind, func(_ context.Context, evt event.Event) error {
			timeline = append(timeline, string(evt.Type)+":"+toolNameOf(evt))
			return nil
		})
	}
	var asked []bool
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
	})
	engine.SetMasteryClosing(func(_ context.Context, openedWhole bool) (*types.AgentStep, error) {
		asked = append(asked, openedWhole)
		step := closingStatus()
		return &step, nil
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "an idea is an abstract concept",
		emptyMessages())
	require.NoError(t, err)
	require.Equal(t, []bool{false}, asked, "asked once, once the tutor was done")

	// Published after everything the tutor said — its call, then its answer —
	// and before the turn says it is complete.
	require.Equal(t, []string{
		string(event.EventAgentToolCall) + ":mastery_assess",
		string(event.EventAgentToolResult) + ":mastery_assess",
		string(event.EventAgentToolCall) + ":mastery_status",
		string(event.EventAgentToolResult) + ":mastery_status",
		string(event.EventAgentComplete) + ":",
	}, timeline)

	// On the turn's record, last, with the tutor's last round; not counted as
	// the model's work; and kept as it is through storage sanitizing, so a
	// reload shows it again.
	require.Len(t, state.RoundSteps, 3, "the tutor's call, its reply, then the status")
	closing := state.RoundSteps[2]
	require.Equal(t, state.RoundSteps[1].Iteration, closing.Iteration, "kept with the tutor's last round")
	call := closing.ToolCalls[0]
	require.Equal(t, types.MasteryToolCallIDPrefix+"status-msg-1", call.ID)
	require.Equal(t, 1, countTotalToolCalls(state.RoundSteps), "the tutor's call alone is its work")
	require.True(t, isOpeningRuling(closing), "the engine's record, as its rulings are")
	stored := agenttools.SanitizeAgentStepsForStorage(state.RoundSteps)
	require.Len(t, stored[2].ToolCalls, 1)
	require.True(t, stored[2].ToolCalls[0].Result.Success)

	// The model was never handed it: not while the turn ran, and not as a
	// call of its own — the one it made is still its own.
	require.Len(t, model.calls, 2)
	for _, sent := range model.calls {
		for _, message := range sent {
			require.NotEqual(t, "mastery_status", message.Name, "not a tool result the model asked for")
			for _, made := range message.ToolCalls {
				require.NotEqual(t, "mastery_status", made.Function.Name, "not a tool call the model made")
			}
		}
	}
}

func toolNameOf(evt event.Event) string {
	switch data := evt.Data.(type) {
	case event.AgentToolCallData:
		return data.ToolName
	case event.AgentToolResultData:
		return data.ToolName
	}
	return ""
}

// Only a turn that touched the route can have left it other than it opened:
// one that only speaks, or only reads the route's status, is not asked at
// the turn's end. One whose card was graded before the tutor was asked
// anything did touch it — the last answer may be given on the card.
func TestExecuteAsksTheClosingOfATurnThatTouchedTheRoute(t *testing.T) {
	speaks := func(final string) *mockChat {
		return &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
			{ResponseType: types.ResponseTypeAnswer, Content: final, Done: true, FinishReason: "stop"},
		}}}}
	}
	for _, tc := range []struct {
		name   string
		model  *mockChat
		tool   string
		ruling types.AgentSteps
		whole  bool
		asked  bool
		// steps is what the turn keeps: the tutor's own work, and no status.
		steps int
	}{
		{name: "a turn that only speaks", model: speaks("Well done."), steps: 1},
		{name: "a turn that only reads the route", model: tutorCalling("mastery_status", "You are on Facts."),
			tool: "mastery_status", steps: 2},
		{name: "a turn whose card was graded as it opened", model: speaks("Right."),
			ruling: openingRuling(), asked: true, steps: 2},
		{name: "a turn that reopened a whole route", model: speaks("Let us look at it again."),
			ruling: openingRuling(), whole: true, asked: true, steps: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := newTestEngine(t, tc.model)
			engine.toolRegistry = agenttools.NewToolRegistry()
			if tc.tool != "" {
				registerMasteryTestTool(t, engine, tc.tool)
			}
			var asked []bool
			engine.SetMasteryTurn(&types.MasteryTurnOpening{
				Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
				Steps:    tc.ruling, Complete: tc.whole,
			})
			engine.SetMasteryClosing(func(_ context.Context, openedWhole bool) (*types.AgentStep, error) {
				asked = append(asked, openedWhole)
				return nil, nil
			})

			state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "hi", emptyMessages())
			require.NoError(t, err)
			require.Len(t, state.RoundSteps, tc.steps, "nothing was added to what the tutor did")
			if tc.asked {
				require.Equal(t, []bool{tc.whole}, asked, "told whether the route was whole as the turn opened")
			} else {
				require.Empty(t, asked)
			}
		})
	}
}

// A closing that fails, or has nothing to say, leaves the turn as the tutor
// made it; so does a turn that touched a route with no closing to read.
func TestExecuteClosingNeverSinksTheTurn(t *testing.T) {
	step := closingStatus()
	for _, tc := range []struct {
		name    string
		closing types.MasteryClosing
		steps   int
	}{
		{name: "no closing to read", closing: nil, steps: 2},
		{name: "the status could not be read", closing: func(context.Context, bool) (*types.AgentStep, error) {
			return nil, errors.New("the store is down")
		}, steps: 2},
		{name: "nothing to say of the route", closing: func(context.Context, bool) (*types.AgentStep, error) {
			return nil, nil
		}, steps: 2},
		{name: "something to say", closing: func(context.Context, bool) (*types.AgentStep, error) {
			return &step, nil
		}, steps: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := newTestEngine(t, tutorCalling("mastery_assess", "Done."))
			engine.toolRegistry = agenttools.NewToolRegistry()
			registerMasteryTestTool(t, engine, "mastery_assess")
			var results []string
			engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
				results = append(results, evt.Data.(event.AgentToolResultData).ToolName)
				return nil
			})
			if tc.closing != nil {
				engine.SetMasteryClosing(tc.closing)
			}

			state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "why", emptyMessages())
			require.NoError(t, err)
			require.Equal(t, "Done.", state.FinalAnswer)
			require.Len(t, state.RoundSteps, tc.steps)
			if tc.steps == 3 {
				require.Equal(t, []string{"mastery_assess", "mastery_status"}, results)
			} else {
				require.Equal(t, []string{"mastery_assess"}, results)
			}
		})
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

	// A step that carries only the opening is the engine's record as well.
	carrier := types.AgentStep{Opening: &types.TurnOpening{Snapshot: "status"}}
	require.True(t, isOpeningRuling(carrier))
}

// The opening a turn ran on is kept with the turn's published record, for the
// next turn to replay: on the first step, where the rulings already are.
func TestCompletionKeepsTheTurnOpeningWithTheRecord(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "Right.", Done: true, FinishReason: "stop"},
	}}}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		Seed:     "[Mastery] The engine already graded this reply; do not call mastery_grade.",
		Steps:    openingRuling(),
	})
	var completed event.AgentCompleteData
	engine.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		completed = evt.Data.(event.AgentCompleteData)
		return nil
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "4", emptyMessages())
	require.NoError(t, err)

	want := types.TurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		Ruling:   "[Mastery] The engine already graded this reply; do not call mastery_grade.",
	}
	published := completed.AgentSteps.([]types.AgentStep)
	require.Len(t, published, 2, "the ruling, then the tutor's reply")
	require.Equal(t, &want, published[0].Opening)
	require.Nil(t, published[1].Opening, "kept once, on the turn's first step")
	for i := range state.RoundSteps {
		require.Nil(t, state.RoundSteps[i].Opening, "the run's own steps are left as they were")
	}

	// Through storage sanitizing and a JSON round trip, as a reload reads it.
	stored, err := json.Marshal(agenttools.SanitizeAgentStepsForStorage(published))
	require.NoError(t, err)
	var reloaded types.AgentSteps
	require.NoError(t, json.Unmarshal(stored, &reloaded))
	require.Equal(t, &want, reloaded[0].Opening)
}

// A turn that recorded no step gets one to carry its opening, and a turn that
// opened with nothing gets none.
func TestTurnOpeningIsKeptOnceAndOnAStepOfItsOwn(t *testing.T) {
	opening := &types.MasteryTurnOpening{Snapshot: "status", Seed: "ruling"}
	want := types.TurnOpening{Snapshot: "status", Ruling: "ruling"}

	steps := withTurnOpening(nil, opening)
	require.Len(t, steps, 1)
	require.Empty(t, steps[0].ToolCalls, "a carrier holds no call of the model's")
	require.Equal(t, &want, steps[0].Opening)

	run := types.AgentSteps{{Iteration: 1, Thought: "thinking"}, {Iteration: 2}}
	kept := withTurnOpening(run, opening)
	require.Nil(t, run[0].Opening, "the run's steps are not touched")
	require.Equal(t, &want, kept[0].Opening)
	require.Nil(t, kept[1].Opening)

	// Recorded already: left as it is, whatever the engine holds now.
	again := withTurnOpening(kept, &types.MasteryTurnOpening{Snapshot: "later", Seed: "later"})
	require.Same(t, kept[0].Opening, again[0].Opening)

	// A turn that opened with nothing is given no step.
	untouched := withTurnOpening(run, nil)
	require.Nil(t, untouched[0].Opening)
	require.Len(t, untouched, 2)
	require.Nil(t, withTurnOpening(run, &types.MasteryTurnOpening{})[0].Opening)
	require.Empty(t, withTurnOpening(nil, &types.MasteryTurnOpening{}))
}

// The block a turn reads live is the block a later turn replays, so the
// snapshot means the same thing in both.
func TestMasteryTurnBlockCarriesStatusAndRuling(t *testing.T) {
	require.Equal(t, "", MasteryTurnBlock("", ""))
	require.Equal(t, "", MasteryTurnBlock("  ", ""))

	block := MasteryTurnBlock("status <A>", "ruling")
	require.Equal(t, `<mastery scope="this_turn">`+"\n"+
		"  <status_snapshot>\n"+
		"    status &lt;A&gt;\n"+
		"  </status_snapshot>\n"+
		"  <engine_ruling>\n"+
		"    ruling\n"+
		"  </engine_ruling>\n"+
		"</mastery>", block)

	// A ruling without a snapshot, as a turn on an unmoved path replays it.
	ruling := MasteryTurnBlock("", "ruling")
	require.NotContains(t, ruling, "status_snapshot")
	require.Contains(t, ruling, "<engine_ruling>")
}

// A turn whose path could not be read opens on a block that says so. Absent,
// the block is what tells the tutor a conversation is on no path — and to
// design a route, over the path being studied.
func TestMasteryTurnBlockSaysWhenTheStatusCouldNotBeRead(t *testing.T) {
	require.Empty(t, MasteryUnavailableBlock("  \n"))

	const notice = "The status <could not> be read & ruled on."
	require.Equal(t, `<mastery scope="this_turn">`+"\n"+
		"  <status_unavailable>\n"+
		"    The status &lt;could not&gt; be read &amp; ruled on.\n"+
		"  </status_unavailable>\n"+
		"</mastery>", MasteryUnavailableBlock(" "+notice+"\n"))

	// In the turn's context it stands where a snapshot would, and whatever
	// else the opening carries is not written: none of it was read.
	turn := &types.MasteryTurnOpening{
		Unavailable: mastery.StatusUnavailableNotice,
		Snapshot:    "[Current-turn mastery_status snapshot]\n{}", Seed: "a ruling",
	}
	block := buildRuntimeContextBlock("sess-1", nil, nil, nil, nil, "", turn)
	require.Contains(t, block, "<status_unavailable>")
	require.Contains(t, block, escapeXMLText(mastery.StatusUnavailableNotice))
	require.NotContains(t, block, "<status_snapshot>")
	require.NotContains(t, block, "<engine_ruling>")
	require.NotContains(t, buildRuntimeContextBlock("sess-1", nil, nil, nil, nil, "", nil), "<mastery")

	// Nothing of it is kept: the next turn reads the path again.
	require.Empty(t, withTurnOpening(nil, turn))
	steps := withTurnOpening(types.AgentSteps{{Iteration: 0}}, turn)
	require.Nil(t, steps[0].Opening)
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
