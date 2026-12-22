package agent

// What a learner may read of a tutor's turn before they have answered. The
// dialogues showed a question's answer twice over before the card asked for
// it: in the tutor's reasoning — streamed as it was thought, where the question
// is designed — and in the words that introduced the card, written before the
// call that carried the key. So a tutor's reasoning reaches nobody, and its
// text is held until the round is read against the key of the question it
// posed (see learnerStream and notePosedQuestion).

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

const posedKey = "ROLLBACK the whole transaction"

// thoughts is every thought event a turn streamed, as the stream handler
// forwards them.
type thoughts struct {
	mu     sync.Mutex
	events int
	text   strings.Builder
}

func recordThoughts(engine *AgentEngine) *thoughts {
	seen := &thoughts{}
	engine.eventBus.On(event.EventAgentThought, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.AgentThoughtData)
		if !ok {
			return nil
		}
		seen.mu.Lock()
		defer seen.mu.Unlock()
		seen.events++
		seen.text.WriteString(data.Content)
		return nil
	})
	return seen
}

func (t *thoughts) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.text.String()
}

// posingCall is a mastery_quiz call carrying a question and its key, as the
// model writes one.
func posingCall(id, expected string) types.LLMToolCall {
	args, _ := json.Marshal(map[string]any{
		"knowledge_point_id": "kp-1",
		"question":           "A transfer fails halfway. Which statement undoes all of it?",
		"question_type":      "choice",
		"expected_answer":    expected,
		"options": []map[string]string{
			{"label": "A", "body": "COMMIT"},
			{"label": "B", "body": posedKey},
		},
	})
	return types.LLMToolCall{ID: id, Type: "function", Function: types.FunctionCall{
		Name: agenttools.ToolMasteryQuiz, Arguments: string(args),
	}}
}

// roundWith is one model reply whose chunks are given whole.
func roundWith(chunks ...types.StreamResponse) mockResponse {
	return mockResponse{chunks: chunks}
}

// A tutor's reasoning — the provider's thinking channel, a <think> block in
// the plain channel, a thinking tool's thought — is where the question is
// designed, and reaches nobody. Another agent's reasoning streams as it
// always did.
func TestATutorsReasoningReachesNobody(t *testing.T) {
	chunks := []types.StreamResponse{
		{ResponseType: types.ResponseTypeThinking, Content: "The key is " + posedKey + ". "},
		{ResponseType: types.ResponseTypeAnswer, Content: "<think>So the key is " + posedKey + "</think>"},
		{ResponseType: types.ResponseTypeThinking, Content: "it " + posedKey + ".",
			Data: map[string]interface{}{"source": "thinking_tool", "tool_call_id": "think-1"}},
		{ResponseType: types.ResponseTypeAnswer, Content: "Here is a question:", Done: true, FinishReason: "tool_calls",
			ToolCalls: []types.LLMToolCall{posingCall("quiz-1", posedKey)}},
	}
	model := &mockChat{responses: []mockResponse{roundWith(chunks...)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	reasoned := recordThoughts(engine)
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "", reasoned.String(), "no thought of the tutor's is streamed")
	require.Equal(t, "Here is a question:", state.FinalAnswer, "the words beside the card stand")
	require.Equal(t, state.FinalAnswer, seen.text())
	require.NotContains(t, seen.text(), posedKey)
	// The model's own reasoning is kept for it to be replayed from.
	require.Contains(t, state.RoundSteps[0].ReasoningContent, posedKey)

	// The same chunks from an agent that poses no question stream as before.
	plain := append([]types.StreamResponse{}, chunks[:2]...)
	plain = append(plain, types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "The key is " + posedKey + ".",
		Done: true, FinishReason: "stop"})
	model = &mockChat{responses: []mockResponse{roundWith(plain...)}}
	engine = newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	reasoned = recordThoughts(engine)
	_, err = engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Contains(t, reasoned.String(), "The key is "+posedKey)
}

// The words written before the call that posed the question are read against
// its key once the call has run. What states it is shown nowhere — not as the
// round's progress, not on the record of the step — and what states nothing
// reaches the learner as the tutor wrote it.
func TestTheWordsBeforeTheQuestionAreReadAgainstItsKey(t *testing.T) {
	const gaveAway = "The key is to " + posedKey + ". Let me look at where you are."
	const harmless = "Let me look at where you are."

	for _, tc := range []struct {
		name, preamble string
		kept           bool
	}{
		{"the answer stated", gaveAway, false},
		{"nothing stated", harmless, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockChat{responses: []mockResponse{modelRound(tc.preamble,
				toolCallOf("lookup", "call-1"), posingCall("quiz-1", posedKey))}}
			engine := newTestEngine(t, model)
			engine.toolRegistry = agenttools.NewToolRegistry()
			scriptTool(engine, "lookup", &types.ToolResult{Success: true, Output: "standing"})
			scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
			trace := newAnswerTrace(engine.eventBus)

			state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
			require.NoError(t, err)
			require.True(t, state.IsComplete)
			require.Len(t, model.calls, 1)
			require.Empty(t, state.FinalAnswer, "the card is the turn's answer")
			require.NotContains(t, trace.answer(), posedKey)

			step := state.RoundSteps[0]
			if tc.kept {
				require.Equal(t, []string{harmless}, trace.progressText())
				require.Equal(t, harmless, step.Progress)
				require.Equal(t, harmless, step.Thought)
				return
			}
			require.Empty(t, trace.progressText(), "the words that state the key are published nowhere")
			require.Empty(t, step.Progress)
			require.Empty(t, step.Thought, "and are kept nowhere to be shown again on reload")
			require.Equal(t, []string{posedKey}, engine.hiddenAnswers, "the posed question's key is the turn's to hold")
		})
	}
}

// The reply that stands beside the card is the turn's answer, and is shown
// without the sentence that states the key. The card is already posted, so
// the round is not sent back to be written again.
func TestTheReplyBesideTheCardIsShownWithoutTheAnswer(t *testing.T) {
	const beside = "The answer is to " + posedKey + ". Here is your question:"
	model := &mockChat{responses: []mockResponse{modelRound(beside, posingCall("quiz-1", posedKey))}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posted := scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *posted)
	require.Len(t, model.calls, 1, "the card is posted; the round is not sent back")
	require.Equal(t, "Here is your question:", state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, seen.text())
	require.NotContains(t, seen.text(), posedKey)
}

// What a real tutor wrote over this card: the option said again with a word
// changed, between two sentences that only set the question up. The paraphrase
// states the key as surely as the option itself would, and is shown nowhere;
// the sentences around it reach the learner.
func TestTheOptionSaidAgainBesideItsCardIsHeldBack(t *testing.T) {
	const option = "ROLLBACK，撤销 START TRANSACTION 之后的全部改动，让 X、Y 都回到转账前"
	const scaffold = "第一步那条 UPDATE 虽然成功，此刻仍是未提交的暂存改动；"
	const paraphrase = "而 ROLLBACK 撤销的是 START TRANSACTION 之后的全部改动。"
	const closing = "最后一步发什么，你来拍板。"
	model := &mockChat{responses: []mockResponse{modelRound(scaffold+paraphrase+closing,
		posingCall("quiz-1", option))}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posted := scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *posted)
	require.Len(t, model.calls, 1, "the card is posted; the round is not sent back")
	shown := seen.text()
	require.Contains(t, shown, "仍是未提交的暂存改动")
	require.Contains(t, shown, "你来拍板")
	require.NotContains(t, shown, "撤销的是", "the option said again is shown nowhere")
	step := state.RoundSteps[0]
	require.NotContains(t, step.Thought, "撤销的是", "and is kept nowhere to be shown again on reload")
	require.NotContains(t, step.Progress, "撤销的是")
}

// A number in the key is given away by its being stated as a result, whichever
// of the key's numbers it is: the two balances of the dialogue were both shown
// before the learner had worked either out.
func TestEachNumberOfAKeyIsHeldBack(t *testing.T) {
	const beside = "A ends with 500 and B is left with 300. Your question:"
	model := &mockChat{responses: []mockResponse{modelRound(beside,
		posingCall("quiz-1", "A has 500 and B has 300"))}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "Your question:", state.FinalAnswer)
	require.NotContains(t, seen.text(), "500")
	require.NotContains(t, seen.text(), "300")
}

// The question the path held open as the turn began is read for too: a reply
// asked over its card that states its key is sent back to be written again,
// the way a worked problem's answer is, and one that states it still is shown
// without the sentence that says it.
func TestTheOpenQuestionsKeyIsHeldBackAcrossTurns(t *testing.T) {
	const gaveAway = "The answer is to " + posedKey + ". Think about why."
	const hint = "Think about what undoes every statement before it."

	// The path held the question open as the turn began, and its key with it.
	model := &mockChat{responses: []mockResponse{modelRound(gaveAway), modelRound(hint)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:      "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		HiddenAnswers: []string{posedKey},
	})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Why is COMMIT wrong here?", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"answer_stated"`)
	require.Contains(t, model.opts[1].RuntimeNotice, posedKey)
	require.Equal(t, hint, state.FinalAnswer)
	require.Equal(t, hint, seen.text())
	require.NotContains(t, seen.text(), posedKey)
}

// What the learner wrote themselves is theirs to have: a reply may say back
// the key they named.
func TestAKeyTheLearnerNamedIsNotHeldBack(t *testing.T) {
	const reply = "Yes — " + posedKey + " is what undoes all of it. Now say why."
	model := &mockChat{responses: []mockResponse{modelRound(reply)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:      "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		HiddenAnswers: []string{posedKey},
	})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1",
		"Is it \""+posedKey+"\"? I think so.", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "nothing is sent back")
	require.Equal(t, reply, state.FinalAnswer)
	require.Equal(t, reply, seen.text())
}

// A thinking tool's thought is the model's reasoning: its argument and what
// it recorded are not shown, while the step itself still is, and the model
// still reads what the tool returned.
func TestTheThinkingToolsThoughtIsNotShown(t *testing.T) {
	thought := "The key is " + posedKey + "."
	args, _ := json.Marshal(map[string]any{
		"thought": thought, "next_thought_needed": false, "thought_number": 1, "total_thoughts": 1,
	})
	call := types.LLMToolCall{ID: "think-1", Type: "function", Function: types.FunctionCall{
		Name: agenttools.ToolThinking, Arguments: string(args)}}
	model := &mockChat{responses: []mockResponse{
		modelRound("Let me think.", call),
		modelRound("Here is what I think."),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolThinking, "", json.RawMessage(`{"type":"object"}`)),
		run: func(context.Context) *types.ToolResult {
			return &types.ToolResult{Success: true, Output: "Thought process recorded", Data: map[string]any{
				"display_type": "thinking", "thought": thought, "thought_number": 1, "total_thoughts": 1,
			}}
		},
	})
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)

	var mu sync.Mutex
	var shownArgs []map[string]any
	var shownData []map[string]any
	engine.eventBus.On(event.EventAgentToolCall, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.AgentToolCallData); ok && data.ToolName == agenttools.ToolThinking {
			mu.Lock()
			shownArgs = append(shownArgs, data.Arguments)
			mu.Unlock()
		}
		return nil
	})
	engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.AgentToolResultData); ok && data.ToolName == agenttools.ToolThinking {
			mu.Lock()
			shownData = append(shownData, data.Data)
			mu.Unlock()
		}
		return nil
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Len(t, shownArgs, 1, "the step is still shown")
	require.Empty(t, shownArgs[0], "without what the tool was asked")
	require.Len(t, shownData, 1)
	require.NotContains(t, shownData[0], "thought")
	require.Equal(t, 1, shownData[0]["thought_number"], "the rest of the record stays")
	// The model reads what the tool returned.
	require.True(t, toolResultSentToModel(model.calls[1], "Thought process recorded"))
	require.Equal(t, 1, len(state.RoundSteps[0].ToolCalls))
	require.Equal(t, thought, state.RoundSteps[0].ToolCalls[0].Args["thought"], "the call itself is untouched")
}
