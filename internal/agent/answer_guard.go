package agent

// The answer a learner has yet to earn (see mastery.AnswerStated). A route cut
// from a problem knows the problem's answer, and the tutor is to leave the
// solving to the learner; what the dialogues showed was the answer in the
// tutor's first reply, in 30 of 40, before anything was taught. A tutor's text
// reaches the learner as it is written, and a round sent back only moves what
// it wrote out of the answer and into its progress, where it is read all the
// same. So on a turn whose route holds an answer back, no text of the turn
// reaches the learner before it is read for it: the round's text is held while
// it is written, a final reply that states the answer is sent back to be
// written again, and one that still does — or a note of progress that does —
// is shown without the sentences that state it.

import (
	"context"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// SetMasteryAnswerReader records how a turn reads the answers of the route it
// designs (see types.MasteryAnswerReader); nil clears it.
func (e *AgentEngine) SetMasteryAnswerReader(reader types.MasteryAnswerReader) {
	e.masteryAnswerReader = reader
}

// designsRoutes reports whether this run can design a route in the
// conversation.
func (e *AgentEngine) designsRoutes() bool {
	if e.toolRegistry == nil {
		return false
	}
	_, err := e.toolRegistry.GetTool(agenttools.ToolMasteryDesignPath)
	return err == nil
}

// holdsAnswer reports whether a round's text is held back until the round is
// read: the route holds an answer the learner has yet to earn, or the turn may
// still design one that will — a tutor's turn on a conversation that is on no
// route designs it in the same breath as its first words, and those are the
// ones that gave the answer away. Once the turn designed its route, or has
// none to design, its text streams as any other.
//
// So is every round of a tutor's: a round may pose a question, and the words
// before the call are written before anyone — the engine included — knows it
// will. What the dialogues showed was the answer in those very words, over the
// card that asked for it. The round's text is read against the key of the
// question once it is posed (see notePosedQuestion), and what states nothing
// is shown as the tutor wrote it.
func (e *AgentEngine) holdsAnswer() bool {
	if e.holdCollaborationAnswer {
		return false
	}
	// The answer that replaces a sent-back lesson is read for whether it
	// teaches in its own words before the lesson stands over it (see
	// kept_lesson.go).
	if e.lessonKept() {
		return true
	}
	if len(e.hiddenAnswers) > 0 {
		return true
	}
	if e.masteryTutor() {
		return true
	}
	// A run that can design a route and pose no question: only the turn that
	// may design one is read.
	return !e.answersRead && e.masteryTurn == nil && e.designsRoutes()
}

// learnerStream reports a run whose every output to the learner is read
// before it reaches them: the tutor's. Such a run mounts the tool that poses a
// question, so any round of it may come to pose one, and what the model
// reasons on the way — its thinking, a thinking tool's thought — is where the
// question and its answer are designed first. None of that is the learner's
// to read: the tools it runs are shown by name, and its text arrives read
// (see holdsAnswer). Another agent's stream is its own.
func (e *AgentEngine) learnerStream() bool {
	return e.masteryTutor()
}

// shownCallArgs is a call's arguments, already without what no learner may
// see, as this run's learner may see them: on a tutor's run without what the
// thinking tool was asked — its argument is the model's reasoning, which is
// not a step of the work shown.
func (e *AgentEngine) shownCallArgs(toolName string, args map[string]any) map[string]any {
	if e.learnerStream() && toolName == agenttools.ToolThinking {
		return nil
	}
	return args
}

// shownToolData is a tool result's data as the learner may see them: on a
// tutor's run, what the thinking tool recorded of the model's thought is
// taken out and the rest of the record — how many thoughts, whether more are
// coming — stays, so the step still reads as the work it was.
func (e *AgentEngine) shownToolData(toolName string, data map[string]any) map[string]any {
	if !e.learnerStream() || toolName != agenttools.ToolThinking || data == nil {
		return data
	}
	shown := make(map[string]any, len(data))
	for key, value := range data {
		if key != "thought" {
			shown[key] = value
		}
	}
	return shown
}

// notePosedQuestion reads the key of each question a round's mastery_quiz
// calls posed, once the calls have run: the round's text was held while it was
// written against the answers already known, and the question it posed has a
// key of its own that the words beside it may state. A call that posed nothing
// — refused, or one that only showed the open card again — adds none.
func (e *AgentEngine) notePosedQuestion(calls []types.ToolCall) {
	for _, call := range calls {
		if !agenttools.IsMasteryQuizTool(call.Name) || call.Result == nil || !call.Result.Success {
			continue
		}
		if keys := mastery.PosedAnswerKeys(call.Args); len(keys) > 0 {
			e.hiddenAnswers = append(e.hiddenAnswers, keys...)
			e.owed = nil
		}
	}
}

// noteDesignedRoute reads the answers of a route this turn designed, once the
// route is on the learner's card: the turn's opening was read before there was
// a route to read. A route that could not be read leaves the turn with the
// answers it opened with, and none other.
func (e *AgentEngine) noteDesignedRoute(ctx context.Context, calls []types.ToolCall) {
	if e.answersRead || e.masteryAnswerReader == nil {
		return
	}
	for _, call := range calls {
		if call.Name != agenttools.ToolMasteryDesignPath || call.Result == nil || !call.Result.Success {
			continue
		}
		e.answersRead = true
		answers, err := e.masteryAnswerReader(ctx)
		if err != nil {
			logger.Warnf(ctx, "[Mastery] the answers of the designed route could not be read: %v", err)
			return
		}
		e.hiddenAnswers, e.owed = append([]string(nil), answers...), nil
		return
	}
}

// unearnedAnswers is the answers the learner has yet to earn, as this turn
// reads them: those the route holds back, less any the learner wrote themselves
// in this turn — their own words are theirs to have, and a tutor may confirm
// what they said.
func (e *AgentEngine) unearnedAnswers() []string {
	if e.owed == nil {
		e.owed = []string{}
		written := e.turnQuery()
		for _, answer := range e.hiddenAnswers {
			if !mastery.AnswerStated(written, answer) {
				e.owed = append(e.owed, answer)
			}
		}
	}
	return e.owed
}

// unearnedAnswer is the answer the learner has yet to earn that text states,
// "" when it states none. What the tutor writes is read widely (see
// mastery.StatesAnswer): an answer with a unit is given away by its number.
func (e *AgentEngine) unearnedAnswer(text string) string {
	said := agenttools.StripThinkBlocks(text)
	for _, answer := range e.unearnedAnswers() {
		if mastery.StatesAnswer(said, []string{answer}) {
			return answer
		}
	}
	return ""
}

// readableText is text as the learner may read it: without the sentences that
// state an answer they have yet to earn. A text that said nothing else says
// that the last step is theirs.
func (e *AgentEngine) readableText(text string) string {
	if len(e.unearnedAnswers()) == 0 || e.unearnedAnswer(text) == "" {
		return text
	}
	kept := mastery.WithoutAnswer(text, e.unearnedAnswers())
	if kept == "" {
		language := e.learnerLanguage()
		if language == "" {
			language = mastery.WrittenIn(text)
		}
		return mastery.AnswerHeldLine(language)
	}
	return kept
}

// withholdStepText takes out of a step the words it keeps when they state an
// answer the learner has yet to earn: a step is shown again when the
// conversation is reloaded, and what was not shown now is not shown then.
func (e *AgentEngine) withholdStepText(step *types.AgentStep, text string) {
	if e.unearnedAnswer(text) != "" {
		step.Thought = ""
	}
}

// answerLeakNotice is what a finishing round is sent back with when its reply
// states an answer the learner has yet to earn, "" when the reply may stand.
func (e *AgentEngine) answerLeakNotice(response *types.ChatResponse) string {
	if answer := e.unearnedAnswer(response.Content); answer != "" {
		return mastery.AnswerLeakNotice(answer)
	}
	return ""
}

// settleAnswerLeak is what the turn's answer is left with once no round is
// sent back again: one that still states an answer the learner has yet to
// earn — written again after it was sent back, cut off by the completion cap,
// or out of rounds — has the sentences that state it taken out. The text was
// held while it was written and has reached nobody, so what replaces it is all
// the learner reads.
func (e *AgentEngine) settleAnswerLeak(ctx context.Context, verdict *responseVerdict, response *types.ChatResponse) {
	if verdict.finalAnswer == "" || response.AnswerStreamed || len(e.unearnedAnswers()) == 0 {
		return
	}
	if answer := e.unearnedAnswer(verdict.finalAnswer); answer != "" {
		logger.Warnf(ctx, "[Agent] the reply still states an answer the learner has yet to earn; "+
			"it is shown without the sentences that say it")
		verdict.finalAnswer = e.readableText(verdict.finalAnswer)
	}
}

// releaseHeldAnswer is the turn's answer reaching the learner at once, read as
// it was for the answers they have yet to earn: a round's text that was held
// while it was written is emitted here, or nowhere. The lesson a sent-back
// round taught stands over it first (see lessonOver), and stands alone over a
// card the turn posted with no words of its own.
func (e *AgentEngine) releaseHeldAnswer(
	ctx context.Context, verdict *responseVerdict, state *types.AgentState, sessionID string,
) {
	if !verdict.held && !(verdict.finalAnswer == "" && e.lessonKept()) {
		return
	}
	verdict.held = false
	verdict.finalAnswer = e.lessonOver(verdict.finalAnswer, state.RoundSteps)
	if verdict.finalAnswer == "" || e.eventBus == nil || verdict.answerID == "" {
		return
	}
	_ = e.eventBus.Emit(ctx, event.Event{
		ID: verdict.answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
		Data: event.AgentFinalAnswerData{Content: verdict.finalAnswer, Truncated: verdict.truncated},
	})
}
