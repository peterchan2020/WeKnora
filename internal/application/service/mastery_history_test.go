package service

// What a later tutor turn reads back of the questions earlier turns posed: the
// path record's copy of the question, onto the call as history replays it.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// poseRecord registers a question on a path as posing it does, key included.
func poseRecord(t *testing.T, service interfaces.MasteryService, pathID string,
	question *mastery.PendingQuestion,
) {
	t.Helper()
	require.NoError(t, service.Mutate(context.Background(), 7, pathID, func(tx interfaces.MasteryPathTx) error {
		_, _, err := mastery.RegisterQuestion(tx, question,
			mastery.RegisterParams{SessionID: "s1", TurnID: "t1"})
		return err
	}))
}

func storedQuestion(id, prompt, answer string) *mastery.PendingQuestion {
	return &mastery.PendingQuestion{
		QuestionID: id, KnowledgePointID: "kp-1", ModuleID: "m1",
		Prompt: prompt, QuestionType: "short", ExpectedAnswer: answer,
		Options: []*mastery.PendingOption{}, Explanation: "Two and two make four.",
	}
}

// A learner's questions are read back across their paths, and only theirs.
func TestStoredQuestionsReadsAcrossTheLearnersPaths(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	mine := f.create(ctx, "learner", "Fractions", "Add fractions")
	alsoMine := f.create(ctx, "learner", "Vectors", "Add vectors")
	theirs := f.create(ctx, "someone-else", "Their path", "Something else")
	for _, path := range []*types.MasteryPath{mine, alsoMine, theirs} {
		f.outline(ctx, path.ID)
	}
	poseRecord(t, f.service, mine.ID, storedQuestion("q-sum", "What is 2 + 2?", "4"))
	poseRecord(t, f.service, alsoMine.ID, storedQuestion("q-mul", "What is 2 × 2?", "4"))
	poseRecord(t, f.service, theirs.ID, storedQuestion("q-theirs", "Whose is this?", "mine"))

	got, err := f.service.StoredQuestions(ctx, 7, "learner", []string{"q-sum", "q-mul", "q-theirs", "q-missing"})
	require.NoError(t, err)
	require.Len(t, got, 2, "one is someone else's, one was never posed")
	assert.Equal(t, "What is 2 + 2?", got["q-sum"].Prompt)
	assert.Equal(t, "4", got["q-sum"].ExpectedAnswer, "the key is what a later turn reads back")
	assert.Equal(t, "What is 2 × 2?", got["q-mul"].Prompt)
}

// An id that names a question on two of the learner's paths is left out rather
// than guessed at.
func TestStoredQuestionsLeavesAnIdOfTwoPathsOut(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	first := f.create(ctx, "learner", "Fractions", "Add fractions")
	second := f.create(ctx, "learner", "Vectors", "Add vectors")
	f.outline(ctx, first.ID)
	f.outline(ctx, second.ID)
	poseRecord(t, f.service, first.ID, storedQuestion("q-1", "What is 2 + 2?", "4"))
	poseRecord(t, f.service, second.ID, storedQuestion("q-1", "What is 2 × 2?", "4"))

	got, err := f.service.StoredQuestions(ctx, 7, "learner", []string{"q-1"})
	require.NoError(t, err)
	assert.Empty(t, got)
}

// keyedQuestions is the mastery service as restoreMasteryKeys reads it.
type keyedQuestions struct {
	interfaces.MasteryService
	questions map[string]*mastery.PendingQuestion
	asked     []string
	err       error
}

func (k *keyedQuestions) StoredQuestions(_ context.Context, _ uint64, _ string, ids []string,
) (map[string]*mastery.PendingQuestion, error) {
	k.asked = ids
	return k.questions, k.err
}

// quizPair is a mastery_quiz call as history replays it: the arguments a
// learner may see, then the card the question traveled on.
func quizPair(callID, args, card string) []chat.Message {
	return []chat.Message{
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID: callID, Type: "function",
			Function: chat.FunctionCall{Name: agenttools.ToolMasteryQuiz, Arguments: args},
		}}},
		{Role: "tool", ToolCallID: callID, Name: agenttools.ToolMasteryQuiz, Content: card},
	}
}

func quizArgs(t *testing.T, history []chat.Message, callID string) map[string]any {
	t.Helper()
	for _, msg := range history {
		for _, call := range msg.ToolCalls {
			if call.ID == callID {
				args := map[string]any{}
				require.NoError(t, json.Unmarshal([]byte(call.Function.Arguments), &args))
				return args
			}
		}
	}
	t.Fatalf("call %s is not in history", callID)
	return nil
}

// The capital question as a tutor posed it, and as the path holds it: the
// engine shuffles the choices, so the key is a letter of the shuffled order.
const (
	capitalsAsked = `{"difficulty":"easy","knowledge_point_id":"kp-1","options":` +
		`[{"label":"A","body":"Paris"},{"label":"B","body":"London"}],` +
		`"question":"The capital of France?","question_type":"choice"}`
	capitalsCard = `{"question_id":"q-cap","prompt":"The capital of France?",` +
		`"options":[{"label":"A","body":"London"},{"label":"B","body":"Paris"}]}`
)

func capitalsRecord() *mastery.PendingQuestion {
	return &mastery.PendingQuestion{
		QuestionID: "q-cap", KnowledgePointID: "kp-1", Prompt: "The capital of France?",
		QuestionType: "choice", ExpectedAnswer: "B",
		Options:     []*mastery.PendingOption{{Label: "A", Body: "London"}, {Label: "B", Body: "Paris"}},
		Explanation: "Paris has been France's capital for centuries.",
	}
}

// restore is the session service reading the keys of history's questions back
// through the mastery service it is given, for the learner of the fixture.
func restore(t *testing.T, history []chat.Message, service interfaces.MasteryService) {
	t.Helper()
	(&sessionService{masteryService: service}).restoreMasteryKeys(
		context.Background(), history, 7, "learner")
}

// A posed question comes back to the tutor whole: the key goes onto the call
// that posed it, as the path holds the question, and onto no other call.
func TestRestoreMasteryKeysHandsTheTutorBackThePosedQuestion(t *testing.T) {
	sum := &mastery.PendingQuestion{
		QuestionID: "q-sum", Prompt: "What is 2 + 2?", QuestionType: "short",
		ExpectedAnswer: "4", Explanation: "Two and two make four.",
	}
	service := &keyedQuestions{questions: map[string]*mastery.PendingQuestion{
		"q-cap": capitalsRecord(), "q-sum": sum,
	}}

	// A short-answer question: its key and explanation, and nothing else.
	asked := `{"knowledge_point_id":"kp-1","question":"What is 2 + 2?","question_type":"short"}`
	history := quizPair("call-sum", asked, `{"question_id":"q-sum","prompt":"What is 2 + 2?"}`)
	restore(t, history, service)
	assert.Equal(t, map[string]any{
		"knowledge_point_id": "kp-1", "question": "What is 2 + 2?", "question_type": "short",
		"expected_answer": "4", "explanation": "Two and two make four.",
	}, quizArgs(t, history, "call-sum"))
	assert.Equal(t, []string{"q-sum"}, service.asked)
	assert.Equal(t, `{"question_id":"q-sum","prompt":"What is 2 + 2?"}`, history[1].Content,
		"the card is read, not rewritten")

	// A choice question: the choices in the order the learner saw them, since
	// the key is a letter of that order.
	history = quizPair("call-cap", capitalsAsked, capitalsCard)
	restore(t, history, service)
	capitals := quizArgs(t, history, "call-cap")
	shown, err := json.Marshal(capitals["options"])
	require.NoError(t, err)
	require.JSONEq(t, `[{"label":"A","body":"London"},{"label":"B","body":"Paris"}]`,
		string(shown), "as the path holds them")
	assert.Equal(t, "B", capitals["expected_answer"])
	assert.Equal(t, "Paris has been France's capital for centuries.", capitals["explanation"])
}

// Not every call above a question's card posed that question, and a key that
// cannot be found is not invented.
func TestRestoreMasteryKeysStaysOffCallsThatPosedNothing(t *testing.T) {
	service := &keyedQuestions{questions: map[string]*mastery.PendingQuestion{"q-cap": capitalsRecord()}}

	// A resume carries no question; the card is the open question's.
	resume := `{"pending_action":"resume","resume_question_id":"q-cap"}`
	history := quizPair("call-resume", resume, capitalsCard)
	restore(t, history, service)
	assert.Equal(t, resume, history[0].ToolCalls[0].Function.Arguments)

	// A call made while this question was open re-presented its card and
	// registered nothing: its own question is no record's.
	reposed := `{"knowledge_point_id":"kp-1","question":"The capital of Germany?","question_type":"short"}`
	history = quizPair("call-other", reposed, capitalsCard)
	restore(t, history, service)
	assert.Equal(t, reposed, history[0].ToolCalls[0].Function.Arguments)

	// The record is gone, or cannot be read.
	gone := `{"knowledge_point_id":"kp-1","question":"The capital of France?"}`
	history = quizPair("call-gone", gone, `{"question_id":"q-gone"}`)
	restore(t, history, service)
	assert.Equal(t, gone, history[0].ToolCalls[0].Function.Arguments)

	history = quizPair("call-cap", capitalsAsked, capitalsCard)
	restore(t, history, &keyedQuestions{err: errors.New("no database")})
	assert.Equal(t, capitalsAsked, history[0].ToolCalls[0].Function.Arguments)

	// A failed call has no card to read an id from.
	history = []chat.Message{
		{Role: "assistant", ToolCalls: []chat.ToolCall{{
			ID: "call-failed", Type: "function",
			Function: chat.FunctionCall{Name: agenttools.ToolMasteryQuiz, Arguments: `{"_raw_redacted":true}`},
		}}},
		{Role: "tool", ToolCallID: "call-failed", Name: agenttools.ToolMasteryQuiz,
			Content: `mastery_quiz needs knowledge_point_id, question, and expected_answer.`},
	}
	service.asked = nil
	restore(t, history, service)
	assert.Equal(t, `{"_raw_redacted":true}`, history[0].ToolCalls[0].Function.Arguments)
	assert.Empty(t, service.asked, "nothing was posed, nothing was looked up")
}

// With no learner to read the paths of, or no mastery service to read them
// through, history is left as it was.
func TestRestoreMasteryKeysNeedsALearnerAndAService(t *testing.T) {
	history := quizPair("call-cap", capitalsAsked, capitalsCard)
	(&sessionService{}).restoreMasteryKeys(context.Background(), history, 7, "learner")
	(&sessionService{masteryService: &keyedQuestions{questions: map[string]*mastery.PendingQuestion{
		"q-cap": capitalsRecord(),
	}}}).restoreMasteryKeys(context.Background(), history, 7, "")
	assert.Equal(t, capitalsAsked, history[0].ToolCalls[0].Function.Arguments)
}

// End to end over stored history: the card a turn's question traveled on is
// replayed for the model, and from its id the question's key is read back.
func TestHistoryHandsTheTutorBackThePosedQuestionsKey(t *testing.T) {
	rows := storedTurns(1)
	card := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(capitalsCard), &card))
	rows[1].AgentSteps = types.AgentSteps{{
		Thought: "A warm-up first.",
		ToolCalls: []types.ToolCall{{
			ID:   "call-cap",
			Name: agenttools.ToolMasteryQuiz,
			Args: map[string]any{"knowledge_point_id": "kp-1", "question": "The capital of France?"},
			Result: &types.ToolResult{Success: true,
				Output: "Tool completed (mastery_question; payload omitted from history)",
				Data:   map[string]any{mastery.QuestionCardKey: card}},
		}},
	}}
	history, _, err := LoadAgentHistory(
		context.Background(), &historyRepo{rows: rows}, "s1", unlimitedBudget, false)
	require.NoError(t, err)
	restore(t, history, &keyedQuestions{questions: map[string]*mastery.PendingQuestion{
		"q-cap": capitalsRecord(),
	}})

	capitals := quizArgs(t, history, "call-cap")
	assert.Equal(t, "B", capitals["expected_answer"])
	assert.Equal(t, "Paris has been France's capital for centuries.", capitals["explanation"])
}
