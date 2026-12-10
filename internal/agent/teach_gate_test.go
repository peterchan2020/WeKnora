package agent

// A question is posed after its objective is taught. The reported turn posed a
// third question in a row, on an objective the learner had missed twice, in a
// reply that said nothing else, right after the learner asked to be taught.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// quizCall is a mastery_quiz call on an objective.
func quizCall(id, objective string) types.LLMToolCall {
	args, _ := json.Marshal(map[string]any{
		"knowledge_point_id": objective, "question": "Which reading is right?", "expected_answer": "x",
	})
	return types.LLMToolCall{ID: id, Type: "function",
		Function: types.FunctionCall{Name: agenttools.ToolMasteryQuiz, Arguments: string(args)}}
}

// registerQuizCounter offers mastery_quiz as a call that counts the questions
// it poses.
func registerQuizCounter(engine *AgentEngine) *int {
	posed := 0
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryQuiz, "", json.RawMessage(`{"type":"object"}`)),
		run:      func(context.Context) *types.ToolResult { posed++; return &types.ToolResult{Success: true} },
	})
	return &posed
}

// runQuizCall runs one call in a round whose reply teaches or does not, and
// returns how it came out.
func runQuizCall(engine *AgentEngine, call types.LLMToolCall, teaches bool) types.ToolCall {
	engine.beginRound(types.AgentStep{}, []types.LLMToolCall{call}, teaches)
	defer engine.endRound()
	return engine.runToolCall(context.Background(), call, 0, 0, 0, "sess-1", "msg-1")
}

// quizRound is a reply that only poses a question, and says nothing.
func quizRound(objective string) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls:    []types.LLMToolCall{quizCall("call-"+objective, objective)},
		Done:         true, FinishReason: "tool_calls",
	}}}
}

// textRound is a reply that ends the turn on text.
func textRound(content string, calls ...types.LLMToolCall) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer, Content: content, ToolCalls: calls,
		Done: true, FinishReason: "stop",
	}}}
}

// lesson is enough of an explanation to stand as teaching.
var lesson = strings.Repeat("术语表要一词一译，全书沿用，首次出现才附英文。", 6)

// The call is put back, once a turn, while the reply teaches nothing; the
// objective that waits for nothing, a re-shown card and a reply that teaches
// all go through.
func TestQuizWaitsForTeaching(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		TeachFirst: map[string]string{"kp-glossary": mastery.TeachMissed},
	})

	held := runQuizCall(engine, quizCall("call-1", "kp-glossary"), false)
	require.True(t, agenttools.IsTeachFirstRefusal(held.Result))
	require.Contains(t, held.Result.Error, mastery.TeachMissed)
	require.Contains(t, held.Result.Error, "NOT posed")
	require.Zero(t, *posed, "the question never reached the card")

	// Another objective waits for nothing.
	done := runQuizCall(engine, quizCall("call-2", "kp-foreword"), false)
	require.True(t, done.Result.Success)
	require.Equal(t, 1, *posed)

	// The same objective, the lesson written in the same reply.
	taught := runQuizCall(engine, quizCall("call-3", "kp-glossary"), true)
	require.True(t, taught.Result.Success)
	require.Equal(t, 2, *posed)
}

// A tutor that will not teach is let to quiz on the second ask: a bare
// question serves a learner better than a turn left with nothing.
func TestQuizWaitsForTeachingOnceATurn(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		TeachFirst: map[string]string{"kp-glossary": mastery.TeachUntouched},
	})

	held := runQuizCall(engine, quizCall("call-1", "kp-glossary"), false)
	require.True(t, agenttools.IsTeachFirstRefusal(held.Result))
	require.Contains(t, held.Result.Error, mastery.TeachUntouched)
	let := runQuizCall(engine, quizCall("call-2", "kp-glossary"), false)
	require.True(t, let.Result.Success)
	require.Equal(t, 1, *posed)
}

// Showing the open card again poses nothing new, and a call that is none of
// these is never held.
func TestQuizHeldBackForNothingElse(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	waiting := map[string]any{"knowledge_point_id": "kp-glossary"}

	// No mastery turn at all: nothing to wait for.
	require.Nil(t, engine.quizTeachRefusal(agenttools.ToolMasteryQuiz, waiting))
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		TeachFirst: map[string]string{"kp-glossary": mastery.TeachMissed},
	})
	// A blank objective id waits for nothing, and another tool is no question.
	require.Nil(t, engine.quizTeachRefusal(agenttools.ToolMasteryQuiz, map[string]any{}))
	require.Nil(t, engine.quizTeachRefusal("mastery_assess", waiting))

	resume := quizCall("call-1", "kp-glossary")
	resume.Function.Arguments = `{"pending_action":"resume","resume_question_id":"q-1"}`
	shown := runQuizCall(engine, resume, false)
	require.True(t, shown.Result.Success, "a re-shown card is not a new question")
	require.Equal(t, 1, *posed)
}

// Only a reply that will stand as the answer teaches: text beside cards alone.
func TestReplyTeaches(t *testing.T) {
	quiz := quizCall("call-1", "kp-glossary")
	search := types.LLMToolCall{ID: "call-2", Function: types.FunctionCall{Name: "search_knowledge"}}

	require.False(t, replyTeaches(&types.ChatResponse{Content: lesson}), "a reply with no card ends on its text anyway")
	require.True(t, replyTeaches(&types.ChatResponse{Content: lesson, ToolCalls: []types.LLMToolCall{quiz}}))
	require.True(t, replyTeaches(&types.ChatResponse{
		Content: "<think>which gap to teach?</think>" + lesson, ToolCalls: []types.LLMToolCall{quiz},
	}), "deliberation is not what the learner reads")
	require.False(t, replyTeaches(&types.ChatResponse{Content: "好，来看下一题：", ToolCalls: []types.LLMToolCall{quiz}}))
	// Text sent with a working tool is a preamble the stream retracts: the
	// learner would get the card and none of it.
	require.False(t, replyTeaches(&types.ChatResponse{
		Content: lesson, ToolCalls: []types.LLMToolCall{search, quiz},
	}))
}

// A held call selected no question: the tutor owes no card and may end its
// turn with the explanation alone.
func TestHeldBackQuizSelectedNothing(t *testing.T) {
	held := types.ToolCall{Name: agenttools.ToolMasteryQuiz, Result: &types.ToolResult{
		Success: false, Error: "held",
		Data: map[string]any{agenttools.TeachFirstKey: map[string]any{"reason": mastery.TeachMissed}},
	}}
	guards := &loopGuards{}
	guards.noteMasteryDelivery([]types.ToolCall{held})
	require.False(t, guards.quizUndelivered())

	// A question the tutor did select, and the path refused, is still owed.
	failed := types.ToolCall{Name: agenttools.ToolMasteryQuiz,
		Result: &types.ToolResult{Success: false, Error: "mastery_quiz needs knowledge_point_id"}}
	guards.noteMasteryDelivery([]types.ToolCall{held, failed})
	require.True(t, guards.quizUndelivered())
}

// The reported turn, as the engine now runs it: a question over nothing
// anyone explained is put back, and the one after the lesson stands with it.
func TestExecuteTeachesBeforeItQuizzes(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		quizRound("kp-glossary"),
		textRound(lesson, quizCall("call-2", "kp-glossary")),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:   mastery.SnapshotHeader + `{"path_id":"path-1"}`,
		TeachFirst: map[string]string{"kp-glossary": mastery.TeachMissed},
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "你给我从第一章讲一讲吧", emptyMessages())
	require.NoError(t, err)
	require.Equal(t, 1, *posed, "the bare question was held back, the one after the lesson posed")
	require.Equal(t, lesson, state.FinalAnswer, "the lesson is the answer, the card under it")
	require.Len(t, model.calls, 2)
	told := false
	for _, message := range model.calls[1] {
		if message.Role == "tool" && strings.Contains(message.Content, mastery.TeachMissed) {
			told = true
		}
	}
	require.True(t, told, "the tutor reads why its question came back")

	// On the turn's record: the held call failed, the posed one did not.
	held, posted := 0, 0
	for _, step := range state.RoundSteps {
		for _, call := range step.ToolCalls {
			if agenttools.IsTeachFirstRefusal(call.Result) {
				held++
			} else if agenttools.IsMasteryQuizTool(call.Name) {
				posted++
			}
		}
	}
	require.Equal(t, 1, held)
	require.Equal(t, 1, posted)
}

// The tutor may take the refusal as leave to teach and stop: no card is owed,
// and the turn is not sent back for one.
func TestExecuteEndsOnTeachingAlone(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		quizRound("kp-glossary"),
		textRound(lesson),
	}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	posed := registerQuizCounter(engine)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:   mastery.SnapshotHeader + `{"path_id":"path-1"}`,
		TeachFirst: map[string]string{"kp-glossary": mastery.TeachMissed},
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "讲一讲", emptyMessages())
	require.NoError(t, err)
	require.Zero(t, *posed)
	require.Equal(t, lesson, state.FinalAnswer)
	require.Len(t, model.calls, 2, "not sent back to deliver a question it no longer owes")
}
