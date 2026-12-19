package service

// The tutor's tools on a path, and what a turn on a mastery path opens with.
// The engine rules on the card the learner answered or declined before the
// tutor is asked anything, through the same code the tutor's own tools call.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// toolResultKey names the tools whose result a ruling on a card is published
// as.
const (
	masteryGradeTool = "mastery_grade"
	masterySkipTool  = "mastery_skip_question"
	// masteryDesignTool and masteryConfirmTool are the two the engine itself
	// runs when the learner acts on a route's card.
	masteryDesignTool  = tools.ToolMasteryDesignPath
	masteryConfirmTool = tools.ToolMasteryConfirmPath
	// masteryAnswerRejected is where a card reads why its reply was not
	// graded.
	masteryAnswerRejected = "mastery_answer_rejected"
	// staleCard is the rejection reason of a reply to a card that was already
	// completed.
	staleCard = "stale_card"
)

// Status is mastery_status: the path's map, the objective to work on now and
// the question the learner has open — the working brief when asked for. On a
// draft it is the route on the learner's card and the one thing to do next:
// nothing on the path has been studied.
func (s *masteryService) Status(ctx context.Context, tenantID uint64, pathID string,
	options mastery.StatusOptions,
) (*mastery.ToolOutcome, error) {
	// The clock is the service's: a caller that names no time means now.
	if options.Now == 0 {
		options.Now = s.now()
	}
	path, err := s.paths.GetPath(ctx, tenantID, pathID)
	if err != nil {
		return nil, err
	}
	if path.Status == types.MasteryPathDraft {
		return mastery.DraftStatusTool(s.store(ctx, tenantID, pathID), s.identity(ctx, path))
	}
	return mastery.StatusTool(s.store(ctx, tenantID, pathID), s.identity(ctx, path), options)
}

// refuseDraft is the result of a tool that poses, grades, assesses or moves a
// path whose route is still a draft on the learner's card. nil, nil when the
// path is not a draft, and the tool goes on.
func (s *masteryService) refuseDraft(ctx context.Context, tenantID uint64, pathID, tool string,
) (*mastery.ToolOutcome, error) {
	path, err := s.paths.GetPath(ctx, tenantID, pathID)
	if err != nil || path.Status != types.MasteryPathDraft {
		return nil, err
	}
	return &mastery.ToolOutcome{Content: mastery.DraftRefusalMessage(tool)}, nil
}

// Pose is mastery_quiz: one question and its answer key are registered with
// the server, and the question is put in front of the learner on its card.
// What the call cannot register is a failed outcome, never an error.
func (s *masteryService) Pose(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	if refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasteryQuiz); refused != nil || err != nil {
		return refused, err
	}
	return mastery.QuizTool(s.store(ctx, tenantID, pathID), args, mastery.ToolSource{
		NewQuestionID: func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") },
		Randbelow:     rand.Intn,
	})
}

// Grade is mastery_grade: the learner's answer to the open question — or the
// one the call names — is ruled on, exactly where the stored key settles it
// and by the judge otherwise. models is how the judge reaches a model and is
// asked of it, as the tutoring agent holds them.
func (s *masteryService) Grade(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	if refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasteryGrade); refused != nil || err != nil {
		return refused, err
	}
	return mastery.GradeTool(ctx, s.store(ctx, tenantID, pathID), args, s.judge(models))
}

// Assess is mastery_assess: the learner's explanation of a concept-type
// objective goes to the judge, and a final verdict is recorded on its gate.
// models is as for Grade.
func (s *masteryService) Assess(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	if refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasteryAssess); refused != nil || err != nil {
		return refused, err
	}
	return mastery.AssessTool(ctx, s.store(ctx, tenantID, pathID), args, s.judge(models))
}

// Repair is mastery_repair_question: an invalid question is voided, or its
// answer key corrected and the stored reply judged again, so a bad question
// stops counting against the learner. models is as for Grade.
func (s *masteryService) Repair(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	if refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasteryRepairQuestion); refused != nil || err != nil {
		return refused, err
	}
	return mastery.RepairTool(ctx, s.store(ctx, tenantID, pathID), args, s.judge(models), mastery.ToolSource{
		NewQuestionID: func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") },
	})
}

// Skip is mastery_skip_question: the open question is abandoned without an
// attempt or mastery credit, and its objective is left for later.
func (s *masteryService) Skip(ctx context.Context, tenantID uint64, pathID string,
) (*mastery.ToolOutcome, error) {
	refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasterySkipQuestion)
	if refused != nil || err != nil {
		return refused, err
	}
	return mastery.SkipSettingAsideTool(s.store(ctx, tenantID, pathID))
}

// Defer is mastery_defer_objective: an objective is left for later, without
// being marked mastered.
func (s *masteryService) Defer(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	refused, err := s.refuseDraft(ctx, tenantID, pathID, tools.ToolMasteryDeferObjective)
	if refused != nil || err != nil {
		return refused, err
	}
	return mastery.DeferTool(s.store(ctx, tenantID, pathID), args)
}

// OpenTurn is what a turn on a mastery path opens with. What the learner asked
// of a route's card — to start the route, or to have it designed again — is
// done first. The card the learner answered is graded and the one they
// declined is dropped before the tutor starts, so the card shows its verdict
// at once and the tutor's first status read already sees the path without
// them. Both are best-effort: a card that cannot be ruled on is told so and
// left as it was for the tutor to sort out, and never sinks the turn. The
// session is on no path of the tenant when nil is returned, unless it asked
// something of a route: then what it is told is all the turn opens with.
// models is how the turn's own calls reach their models, as the tutoring
// agent holds them.
func (s *masteryService) OpenTurn(ctx context.Context, tenantID uint64, sessionID, turnID string,
	answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, models types.MasteryModels,
	action *types.MasteryPathAction,
) (*types.MasteryTurnOpening, error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		// A review automation's run opens a conversation of its own, which is
		// on no path until it is bound to the one the automation reviews.
		binding = s.reviewBinding(ctx, tenantID, sessionID)
	}
	opening := &types.MasteryTurnOpening{}
	// The route the turn opened on: a card answered or declined in it is that
	// route's, and is ruled on there wherever the turn has since moved the
	// session.
	openedOn := ""
	if binding != nil {
		openedOn = binding.PathID
		// Where the route stood before anything in this turn touched it. The
		// rulings below are the turn's own work — the answer graded as the
		// turn opens may be the one that masters the route — so the turn is
		// not read as having opened on what they left.
		opening.Complete = s.routeWhole(ctx, tenantID, binding.PathID)
	}
	submitted, replied, declined := action.Normalize(), answer.Normalize(), skip.Normalize()
	// What a card sent asks for no route to be designed: the tutor's own call
	// for one in this turn is put back (see designUnaskedRefusal).
	opening.FromCard = submitted != nil || replied != nil || declined != nil
	if submitted != nil {
		opening.Steps, opening.Seed = s.actOnRoute(ctx, tenantID, sessionID, turnID, binding, submitted, models)
		// A route designed from the card — one that goes on from it, covers what
		// it left out, or is laid out again beside one being studied — is a
		// route of its own, and the session moved to it. What the tutor is
		// read of the route is read where the session is now: left on the route
		// the turn opened on, it would be told of that one as the one on the
		// card, and to teach its next objective.
		if submitted.Action != types.MasteryPathActionStart {
			if moved, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID); err == nil && moved != nil {
				binding = moved
			}
		}
	}
	if binding == nil {
		if len(opening.Steps) == 0 {
			return nil, nil
		}
		return opening, nil
	}
	var grade map[string]any
	stale, skipped := false, false
	if replied != nil {
		var ruled types.AgentSteps
		grade, ruled = s.gradeCardAnswer(ctx, tenantID, openedOn, sessionID, turnID, replied, models)
		stale = grade == nil && rejectedAs(ruled, staleCard)
		opening.Steps = append(opening.Steps, ruled...)
	}
	if declined != nil {
		dropped, steps := s.dropCardQuestion(ctx, tenantID, openedOn, sessionID, turnID, declined)
		skipped = dropped
		opening.Steps = append(opening.Steps, steps...)
	}
	pathID := binding.PathID
	// The tutor's snapshot comes after the rulings, so it already shows the
	// attempt; which route it describes is not what the turn opened on.
	opening.Snapshot, err = s.snapshot(ctx, tenantID, pathID, sessionID)
	if err != nil {
		return nil, err
	}
	if opening.Seed == "" {
		opening.Seed = mastery.OpeningSeed(stale, skipped, grade)
	}
	// Which objectives a question has to wait for the tutor to teach, as the
	// rulings above left the route — and which objective this turn is only to
	// teach, when the one it opens on asks for nothing else. A turn that was
	// asked something of a route's card is not teaching it: a route awaiting
	// confirmation teaches nothing, and the one just started is read like any
	// other.
	facts, err := s.openingFacts(ctx, tenantID, pathID, opening.Seed)
	if err != nil {
		return nil, err
	}
	opening.TeachFirst, opening.TeachOnly, opening.LearnerLanguage = facts.teachFirst, facts.teachOnly, facts.language
	opening.NextAction, opening.NextObjective, opening.NextGate = facts.nextAction, facts.nextObjective, facts.nextGate
	// What the route's problems come to that the learner has yet to work out
	// themselves: the tutor's reply is read for it before it reaches them.
	opening.HiddenAnswers = s.unearnedAnswers(ctx, tenantID, pathID)
	return opening, nil
}

// UnearnedAnswers is the final answers of the problems the session's route
// was cut from that the learner has yet to produce themselves (see
// mastery.UnearnedAnswers): what a turn that designed a route in this very
// conversation reads its reply against. None on a session on no path.
func (s *masteryService) UnearnedAnswers(ctx context.Context, tenantID uint64, sessionID string,
) ([]string, error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return nil, err
	}
	return s.unearnedAnswers(ctx, tenantID, binding.PathID), nil
}

// unearnedAnswers is the answers of the path's problems the learner has yet
// to produce themselves, none when the route cannot be read: a reply refused
// on an answer nobody knows of would be refused blind.
func (s *masteryService) unearnedAnswers(ctx context.Context, tenantID uint64, pathID string) []string {
	var answers []string
	if err := s.store(ctx, tenantID, pathID).Mutate(func(tx mastery.InteractionTx) error {
		answers = mastery.UnearnedAnswers(tx)
		return nil
	}); err != nil {
		logger.Warnf(ctx, "[Mastery] the route could not be read for the answers it holds back, path %s: %v",
			pathID, err)
		return nil
	}
	return answers
}

// routeFacts is what the turn's gate and its lesson are told by the route as
// the turn opens.
type routeFacts struct {
	// teachFirst is the objectives a question has to wait for the tutor to
	// teach, each with why (see mastery.TeachBeforeQuestion).
	teachFirst map[string]string
	// teachOnly is the objective the turn is only to teach: the next one, when
	// it asks for no question and the seed does not have the tutor doing
	// something else.
	teachOnly string
	// language is the language the learner writes in.
	language string
	// nextAction is what the route's next step asks for, nextObjective the
	// objective it names, and nextGate the gate that objective has to clear.
	nextAction, nextObjective, nextGate string
}

// openingFacts reads the route as the turn opens. Nothing of them on a route
// that cannot be read, where a question refused would be a question refused
// blind.
func (s *masteryService) openingFacts(ctx context.Context, tenantID uint64, pathID, seed string,
) (*routeFacts, error) {
	progress, err := s.LoadState(ctx, tenantID, pathID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the route could not be read for what waits to be taught, path %s: %v",
			pathID, err)
		return &routeFacts{}, nil
	}
	next := mastery.NextObjective(progress, s.now(), "")
	teachOnly := ""
	if (seed == "" || seed == mastery.ConfirmSeed) && next.Action == "teach" &&
		next.Requirement == mastery.RequirementFamiliar {
		teachOnly = next.KnowledgePointID
	}
	return &routeFacts{
		teachFirst: mastery.TeachBeforeQuestion(progress), teachOnly: teachOnly, language: progress.LearnerLanguage,
		nextAction: next.Action, nextObjective: next.KnowledgePointID, nextGate: next.Gate,
	}, nil
}

// RecordLesson keeps that the objective was taught, when the turn reported a
// lesson: the gate of an objective that asks only for familiarity (see
// mastery.RecordTaught). Nothing is kept for an objective that is not one of
// those — an examined one is opened by its answers, not by a lesson — nor for
// one already recorded.
func (s *masteryService) RecordLesson(ctx context.Context, tenantID uint64, kpID, sessionID, turnID string,
	taught bool,
) error {
	if !taught || kpID == "" {
		return nil
	}
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return err
	}
	return s.paths.Mutate(ctx, tenantID, binding.PathID, func(tx interfaces.MasteryPathTx) error {
		progress := tx.Progress()
		kp, _, _ := mastery.FindKnowledgePoint(progress, kpID)
		if kp == nil || kp.Requirement() != mastery.RequirementFamiliar || mastery.IsTaught(progress, kpID) {
			return nil
		}
		mastery.RecordTaught(progress, kpID, sessionID, turnID, tx.Now())
		tx.Touch()
		return nil
	})
}

// CloseTurn is what a turn on a mastery path closes with. The tutor reads the
// route's status as the turn opens and works on from there, so nothing else
// would tell the learner's conversation where the turn left the route — and
// the turn that masters its last objective is the one that finishes it. The
// status is read again as the turn leaves it, as the tutor's own call reads
// it, and comes back as that call's result when the route is whole where it
// opened not whole, or the other way round. While the route stands as it did
// there is nothing to say that the conversation has not been shown. A draft
// is never whole: nothing on it has been studied.
func (s *masteryService) CloseTurn(ctx context.Context, tenantID uint64, sessionID, turnID string,
	openedWhole bool,
) (*types.AgentStep, error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return nil, err
	}
	outcome, err := s.Status(ctx, tenantID, binding.PathID, mastery.StatusOptions{
		Now: s.now(), SessionID: sessionID,
	})
	if err != nil {
		return nil, err
	}
	// The turn is over: whatever reviews the path's spaced repetition has
	// scheduled by now are what its automation is made to stand as.
	s.syncReviews(ctx, tenantID, binding)
	payload, _ := outcome.Metadata["mastery_status"].(map[string]any)
	if !outcome.Success || routeIsWhole(payload) == openedWhole {
		return nil, nil
	}
	step := rulingStep(types.MasteryToolCallIDPrefix+"status-"+turnID, tools.ToolMasteryStatus,
		mastery.ToolArgs{}, &types.ToolResult{
			Success: true, Output: outcome.Content,
			Data: tools.MasteryToolData(tools.ToolMasteryStatus, outcome.Metadata),
		})
	return &step, nil
}

// masteryRouteCallID is the call a turn's route action is published under: one
// per turn, whichever of the two tools it ran, as the tutor is never asked.
func masteryRouteCallID(turnID string) string {
	return types.MasteryToolCallIDPrefix + "route-" + turnID
}

// actOnRoute does what the learner asked of a route's card — started it,
// asked to have it designed again, or to have the files it left out covered —
// and says how the tutor is to go on. The outcome is published as the tool
// result it is: the card the learner acted on shows it at once, and again
// after a reload. A card of a route the session has left is told so rather
// than acted on: what it shows is no longer what the conversation is on.
// models is how a redesign reaches its model.
func (s *masteryService) actOnRoute(ctx context.Context, tenantID uint64, sessionID, turnID string,
	binding *types.MasteryPathSession, action *types.MasteryPathAction, models types.MasteryModels,
) (types.AgentSteps, string) {
	tool, args := masteryConfirmTool, mastery.ToolArgs{"action": action.Action}
	switch action.Action {
	case types.MasteryPathActionRedesign:
		tool, args["restart"] = masteryDesignTool, true
	case types.MasteryPathActionCover:
		tool, args["must_cover"] = masteryDesignTool, action.Documents
	case types.MasteryPathActionContinue:
		tool, args["continue_route"] = masteryDesignTool, true
	}
	if action.PathID != "" {
		args["path_id"] = action.PathID
	}
	callID := masteryRouteCallID(turnID)
	if binding == nil || binding.PathID != action.PathID {
		return types.AgentSteps{rulingStep(callID, tool, args, tools.MasteryRouteFailure(mastery.DesignStaleRoute))},
			mastery.ActionFailedSeed
	}
	if action.Action == types.MasteryPathActionStart {
		path, err := s.ConfirmPath(ctx, tenantID, "", sessionID)
		if err != nil {
			logger.Warnf(ctx, "[Mastery] route could not be started, session %s path %s: %v",
				sessionID, action.PathID, err)
			return types.AgentSteps{rulingStep(callID, tool, args,
				tools.MasteryRouteFailure(masteryConfirmFailureReason(err)))}, mastery.ActionFailedSeed
		}
		return types.AgentSteps{rulingStep(callID, tool, args,
				tools.MasteryConfirmResult(mastery.ConfirmPayload(path.ID, path.Revision), nil))},
			mastery.ConfirmSeed
	}
	if action.Action == types.MasteryPathActionCover {
		return s.coverRoute(ctx, tenantID, sessionID, binding.PathID, callID, args, action.Documents, models)
	}
	if action.Action == types.MasteryPathActionContinue {
		design, err := s.DesignPath(ctx, tenantID, binding.UserID, sessionID,
			types.MasteryDesignRequest{Continue: true, Models: models})
		if err != nil {
			logger.Warnf(ctx, "[Mastery] no route could be designed on from the one of session %s path %s: %v",
				sessionID, action.PathID, err)
			return types.AgentSteps{rulingStep(callID, tool, args, tools.MasteryDesignFailure(err))},
				mastery.ActionFailedSeed
		}
		return types.AgentSteps{rulingStep(callID, tool, args, tools.MasteryDesignResult(design))},
			mastery.ContinueSeed
	}
	design, err := s.DesignPath(ctx, tenantID, binding.UserID, sessionID,
		types.MasteryDesignRequest{Restart: true, Models: models})
	if err != nil {
		logger.Warnf(ctx, "[Mastery] route could not be designed again, session %s path %s: %v",
			sessionID, action.PathID, err)
		return types.AgentSteps{rulingStep(callID, tool, args, tools.MasteryDesignFailure(err))},
			mastery.ActionFailedSeed
	}
	return types.AgentSteps{rulingStep(callID, tool, args, tools.MasteryDesignResult(design))},
		mastery.RedesignSeed
}

// coverRoute designs the route on the card again with the files it left out
// in mind, as upstream's coverage notice asks a draft for them: no tutor is
// asked, so the names are the card's own. Only a route awaiting confirmation
// is covered; one being studied keeps its progress, and is designed beside
// itself only when the learner asks for that.
func (s *masteryService) coverRoute(ctx context.Context, tenantID uint64, sessionID, pathID, callID string,
	args mastery.ToolArgs, documents []string, models types.MasteryModels,
) (types.AgentSteps, string) {
	failed := func(result *types.ToolResult) (types.AgentSteps, string) {
		return types.AgentSteps{rulingStep(callID, masteryDesignTool, args, result)}, mastery.ActionFailedSeed
	}
	path, err := s.paths.GetPath(ctx, tenantID, pathID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the files left out could not be covered, session %s path %s: %v",
			sessionID, pathID, err)
		return failed(tools.MasteryDesignFailure(err))
	}
	if path.Status != types.MasteryPathDraft {
		logger.Warnf(ctx, "[Mastery] the files of a route being studied are not covered, session %s path %s",
			sessionID, pathID)
		return failed(tools.MasteryRouteFailure(mastery.RouteActionFailed))
	}
	design, err := s.DesignPath(ctx, tenantID, path.UserID, sessionID,
		types.MasteryDesignRequest{MustCover: documents, Models: models})
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the files left out could not be covered, session %s path %s: %v",
			sessionID, pathID, err)
		return failed(tools.MasteryDesignFailure(err))
	}
	return types.AgentSteps{rulingStep(callID, masteryDesignTool, args, tools.MasteryDesignResult(design))},
		mastery.CoverSeed
}

// masteryConfirmFailureReason is which of the reasons a card knows a route
// that could not be started is.
func masteryConfirmFailureReason(err error) string {
	switch {
	case errors.Is(err, ErrMasteryPathNotFound):
		return mastery.RouteGone
	case errors.Is(err, ErrMasteryPathNoOutline):
		return mastery.RouteNoOutline
	}
	return mastery.RouteActionFailed
}

// gradeCardAnswer rules on the answer the learner submitted on their card, by
// the tool the tutor would call. The reply is recorded on its question first.
// The ruling is the mastery_grade payload, and the step it is published as. A
// card that was already completed rejects the reply rather than showing it an
// earlier attempt's verdict.
func (s *masteryService) gradeCardAnswer(ctx context.Context, tenantID uint64, pathID,
	sessionID, turnID string, answer *types.MasteryCardAnswer, models types.MasteryModels,
) (map[string]any, types.AgentSteps) {
	args := mastery.ToolArgs{
		"question_id": answer.QuestionID, "answer": answer.Text,
		"_session_id": sessionID, "_turn_id": turnID,
	}
	callID := types.MasteryToolCallIDPrefix + "grade-" + turnID + "-" + answer.QuestionID
	rejected := func(reason, message string) types.AgentSteps {
		detail := map[string]any{"question_id": answer.QuestionID, "message": message}
		if reason != "" {
			detail["reason"] = reason
		}
		return types.AgentSteps{rulingStep(callID, masteryGradeTool, args, &types.ToolResult{
			Error: message,
			Data:  map[string]any{masteryAnswerRejected: detail},
		})}
	}
	s.commitCardAnswer(ctx, tenantID, pathID, sessionID, turnID, answer)
	outcome, err := s.Grade(ctx, tenantID, pathID, args, models)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] card answer could not be graded, path %s question %s: %v",
			pathID, answer.QuestionID, err)
		return nil, rejected("", mastery.UnsubmittedAnswerRejection)
	}
	if !outcome.Success {
		return nil, rejected("", mastery.UnsubmittedAnswerRejection)
	}
	grade, _ := outcome.Metadata[masteryGradeTool].(map[string]any)
	if mastery.MismatchedCardReplay(grade, s.question(ctx, tenantID, pathID, answer.QuestionID), answer.Text) {
		return nil, rejected(staleCard, mastery.StaleCardRejection)
	}
	return grade, types.AgentSteps{rulingStep(callID, masteryGradeTool, args, &types.ToolResult{
		Success: true, Output: outcome.Content, Data: tools.MasteryToolData(masteryGradeTool, outcome.Metadata),
	})}
}

// commitCardAnswer records the reply on its question before anything rules on
// it. A question whose last ruling was not final still awaits an answer, and
// the reply to it is the learner's revised attempt: stored first, the ruling
// judges what they wrote now instead of the attempt it replaces, and the
// tutor's first status read already reports it as answered. Best-effort: the
// answer is also the message the learner sent, so a card that is stale or a
// record that cannot be written is logged and the ruling goes on.
func (s *masteryService) commitCardAnswer(ctx context.Context, tenantID uint64, pathID,
	sessionID, turnID string, answer *types.MasteryCardAnswer,
) {
	err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		_, err := mastery.RecordQuestionAnswer(tx, answer.Text, answer.QuestionID, sessionID, turnID)
		return err
	})
	if err != nil {
		logger.Warnf(ctx, "[Mastery] card answer could not be recorded, path %s question %s: %v",
			pathID, answer.QuestionID, err)
	}
}

// dropCardQuestion abandons the question the learner declined, and reports
// whether anything was dropped. It is scoped to the question the card named:
// by the time a turn starts, an open question that is not the one on the
// learner's card is one they never declined, and nothing is published for a
// card that already shows a result of its own.
func (s *masteryService) dropCardQuestion(ctx context.Context, tenantID uint64, pathID,
	sessionID, turnID string, skip *types.MasteryCardSkip,
) (bool, types.AgentSteps) {
	activeID, err := s.activeQuestionID(ctx, tenantID, pathID)
	if err != nil || activeID != skip.QuestionID {
		if err != nil {
			logger.Warnf(ctx, "[Mastery] open question could not be read, path %s: %v", pathID, err)
		}
		return false, nil
	}
	outcome, err := s.Skip(ctx, tenantID, pathID)
	if err != nil || !outcome.Success {
		if err != nil {
			logger.Warnf(ctx, "[Mastery] card question could not be skipped, path %s question %s: %v",
				pathID, skip.QuestionID, err)
		}
		return false, nil
	}
	// The tool reports the interaction it dropped; the card matches on the id
	// it was posed with, which is the same value.
	payload := map[string]any{}
	if skipped, ok := outcome.Metadata[masterySkipTool].(map[string]any); ok {
		for key, value := range skipped {
			payload[key] = value
		}
	}
	payload["question_id"] = skip.QuestionID
	args := mastery.ToolArgs{"question_id": skip.QuestionID}
	callID := types.MasteryToolCallIDPrefix + "skip-" + turnID + "-" + skip.QuestionID
	return payload["skipped"] == true, types.AgentSteps{
		rulingStep(callID, masterySkipTool, args, &types.ToolResult{
			Success: true, Output: outcome.Content,
			Data: map[string]any{masterySkipTool: payload},
		}),
	}
}

// rejectedAs reports whether a ruling's single step is a rejection for the
// given reason.
func rejectedAs(steps types.AgentSteps, reason string) bool {
	if len(steps) != 1 || len(steps[0].ToolCalls) != 1 || steps[0].ToolCalls[0].Result == nil {
		return false
	}
	detail, _ := steps[0].ToolCalls[0].Result.Data[masteryAnswerRejected].(map[string]any)
	return detail["reason"] == reason
}

// rulingStep is one of the engine's own records as the turn keeps it — a
// ruling on the learner's card, or the status it read once the tutor was
// done: a tool result under the engine's own call id, so it is published like
// any other and left out of what the model is handed back as its own calls.
func rulingStep(callID, tool string, args mastery.ToolArgs, result *types.ToolResult) types.AgentStep {
	shown := map[string]any{}
	for key, value := range args {
		if !strings.HasPrefix(key, "_") {
			shown[key] = value
		}
	}
	return types.AgentStep{
		Iteration: 0, Timestamp: time.Now().UTC(),
		ToolCalls: []types.ToolCall{{ID: callID, Name: tool, Args: shown, Result: result}},
	}
}

// snapshot is the path's status as a turn reads it: the working brief, kept to
// what changes between turns.
func (s *masteryService) snapshot(ctx context.Context, tenantID uint64, pathID, sessionID string,
) (string, error) {
	outcome, err := s.Status(ctx, tenantID, pathID, mastery.StatusOptions{
		Now: s.now(), SessionID: sessionID, WorkingBrief: true,
	})
	if err != nil {
		return "", err
	}
	payload, _ := outcome.Metadata["mastery_status"].(map[string]any)
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(mastery.CompactStatus(payload)); err != nil {
		return "", err
	}
	return mastery.SnapshotHeader + strings.TrimSuffix(text.String(), "\n"), nil
}

// routeWhole is whether the route of a path is whole, as its map counts it,
// read without the working brief a turn's tutor reads. A route that cannot be
// read is taken as not whole: the turn then closes with the status if it
// leaves one that is, which says no more than is true.
func (s *masteryService) routeWhole(ctx context.Context, tenantID uint64, pathID string) bool {
	progress, err := s.LoadState(ctx, tenantID, pathID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the route could not be read as a turn opened, path %s: %v", pathID, err)
		return false
	}
	return mapIsWhole(mastery.MapSummary(progress, s.now()))
}

// routeIsWhole says whether every objective of the route a status payload
// describes is mastered, as the route's map counts it. A payload with no map
// — a route still a draft, or one with nothing to practise — is not whole.
func routeIsWhole(payload map[string]any) bool {
	overview, _ := payload["map"].(map[string]any)
	return mapIsWhole(overview)
}

// mapIsWhole says whether a route's map counts every objective mastered.
func mapIsWhole(overview map[string]any) bool {
	return overview["complete"] == true
}

// question is the path's question of that id, nil when there is none.
func (s *masteryService) question(ctx context.Context, tenantID uint64, pathID,
	questionID string,
) *mastery.PendingQuestion {
	var question *mastery.PendingQuestion
	if err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		if interaction := tx.GetInteraction(questionID); interaction != nil {
			question = interaction.Question
		}
		return nil
	}); err != nil {
		logger.Warnf(ctx, "[Mastery] question could not be read, path %s question %s: %v",
			pathID, questionID, err)
	}
	return question
}

// StoredQuestions is the path record's copy of the questions, answer key
// included: what a later turn replays a posed question from
// (restoreMasteryKeys).
func (s *masteryService) StoredQuestions(ctx context.Context, tenantID uint64, userID string,
	ids []string,
) (map[string]*mastery.PendingQuestion, error) {
	interactions, err := s.paths.FindInteractions(ctx, tenantID, userID, ids)
	if err != nil {
		return nil, err
	}
	questions := make(map[string]*mastery.PendingQuestion, len(interactions))
	twoPaths := map[string]bool{}
	for _, interaction := range interactions {
		if interaction == nil || interaction.Question == nil {
			continue
		}
		if _, seen := questions[interaction.InteractionID]; seen {
			twoPaths[interaction.InteractionID] = true
			continue
		}
		questions[interaction.InteractionID] = interaction.Question
	}
	// Which of the learner's paths meant it is not this read's to know.
	for id := range twoPaths {
		delete(questions, id)
	}
	return questions, nil
}

// activeQuestionID is the id of the question the path holds open, "" when none.
func (s *masteryService) activeQuestionID(ctx context.Context, tenantID uint64, pathID string,
) (string, error) {
	var id string
	err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		if active := tx.ActiveInteraction(); active != nil {
			id = active.InteractionID
		}
		return nil
	})
	return id, err
}

// identity names the path the way the learner knows it: its id, display name,
// the goal in their own words, and the materials its route was designed from.
func (s *masteryService) identity(ctx context.Context, path *types.MasteryPath,
) mastery.StatusIdentity {
	identity := mastery.StatusIdentity{
		PathID: path.ID, PathName: path.Name, Goal: path.Goal,
		Sources: []map[string]any{},
	}
	for _, source := range path.SourceList() {
		identity.Sources = append(identity.Sources, s.sourceStatus(ctx, source))
	}
	return identity
}

// sourceStatus is one of a path's sources as a status read names it: by id and
// kind, with the name the learner knows and whether it is still there to be
// read. An upload is not: what it said is in the route. One that could not be
// read when the route was designed stays unavailable, with why, until the
// route is designed again: the route is not built from what it holds, whatever
// it holds now — as upstream keeps a source unavailable from generation.
func (s *masteryService) sourceStatus(ctx context.Context, source types.MasterySource,
) map[string]any {
	shown := map[string]any{
		"id": source.ID, "kind": source.Kind, "label": source.Label, "available": false,
	}
	if source.Unavailable {
		shown["unavailable_reason"] = source.UnavailableReason
		return shown
	}
	switch source.Kind {
	case types.MasterySourceKnowledgeBase:
		if kb, err := s.knowledgeBases.GetKnowledgeBaseByID(ctx, source.ID); err == nil && kb != nil {
			shown["id"], shown["label"], shown["available"] = kb.ID, kb.Name, true
		}
	case types.MasterySourceKnowledge:
		if s.knowledge == nil {
			break
		}
		if document, err := s.knowledge.GetKnowledgeByID(ctx, source.ID); err == nil && document != nil {
			shown["label"], shown["available"] = documentTitle(document), true
		}
	}
	return shown
}
