package agent

// A reply that says a question card is there, and posts none. The tutor's
// prompt makes the learner's card the only way a question is posed and tells
// the tutor to call mastery_quiz in the same reply as the words that
// introduce it; a model that designed its question in the reasoning still
// writes "Here it is:" and stops. What it wrote is read as it ends (see
// mastery.AnnouncesQuestionCard): the round is sent back once, and an answer
// that comes back still announcing the card ends on what was delivered.

import (
	"context"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// masteryTutor reports whether this run is the tutor's: it holds the tool
// that poses a mastery question. A conversation that is yet to get its route
// opens no mastery turn, and is still the tutor's.
func (e *AgentEngine) masteryTutor() bool {
	if e.toolRegistry == nil {
		return false
	}
	_, err := e.toolRegistry.GetTool(agenttools.ToolMasteryQuiz)
	return err == nil
}

// settleCardAnnouncement ends the turn's answer on what the turn delivered.
// The reply says a question card is there, and none reached the learner: what
// would read as the question's introduction is taken out of the answer — it
// stays on the record as the tutor's progress — and the answer closes with
// what became of the card, the way an answer that recorded no assessment
// does. A card the turn did post makes the introduction true, and an answer
// that only offers a question says nothing that is not; both are left as
// they are, and so is the reply of an agent that poses no questions.
//
// On a conversation that has no route, the card the reply says is there may
// be a route's — "I'm designing a learning route for you, coming right up",
// said again after the send-back: the promise is taken out the same way, and
// what became of the route is what the answer closes with.
func (e *AgentEngine) settleCardAnnouncement(
	ctx context.Context, verdict *responseVerdict, response *types.ChatResponse,
	state *types.AgentState, sessionID string, cardPosted bool,
) {
	if cardPosted || e.holdCollaborationAnswer || !e.masteryTutor() ||
		mastery.AnnouncesQuestionCard(verdict.finalAnswer) != mastery.CardPromised {
		return
	}
	kept := mastery.WithoutCardAnnouncement(verdict.finalAnswer)
	// The line is written in the language of the answer it closes.
	language := mastery.WrittenIn(verdict.finalAnswer)
	notice := mastery.CardUnavailableNotice(language)
	if e.masteryTurn == nil && mastery.AnnouncesRouteCard(verdict.finalAnswer) {
		notice = mastery.RouteUnavailableNotice(language)
	}
	answer := mastery.WithAssessmentNotice(notice, kept, kept == "")
	e.restateAnswer(ctx, verdict, response, state, sessionID, answer)
}

// restateAnswer replaces the turn's answer after the reply may
// have reached the learner: what the model wrote stays on the record as the
// tutor's progress, and the answer is sent again, whole, under a new id.
func (e *AgentEngine) restateAnswer(
	ctx context.Context, verdict *responseVerdict, response *types.ChatResponse,
	state *types.AgentState, sessionID, answer string,
) {
	if e.eventBus != nil && verdict.answerID != "" {
		said := *response
		said.Content, said.AnswerEventID = verdict.finalAnswer, verdict.answerID
		e.publishProgress(ctx, state, &said, &verdict.step, sessionID)
		verdict.answerID = generateEventID("answer")
		_ = e.eventBus.Emit(ctx, event.Event{
			ID: verdict.answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
			Data: event.AgentFinalAnswerData{Content: answer},
		})
		// That was the answer reaching the learner, whole: one held while it was
		// written is not emitted a second time (see releaseHeldAnswer).
		verdict.held = false
	}
	verdict.finalAnswer = answer
	// The words are the record of a step now; the answer is the turn's.
	verdict.step.Thought = ""
}
