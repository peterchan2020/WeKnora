package agent

// The tutor answers in the language the learner writes in. Its prompt is
// silent on that, and the language the engine hands every agent is the
// interface's: a learner who wrote in English on a Chinese interface was
// answered, taught and quizzed in Chinese for whole dialogues. The route
// records the learner's language off their goal (see mastery.RouteLanguage),
// and the turn holds to it: a reply in the other language is sent back to be
// rewritten, a question written in it is put back rather than posed.

import (
	"context"
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// settleCardLanguage ends on the learner's own language a turn that cannot be
// sent back for it: one that already put its card in front of them and wrote
// its answer beside it (besideCard). A round sent back would design the route
// twice, or pose the question twice, so what the tutor wrote in another
// language than the learner's is not shown as the answer — the card is
// introduced in the learner's language instead, and what was written stays on
// the record as the tutor's progress. calls are the round's: the card the turn
// posted says which line it is.
func (e *AgentEngine) settleCardLanguage(
	ctx context.Context, verdict *responseVerdict, response *types.ChatResponse,
	state *types.AgentState, sessionID string, besideCard bool, calls []types.ToolCall,
) {
	if !besideCard || strings.TrimSpace(verdict.finalAnswer) == "" || e.answerLanguageNotice(response) == "" {
		return
	}
	line := ""
	for _, call := range calls {
		if call.Result == nil || !call.Result.Success {
			continue
		}
		switch {
		case call.Name == agenttools.ToolMasteryDesignPath:
			line = mastery.RoutePresentedLine(e.learnerLanguage())
		case agenttools.IsMasteryQuizTool(call.Name):
			line = mastery.QuestionPresentedLine(e.learnerLanguage())
		}
		if line != "" {
			break
		}
	}
	if line == "" {
		return
	}
	logger.Warnf(ctx, "[Agent] the reply beside the card is written in another language than the learner's; "+
		"the card is introduced in theirs instead")
	if e.eventBus != nil && verdict.answerID != "" {
		said := *response
		said.Content, said.AnswerEventID = verdict.finalAnswer, verdict.answerID
		e.publishProgress(ctx, state, &said, &verdict.step, sessionID)
		verdict.answerID = generateEventID("answer")
		_ = e.eventBus.Emit(ctx, event.Event{
			ID: verdict.answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
			Data: event.AgentFinalAnswerData{Content: line},
		})
		// That was the answer reaching the learner, whole: one held while it was
		// written is not emitted a second time (see releaseHeldAnswer).
		verdict.held = false
	}
	verdict.finalAnswer = line
	// The words are the record of a step now; the answer is the turn's.
	verdict.step.Thought = ""
}

// learnerLanguage is the language the learner writes in, "zh" or "en": read
// off what they wrote this turn, else off the route's record of their goal.
// "" when neither says — a run that poses no questions, or a message too
// short to tell.
func (e *AgentEngine) learnerLanguage() string {
	if !e.masteryTutor() {
		return ""
	}
	if written := mastery.WrittenIn(e.turnQuery()); written != "" {
		return written
	}
	if e.masteryTurn != nil {
		return e.masteryTurn.LearnerLanguage
	}
	return ""
}

// answerLanguageNotice is what a finishing round is sent back with when its
// reply is written in the other language than the learner's, "" when the
// reply may stand: it is in their language, or there is too little writing
// in either to tell.
func (e *AgentEngine) answerLanguageNotice(response *types.ChatResponse) string {
	learner := e.learnerLanguage()
	if learner == "" {
		return ""
	}
	said := agenttools.StripThinkBlocks(response.Content)
	written := mastery.WrittenIn(said)
	if written == "" || mastery.InLanguage(said, learner) {
		return ""
	}
	return mastery.ReplyLanguageNotice(written, learner)
}

// quizLanguageRefusal is the result of a mastery_quiz call the turn puts back
// when its question is written in the other language than the learner's.
// nil when the call goes on: not a question, a language nothing says, a
// question in the learner's, the open card shown again, or one this turn has
// already put back — a tutor that will not write in it is let to quiz, a
// question serving a learner better than a turn left with nothing.
func (e *AgentEngine) quizLanguageRefusal(name string, args map[string]any) *types.ToolResult {
	if !agenttools.IsMasteryQuizTool(name) {
		return nil
	}
	// Showing the open card again poses nothing new.
	if action, _ := args["pending_action"].(string); strings.EqualFold(action, "resume") {
		return nil
	}
	learner := e.learnerLanguage()
	if learner == "" {
		return nil
	}
	question, _ := args["question"].(string)
	said := question + "\n" + optionText(args["options"])
	written := mastery.WrittenIn(said)
	if written == "" || mastery.InLanguage(said, learner) {
		return nil
	}
	e.progress.mu.Lock()
	defer e.progress.mu.Unlock()
	if e.progress.quizLanguageRefused {
		return nil
	}
	e.progress.quizLanguageRefused = true
	refusal := mastery.QuizLanguageRefusal(written, learner)
	return &types.ToolResult{Success: false, Error: refusal, Output: refusal}
}

// optionText is what a question's options say: each is an object with a body,
// or a string of its own.
func optionText(options any) string {
	list, _ := options.([]any)
	parts := make([]string, 0, len(list))
	for _, option := range list {
		switch typed := option.(type) {
		case string:
			parts = append(parts, typed)
		case map[string]any:
			if body, _ := typed["body"].(string); body != "" {
				parts = append(parts, body)
			}
		}
	}
	return strings.Join(parts, "\n")
}
