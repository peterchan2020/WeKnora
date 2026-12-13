package agent

// A question is posed after its objective is taught, not before.
//
// The tutor's prompt asks for that; a model that follows its snapshot over its
// learner does not. "Objective is below its mastery gate; keep working it" is
// read as "ask again", and a learner who said "teach me this chapter" got the
// third question in a row on an objective nobody had explained to them, in a
// reply that said nothing else. So the turn holds the call back: the objective
// is one the path says has to be taught first, and the reply it comes in
// teaches nothing. The tutor is told by the refusal and asked again.

import (
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// quizTeachRefusal is the result of a mastery_quiz call the turn puts back
// when the objective it asks about has to be taught first and the reply it
// comes in teaches nothing. nil when the call goes on: not a question, an
// objective that waits for nothing, a reply that teaches, no round open, or
// one this turn has already put back — a tutor that will not teach is let to
// quiz, a bare question serving a learner better than a turn left with
// nothing.
func (e *AgentEngine) quizTeachRefusal(name string, args map[string]any) *types.ToolResult {
	if !agenttools.IsMasteryQuizTool(name) || e.masteryTurn == nil || len(e.masteryTurn.TeachFirst) == 0 {
		return nil
	}
	// Showing the open card again poses nothing new.
	if action, _ := args["pending_action"].(string); strings.EqualFold(action, "resume") {
		return nil
	}
	objective, _ := args["knowledge_point_id"].(string)
	objective = strings.TrimSpace(objective)
	reason, waiting := e.masteryTurn.TeachFirst[objective]
	if !waiting {
		return nil
	}
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	if e.progress.round == nil || e.progress.round.teaches || e.progress.quizTeachRefused {
		return nil
	}
	e.progress.quizTeachRefused = true
	refusal := mastery.TeachFirstRefusal(reason)
	return &types.ToolResult{
		Success: false,
		Error:   refusal,
		Output:  refusal,
		Data: map[string]any{agenttools.TeachFirstKey: map[string]any{
			"knowledge_point_id": objective, "reason": reason,
		}},
	}
}

// letQuestionThrough has the gate hold no question back for the rest of the
// turn. The objective was taught in it: a lesson sent back for the question
// that follows it stays on the record, as the tutor's progress, and a gate
// that then put that question back — it exists for a question asked over no
// explanation — would only cost the tutor a round to be told what it knows.
func (e *AgentEngine) letQuestionThrough() {
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	e.progress.quizTeachRefused = true
}

// replyTeaches reports whether the reply a round executes will reach the
// learner with an explanation standing as its answer: its text is teaching,
// and every tool it calls is a card, so the turn ends on that text with the
// cards under it. A reply that calls anything else is a working round — its
// text is a preamble the stream retracts — whatever it says.
func replyTeaches(response *types.ChatResponse) bool {
	if len(response.ToolCalls) == 0 {
		return false
	}
	for _, call := range response.ToolCalls {
		if !agenttools.IsTerminalCardTool(call.Function.Name) {
			return false
		}
	}
	return mastery.Teaches(agenttools.StripThinkBlocks(response.Content))
}
