package mastery

/*
The durable lifecycle of one learner-facing mastery interaction: register,
await, answer, grade, abandon.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/service.py (register_question,
mark_question_awaiting, record_question_answer, grade_interaction,
_evaluate_question, abandon_active_question, defer_objective, the interaction
errors) and the interaction half of deeptutor/learning/storage.py
(LearningTransaction). Question groups, visual practice and source contracts
are not ported.

The chat runtime may disappear at any point; this state is the source of
truth for whether a question still needs an answer or has already been
graded. Terminal interactions are retained for idempotent retries and audit
history.

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

import (
	"encoding/json"
	"errors"
	"fmt"
)

// InteractionStatus is the durable lifecycle of one mastery interaction.
type InteractionStatus string

// The five states, in canonical spelling.
const (
	InteractionRegistered    InteractionStatus = "registered"
	InteractionAwaitingInput InteractionStatus = "awaiting_input"
	InteractionAnswered      InteractionStatus = "answered"
	InteractionGraded        InteractionStatus = "graded"
	InteractionAbandoned     InteractionStatus = "abandoned"
)

// InteractionActive lists the states an interaction can still be acted on.
var InteractionActive = []InteractionStatus{
	InteractionRegistered, InteractionAwaitingInput, InteractionAnswered,
}

var interactionTransitions = map[InteractionStatus]map[InteractionStatus]bool{
	InteractionRegistered: {
		InteractionRegistered: true, InteractionAwaitingInput: true, InteractionAnswered: true,
		InteractionGraded: true, InteractionAbandoned: true,
	},
	InteractionAwaitingInput: {
		InteractionAwaitingInput: true, InteractionAnswered: true,
		InteractionGraded: true, InteractionAbandoned: true,
	},
	InteractionAnswered: {
		InteractionAnswered: true, InteractionGraded: true, InteractionAbandoned: true,
	},
	InteractionGraded:    {InteractionGraded: true},
	InteractionAbandoned: {InteractionAbandoned: true},
}

// IsActiveInteraction reports whether an interaction in this status is still
// open for the learner or the tutor.
func IsActiveInteraction(status InteractionStatus) bool {
	return status == InteractionRegistered || status == InteractionAwaitingInput ||
		status == InteractionAnswered
}

// CanTransition reports whether an interaction may move from current to next.
// Terminal states only lead to themselves.
func CanTransition(current, next InteractionStatus) bool {
	return interactionTransitions[current][next]
}

// Interaction is a persisted question/answer transaction for a path.
type Interaction struct {
	InteractionID string            `json:"interaction_id"`
	PathID        string            `json:"path_id"`
	Question      *PendingQuestion  `json:"question"`
	Status        InteractionStatus `json:"status"`
	SessionID     string            `json:"session_id"`
	TurnID        string            `json:"turn_id"`
	UserAnswer    string            `json:"user_answer"`
	Answers       map[string]string `json:"answers"`
	Result        map[string]any    `json:"result"`
	CreatedAt     float64           `json:"created_at"`
	UpdatedAt     float64           `json:"updated_at"`
}

// NewInteraction builds a registered interaction around one posed
// question; now is its creation time.
func NewInteraction(pathID string, question *PendingQuestion, sessionID, turnID string,
	now float64,
) *Interaction {
	return &Interaction{
		InteractionID: question.QuestionID,
		PathID:        pathID,
		Question:      question,
		Status:        InteractionRegistered,
		SessionID:     sessionID,
		TurnID:        turnID,
		Answers:       map[string]string{},
		Result:        map[string]any{},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// InteractionError is an invalid durable question lifecycle transition.
type InteractionError struct {
	Message string
	// Rejection is how a card's reply reads the error (see turn.go): empty
	// when it is none of the reasons a card knows.
	Rejection string
}

func (e *InteractionError) Error() string { return e.Message }

// NoPendingInteractionError is grading or resuming without an outstanding
// question.
type NoPendingInteractionError struct {
	Message string
}

func (e *NoPendingInteractionError) Error() string { return e.Message }

// StaleInteractionError is a caller submitting an answer for a superseded
// question.
type StaleInteractionError struct {
	SubmittedID string
	CurrentID   string
}

func (e *StaleInteractionError) Error() string {
	return fmt.Sprintf("Question %s is no longer pending; answer %s instead",
		pyReprOf(e.SubmittedID), pyReprOf(e.CurrentID))
}

// TransitionError is the store refusing a status change the lifecycle does
// not allow: a graded or abandoned interaction never reopens under its id.
type TransitionError struct {
	From, To InteractionStatus
}

func (e *TransitionError) Error() string {
	return fmt.Sprintf("Invalid mastery interaction transition: %s -> %s", e.From, e.To)
}

// InteractionTx is what the lifecycle sees of one storage transaction: the
// path's aggregate, its interaction rows, and the change marker the store
// commits with one revision bump — or rolls back, when the lifecycle returns
// an error.
type InteractionTx interface {
	// Progress is the path aggregate of this transaction.
	Progress() *LearningProgress
	// Now is the transaction's clock.
	Now() float64
	// GetInteraction is the interaction with that id, nil when there is none.
	GetInteraction(interactionID string) *Interaction
	// ActiveInteraction is the latest interaction still open, nil when none is.
	ActiveInteraction() *Interaction
	// PutInteraction stores an interaction. It refuses a transition the
	// lifecycle does not allow and stamps the row's update time.
	PutInteraction(interaction *Interaction) error
	// AbandonActiveInteractions abandons every open interaction and returns
	// how many there were.
	AbandonActiveInteractions() (int, error)
	// Touch marks the aggregate changed, so the store saves it.
	Touch()
	// Emit records a public event of this transaction. EmitEvent is what it
	// does.
	Emit(eventType string, payload map[string]any, sessionID, turnID string)
	// PendingExplanations are the explanations clarification requests are
	// waiting to have completed, oldest first.
	PendingExplanations() []*PendingClarification
	// SetPendingExplanations replaces them. They are kept even when nothing
	// else changed, and never count as a change on their own.
	SetPendingExplanations(records []*PendingClarification)
}

// UnmarshalJSON reads a stored interaction the way the upstream model does:
// the question is required and validated, the status has to be one of the
// five, and the tables are empty rather than null.
func (i *Interaction) UnmarshalJSON(data []byte) error {
	type alias Interaction
	record := alias{}
	if err := json.Unmarshal(data, &record); err != nil {
		return err
	}
	if record.Question == nil {
		return errors.New("question is required")
	}
	if record.Status == "" {
		record.Status = InteractionRegistered
	}
	if !knownInteractionStatus(record.Status) {
		return fmt.Errorf("unknown interaction status %q", record.Status)
	}
	if record.Answers == nil {
		record.Answers = map[string]string{}
	}
	if record.Result == nil {
		record.Result = map[string]any{}
	}
	*i = Interaction(record)
	return nil
}

// MarshalJSON writes the interaction's tables as empty rather than null, so
// the same interaction hashes the same however it was loaded.
func (i Interaction) MarshalJSON() ([]byte, error) {
	type alias Interaction
	record := alias(i)
	if record.Answers == nil {
		record.Answers = map[string]string{}
	}
	if record.Result == nil {
		record.Result = map[string]any{}
	}
	return json.Marshal(record)
}

func knownInteractionStatus(status InteractionStatus) bool {
	switch status {
	case InteractionRegistered, InteractionAwaitingInput, InteractionAnswered,
		InteractionGraded, InteractionAbandoned:
		return true
	}
	return false
}

// ── register ─────────────────────────────────────────────────────────────────

// Pending actions a mastery_quiz call may take towards the open question.
const (
	PendingRetain  = "retain"
	PendingReplace = "replace"
	PendingResume  = "resume"
)

// RegisterParams is how one question is registered.
type RegisterParams struct {
	// PendingAction is retain (the default, also when left empty), replace,
	// or resume.
	PendingAction string
	// ReplaceQuestionID is the currently pending question a replacement
	// retires.
	ReplaceQuestionID string
	// ResumeQuestionID is the pending question a resume re-presents.
	ResumeQuestionID string
	SessionID        string
	TurnID           string
}

// RegisterQuestion atomically registers one outstanding question, and reports
// whether it was created. Retrying within the same session returns the
// existing interaction. A validated question from a different session
// archives the old pending interaction; previously committed answers must be
// assessed first. pending is nil for a resume.
func RegisterQuestion(tx InteractionTx, pending *PendingQuestion, params RegisterParams,
) (*Interaction, bool, error) {
	action := params.PendingAction
	if action == "" {
		action = PendingRetain
	}
	if action != PendingRetain && action != PendingReplace && action != PendingResume {
		return nil, false, &InteractionError{
			Message: "pending_action must be retain, replace or resume",
		}
	}
	switch action {
	case PendingResume:
		if pending != nil || params.ReplaceQuestionID != "" || params.ResumeQuestionID == "" {
			return nil, false, &InteractionError{
				Message: "Resume needs only the exact pending parent question_id",
			}
		}
	default:
		if pending == nil || params.ResumeQuestionID != "" {
			return nil, false, &InteractionError{
				Message: "A new question contract cannot include resume_question_id",
			}
		}
	}

	progress := tx.Progress()
	active := tx.ActiveInteraction()
	if active == nil {
		if legacy := interactionFromLegacyPending(progress, params.SessionID, params.TurnID, tx.Now()); legacy != nil {
			persisted := tx.GetInteraction(legacy.InteractionID)
			switch {
			case persisted != nil &&
				(persisted.Status == InteractionGraded || persisted.Status == InteractionAbandoned):
				// Repair a legacy aggregate whose compatibility field survived
				// after the durable interaction completed.
				progress.PendingQuestion = nil
				tx.Touch()
			case persisted != nil:
				active = persisted
			default:
				if err := tx.PutInteraction(legacy); err != nil {
					return nil, false, err
				}
				active = legacy
			}
		}
	}
	if action == PendingResume {
		if active == nil || active.InteractionID != params.ResumeQuestionID {
			return nil, false, staleInteraction(params.ResumeQuestionID, active)
		}
		if !IsActiveInteraction(active.Status) {
			return nil, false, &InteractionError{
				Message: "This question is no longer awaiting input; refresh mastery_status",
			}
		}
		known := knownObjectiveIDs(progress)
		graded := gradedQuestionIDs(active)
		if unreviewedAnswers(active, graded) {
			return nil, false, &InteractionError{
				Message: "Grade the committed answers before re-presenting the remaining card",
			}
		}
		if !graded[active.Question.QuestionID] {
			if _, ok := known[active.Question.KnowledgePointID]; !ok {
				return nil, false, &InteractionError{
					Message: "The pending objective changed; refresh mastery_status",
				}
			}
		}
		return active, false, nil
	}
	newSession := active != nil && params.SessionID != "" && active.SessionID != "" &&
		active.SessionID != params.SessionID
	if active != nil && newSession {
		if unreviewedAnswers(active, reviewedQuestionIDs(active)) ||
			(active.Status == InteractionAnswered &&
				!unresolvedChoiceReply(active.Question, active.UserAnswer)) {
			return nil, false, &InteractionError{
				Message: "Assess the previous session's committed answers before starting a new question.",
			}
		}
	}
	if active != nil && action == PendingRetain && !newSession {
		return active, false, nil
	}
	if action == PendingReplace && (active == nil || active.InteractionID != params.ReplaceQuestionID) {
		return nil, false, staleInteraction(params.ReplaceQuestionID, active)
	}
	known := knownObjectiveIDs(progress)
	if _, ok := known[pending.KnowledgePointID]; !ok {
		return nil, false, &InteractionError{Message: fmt.Sprintf(
			"Unknown objective %s; refresh mastery_status", pyReprOf(pending.KnowledgePointID))}
	}
	// The question's source evidence is its registration snapshot: there is
	// no lesson packet to validate against in this build.
	pending.AssistanceContext = map[string]string{"session_id": params.SessionID, "turn_id": params.TurnID}
	pending.CreatedAt = tx.Now()
	ApplySourceAssistance(progress, pending)
	// A question whose key the route the learner read already states shows
	// nothing they could not read off their own route: it is practice with
	// the answer in view, never an independent attempt (see QuestionKeySeen).
	if QuestionKeySeen(progress, pending) {
		pending.KeySeen = true
		pending.AssistanceUsed = true
	}

	if active != nil {
		active.Status = InteractionAbandoned
		if err := tx.PutInteraction(active); err != nil {
			return nil, false, err
		}
		reason := "explicit_replacement"
		if newSession {
			reason = "new_session"
		}
		tx.Emit("interaction.abandoned", map[string]any{
			"interaction_id": active.InteractionID,
			"reason":         reason,
			"replacement_id": pending.QuestionID,
		}, params.SessionID, params.TurnID)
	}

	interaction := NewInteraction(progress.BookID, pending, params.SessionID, params.TurnID, tx.Now())
	progress.PendingQuestion = pending
	delete(progress.DeferredObjectives, pending.KnowledgePointID)
	if err := tx.PutInteraction(interaction); err != nil {
		return nil, false, err
	}
	tx.Emit("interaction.registered", map[string]any{
		"interaction_id":     interaction.InteractionID,
		"knowledge_point_id": pending.KnowledgePointID,
		"question":           PublicPendingQuestionOf(pending).ToDict(),
	}, params.SessionID, params.TurnID)
	return interaction, true, nil
}

func staleInteraction(submittedID string, active *Interaction) error {
	currentID := ""
	if active != nil {
		currentID = active.InteractionID
	}
	return &StaleInteractionError{SubmittedID: submittedID, CurrentID: currentID}
}

func interactionFromLegacyPending(progress *LearningProgress, sessionID, turnID string, now float64,
) *Interaction {
	pending := progress.PendingQuestion
	if pending == nil {
		return nil
	}
	return NewInteraction(progress.BookID, pending, sessionID, turnID, now)
}

func knownObjectiveIDs(progress *LearningProgress) map[string]bool {
	known := map[string]bool{}
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			known[kp.ID] = true
		}
	}
	return known
}

// gradedQuestionIDs are the questions of a group interaction whose verdict is
// final.
func gradedQuestionIDs(interaction *Interaction) map[string]bool {
	graded := map[string]bool{}
	for _, row := range asList(interaction.Result["results"]) {
		if record, ok := row.(map[string]any); ok && record["final"] != false {
			graded[asString(record["question_id"])] = true
		}
	}
	return graded
}

// reviewedQuestionIDs are the questions of a group interaction that carry a
// verdict, final or not.
func reviewedQuestionIDs(interaction *Interaction) map[string]bool {
	reviewed := map[string]bool{}
	for _, row := range asList(interaction.Result["results"]) {
		if record, ok := row.(map[string]any); ok {
			reviewed[asString(record["question_id"])] = true
		}
	}
	return reviewed
}

func unreviewedAnswers(interaction *Interaction, reviewed map[string]bool) bool {
	for questionID := range interaction.Answers {
		if !reviewed[questionID] {
			return true
		}
	}
	return false
}

// unresolvedChoiceReply reports a reply to a choice question that names no
// definite option: clarifying prose rather than a pick.
func unresolvedChoiceReply(question *PendingQuestion, reply string) bool {
	return question.QuestionType == "choice" && len(question.ChoiceMap()) > 0 &&
		!IsReadableChoiceAnswer(reply, question.ChoiceMap())
}

// ── await, answer ────────────────────────────────────────────────────────────

// MarkQuestionAwaiting persists that an interaction card has been presented
// to the learner. The result is nil when no interaction is open.
func MarkQuestionAwaiting(tx InteractionTx, interactionID, sessionID, turnID string,
) (*Interaction, error) {
	var interaction *Interaction
	if interactionID != "" {
		interaction = tx.GetInteraction(interactionID)
	} else {
		interaction = tx.ActiveInteraction()
	}
	if interaction == nil {
		active := tx.ActiveInteraction()
		if active != nil && interactionID != "" {
			return nil, staleInteraction(interactionID, active)
		}
		interaction = interactionFromLegacyPending(tx.Progress(), sessionID, turnID, tx.Now())
		if interaction == nil {
			return nil, nil
		}
		if interactionID != "" && interaction.InteractionID != interactionID {
			return nil, staleInteraction(interactionID, interaction)
		}
	}
	if interaction.Status == InteractionRegistered {
		interaction.Status = InteractionAwaitingInput
		if sessionID != "" {
			interaction.SessionID = sessionID
		}
		if turnID != "" {
			interaction.TurnID = turnID
		}
		if err := tx.PutInteraction(interaction); err != nil {
			return nil, err
		}
		tx.Emit("interaction.awaiting_input", map[string]any{
			"interaction_id": interaction.InteractionID,
		}, interaction.SessionID, interaction.TurnID)
	}
	return interaction, nil
}

// RecordQuestionAnswer durably records a reply before the model gets another
// reasoning round. The result is nil when no interaction is open.
func RecordQuestionAnswer(tx InteractionTx, answer, interactionID, sessionID, turnID string,
) (*Interaction, error) {
	var interaction *Interaction
	if interactionID != "" {
		interaction = tx.GetInteraction(interactionID)
	} else {
		interaction = tx.ActiveInteraction()
	}
	if interaction == nil {
		active := tx.ActiveInteraction()
		if active != nil && interactionID != "" {
			return nil, staleInteraction(interactionID, active)
		}
		interaction = interactionFromLegacyPending(tx.Progress(), sessionID, turnID, tx.Now())
	}
	if interaction == nil {
		return nil, nil
	}
	if interactionID != "" && interaction.InteractionID != interactionID {
		return nil, staleInteraction(interactionID, interaction)
	}
	// A composer follow-up stays in chat until the learner picks an option.
	if unresolvedChoiceReply(interaction.Question, answer) {
		return interaction, nil
	}
	switch {
	case interaction.Status == InteractionRegistered || interaction.Status == InteractionAwaitingInput:
		interaction.Status = InteractionAnswered
		interaction.UserAnswer = pyTruthyDefault(answer, "")
		if sessionID != "" {
			interaction.SessionID = sessionID
		}
		if turnID != "" {
			interaction.TurnID = turnID
		}
		if err := tx.PutInteraction(interaction); err != nil {
			return nil, err
		}
		tx.Emit("interaction.answered", map[string]any{
			"interaction_id": interaction.InteractionID,
		}, interaction.SessionID, interaction.TurnID)
	case interaction.Status == InteractionAnswered && interaction.Result["final"] == false:
		tx.Emit("assessment.revised", map[string]any{
			"question_id":     interaction.InteractionID,
			"previous_answer": interaction.UserAnswer,
			"previous_result": interaction.Result,
		}, sessionID, turnID)
		interaction.UserAnswer = pyTruthyDefault(answer, "")
		if sessionID != "" {
			interaction.SessionID = sessionID
		}
		if turnID != "" {
			interaction.TurnID = turnID
		}
		if err := tx.PutInteraction(interaction); err != nil {
			return nil, err
		}
	case interaction.Status == InteractionAnswered && interaction.Question.QuestionType == "choice":
		// Recover from a prior unreadable composer commit: a later readable
		// pick may replace the stalled answer.
		options := interaction.Question.ChoiceMap()
		incoming := pyTruthyDefault(answer, "")
		if !IsReadableChoiceAnswer(interaction.UserAnswer, options) &&
			IsReadableChoiceAnswer(incoming, options) {
			interaction.UserAnswer = incoming
			if sessionID != "" {
				interaction.SessionID = sessionID
			}
			if turnID != "" {
				interaction.TurnID = turnID
			}
			if err := tx.PutInteraction(interaction); err != nil {
				return nil, err
			}
			tx.Emit("interaction.answered", map[string]any{
				"interaction_id": interaction.InteractionID,
			}, interaction.SessionID, interaction.TurnID)
		}
	}
	return interaction, nil
}

// ── grade ────────────────────────────────────────────────────────────────────

// Assessment is what a round of judging produced outside the transaction, to
// be fenced at commit: the interaction as it was judged, the objectives as
// they were, and the verdicts.
type Assessment struct {
	// State is the fingerprint of the interaction as judged.
	State string
	// Objectives maps each judged knowledge point to its fingerprint.
	Objectives map[string]string
	// Verdicts holds a receipt per question id.
	Verdicts map[string]map[string]any
	// Reasoning is what the judge made of a right answer's independence,
	// nil when nothing about it was ruled on (see verification.go).
	Reasoning *ReasoningVerdict
}

// GradeInteractionParams is how one interaction is graded.
type GradeInteractionParams struct {
	Answer     string
	QuestionID string
	// Rationale is what the learner wrote beside the option they confirmed.
	// It is never graded as the answer: it is what the ruling reads for
	// whether a right answer showed understanding (see verification.go).
	Rationale string
	// AnswerForGrading is the answer to compare when it differs from the one
	// shown (a choice resolved to its label for a legacy question).
	AnswerForGrading *string
	// ExpectedAnswer overrides the stored key when given.
	ExpectedAnswer *string
	// ResolvedChoiceOptions are option bodies recovered for a legacy question.
	ResolvedChoiceOptions []OptionPair
	Scheduler             *SpacedRepetitionScheduler
	SessionID             string
	TurnID                string
	Assessment            *Assessment
}

// GradeInteraction grades and resolves an interaction in one idempotent
// transaction, and reports whether the stored result was replayed. A retry
// carrying the same question id returns the stored result and never appends
// a second attempt.
func GradeInteraction(tx InteractionTx, params GradeInteractionParams) (*Interaction, bool, error) {
	questionID := params.QuestionID
	var interaction *Interaction
	if questionID != "" {
		interaction = tx.GetInteraction(questionID)
	} else {
		interaction = tx.ActiveInteraction()
	}
	if interaction == nil {
		legacy := interactionFromLegacyPending(tx.Progress(), params.SessionID, params.TurnID, tx.Now())
		if legacy != nil && (questionID == "" || legacy.InteractionID == questionID) {
			interaction = legacy
			if err := tx.PutInteraction(interaction); err != nil {
				return nil, false, err
			}
		}
	}
	if interaction == nil {
		if active := tx.ActiveInteraction(); active != nil && questionID != "" {
			return nil, false, staleInteraction(questionID, active)
		}
		return nil, false, &NoPendingInteractionError{Message: "No question is awaiting an answer"}
	}
	if questionID != "" && interaction.InteractionID != questionID {
		return nil, false, staleInteraction(questionID, interaction)
	}
	if interaction.Status == InteractionGraded {
		return interaction, true, nil
	}
	if interaction.Status == InteractionAbandoned {
		return nil, false, &NoPendingInteractionError{Message: "The question was abandoned"}
	}
	if params.Assessment != nil {
		state, err := Fingerprint(interaction)
		if err != nil {
			return nil, false, err
		}
		if state != params.Assessment.State || !objectivesUnchanged(tx.Progress(), params.Assessment.Objectives) {
			return nil, false, &InteractionError{
				Message: "The question, answer or objective changed during assessment; retry.",
			}
		}
	}
	// receipt is the verdict a round of judging issued, nil when the grade
	// is the exact grader's own.
	var receipt map[string]any
	if params.Assessment != nil {
		if judged, ok := params.Assessment.Verdicts[interaction.Question.QuestionID]; ok {
			receipt = judged
		}
	}
	rawAnswer, isCorrect, err := EvaluateQuestion(tx, interaction, params, receipt)
	if err != nil {
		return nil, false, err
	}
	pending := interaction.Question
	if progress := tx.Progress(); progress.PendingQuestion != nil &&
		progress.PendingQuestion.QuestionID == pending.QuestionID && receipt["final"] != false {
		progress.PendingQuestion = nil
	}
	final := receipt["final"] != false
	interaction.Status = InteractionGraded
	if !final {
		interaction.Status = InteractionAnswered
	}
	interaction.UserAnswer = rawAnswer
	if params.SessionID != "" {
		interaction.SessionID = params.SessionID
	}
	if params.TurnID != "" {
		interaction.TurnID = params.TurnID
	}
	result := map[string]any{
		"is_correct":         isCorrect,
		"knowledge_point_id": pending.KnowledgePointID,
		"independent":        QuestionIndependent(pending),
	}
	for key, value := range receipt {
		result[key] = value
	}
	var reasoning *ReasoningVerdict
	if params.Assessment != nil {
		reasoning = params.Assessment.Reasoning
	}
	for key, value := range ApplyVerification(tx.Progress(), pending, isCorrect, final, reasoning, tx.Now()) {
		result[key] = value
	}
	interaction.Result = result
	if err := tx.PutInteraction(interaction); err != nil {
		return nil, false, err
	}
	// A verdict that is not final is practice, not an attempt: nothing was
	// learned from it, so no evidence is announced for it either.
	practice := "attempt.recorded"
	if receipt["result"] == string(VerdictUngraded) {
		practice = "practice.ungraded"
	}
	tx.Emit(practice, map[string]any{
		"interaction_id":     interaction.InteractionID,
		"knowledge_point_id": pending.KnowledgePointID,
		"is_correct":         isCorrect,
	}, interaction.SessionID, interaction.TurnID)
	if practice == "attempt.recorded" {
		if evidence := tx.Progress().LearningEvidence; len(evidence) > 0 {
			if latest := evidence[len(evidence)-1]; latest.KnowledgePointID == pending.KnowledgePointID {
				tx.Emit("evidence.recorded", map[string]any{
					"knowledge_point_id": latest.KnowledgePointID,
					"assessment_type":    latest.AssessmentType,
					"result":             latest.Result,
					"quality":            latest.Quality,
				}, interaction.SessionID, interaction.TurnID)
			}
		}
	}
	tx.Emit("interaction.graded", copyAnyMap(interaction.Result), interaction.SessionID, interaction.TurnID)
	return interaction, false, nil
}

func objectivesUnchanged(progress *LearningProgress, judged map[string]string) bool {
	for kpID, fingerprint := range judged {
		current, err := ObjectiveFingerprint(progress, kpID)
		if err != nil || current != fingerprint {
			return false
		}
	}
	return true
}

// EvaluateQuestion is the leaf grader: it applies the grade to the aggregate
// and never commits separately. It returns the answer as shown on the card,
// whether it was right (nil when no final verdict was issued), and an error
// for a grade the aggregate refuses. verdict is the receipt a judge issued;
// nil or empty means the exact grader's own verdict is the grade.
func EvaluateQuestion(tx InteractionTx, interaction *Interaction, params GradeInteractionParams,
	verdict map[string]any,
) (string, *bool, error) {
	hasVerdict := len(verdict) > 0
	progress := tx.Progress()
	pending := interaction.Question
	ApplySourceAssistance(progress, pending)
	rawAnswer := pyTruthyDefault(params.Answer, "")
	gradedAnswer := rawAnswer
	if params.AnswerForGrading != nil {
		gradedAnswer = *params.AnswerForGrading
	}
	if interaction.Status == InteractionAnswered {
		stored := interaction.UserAnswer
		if pending.QuestionType == "choice" {
			options := pending.ChoiceMap()
			switch {
			case IsReadableChoiceAnswer(stored, options):
				rawAnswer = stored
			case IsReadableChoiceAnswer(rawAnswer, options):
				// A prior unreadable commit is replaced by this readable
				// answer, and storage is rewritten with it.
				interaction.UserAnswer = rawAnswer
			default:
				rawAnswer = stored
			}
			if HasOptionBodies(options) {
				if label := ResolveChoiceSubmission(rawAnswer, options); label != "" {
					gradedAnswer = label
				} else {
					gradedAnswer = rawAnswer
				}
			} else if params.AnswerForGrading == nil {
				gradedAnswer = rawAnswer
			} else {
				gradedAnswer = *params.AnswerForGrading
			}
		} else {
			rawAnswer = stored
			gradedAnswer = rawAnswer
		}
	}
	authoritativeAnswer := pending.ExpectedAnswer
	if params.ExpectedAnswer != nil {
		authoritativeAnswer = *params.ExpectedAnswer
	}
	if pending.QuestionType == "choice" && len(params.ResolvedChoiceOptions) > 0 {
		// Bodies recovered for a legacy question: store them in the structured
		// form so nothing has to recover them again.
		options := make([]*PendingOption, 0, len(params.ResolvedChoiceOptions))
		for _, pair := range params.ResolvedChoiceOptions {
			options = append(options, &PendingOption{Label: pair.Label, Body: pair.Body})
		}
		pending.Options = options
		pending.ExpectedAnswer = authoritativeAnswer
		interaction.Question = pending
	}
	var isCorrect *bool
	if !hasVerdict || verdict["final"] != false {
		correct, err := ApplyGrade(progress, GradeParams{
			QuestionID:       pending.QuestionID,
			KnowledgePointID: pending.KnowledgePointID,
			ModuleID:         pending.ModuleID,
			UserAnswer:       gradedAnswer,
			ExpectedAnswer:   authoritativeAnswer,
			QuestionType:     pending.QuestionType,
			SessionID:        params.SessionID,
			TurnID:           params.TurnID,
			VisualContext:    pending.VisualContext,
			AssistanceUsed:   pending.AssistanceUsed,
			Verdict:          verdictForGrade(verdict),
		}, params.Scheduler, tx.Now())
		if err != nil {
			return "", nil, err
		}
		isCorrect = &correct
	}
	if hasVerdict {
		if value, ok := verdict["is_correct"].(bool); ok {
			isCorrect = &value
		} else {
			isCorrect = nil
		}
	}
	return rawAnswer, isCorrect, nil
}

// verdictForGrade is the Verdict a receipt stands for; _apply_grade reads a
// verdict's result, confidence and feedback and nothing else.
func verdictForGrade(receipt map[string]any) *Verdict {
	if len(receipt) == 0 {
		return nil
	}
	result, _ := receipt["result"].(string)
	confidence, _ := receipt["confidence"].(float64)
	feedback, _ := receipt["feedback"].(string)
	return &Verdict{Result: VerdictResult(result), Confidence: confidence, Feedback: feedback}
}

// ── abandon, defer ───────────────────────────────────────────────────────────

// AbandonActiveQuestion drops the outstanding question so the path can move
// on, and reports whether anything was outstanding. A posed question outranks
// everything in next_objective and blocks another from being posed, which is
// what keeps the gate honest — but also means a question the learner can no
// longer answer would stall the path with no way out short of resetting all
// progress. Abandoning is deliberately explicit rather than automatic.
func AbandonActiveQuestion(tx InteractionTx) (bool, error) {
	interaction := tx.ActiveInteraction()
	abandonedCount, err := tx.AbandonActiveInteractions()
	if err != nil {
		return false, err
	}
	abandoned := abandonedCount > 0
	progress := tx.Progress()
	if progress.PendingQuestion != nil {
		progress.PendingQuestion = nil
		abandoned = true
	}
	if !abandoned {
		return false, nil
	}
	tx.Touch()
	interactionID := ""
	if interaction != nil {
		interactionID = interaction.InteractionID
	}
	tx.Emit("interaction.abandoned", map[string]any{"interaction_id": interactionID}, "", "")
	return true, nil
}

// DeferObjectiveIn skips an objective for now without recording mastery, and
// abandons its outstanding question. With an empty kpID the pending question's
// objective (or the next objective) is deferred. The note is stored on the
// objective, stripped and cut to 500 characters.
func DeferObjectiveIn(tx InteractionTx, kpID, note, sessionID, turnID string) (map[string]any, error) {
	progress := tx.Progress()
	progress.EnsureMaps()
	targetID := PyStrip(kpID)
	if targetID == "" {
		if pending := progress.PendingQuestion; pending != nil {
			targetID = pending.KnowledgePointID
		} else {
			targetID = NextObjective(progress, tx.Now(), "").KnowledgePointID
		}
	}
	kp, _, _ := FindKnowledgePoint(progress, targetID)
	if kp == nil {
		return nil, &InteractionError{Message: fmt.Sprintf(
			"Unknown objective %s", pyReprOf(targetID))}
	}
	if IsMastered(progress, kp) {
		return nil, &InteractionError{Message: fmt.Sprintf(
			"%s is already mastered, so there is nothing to defer", pyReprOf(kp.Name))}
	}
	abandoned := false
	if pending := progress.PendingQuestion; pending != nil && coversObjective(pending, targetID) {
		progress.PendingQuestion = nil
		abandoned = true
	}
	if active := tx.ActiveInteraction(); active != nil && coversObjective(active.Question, targetID) {
		if _, err := tx.AbandonActiveInteractions(); err != nil {
			return nil, err
		}
		abandoned = true
	}
	storedNote := clampRunes(PyStrip(note), 500)
	progress.DeferredObjectives[targetID] = &DeferredObjective{
		KnowledgePointID: targetID,
		Note:             storedNote,
		CreatedAt:        tx.Now(),
	}
	tx.Touch()
	tx.Emit("objective.deferred", map[string]any{
		"knowledge_point_id": targetID,
		"note":               storedNote,
		"abandoned_question": abandoned,
	}, sessionID, turnID)
	return map[string]any{
		"knowledge_point_id": targetID,
		"abandoned_question": abandoned,
	}, nil
}

// coversObjective reports whether a question, or any leaf of it, tests the
// objective.
func coversObjective(question *PendingQuestion, kpID string) bool {
	if len(question.Questions) > 0 {
		for _, leaf := range question.Questions {
			if coversObjective(leaf, kpID) {
				return true
			}
		}
		return false
	}
	return question.KnowledgePointID == kpID
}
