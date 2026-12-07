package service

// The tutor's tools on a path, and what a turn on a mastery path opens with.
// The engine rules on the card the learner answered or declined before the
// tutor is asked anything, through the same code the tutor's own tools call.

import (
	"bytes"
	"context"
	"encoding/json"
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
	// masteryAnswerRejected is where a card reads why its reply was not
	// graded.
	masteryAnswerRejected = "mastery_answer_rejected"
	// staleCard is the rejection reason of a reply to a card that was already
	// completed.
	staleCard = "stale_card"
)

// Status is mastery_status: the path's map, the objective to work on now and
// the question the learner has open — the working brief when asked for.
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
	return mastery.StatusTool(s.store(ctx, tenantID, pathID), s.identity(ctx, path), options)
}

// Pose is mastery_quiz: one question and its answer key are registered with
// the server, and the question is put in front of the learner on its card.
// What the call cannot register is a failed outcome, never an error.
func (s *masteryService) Pose(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	return mastery.QuizTool(s.store(ctx, tenantID, pathID), args, mastery.ToolSource{
		NewQuestionID: func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") },
		Randbelow:     rand.Intn,
	})
}

// Grade is mastery_grade: the learner's answer to the open question — or the
// one the call names — is ruled on, exactly where the stored key settles it
// and by the judge otherwise.
func (s *masteryService) Grade(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, modelID string,
) (*mastery.ToolOutcome, error) {
	return mastery.GradeTool(ctx, s.store(ctx, tenantID, pathID), args, s.judge(modelID))
}

// Assess is mastery_assess: the learner's explanation of a concept-type
// objective goes to the judge, and a final verdict is recorded on its gate.
func (s *masteryService) Assess(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, modelID string,
) (*mastery.ToolOutcome, error) {
	return mastery.AssessTool(ctx, s.store(ctx, tenantID, pathID), args, s.judge(modelID))
}

// Skip is mastery_skip_question: the open question is abandoned without an
// attempt or mastery credit.
func (s *masteryService) Skip(ctx context.Context, tenantID uint64, pathID string,
) (*mastery.ToolOutcome, error) {
	return mastery.SkipTool(s.store(ctx, tenantID, pathID))
}

// Defer is mastery_defer_objective: an objective is left for later, without
// being marked mastered.
func (s *masteryService) Defer(ctx context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	return mastery.DeferTool(s.store(ctx, tenantID, pathID), args)
}

// OpenTurn is what a turn on a mastery path opens with. The card the learner
// answered is graded and the one they declined is dropped before the tutor
// starts, so the card shows its verdict at once and the tutor's first status
// read already sees the path without them. Both are best-effort: a card that
// cannot be ruled on is told so and left as it was for the tutor to sort out,
// and never sinks the turn. The session is on no path of the tenant when nil
// is returned.
func (s *masteryService) OpenTurn(ctx context.Context, tenantID uint64, sessionID, turnID string,
	answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, modelID string,
) (*types.MasteryTurnOpening, error) {
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, nil
	}
	pathID := binding.PathID
	opening := &types.MasteryTurnOpening{}
	var grade map[string]any
	stale, skipped := false, false
	if submitted := answer.Normalize(); submitted != nil {
		var ruled types.AgentSteps
		grade, ruled = s.gradeCardAnswer(ctx, tenantID, pathID, sessionID, turnID, submitted, modelID)
		stale = grade == nil && rejectedAs(ruled, staleCard)
		opening.Steps = append(opening.Steps, ruled...)
	}
	if declined := skip.Normalize(); declined != nil {
		dropped, steps := s.dropCardQuestion(ctx, tenantID, pathID, sessionID, turnID, declined)
		skipped = dropped
		opening.Steps = append(opening.Steps, steps...)
	}
	opening.Snapshot, err = s.snapshot(ctx, tenantID, pathID, sessionID)
	if err != nil {
		return nil, err
	}
	opening.Seed = mastery.OpeningSeed(stale, skipped, grade)
	return opening, nil
}

// gradeCardAnswer rules on the answer the learner submitted on their card, by
// the tool the tutor would call. The ruling is the mastery_grade payload, and
// the step it is published as. A card that was already completed rejects the
// reply rather than showing it an earlier attempt's verdict.
func (s *masteryService) gradeCardAnswer(ctx context.Context, tenantID uint64, pathID,
	sessionID, turnID string, answer *types.MasteryCardAnswer, modelID string,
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
	outcome, err := s.Grade(ctx, tenantID, pathID, args, modelID)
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

// rulingStep is one ruling as the turn keeps it: a tool result under the
// engine's own call id, so it is published like any other and left out of
// what the model is handed back as its own calls.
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
// the goal in their own words, and the knowledge base it draws on.
func (s *masteryService) identity(ctx context.Context, path *types.MasteryPath,
) mastery.StatusIdentity {
	identity := mastery.StatusIdentity{
		PathID: path.ID, PathName: path.Name, Goal: path.Goal,
		Sources: []map[string]any{{
			"id": path.KnowledgeBaseID, "kind": "knowledge_base", "available": false,
		}},
	}
	if kb, err := s.knowledgeBases.GetKnowledgeBaseByID(ctx, path.KnowledgeBaseID); err == nil && kb != nil {
		identity.Sources = []map[string]any{{
			"id": kb.ID, "kind": "knowledge_base", "label": kb.Name, "available": true,
		}}
	}
	return identity
}
