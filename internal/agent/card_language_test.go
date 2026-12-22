package agent

// The words a tutor writes beside its card. A turn that ended on the card
// cannot be sent back for them — the card is already the learner's — so they
// are read here instead. What the first replay after the fix showed on the
// turn that designs the route: a reply in Chinese, stating the answer, to a
// learner who writes English, with nothing to send it back for.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// designTutorEngine is the tutor's turn on a conversation that is on no route,
// whose problem's answer the route it designs will hold back, with the model's
// rounds scripted.
func designTutorEngine(t *testing.T, answer string, rounds ...mockResponse) (*mockChat, *AgentEngine, *answerTrace) {
	t.Helper()
	model := &mockChat{responses: rounds}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	scriptTool(engine, agenttools.ToolMasteryDesignPath, &types.ToolResult{Success: true})
	registerMasteryTestTool(t, engine, agenttools.ToolMasteryQuiz)
	engine.SetMasteryAnswerReader(func(context.Context) ([]string, error) { return []string{answer}, nil })
	return model, engine, newAnswerTrace(engine.eventBus)
}

const openingEggs = "I want to master solving problems like this one:\n\nHaman's father has an egg business…\n\n" +
	"I tried this one on my own, and here is my attempt:\n\n10 - 2 = 8, 8 + 7 = 15, 15 x 30 = 450.\n\n" +
	"My goal is to be able to solve problems like this correctly on my own."

// Beside the route's card, a reply in another language than the learner's is
// not the answer: the card is introduced in the learner's language, what was
// written stays on the record, and nothing of it reaches the answer area.
func TestAReplyBesideTheCardInAnotherLanguageIsNotTheAnswer(t *testing.T) {
	const said = "你的解题思路我看了：两步都在正确的位置——先算掉落后的盘数 $10-2=8$，再加补的 $8+7=15$ 盘。\n\n" +
		"真正的分歧点在一个关键细节上：**每盘装多少个鸡蛋**。题目本身没有明说，参考解答里给的是每盘 36 个" +
		"，而不是你假设的 30 个——按 36 个/盘算，$15 \\times 36 = 540$。\n\n我来为你设计一条练习路线。"
	model, engine, trace := designTutorEngine(t, "540 eggs",
		modelRound(said, toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", openingEggs, nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 1, "the card is posted: the round is not sent back to design it twice")
	line := mastery.RoutePresentedLine("en")
	require.Equal(t, line, state.FinalAnswer)
	require.Equal(t, line, trace.answer(), "shown once, in the learner's language")
	require.Empty(t, trace.retractedText(), "and the answer it stated is shown nowhere, not even as progress")
	require.Empty(t, state.RoundSteps[0].Thought, "nor kept where a reload would show it again")
}

// In the learner's own language, the words beside the card are the answer,
// less the sentences that state the answer the learner has yet to earn —
// given as a bare number or with its unit.
func TestAReplyBesideTheCardKeepsItsWordsButTheAnswer(t *testing.T) {
	const said = "Your first two steps are right: 10 − 2 = 8, then 8 + 7 = 15 trays.\n\n" +
		"The tray size is the catch: at 36 eggs a tray, that comes to 15 × 36 = 540.\n\n" +
		"I've designed a route for you from this problem."
	model, engine, trace := designTutorEngine(t, "540 eggs",
		modelRound(said, toolCallOf(agenttools.ToolMasteryDesignPath, "route-1")))

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", openingEggs, nil, nil)
	require.NoError(t, err)
	require.Len(t, model.calls, 1, "the words are the answer: the card is not designed twice")
	answer := "Your first two steps are right: 10 − 2 = 8, then 8 + 7 = 15 trays.\n\n" +
		"I've designed a route for you from this problem."
	require.Equal(t, answer, state.FinalAnswer)
	require.Equal(t, answer, trace.answer())
	require.NotContains(t, trace.answer(), "540")
}

// A posed question's card is introduced the same way, a reply that streamed
// being moved out of the answer area first; and words in the learner's own
// language beside a card are left as they are.
func TestACardIsIntroducedOnlyWhenTheWordsAreNotInTheLearnersLanguage(t *testing.T) {
	const said = "来看这一步：新情境里再算一次。"
	const leadIn = "Same step, in a new situation:"
	_, engine, trace, _ := openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "practice", NextObjective: "kp-1", LearnerLanguage: "en",
	}, modelRound(said, quizCall("quiz-1", "kp-1")))
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	line := mastery.QuestionPresentedLine("en")
	require.Equal(t, line, state.FinalAnswer)
	require.Equal(t, line, trace.answer())
	require.Equal(t, []string{said}, trace.progressText(), "what was written reaches the learner as progress")
	require.Equal(t, 1, countTotalToolCalls(state.RoundSteps), "the question was posed all the same")

	_, engine, trace, _ = openingTutorEngine(t, &types.MasteryTurnOpening{
		NextAction: "practice", NextObjective: "kp-1", LearnerLanguage: "en",
	}, modelRound(leadIn, quizCall("quiz-1", "kp-1")))
	state, err = engine.Execute(context.Background(), "sess-1", "msg-1", "continue", nil, nil)
	require.NoError(t, err)
	require.Equal(t, leadIn, state.FinalAnswer)
	require.Equal(t, leadIn, trace.answer())
	require.Empty(t, trace.retractedText())
}
