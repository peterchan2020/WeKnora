package handler

// What a learner may read again of a tutor's turn. The record of a turn keeps
// the model's reasoning, and the words it wrote before a call, so that the
// next turn replays it from them (see service.LoadAgentHistory); neither is
// the learner's to read. Live, a tutor's reasoning reaches nobody and its
// words arrive read against the key of the question they pose (see
// agent.learnerStream); a turn recorded before that was so keeps both as they
// streamed, and the dialogues showed the answer in both. So a tutor's turn is
// handed to the client as a copy: its reasoning left out, and the words
// before the call that posed a question left out with it. What is stored is
// untouched — the copy is made on the messages as they were loaded, and
// nothing is written back.

import (
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

// isTutorTurn reports an assistant message that was the tutor's: made by the
// built-in tutor, or one that worked on a mastery path — a turn on a path
// opens on its status, and a route is designed and a question posed by the
// tutor's tools. A custom agent with the tutor's tools is known by its work.
func isTutorTurn(message *types.Message) bool {
	if message == nil || message.Role != "assistant" {
		return false
	}
	if message.AgentID == types.BuiltinMasteryTutorID {
		return true
	}
	for _, step := range message.AgentSteps {
		if step.Opening != nil {
			return true
		}
		for _, call := range step.ToolCalls {
			if tools.IsMasteryTool(call.Name) || tools.IsMasteryQuizTool(call.Name) {
				return true
			}
		}
	}
	return false
}

// posesQuestion reports a step whose calls posed a mastery question. The
// words the model wrote before such a call are kept on the step as its
// thought, and are the ones that may state the question's key.
func posesQuestion(step types.AgentStep) bool {
	for _, call := range step.ToolCalls {
		if tools.IsMasteryQuizTool(call.Name) {
			return true
		}
	}
	return false
}

// projectLearnerSteps is a tutor turn's steps as the learner may read them.
func projectLearnerSteps(steps types.AgentSteps) types.AgentSteps {
	if len(steps) == 0 {
		return steps
	}
	out := make(types.AgentSteps, len(steps))
	for i, step := range steps {
		out[i] = step
		out[i].ReasoningContent = ""
		if posesQuestion(step) {
			out[i].Thought = ""
		}
		if len(step.ToolCalls) == 0 {
			continue
		}
		calls := make([]types.ToolCall, len(step.ToolCalls))
		for j, call := range step.ToolCalls {
			calls[j] = call
			if call.Name != tools.ToolThinking {
				continue
			}
			// What the thinking tool was asked and what it recorded of the
			// thought are the model's reasoning (see agent.shownToolData).
			calls[j].Args = withoutKey(call.Args, "thought")
			if call.Result != nil && call.Result.Data != nil {
				result := *call.Result
				result.Data = withoutKey(call.Result.Data, "thought")
				calls[j].Result = &result
			}
		}
		out[i].ToolCalls = calls
	}
	return out
}

// withoutKey is data without one key, copied; nil and empty stay as they are.
func withoutKey(data map[string]any, key string) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for name, value := range data {
		if name != key {
			out[name] = value
		}
	}
	return out
}

// projectLearnerMessages is the loaded messages with every tutor's turn
// projected for the learner, the rest as they are.
func projectLearnerMessages(messages []*types.Message) {
	for _, message := range messages {
		if isTutorTurn(message) {
			message.AgentSteps = projectLearnerSteps(message.AgentSteps)
		}
	}
}
