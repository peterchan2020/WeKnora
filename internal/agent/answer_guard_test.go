package agent

// The answer a learner has yet to earn. What 40 dialogues on real math
// problems showed: the answer in the tutor's first reply, in 30 of 40, before
// anything was taught — "所以今天比昨天少了 20 个", "The answer is 12 dollars" —
// written as the tutor introduced the route it was designing. A reply streams
// to the learner as it is written, so a round sent back for it has been read
// already: on a turn whose route holds an answer back, no text reaches the
// learner before it is read for it.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// shown is every text a turn showed the learner, answer and progress alike.
type shown struct {
	mu       sync.Mutex
	answer   strings.Builder
	progress []string
}

// recordShown reads the answer and progress events of the engine's bus.
func recordShown(engine *AgentEngine) *shown {
	seen := &shown{}
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.AgentFinalAnswerData); ok {
			seen.mu.Lock()
			defer seen.mu.Unlock()
			if data.Replace {
				seen.answer.Reset()
			}
			seen.answer.WriteString(data.Content)
		}
		return nil
	})
	engine.eventBus.On(event.EventAgentProgress, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.AgentProgressData); ok {
			seen.mu.Lock()
			defer seen.mu.Unlock()
			seen.progress = append(seen.progress, data.Content)
		}
		return nil
	})
	return seen
}

// text is all of it together.
func (s *shown) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSuffix(s.answer.String()+"\n"+strings.Join(s.progress, "\n"), "\n")
}

// heldTutorEngine is a tutor's turn on a route whose problem's answer the
// learner has yet to earn, with the model's rounds scripted.
func heldTutorEngine(t *testing.T, rounds ...mockResponse) (*mockChat, *AgentEngine, *shown) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:      "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		HiddenAnswers: []string{"18 cans"},
	})
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	return model, engine, recordShown(engine)
}

const (
	gaveAway  = "The total is 18 cans. That comes from multiplying first."
	withheld  = "Multiply first — 4 × 3 — then add the loose cans. What do you get?"
	stillSays = "Multiply first: 4 × 3 = 12, then add 6. The answer is 18 cans."
	onlySays  = "So the answer is 18 cans."
)

// A reply that states the answer is not shown: the round is sent back with
// that said, and the reply that comes back without it is the turn's answer.
func TestAReplyThatStatesTheAnswerIsSentBack(t *testing.T) {
	model, engine, seen := heldTutorEngine(t, modelRound(gaveAway), modelRound(withheld))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I added them all", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Contains(t, model.opts[1].RuntimeNotice, `"type":"answer_stated"`)
	require.Contains(t, model.opts[1].RuntimeNotice, "18 cans")
	require.Contains(t, model.opts[1].RuntimeNotice, "leave the last step and the result to the learner")

	require.Equal(t, withheld, state.FinalAnswer)
	require.Equal(t, withheld, seen.text(), "the answer reaches the learner once it is read")
	require.NotContains(t, seen.text(), "18 cans")
}

// The round is sent back once. A reply that still states the answer is shown
// without the sentences that say it, and one that said nothing else says the
// last step is the learner's.
func TestAReplyThatStillStatesTheAnswerIsShownWithoutIt(t *testing.T) {
	model, engine, seen := heldTutorEngine(t, modelRound(gaveAway), modelRound(stillSays))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I added them all", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 2)
	require.Equal(t, "Multiply first: 4 × 3 = 12, then add 6.", state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, seen.text())
	require.NotContains(t, seen.text(), "18 cans")

	model, engine, seen = heldTutorEngine(t, modelRound(gaveAway), modelRound(onlySays))
	state, err = engine.Execute(context.Background(), "sess-1", "msg-1", "I added them all", nil, nil)
	require.NoError(t, err)
	require.Equal(t, mastery.AnswerHeldLine("en"), state.FinalAnswer, "the answer is all it said")
	require.Equal(t, state.FinalAnswer, seen.text())
	require.NotContains(t, seen.text(), "18 cans")
}

// What the learner wrote themselves is theirs to have: a tutor may say back
// the answer they asked about.
func TestTheLearnersOwnAnswerIsTheirsToHave(t *testing.T) {
	const reply = "Yes — 18 cans is right. You multiplied first this time."
	model, engine, seen := heldTutorEngine(t, modelRound(reply))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1",
		"Is it 18 cans? I did 4 × 3 and added 6.", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "nothing is sent back")
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, reply, state.FinalAnswer)
	require.Equal(t, reply, seen.text())
}

// The turn that designs the route gives the answer away in the words it wrote
// before the call — the words that stand beside the route's card as the
// turn's answer. They are read against the route's answers once it is
// designed, and what states one is shown nowhere: the answer beside the card
// is what is left without it.
func TestTheTurnThatDesignsTheRouteReadsItsWordsAgainstItsAnswers(t *testing.T) {
	const before = "Looking at your work: the answer is 18 cans. Let me set up a route for this."
	model := &mockChat{responses: []mockResponse{
		modelRound(before, toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	scriptTool(engine, agenttools.ToolMasteryDesignPath, &types.ToolResult{Success: true})
	asked := 0
	engine.SetMasteryAnswerReader(func(context.Context) ([]string, error) {
		asked++
		return []string{"18 cans"}, nil
	})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I want to master this problem", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 1, "the route's card ends the turn")
	require.Equal(t, 1, asked, "the route's answers are read once the route is designed")
	require.Equal(t, "Let me set up a route for this.", state.FinalAnswer)
	require.Equal(t, state.FinalAnswer, seen.text())
	require.NotContains(t, seen.text(), "18 cans")
	require.Equal(t, []string{"18 cans"}, engine.hiddenAnswers)

	// A route that holds nothing back leaves the words beside its card as
	// the tutor wrote them.
	const clean = "Looking at your work: the rate comes before the total. Let me set up a route for this."
	model = &mockChat{responses: []mockResponse{
		modelRound(clean, toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")),
	}}
	engine = newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	scriptTool(engine, agenttools.ToolMasteryDesignPath, &types.ToolResult{Success: true})
	engine.SetMasteryAnswerReader(func(context.Context) ([]string, error) { return nil, nil })
	seen = recordShown(engine)
	state, err = engine.Execute(context.Background(), "sess-1", "msg-1", "I want to master this problem", nil, nil)
	require.NoError(t, err)
	require.Equal(t, clean, state.FinalAnswer)
	require.Equal(t, clean, seen.text())
	require.Empty(t, engine.hiddenAnswers)
	// A tutor's round is held whatever the route holds back: any round may pose
	// a question, and its key is known only once it has (see holdsAnswer).
	require.True(t, engine.holdsAnswer())
}

// A note of progress that states the answer is shown nowhere either, and is
// kept nowhere to be shown again on reload.
func TestProgressThatStatesTheAnswerIsNotShown(t *testing.T) {
	const before = "The answer is 18 cans. Let me read where the route stands."
	model := &mockChat{responses: []mockResponse{
		modelRound(before, toolCallOf("lookup", "call-1")),
		modelRound(withheld, toolCallOf("lookup", "call-2")),
		modelRound(withheld),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	scriptTool(engine, "lookup", &types.ToolResult{Success: true, Output: "standing"})
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:      "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		HiddenAnswers: []string{"18 cans"},
	})
	seen := recordShown(engine)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I added them all", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 3)
	require.Equal(t, withheld, state.FinalAnswer)
	require.Equal(t, withheld, seen.text(), "nothing of the first round reached the learner")
	require.Empty(t, state.RoundSteps[0].Thought, "and nothing of it is kept to be shown again")
}

// A route that cannot be read for its answers leaves the turn with the ones
// it opened with, and none other.
func TestARouteThatCannotBeReadHoldsNothingBack(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		modelRound("Let me set up a route.", toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	scriptTool(engine, agenttools.ToolMasteryDesignPath, &types.ToolResult{Success: true})
	engine.SetMasteryAnswerReader(func(context.Context) ([]string, error) {
		return nil, context.DeadlineExceeded
	})

	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "I want to master this problem", nil, nil)
	require.NoError(t, err)
	require.True(t, engine.answersRead)
	require.Empty(t, engine.hiddenAnswers)
	// A tutor's round is held whatever the route holds back: any round may pose
	// a question, and its key is known only once it has (see holdsAnswer).
	require.True(t, engine.holdsAnswer())
}

// Only a tutor's turn is read for it. Another agent's reply is its own; a
// tutor's is held whatever the route holds back — any round may pose a
// question — and, on a route with no answer to hold, reaches the learner as
// it was written.
func TestOnlyATutorsTurnIsReadForTheAnswer(t *testing.T) {
	model := &mockChat{responses: []mockResponse{modelRound(gaveAway)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	require.False(t, engine.holdsAnswer())

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "How many cans?", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1)
	require.Empty(t, model.opts[0].RuntimeNotice)
	require.Equal(t, gaveAway, state.FinalAnswer)

	model, engine, _ = announcingTutorEngine(t, modelRound(gaveAway))
	require.True(t, engine.holdsAnswer(), "a tutor's round is held, with or without an answer to hold back")
	state, err = engine.Execute(context.Background(), "sess-1", "msg-1", "How many cans?", nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1)
	require.Equal(t, gaveAway, state.FinalAnswer)
}
