package agent

// A mastery card ends the turn it was posted in, however that round was
// shaped, and a quiz the turn selected is delivered by its card or not at
// all. Both are DeepTutor's turn protocol for a posed question — the
// final_text_override and finish_instruction of its MasteryLoopCapability
// (HKUDS/DeepTutor a3bbcc70b, Apache-2.0) — kept here on the engine's own
// stream: the card shows under an answer the engine closes, and a reply in
// prose never stands in for a question.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

const quizContractError = "expected_answer must be one of the options"

// answerTrace is the answer stream as the stream handler keeps it: the text
// of each answer event, the ones a progress event retracted, and the text
// each progress event published.
type answerTrace struct {
	mu        sync.Mutex
	order     []string
	text      map[string]string
	done      []string
	retracted map[string]bool
	progress  []string
}

func newAnswerTrace(bus *event.EventBus) *answerTrace {
	trace := &answerTrace{text: map[string]string{}, retracted: map[string]bool{}}
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.AgentFinalAnswerData)
		if !ok {
			return nil
		}
		trace.mu.Lock()
		defer trace.mu.Unlock()
		if _, seen := trace.text[evt.ID]; !seen {
			trace.order = append(trace.order, evt.ID)
		}
		if data.Replace {
			trace.text[evt.ID] = data.Content
		} else {
			trace.text[evt.ID] += data.Content
		}
		if data.Done {
			trace.done = append(trace.done, evt.ID)
		}
		return nil
	})
	bus.On(event.EventAgentProgress, func(_ context.Context, evt event.Event) error {
		data, ok := evt.Data.(event.AgentProgressData)
		if !ok {
			return nil
		}
		trace.mu.Lock()
		defer trace.mu.Unlock()
		trace.retracted[evt.ID] = true
		if data.Content != "" {
			trace.progress = append(trace.progress, data.Content)
		}
		return nil
	})
	return trace
}

// answer is the text left in the answer area once what was retracted is gone.
func (a *answerTrace) answer() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var live strings.Builder
	for _, id := range a.order {
		if !a.retracted[id] {
			live.WriteString(a.text[id])
		}
	}
	return live.String()
}

// retracted is the text that left the answer area, in the order it did. A
// tutor's round is held while it is written (see holdsAnswer), so on a tutor's
// turn nothing streamed and nothing was retracted: what the round wrote went
// straight to progress.
func (a *answerTrace) retractedText() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var gone []string
	for _, id := range a.order {
		if a.retracted[id] && a.text[id] != "" {
			gone = append(gone, a.text[id])
		}
	}
	return gone
}

// progressText is what the turn published as its progress, in order: the
// words of a round that went on to other work, read before they reached the
// learner.
func (a *answerTrace) progressText() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.progress...)
}

// closed reports how many answer streams were closed with a Done marker.
func (a *answerTrace) closed() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.done)
}

// scriptTool registers a tool whose every call answers with result, and
// returns a counter of its calls.
func scriptTool(engine *AgentEngine, name string, result *types.ToolResult) *int {
	calls := 0
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(name, "", json.RawMessage(`{"type":"object"}`)),
		run: func(context.Context) *types.ToolResult {
			calls++
			return result
		},
	})
	return &calls
}

func toolCallOf(name, id string) types.LLMToolCall {
	return types.LLMToolCall{ID: id, Type: "function", Function: types.FunctionCall{Name: name, Arguments: `{}`}}
}

// modelRound is one model reply: its text, then the tool calls it asks for.
// With none, the reply is a plain answer.
func modelRound(text string, calls ...types.LLMToolCall) mockResponse {
	chunk := types.StreamResponse{Done: true, FinishReason: "stop"}
	if text != "" {
		chunk.ResponseType, chunk.Content = types.ResponseTypeAnswer, text
	}
	if len(calls) > 0 {
		chunk.FinishReason, chunk.ToolCalls = "tool_calls", calls
	}
	return mockResponse{chunks: []types.StreamResponse{chunk}}
}

// quizThatFailsOnce is a mastery_quiz whose first call is refused by the
// question contract and whose next one posts a question.
func quizThatFailsOnce(engine *AgentEngine) *int {
	attempts := 0
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryQuiz, "", json.RawMessage(`{"type":"object"}`)),
		run: func(context.Context) *types.ToolResult {
			attempts++
			if attempts == 1 {
				return &types.ToolResult{Success: false, Error: quizContractError}
			}
			return &types.ToolResult{Success: true, Output: "The question is on the learner's answer card."}
		},
	})
	return &attempts
}

// refusedQuiz is a mastery_quiz no call can post a question through.
func refusedQuiz(engine *AgentEngine) *int {
	return scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: false, Error: quizContractError})
}

// toolResultSentToModel reports whether the model was handed a tool result
// holding the given text.
func toolResultSentToModel(messages []chat.Message, text string) bool {
	for _, message := range messages {
		if message.Role == "tool" && strings.Contains(message.Content, text) {
			return true
		}
	}
	return false
}

// A question posted with nothing said beside it is still the turn's whole
// deliverable. Before, such a round went on to another model call, which had
// to be told by prompt to stop — and an empty stop there read as a stall.
func TestMasteryQuizEndsTheTurnWithNothingSaidBesideIt(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posted := scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Pose a question", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *posted)
	require.Len(t, model.calls, 1, "the turn ends on the round that posted the card")
	require.Empty(t, state.FinalAnswer, "the card is all the turn had to say")

	// One answer stream, closed, with nothing said over the card: the client
	// ends its turn, and the question card is what it shows.
	require.Equal(t, 1, trace.closed())
	require.Empty(t, trace.answer(), "no fallback is spoken over a delivered card")
	require.Len(t, state.RoundSteps, 1)
	require.Equal(t, agenttools.ToolMasteryQuiz, state.RoundSteps[0].ToolCalls[0].Name)
}

// A question posted beside other work ends the turn the same way. The text
// before a tool that is not a card was a preamble, which the stream dropped
// when that tool was called: it is not the answer, and it is kept as progress.
func TestMasteryQuizEndsTheTurnBesideOtherWork(t *testing.T) {
	const preamble = "Let me look at where you are."
	model := &mockChat{responses: []mockResponse{
		modelRound(preamble, toolCallOf(agenttools.ToolSearchKnowledge, "search-1"),
			toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	searched := scriptTool(engine, agenttools.ToolSearchKnowledge, &types.ToolResult{Success: true})
	posted := scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *searched)
	require.Equal(t, 1, *posted)
	require.Len(t, model.calls, 1, "the other call's result is nothing the model needs back")
	require.Empty(t, state.FinalAnswer)
	require.Empty(t, trace.retractedText(), "a held round streams nothing to retract")
	require.Equal(t, []string{preamble}, trace.progressText(), "the preamble reaches the learner as progress")
	require.Equal(t, preamble, state.RoundSteps[0].Progress, "and is kept as what it was")
	require.Equal(t, preamble, state.RoundSteps[0].Thought)
	require.Equal(t, 1, trace.closed())
	require.Empty(t, trace.answer())
}

// The shape that already ended a turn still does: text with only cards beside
// it is an answer, and the card renders under the text.
func TestMasteryQuizKeepsTheAnswerWrittenBeforeIt(t *testing.T) {
	const answer = "Time to check what you have learned."
	model := &mockChat{responses: []mockResponse{
		modelRound(answer, toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	scriptTool(engine, agenttools.ToolMasteryQuiz, &types.ToolResult{Success: true})
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, answer, state.FinalAnswer)
	require.Empty(t, trace.retractedText(), "the answer is not retracted")
	require.Empty(t, state.RoundSteps[0].Thought, "the text is the answer, not a step")
	require.Equal(t, 1, trace.closed())
	require.Equal(t, answer, trace.answer())
}

// A card that failed to post ends nothing: the model is shown the error and
// the round goes on, and the turn ends when the card does reach the learner.
func TestAFailedMasteryQuizDoesNotEndTheTurn(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-2")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	attempts := quizThatFailsOnce(engine)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 2, *attempts)
	require.Len(t, model.calls, 2)
	require.True(t, toolResultSentToModel(model.calls[1], quizContractError),
		"the model reads why its call was refused")
	require.Empty(t, state.FinalAnswer)
	require.Equal(t, 1, trace.closed(), "the failed round closes no answer stream")
	require.Empty(t, trace.answer())
}

// A quiz the turn selected and never delivered is not answered in prose: the
// round is sent back with that said, and the question the model then posts
// ends the turn. What it wrote first stays on the record as progress.
func TestAnUndeliveredQuizSendsAProseReplyBack(t *testing.T) {
	const prose = "I could not pose a question right now."
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
		modelRound(prose),
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-2")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	attempts := quizThatFailsOnce(engine)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 2, *attempts)
	require.Len(t, model.calls, 3)
	require.Empty(t, state.FinalAnswer, "the card, not the prose, is how the turn ends")

	// The instruction rides the next model call only, as runtime context.
	require.Empty(t, model.opts[1].RuntimeNotice)
	require.Contains(t, model.opts[2].RuntimeNotice, `"type":"quiz_undelivered"`)
	require.Contains(t, model.opts[2].RuntimeNotice, "retry mastery_quiz with corrected arguments")
	require.Contains(t, model.opts[2].RuntimeNotice, "this turn must fail rather than report successful completion")

	// What the model wrote is in its transcript as its own words, never as an
	// instruction, and is no longer the answer on the stream.
	said := false
	for _, message := range model.calls[2] {
		if message.Role == "assistant" && message.Content == prose {
			said = true
		}
		require.NotContains(t, message.Content, `"type":"quiz_undelivered"`,
			"the instruction is not written into the transcript")
	}
	require.True(t, said)
	require.Equal(t, []string{prose}, trace.progressText())
	require.Equal(t, prose, state.RoundSteps[1].Progress)
	require.Equal(t, 1, trace.closed())
	require.Empty(t, trace.answer())
}

// The round is sent back once. A quiz the path cannot take is refused for
// good, and the tutor's account of why is then the turn's answer.
func TestAnUndeliveredQuizIsSentBackOnlyOnce(t *testing.T) {
	const first = "I could not pose a question right now."
	const account = "This objective has no question to pose yet; confirm the route first."
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
		modelRound(first),
		modelRound(account),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	refused := refusedQuiz(engine)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, 1, *refused)
	require.Len(t, model.calls, 3)
	require.Empty(t, model.opts[1].RuntimeNotice)
	require.Contains(t, model.opts[2].RuntimeNotice, `"type":"quiz_undelivered"`)
	require.Equal(t, account, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, account, trace.answer(), "only the final account is left in the answer area")
	require.Equal(t, []string{first}, trace.progressText())
}

// With no round left to send back to, what the model wrote stands.
func TestAnUndeliveredQuizIsNotSentBackWithoutARoundLeft(t *testing.T) {
	const prose = "No question could be posed."
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
		modelRound(prose),
	}}
	engine := newTestEngine(t, model, withMaxIterations(2))
	engine.toolRegistry = agenttools.NewToolRegistry()
	refusedQuiz(engine)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)
	require.Empty(t, model.opts[1].RuntimeNotice)
	require.Equal(t, prose, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, prose, trace.answer())
}

// A turn that ran out of rounds without ever posting its question is summed
// up, and the sum-up is told what it may not claim: no question was delivered.
func TestARunOutOfRoundsWithItsQuizUndeliveredIsSummedUpHonestly(t *testing.T) {
	const sumUp = "I could not put a question on your card. Please try again."
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-1")),
		modelRound("", toolCallOf(agenttools.ToolMasteryQuiz, "quiz-2")),
		modelRound(sumUp),
	}}
	engine := newTestEngine(t, model, withMaxIterations(2))
	engine.toolRegistry = agenttools.NewToolRegistry()
	refusedQuiz(engine)
	trace := newAnswerTrace(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Quiz me", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 3, "two rounds, then the synthesis")
	notice := model.opts[2].RuntimeNotice
	require.Contains(t, notice, `"type":"final_synthesis"`)
	require.Contains(t, notice, `"type":"quiz_undelivered"`)
	require.Contains(t, notice, "Do not claim that a question was delivered, and do not pose one in prose")
	require.Equal(t, "none", model.opts[2].ToolChoice)
	require.Equal(t, sumUp, state.FinalAnswer)
	require.Equal(t, 1, trace.closed())
	require.Equal(t, sumUp, trace.answer())
}

// The guidance is the turn's own: a run that ran out of rounds without
// selecting a quiz is summed up as before.
func TestARunOutOfRoundsWithoutAQuizIsSummedUpAsBefore(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		modelRound("", toolCallOf(agenttools.ToolSearchKnowledge, "search-1")),
		modelRound("Here is what I found."),
	}}
	engine := newTestEngine(t, model, withMaxIterations(1))
	engine.toolRegistry = agenttools.NewToolRegistry()
	scriptTool(engine, agenttools.ToolSearchKnowledge, &types.ToolResult{Success: true})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "Look it up", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"final_synthesis"`)
	require.NotContains(t, model.opts[1].RuntimeNotice, `"type":"quiz_undelivered"`)
	require.Equal(t, "Here is what I found.", state.FinalAnswer)
}
