package agent

// The question a route asks its turn for, and the turn does not pose.
//
// A reply that says a question card is there is read by how it is worded (see
// card_announcement.go), and a model that designed its question in the
// reasoning gets past that in a new wording every time: "Two correct in a row
// now — … A new situation: Ama's oranges.", "Here it is now, same step: the
// intermediate subtraction, new situation with Ama's oranges." — and no call,
// until the learner has asked for the card three times. The route says what
// the turn owes without a wording: its next step is one that is worked by
// asking, and nothing holds a question back. So the turn is read against that:
// a reply that poses none is sent back for it, and one that comes back the
// same way ends on what became of the question.

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// turnGuards are a turn's counters, opened on what the route asks of the turn:
// the step it wants next is what a reply that poses no question is read
// against (see loopGuards.questionDue).
func (e *AgentEngine) turnGuards() *loopGuards {
	guards := &loopGuards{}
	if turn := e.masteryTurn; turn != nil {
		guards.nextAction, guards.nextObjective, guards.nextGate = turn.NextAction, turn.NextObjective, turn.NextGate
	}
	return guards
}

// questionOutstanding reports whether the turn still owes the question its
// route asks for, read with text, the reply that would end it: the next step
// is one that is worked by asking and nothing holds a question back (see
// loopGuards.questionDue), or the objective was taught by a lesson the turn
// kept — the answer the learner reads stands over that lesson (see
// lessonOver), and the line the tutor came back with may teach nothing.
func (e *AgentEngine) questionOutstanding(guards *loopGuards, text string) bool {
	return guards.questionDue(e.masteryTurn, text) ||
		!guards.cardPosted && e.lessonKept() && guards.taughtWaiting(e.masteryTurn, e.keptLesson())
}

// takeBackPendingLine takes the pending line off a reply that ends on it over
// a card the turn did post. The tutor copies the line from the turn before,
// where the learner read it under no card; under a card it is false, and the
// learner would ask again for a question that is on their answer card.
func (e *AgentEngine) takeBackPendingLine(
	ctx context.Context, verdict *responseVerdict, response *types.ChatResponse,
	state *types.AgentState, sessionID string, cardPosted bool,
) {
	if !cardPosted {
		return
	}
	spoken := strings.TrimSpace(verdict.finalAnswer)
	for _, language := range []string{"en", "zh"} {
		if line := mastery.QuestionPendingNotice(language); strings.HasSuffix(spoken, line) {
			e.restateAnswer(ctx, verdict, response, state, sessionID, strings.TrimSpace(strings.TrimSuffix(spoken, line)))
			return
		}
	}
}

// settleQuestionDue closes the turn's answer with what became of the question
// the route asked for. The reply was sent back for posing none, and came back
// without one — twice, where the second sending said it was the last (see
// roundSentBack): what it said stands, it may well be the answer to something
// else the learner asked — and the learner is told where the next question is
// not, and how to have it. An answer that already says what became of a card
// it announced is left to that.
func (e *AgentEngine) settleQuestionDue(
	ctx context.Context, verdict *responseVerdict, sessionID string, guards *loopGuards,
) {
	if !guards.quizDeliveryUrged || !e.questionOutstanding(guards, verdict.finalAnswer) {
		return
	}
	spoken := strings.TrimSpace(verdict.finalAnswer)
	// A reply that ends on the line itself says it once: a tutor copies it from
	// the turn before, where the learner read it under the same missing card.
	if spoken == "" || strings.HasSuffix(spoken, mastery.CardUnavailableNotice("en")) ||
		strings.HasSuffix(spoken, mastery.CardUnavailableNotice("zh")) ||
		strings.HasSuffix(spoken, mastery.QuestionPendingNotice("en")) ||
		strings.HasSuffix(spoken, mastery.QuestionPendingNotice("zh")) {
		return
	}
	notice := mastery.QuestionPendingNotice(e.noticeLanguage(ctx, spoken))
	verdict.finalAnswer = mastery.WithAssessmentNotice(notice, verdict.finalAnswer, false)
	// A held answer is emitted whole by the caller, notice and all.
	if verdict.held || e.holdCollaborationAnswer || e.eventBus == nil || verdict.answerID == "" {
		return
	}
	_ = e.eventBus.Emit(ctx, event.Event{
		ID: verdict.answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
		Data: event.AgentFinalAnswerData{
			Content: mastery.AssessmentNoticeChunk(notice, spoken), Truncated: verdict.truncated,
		},
	})
}

// noticeLanguage is the language a line of the engine's own is written in for
// the learner: theirs, as they wrote this turn or as their route recorded it,
// else as the answer the line closes is written, and the interface's when
// nothing says — an English learner at a Chinese interface is told in English.
func (e *AgentEngine) noticeLanguage(ctx context.Context, answer string) string {
	if language := e.learnerLanguage(); language != "" {
		return language
	}
	if written := mastery.WrittenIn(answer); written != "" {
		return written
	}
	return types.LanguageFromContextOrDefault(ctx)
}
