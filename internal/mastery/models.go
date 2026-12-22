package mastery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"unicode/utf8"
)

/*
Deterministic engine types for a mastery path: knowledge points, modules,
attempts, evidence, review state, pending questions, and the learner profile
around the aggregate root.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/models.py, commit a3bbcc70b (v1.7.5). Pydantic models
become JSON-tagged structs with the same field names, so aggregates
serialize to the same documents; validation runs in constructors and on
deserialization. Timestamps are explicit Unix seconds — nothing here reads
the clock.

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

// KnowledgeType classifies a knowledge point; the type selects its gate.
type KnowledgeType string

// The four knowledge types, in the engine's canonical spelling.
const (
	KnowledgeMemory    KnowledgeType = "memory"
	KnowledgeConcept   KnowledgeType = "concept"
	KnowledgeProcedure KnowledgeType = "procedure"
	KnowledgeDesign    KnowledgeType = "design"
)

// knowledgeTypeLegacy maps pre-Mastery-Path Chinese labels still found in
// persisted outlines.
var knowledgeTypeLegacy = map[string]KnowledgeType{
	"记忆型": KnowledgeMemory,
	"概念型": KnowledgeConcept,
	"程序型": KnowledgeProcedure,
	"设计型": KnowledgeDesign,
}

// ParseKnowledgeType accepts canonical values and legacy Chinese aliases.
func ParseKnowledgeType(value string) (KnowledgeType, error) {
	kt := KnowledgeType(value)
	switch kt {
	case KnowledgeMemory, KnowledgeConcept, KnowledgeProcedure, KnowledgeDesign:
		return kt, nil
	}
	if mapped, ok := knowledgeTypeLegacy[value]; ok {
		return mapped, nil
	}
	return "", fmt.Errorf("unknown knowledge type %q", value)
}

// MarshalJSON emits the canonical string value.
func (k KnowledgeType) MarshalJSON() ([]byte, error) { return json.Marshal(string(k)) }

// UnmarshalJSON accepts canonical values and legacy Chinese aliases.
func (k *KnowledgeType) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed, err := ParseKnowledgeType(raw)
	if err != nil {
		return err
	}
	*k = parsed
	return nil
}

// UnmarshalText reads a knowledge type standing as a map key, which
// encoding/json never routes through UnmarshalJSON: without it a legacy alias
// in key position ("记忆型") would stay an unvalidated raw string.
func (k *KnowledgeType) UnmarshalText(text []byte) error {
	parsed, err := ParseKnowledgeType(string(text))
	if err != nil {
		return err
	}
	*k = parsed
	return nil
}

// ErrorType is the coarse taxonomy for a wrong answer.
type ErrorType string

// The four error types, in the engine's canonical spelling.
const (
	ErrorStructural    ErrorType = "structural"
	ErrorDeviation     ErrorType = "deviation"
	ErrorApplication   ErrorType = "application"
	ErrorMetacognitive ErrorType = "metacognitive"
)

var errorTypeLegacy = map[string]ErrorType{
	"知识结构性": ErrorStructural,
	"理解偏差型": ErrorDeviation,
	"应用错误":  ErrorApplication,
	"元认知型":  ErrorMetacognitive,
}

// ParseErrorType accepts canonical values and legacy Chinese aliases.
func ParseErrorType(value string) (ErrorType, error) {
	et := ErrorType(value)
	switch et {
	case ErrorStructural, ErrorDeviation, ErrorApplication, ErrorMetacognitive:
		return et, nil
	}
	if mapped, ok := errorTypeLegacy[value]; ok {
		return mapped, nil
	}
	return "", fmt.Errorf("unknown error type %q", value)
}

// MarshalJSON emits the canonical string value.
func (e ErrorType) MarshalJSON() ([]byte, error) { return json.Marshal(string(e)) }

// UnmarshalJSON accepts canonical values and legacy Chinese aliases.
func (e *ErrorType) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed, err := ParseErrorType(raw)
	if err != nil {
		return err
	}
	*e = parsed
	return nil
}

// LearningStage is one step of the Mastery Path loop: diagnose once, then per
// knowledge point teach and check understanding, then practice the module,
// diagnose errors, and schedule spaced review.
type LearningStage string

// The stages of the loop, in canonical spelling.
const (
	StageDiagnostic     LearningStage = "diagnostic"
	StageExplain        LearningStage = "explain"
	StageFeynmanCheck   LearningStage = "feynman_check"
	StagePractice       LearningStage = "practice"
	StageErrorDiagnosis LearningStage = "error_diagnosis"
	StageReview         LearningStage = "review"
	StageCompleted      LearningStage = "completed"
)

// stageLegacy maps stages removed in the Mastery Path simplification onto the
// nearest surviving stage so older persisted progress still deserializes.
var stageLegacy = map[string]LearningStage{
	"diagnostic_phase1":   StageDiagnostic,
	"diagnostic_phase2":   StageDiagnostic,
	"metacognitive_intro": StageExplain,
	"plan":                StageExplain,
	"pretest":             StageExplain,
	"practice_quiz":       StagePractice,
	"module_test":         StageReview,
}

// ParseLearningStage accepts canonical values and retired stage strings.
func ParseLearningStage(value string) (LearningStage, error) {
	stage := LearningStage(value)
	switch stage {
	case StageDiagnostic, StageExplain, StageFeynmanCheck, StagePractice,
		StageErrorDiagnosis, StageReview, StageCompleted:
		return stage, nil
	}
	if mapped, ok := stageLegacy[value]; ok {
		return mapped, nil
	}
	return "", fmt.Errorf("unknown learning stage %q", value)
}

// MarshalJSON emits the canonical string value.
func (s LearningStage) MarshalJSON() ([]byte, error) { return json.Marshal(string(s)) }

// UnmarshalJSON accepts canonical values and retired stage strings.
func (s *LearningStage) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed, err := ParseLearningStage(raw)
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// KnowledgePoint is one objective on the path.
type KnowledgePoint struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Type     KnowledgeType `json:"type"`
	ModuleID string        `json:"module_id"`
	// PrerequisiteIDs lists required objectives, not a presentation order.
	PrerequisiteIDs []string `json:"prerequisite_ids"`
	// TopicSourceIDs are selected non-goal sources that justify this
	// objective: curriculum provenance, not retrieval permission.
	TopicSourceIDs []string `json:"topic_source_ids"`
	// RequiredVisualTasks lists required image-based task kinds.
	RequiredVisualTasks []string `json:"required_visual_tasks"`
	// Page is the wiki page the objective teaches, and the idea of it the
	// objective is. Nil on an outline designed without a learning graph.
	Page *PageRef `json:"page,omitempty"`
	// MasteryRequirement is how well the learner has to know the objective,
	// as its route classified it (see Requirement). Empty on an outline
	// designed before requirements existed, which asks for mastery.
	MasteryRequirement Requirement `json:"mastery_requirement,omitempty"`
	// Evidence is what the learner's own attempt showed of this objective as
	// the route was designed: EvidenceFlawed, EvidenceUnshown or
	// EvidenceCorrect. Empty on a route designed with no attempt to read.
	Evidence string `json:"evidence,omitempty"`
	// LearnerError is what the learner got wrong on the objective, as the
	// design read their attempt. Empty unless Evidence is EvidenceFlawed.
	LearnerError string `json:"learner_error,omitempty"`
	// KeyAnswer is what a question on this objective comes to, as the design
	// read it from the material: the handling to choose, the values it leaves,
	// the conclusion to reach. It is the server's alone — never on a card,
	// never in a route — and what every learner-facing text of the route is
	// read against (see route_guard.go). Empty on a route designed before
	// keys were kept, or one whose design had no answer to keep.
	KeyAnswer string `json:"key_answer,omitempty"`
	// GradingBasis is what makes an answer on this objective right, in a
	// clause. Private like KeyAnswer.
	GradingBasis string `json:"grading_basis,omitempty"`
}

// LearningModule groups knowledge points into one teaching block.
type LearningModule struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Order         int     `json:"order"`
	PassThreshold float64 `json:"pass_threshold"`
	// Objective states what this module is *for*, in one sentence. Empty on
	// outlines built before the field existed; readers fall back to Name.
	Objective string `json:"objective"`
	// Layer is how many generations of prerequisites stand before the module's
	// pages, on a route cut from a learning graph: 0 for a module that needs
	// nothing first, and on every route designed without one.
	Layer int `json:"layer,omitempty"`
	// Stage is the milestone the module is a series of, as a model named it
	// when a large route was planned by milestones (see planByMilestones), and
	// StageGoal what the learner can do once that milestone is done; empty on
	// every other route.
	Stage           string            `json:"stage,omitempty"`
	StageGoal       string            `json:"stage_goal,omitempty"`
	KnowledgePoints []*KnowledgePoint `json:"knowledge_points"`
}

// NewLearningModule fills the upstream defaults: the pass threshold and an
// empty knowledge point list (the model never serializes one as null).
func NewLearningModule(id, name string, order int) *LearningModule {
	return &LearningModule{
		ID: id, Name: name, Order: order, PassThreshold: 0.7,
		KnowledgePoints: []*KnowledgePoint{},
	}
}

// DiagnosticResult summarizes one diagnostic run.
type DiagnosticResult struct {
	TotalQuestions int                `json:"total_questions"`
	CorrectCount   int                `json:"correct_count"`
	ModuleMastery  map[string]float64 `json:"module_mastery"`
}

// QuizAttempt is one graded answer on the path.
type QuizAttempt struct {
	QuestionID       string `json:"question_id"`
	KnowledgePointID string `json:"knowledge_point_id"`
	ModuleID         string `json:"module_id"`
	IsCorrect        bool   `json:"is_correct"`
	// Result is null on aggregates persisted before the field existed;
	// NewQuizAttempt derives it from IsCorrect.
	Result          *string    `json:"result"`
	UserAnswer      any        `json:"user_answer"`
	ErrorType       *ErrorType `json:"error_type"`
	SelfAttribution string     `json:"self_attribution"`
	MasteryEstimate float64    `json:"mastery_estimate"`
	Timestamp       float64    `json:"timestamp"`
	// Voided attempts are kept for audit but excluded from mastery, errors,
	// and spaced repetition.
	Voided     bool   `json:"voided"`
	VoidReason string `json:"void_reason"`
	// Independent marks an answer given without hints or page assistance.
	Independent   bool           `json:"independent"`
	VisualContext map[string]any `json:"visual_context"`
}

// NewQuizAttempt derives result from correctness, like the upstream model
// validator; now is the attempt time.
func NewQuizAttempt(questionID, knowledgePointID, moduleID string, isCorrect bool, now float64) *QuizAttempt {
	result := "correct"
	if !isCorrect {
		result = "incorrect"
	}
	return &QuizAttempt{
		QuestionID:       questionID,
		KnowledgePointID: knowledgePointID,
		ModuleID:         moduleID,
		IsCorrect:        isCorrect,
		Result:           &result,
		Timestamp:        now,
		Independent:      true,
		VisualContext:    map[string]any{},
	}
}

// UnmarshalJSON reads an attempt and applies the upstream model: a record
// persisted before `result` or `independent` existed takes their defaults
// (result follows is_correct, the attempt was independent), and the context
// map is empty rather than null. user_answer is typed Any upstream, so
// numbers keep the literal they were stored with ("5" or "5.0") for str()
// parity.
func (a *QuizAttempt) UnmarshalJSON(data []byte) error {
	type alias QuizAttempt
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var plain alias
	if err := dec.Decode(&plain); err != nil {
		return err
	}
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	*a = QuizAttempt(plain)
	if a.Result == nil {
		result := "incorrect"
		if a.IsCorrect {
			result = "correct"
		}
		a.Result = &result
	}
	if _, ok := fields["independent"]; !ok {
		a.Independent = true
	}
	a.VisualContext = tableOf(a.VisualContext)
	return nil
}

// RetryAttempt is one entry in an error record's retry history.
type RetryAttempt struct {
	Timestamp     float64 `json:"timestamp"`
	IsCorrect     bool    `json:"is_correct"`
	AttemptNumber int     `json:"attempt_number"`
}

// ErrorRecord tracks one wrong answer awaiting repair.
type ErrorRecord struct {
	ID               string          `json:"id"`
	QuestionID       string          `json:"question_id"`
	KnowledgePointID string          `json:"knowledge_point_id"`
	ModuleID         string          `json:"module_id"`
	ErrorType        ErrorType       `json:"error_type"`
	SelfAttribution  string          `json:"self_attribution"`
	AIConfirmation   string          `json:"ai_confirmation"`
	RetryHistory     []*RetryAttempt `json:"retry_history"`
	Status           string          `json:"status"`
	CreatedAt        float64         `json:"created_at"`
}

// LearningEvidence is one durable review/assessment event that can recompute
// retention state. Quality is a normalized 0..1 review strength inferred from
// the outcome (not a learner self-rating).
type LearningEvidence struct {
	EvidenceID       string   `json:"evidence_id"`
	QuestionID       string   `json:"question_id"`
	KnowledgePointID string   `json:"knowledge_point_id"`
	Timestamp        float64  `json:"timestamp"`
	Source           string   `json:"source"`
	AssessmentType   string   `json:"assessment_type"`
	Result           string   `json:"result"`
	Quality          *float64 `json:"quality"`
	HintsUsed        int      `json:"hints_used"`
	AttemptCount     int      `json:"attempt_count"`
	Confidence       *float64 `json:"confidence"`
	LearnerAnswer    string   `json:"learner_answer"`
	Feedback         string   `json:"feedback"`
	ReferenceAnswer  string   `json:"reference_answer"`
	Missing          string   `json:"missing"`
	// AssessmentScope marks a qualitative verdict limited to the facets an
	// incomplete objective-scoped source packet covers.
	AssessmentScope string         `json:"assessment_scope"`
	ResponseTime    *float64       `json:"response_time"`
	SessionID       string         `json:"session_id"`
	TurnID          string         `json:"turn_id"`
	VisualContext   map[string]any `json:"visual_context"`
}

// NewLearningEvidence fills the upstream defaults for the fields the engine
// relies on (source, assessment type, result, attempt count).
func NewLearningEvidence(kpID string) *LearningEvidence {
	return &LearningEvidence{
		KnowledgePointID: kpID,
		Source:           "mastery_path",
		AssessmentType:   "quiz",
		Result:           "incorrect",
		AttemptCount:     1,
		VisualContext:    map[string]any{},
	}
}

// RepetitionState is the spaced-repetition state of one knowledge point.
type RepetitionState struct {
	IntervalIndex      int     `json:"interval_index"`
	ConsecutiveCorrect int     `json:"consecutive_correct"`
	ConsecutiveWrong   int     `json:"consecutive_wrong"`
	NextReviewAt       float64 `json:"next_review_at"`
	// Stability == 0 means "never hydrated" — the scheduler fills it from
	// IntervalIndex without changing the due time.
	Difficulty       float64  `json:"difficulty"`
	Stability        float64  `json:"stability"`
	Retrievability   float64  `json:"retrievability"`
	DesiredRetention float64  `json:"desired_retention"`
	ReviewCount      int      `json:"review_count"`
	LapseCount       int      `json:"lapse_count"`
	LastReviewAt     *float64 `json:"last_review_at"`
	// LastScheduledAt anchors the review (or initial schedule) that set
	// NextReviewAt, so changing the target cannot silently postpone an
	// already-due review.
	LastScheduledAt       *float64 `json:"last_scheduled_at"`
	ScheduledAfterFailure bool     `json:"scheduled_after_failure"`
}

// Clone returns a deep copy, mirroring pydantic model_copy(deep=True).
func (s *RepetitionState) Clone() *RepetitionState {
	if s == nil {
		return nil
	}
	copied := *s
	if s.LastReviewAt != nil {
		v := *s.LastReviewAt
		copied.LastReviewAt = &v
	}
	if s.LastScheduledAt != nil {
		v := *s.LastScheduledAt
		copied.LastScheduledAt = &v
	}
	return &copied
}

// UnmarshalJSON reads a state and fills the upstream defaults for the
// retention fields it did not always have, so state written before adaptive
// SRS loads with the same values pydantic gives it.
func (s *RepetitionState) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("a repetition state must be an object, not null")
	}
	type alias RepetitionState
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*s = RepetitionState(plain)
	if _, ok := fields["difficulty"]; !ok {
		s.Difficulty = 0.3
	}
	if _, ok := fields["retrievability"]; !ok {
		s.Retrievability = 1.0
	}
	if _, ok := fields["desired_retention"]; !ok {
		s.DesiredRetention = defaultDesiredRetention
	}
	return nil
}

// ReviewTask is one scheduled spaced-repetition item.
type ReviewTask struct {
	ID               string           `json:"id"`
	KnowledgePointID string           `json:"knowledge_point_id"`
	KnowledgeType    KnowledgeType    `json:"knowledge_type"`
	DueAt            float64          `json:"due_at"`
	Priority         int              `json:"priority"`
	State            *RepetitionState `json:"state"`
	ForgettingRisk   float64          `json:"forgetting_risk"`
	Reason           string           `json:"reason"`
	EvidenceSource   string           `json:"evidence_source"`
	EvidenceID       string           `json:"evidence_id"`
}

const (
	reviewIntervalMaxDays   = 365
	reviewIntervalMaxRounds = 16
)

// ValidateReviewIntervals enforces the per-round interval contract: every
// knowledge type covered, non-decreasing whole days, only the first round may
// repeat same-day.
func ValidateReviewIntervals(intervals map[KnowledgeType][]int) error {
	for _, kt := range []KnowledgeType{KnowledgeMemory, KnowledgeConcept, KnowledgeProcedure, KnowledgeDesign} {
		rounds, ok := intervals[kt]
		if !ok {
			return fmt.Errorf("intervals must define every knowledge type; missing: %s", kt)
		}
		if len(rounds) == 0 {
			return fmt.Errorf("intervals[%s] must be a non-empty list of round intervals", kt)
		}
		if len(rounds) > reviewIntervalMaxRounds {
			return fmt.Errorf("intervals[%s] exceeds %d review rounds", kt, reviewIntervalMaxRounds)
		}
		for index, days := range rounds {
			if days < 0 || days > reviewIntervalMaxDays {
				return fmt.Errorf("intervals[%s][%d] must be between 0 and %d days",
					kt, index, reviewIntervalMaxDays)
			}
			if days == 0 && index > 0 {
				return fmt.Errorf("intervals[%s][%d]: only the first round may repeat same day",
					kt, index)
			}
			if index > 0 && days < rounds[index-1] {
				return fmt.Errorf("intervals[%s][%d]: rounds must not get shorter", kt, index)
			}
		}
	}
	return nil
}

// ReviewStrategyTemplate is a named set of per-round review intervals, one
// sequence per knowledge type. Preset templates ship with the product; custom
// ones are learner-created.
type ReviewStrategyTemplate struct {
	TemplateID string `json:"template_id"`
	Name       string `json:"name"`
	Desc       string `json:"description"`
	Builtin    bool   `json:"builtin"`
	// DesiredRetention is an optional recall target applied when the strategy
	// binds to a path; nil keeps the path's existing target.
	DesiredRetention *float64                `json:"desired_retention"`
	Intervals        map[KnowledgeType][]int `json:"intervals"`
	CreatedAt        float64                 `json:"created_at"`
	UpdatedAt        float64                 `json:"updated_at"`
}

// Validate checks the template contract: a slug id, a name of 1–120
// characters that is stored stripped, an optional retention target, and the
// interval contract.
func (t *ReviewStrategyTemplate) Validate() error {
	// re.match, not fullmatch: like upstream, a trailing newline after the
	// slug is not what the pattern looks at.
	if id, err := matchAnchored(templateIDPattern, t.TemplateID); err != nil || id == nil {
		return errors.New("template_id must be a lowercase slug (a-z, 0-9, '-', '_')")
	}
	if PyStrip(t.Name) == "" {
		return errors.New("name must not be blank")
	}
	if utf8.RuneCountInString(t.Name) > strategyNameMaxRunes {
		return fmt.Errorf("name must be at most %d characters", strategyNameMaxRunes)
	}
	if utf8.RuneCountInString(t.Desc) > strategyDescriptionMaxRunes {
		return fmt.Errorf("description must be at most %d characters", strategyDescriptionMaxRunes)
	}
	t.Name = PyStrip(t.Name)
	if t.DesiredRetention != nil {
		if _, err := ValidateDesiredRetention(*t.DesiredRetention); err != nil {
			return err
		}
	}
	return ValidateReviewIntervals(t.Intervals)
}

const (
	strategyNameMaxRunes        = 120
	strategyDescriptionMaxRunes = 500
)

// AsBinding snapshots this template onto a path binding; boundAt stamps it.
// The snapshot is independent: later edits to the template, including the
// intervals it holds, never rewrite a bound path.
func (t *ReviewStrategyTemplate) AsBinding(boundAt float64) *ReviewStrategyBinding {
	return &ReviewStrategyBinding{
		TemplateID:       t.TemplateID,
		Name:             t.Name,
		Builtin:          t.Builtin,
		DesiredRetention: copyFloat(t.DesiredRetention),
		Intervals:        copyIntervals(t.Intervals),
		BoundAt:          boundAt,
	}
}

func copyFloat(value *float64) *float64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// copyIntervals returns an independent copy of a per-type interval table.
func copyIntervals(intervals map[KnowledgeType][]int) map[KnowledgeType][]int {
	if intervals == nil {
		return nil
	}
	copied := make(map[KnowledgeType][]int, len(intervals))
	for knowledgeType, rounds := range intervals {
		copied[knowledgeType] = append([]int(nil), rounds...)
	}
	return copied
}

const templateIDPattern = `^[a-z0-9][a-z0-9-_]{1,63}$`

// ReviewStrategyBinding is the frozen template snapshot a path schedules
// with. Editing or deleting a template never rewrites bound paths.
type ReviewStrategyBinding struct {
	TemplateID       string                  `json:"template_id"`
	Name             string                  `json:"name"`
	Builtin          bool                    `json:"builtin"`
	DesiredRetention *float64                `json:"desired_retention"`
	Intervals        map[KnowledgeType][]int `json:"intervals"`
	BoundAt          float64                 `json:"bound_at"`
}

// Validate checks the same contract as the template, minus its slug and name
// rules: the upstream binding validates the retention target and the intervals
// again, on every load.
func (b *ReviewStrategyBinding) Validate() error {
	if b.DesiredRetention != nil {
		if _, err := ValidateDesiredRetention(*b.DesiredRetention); err != nil {
			return err
		}
	}
	return ValidateReviewIntervals(b.Intervals)
}

// PendingOption is one choice a mastery question offers: a stable label and
// its answer text, split because the learner picks the label while the card
// renders the body.
type PendingOption struct {
	Label string `json:"label"`
	Body  string `json:"body"`
}

// PendingQuestion is a question posed to the learner and awaiting their
// answer. Persisted so grading is deterministic across turns: the expected
// answer lives here server-side and never round-trips through the model.
type PendingQuestion struct {
	QuestionID       string           `json:"question_id"`
	KnowledgePointID string           `json:"knowledge_point_id"`
	ModuleID         string           `json:"module_id"`
	Prompt           string           `json:"prompt"`
	QuestionType     string           `json:"question_type"`
	ExpectedAnswer   string           `json:"expected_answer"`
	Options          []*PendingOption `json:"options"`
	// Explanation and difficulty are captured when the question is posed,
	// server-side like ExpectedAnswer; the public projection never carries
	// them so an explanation cannot leak the answer onto the card.
	Explanation string `json:"explanation"`
	Difficulty  string `json:"difficulty"`
	// SourceEvidence is the server-side provenance snapshot.
	SourceEvidence map[string]any `json:"source_evidence"`
	// AssistanceUsed marks server-owned exposure evidence.
	AssistanceUsed bool `json:"assistance_used"`
	// AssistanceContext is the native registration identity; later teaching
	// must not contaminate an unrelated question.
	AssistanceContext map[string]string `json:"assistance_context"`
	// TeachingBefore is what the tutor wrote in the turn that posed the
	// question, before the call: the lesson the card was put beside. It is
	// the server's alone, kept so that the ruling can tell a question the
	// tutor had already worked through from one the learner answered on
	// their own (see verification.go).
	TeachingBefore string `json:"teaching_before,omitempty"`
	// KeySeen marks a question whose key the route the learner read already
	// states (see QuestionKeySeen): answering it shows nothing they could
	// not read off their own route, so it is never an independent attempt.
	KeySeen         bool           `json:"key_seen,omitempty"`
	CreatedAt       float64        `json:"created_at"`
	VisualContext   map[string]any `json:"visual_context"`
	AcceptedAnswers []string       `json:"accepted_answers"`
	// Questions holds the leaves when this is a group; the parent owns
	// lifecycle only, answer keys stay on its leaves.
	Questions []*PendingQuestion `json:"questions"`
}

// ChoiceMap is the {label: body} form grading and the question bank compare
// on, in option order. Like the upstream dict comprehension it keeps the
// first position of a repeated label and the body of its last occurrence.
func (q *PendingQuestion) ChoiceMap() []OptionPair {
	pairs := make([]OptionPair, 0, len(q.Options))
	position := make(map[string]int, len(q.Options))
	for _, option := range q.Options {
		pair := OptionPair{Label: option.Label, Body: option.Body}
		if at, seen := position[option.Label]; seen {
			pairs[at] = pair
			continue
		}
		position[option.Label] = len(pairs)
		pairs = append(pairs, pair)
	}
	return pairs
}

// Validate enforces the group contract from the upstream model validator.
func (q *PendingQuestion) Validate() error {
	if q.QuestionType != "group" {
		if len(q.Questions) > 0 {
			return errors.New("Only a group may contain questions")
		}
		return nil
	}
	if len(q.Questions) < 2 || len(q.Questions) > 4 {
		return errors.New("A question group needs two to four questions")
	}
	seenIDs := make(map[string]bool, len(q.Questions))
	seenKeys := make(map[string]bool, len(q.Questions))
	for _, leaf := range q.Questions {
		id := leaf.QuestionID
		if id == "" || id == q.QuestionID || seenIDs[id] {
			return errors.New("Group question ids must be distinct and nonempty")
		}
		seenIDs[id] = true
		key := leaf.KnowledgePointID + "\x00" + PyStrip(leaf.Prompt)
		if seenKeys[key] {
			return errors.New(
				"A group needs distinct questions, not copies of the same objective prompt")
		}
		seenKeys[key] = true
		if !isLeafQuestionType(leaf.QuestionType) || len(leaf.Questions) > 0 ||
			PyStrip(leaf.ExpectedAnswer) == "" ||
			PyStrip(leaf.Prompt) == "" ||
			PyStrip(leaf.KnowledgePointID) == "" {
			return errors.New("Group leaves need independent, non-nested answer contracts")
		}
	}
	if q.ExpectedAnswer != "" || len(q.Options) > 0 || len(q.VisualContext) > 0 {
		return errors.New("A group parent cannot carry an answer key or visual task")
	}
	return nil
}

func isLeafQuestionType(questionType string) bool {
	return questionType == "choice" || questionType == "short" || questionType == "open"
}

// UnmarshalJSON reads a pending question the way pydantic does. Keys the
// upstream model defaults are filled in when absent (an unset type is a
// "short" question, and every list and map is empty rather than null); a
// null where an option or a group leaf belongs is rejected instead of
// becoming a nil pointer. Legacy flat option strings ("A: body") are migrated
// into split label/body options on the way in, so the regex inference runs
// once instead of on every read.
func (q *PendingQuestion) UnmarshalJSON(data []byte) error {
	type alias PendingQuestion
	var plain struct {
		alias
		Options json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*q = PendingQuestion(plain.alias)
	if options, migrated, err := decodeLegacyOptionStrings(plain.Options); err != nil {
		return err
	} else if migrated {
		q.Options = options
	} else if len(plain.Options) > 0 {
		if err := json.Unmarshal(plain.Options, &q.Options); err != nil {
			return err
		}
	}
	if _, ok := fields["question_type"]; !ok {
		q.QuestionType = "short"
	}
	if q.Options == nil {
		q.Options = []*PendingOption{}
	}
	if q.SourceEvidence == nil {
		q.SourceEvidence = map[string]any{}
	}
	if q.AssistanceContext == nil {
		q.AssistanceContext = map[string]string{}
	}
	if q.VisualContext == nil {
		q.VisualContext = map[string]any{}
	}
	if q.AcceptedAnswers == nil {
		q.AcceptedAnswers = []string{}
	}
	if q.Questions == nil {
		q.Questions = []*PendingQuestion{}
	}
	for i, option := range q.Options {
		if option == nil {
			return fmt.Errorf("options[%d]: null is not an option", i)
		}
	}
	for i, leaf := range q.Questions {
		if leaf == nil {
			return fmt.Errorf("questions[%d]: null is not a question", i)
		}
	}
	return q.Validate()
}

// decodeLegacyOptionStrings converts a JSON array of plain strings
// (["A: body", …]) into split options; ok is false when the value is not an
// all-string list, in which case the plain decode already handled it.
func decodeLegacyOptionStrings(raw json.RawMessage) ([]*PendingOption, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, false, nil
	}
	if len(entries) == 0 {
		return nil, false, nil
	}
	texts := make([]string, 0, len(entries))
	for _, entry := range entries {
		// A null decodes into a string without a word, but is not one: it is
		// a null option, which the caller rejects as such.
		if bytes.Equal(bytes.TrimSpace(entry), []byte("null")) {
			return nil, false, nil
		}
		var text string
		if err := json.Unmarshal(entry, &text); err != nil {
			// Mixed shapes were rejected by the upstream validator too.
			return nil, false, nil
		}
		texts = append(texts, text)
	}
	pairs := ParseOptions(texts)
	options := make([]*PendingOption, 0, len(pairs))
	for _, pair := range pairs {
		options = append(options, &PendingOption{Label: pair.Label, Body: pair.Body})
	}
	return options, true, nil
}

// LearnerMasteryOverride is an explicit learner claim that bypasses, but
// never impersonates, evidence.
type LearnerMasteryOverride struct {
	KnowledgePointID string  `json:"knowledge_point_id"`
	Note             string  `json:"note"`
	CreatedAt        float64 `json:"created_at"`
}

// DeferredObjective marks an objective the learner asked to skip for now
// without claiming mastery.
type DeferredObjective struct {
	KnowledgePointID string  `json:"knowledge_point_id"`
	Note             string  `json:"note"`
	CreatedAt        float64 `json:"created_at"`
}

// TeachingPreference is an explicit path-local request, independent of other
// preferences.
type TeachingPreference struct {
	Text      string  `json:"text"`
	Evidence  string  `json:"evidence"`
	SessionID string  `json:"session_id"`
	TurnID    string  `json:"turn_id"`
	UpdatedAt float64 `json:"updated_at"`
}

// TeachingObservation is a teaching attempt or difficulty; never an
// assessment of mastery.
type TeachingObservation struct {
	KnowledgePointID string  `json:"knowledge_point_id"`
	Text             string  `json:"text"`
	Basis            string  `json:"basis"`
	Strategy         string  `json:"strategy"`
	Outcome          string  `json:"outcome"`
	Evidence         string  `json:"evidence"`
	SessionID        string  `json:"session_id"`
	TurnID           string  `json:"turn_id"`
	UpdatedAt        float64 `json:"updated_at"`
}

// LearnerProfile records who is learning this goal — collected once, honoured
// every turn. Empty fields mean never asked.
type LearnerProfile struct {
	PriorKnowledge string `json:"prior_knowledge"`
	TargetLevel    string `json:"target_level"`
	TimeBudget     string `json:"time_budget"`
	Preferences    string `json:"preferences"`
	// TeachingStrategy is the explicit sequencing preference; existing paths
	// keep the diagnostic default.
	TeachingStrategy     string                          `json:"teaching_strategy"`
	Notes                string                          `json:"notes"`
	TeachingPreferences  map[string]*TeachingPreference  `json:"teaching_preferences"`
	TeachingObservations map[string]*TeachingObservation `json:"teaching_observations"`
	UpdatedAt            float64                         `json:"updated_at"`
}

// NewLearnerProfile fills the upstream defaults: the probe-first strategy and
// empty teaching maps, which the model never serializes as null.
func NewLearnerProfile() *LearnerProfile {
	return &LearnerProfile{
		TeachingStrategy:     "probe_first",
		TeachingPreferences:  map[string]*TeachingPreference{},
		TeachingObservations: map[string]*TeachingObservation{},
	}
}

// IsEmpty reports whether intake has produced nothing yet. Like the upstream
// is_empty, it judges each free-text answer by its stripped text.
func (p *LearnerProfile) IsEmpty() bool {
	if p == nil {
		return true
	}
	return PyStrip(p.PriorKnowledge) == "" && PyStrip(p.TargetLevel) == "" &&
		PyStrip(p.TimeBudget) == "" && PyStrip(p.Preferences) == "" &&
		p.TeachingStrategy == "probe_first" && PyStrip(p.Notes) == "" &&
		len(p.TeachingPreferences) == 0
}

// LearningProgress is the aggregate root of one mastery path.
type LearningProgress struct {
	BookID         string          `json:"book_id"`
	LearnerProfile *LearnerProfile `json:"learner_profile"`
	// Name is the learner-facing name; empty means "never named" and readers
	// derive a display name (PathDisplayName).
	Name            string             `json:"name"`
	Diagnostic      *DiagnosticResult  `json:"diagnostic"`
	Modules         []*LearningModule  `json:"modules"`
	CurrentModuleID string             `json:"current_module_id"`
	CurrentStage    LearningStage      `json:"current_stage"`
	CurrentKpIndex  int                `json:"current_kp_index"`
	MasteryLevels   map[string]float64 `json:"mastery_levels"`
	// QualitativeMastery gates CONCEPT / DESIGN knowledge points: true once
	// the tutor judges the learner's explanation sufficient.
	QualitativeMastery map[string]bool           `json:"qualitative_mastery"`
	KnowledgeTypes     map[string]KnowledgeType  `json:"knowledge_types"`
	LessonEvidence     map[string]map[string]any `json:"lesson_evidence"`
	// AssessmentEvidence holds objective-scoped packets that authorize
	// assessment, kept apart from the single LessonEvidence slot.
	AssessmentEvidence map[string]map[string]any `json:"assessment_evidence"`
	SourceGrounded     bool                      `json:"source_grounded"`
	// SourceExposures lists exact pages authorized for learner display.
	SourceExposures []map[string]any `json:"source_exposures"`
	QuizAttempts    []*QuizAttempt   `json:"quiz_attempts"`
	ErrorRecords    []*ErrorRecord   `json:"error_records"`
	// LearningEvidence is the durable review history used to recompute
	// retention, distinct from QuizAttempts (mastery evidence).
	LearningEvidence []*LearningEvidence `json:"learning_evidence"`
	// DesiredRetention is one target per path, copied into each repetition
	// state when that state is created.
	DesiredRetention float64 `json:"desired_retention"`
	// ReviewStrategy is the bound strategy snapshot; nil schedules by
	// Ebbinghaus's curve (EbbinghausRounds).
	ReviewStrategy *ReviewStrategyBinding `json:"review_strategy"`
	// RepetitionStates is insertion-ordered: review-queue construction
	// depends on the iteration order.
	RepetitionStates StateMap      `json:"repetition_states"`
	ReviewQueue      []*ReviewTask `json:"review_queue"`
	// LearnerMasteryOverrides record explicit learner claims; policy exposes
	// them as separate provenance and assessed mastery stays untouched.
	LearnerMasteryOverrides map[string]*LearnerMasteryOverride `json:"learner_mastery_overrides"`
	// DeferredObjectives are temporarily skipped objectives; they never count
	// as mastered.
	DeferredObjectives  map[string]*DeferredObjective `json:"deferred_objectives"`
	ExplainedObjectives map[string]map[string]any     `json:"explained_objectives"`
	// PendingVerifications are the objectives whose last right answer did
	// not show independent understanding — the reason contradicted the key,
	// the tutor had worked the question through before asking it, or the
	// route the learner read already stated its key. Such an objective is
	// not mastered whatever its score says, until an independent right
	// answer clears it (see verification.go).
	PendingVerifications map[string]*PendingVerification `json:"pending_verifications,omitempty"`
	// PendingQuestion is the single outstanding question; grading reads its
	// expected answer so the model never recalls it across turns.
	PendingQuestion     *PendingQuestion  `json:"pending_question"`
	FeynmanRetries      map[string]int    `json:"feynman_retries"`
	FeynmanExplanations map[string]string `json:"feynman_explanations"`
	StageFailureCounts  map[string]int    `json:"stage_failure_counts"`
	StageFailureNotes   map[string]string `json:"stage_failure_notes"`
	// PrerequisiteGating makes an objective's prerequisites its gates: one
	// whose prerequisites are not all mastered is not next — the first of them
	// is, saying what it unblocks. Off on a path the order alone orders, where
	// it would read the same and change nothing.
	PrerequisiteGating bool `json:"prerequisite_gating,omitempty"`
	// LearnerLanguage is the language the learner writes in, "zh" or "en", read
	// off their goal when the route was designed: the tutor replies and poses
	// its questions in it, whatever language the interface and the material
	// are in. Empty when there was too little writing to tell.
	LearnerLanguage string `json:"learner_language,omitempty"`
	// WorkedAnswers are the final answers of the problems the route was cut
	// from, as the design read them. The tutor holds each back until the
	// learner has produced it themselves: see AnswerEarned.
	WorkedAnswers []string `json:"worked_answers,omitempty"`
	// LearnerAttempt is how the learner's own solution to the problem stood as
	// the route was designed: "correct", "wrong" or "unclear". Empty when the
	// learner brought no solution to work from.
	LearnerAttempt string `json:"learner_attempt,omitempty"`
	// Opening is the learner's own words the route was cut from — the problem
	// and their attempt at it — as they wrote them. The path's goal is the
	// tutor's summary of what they asked for. Empty for any other goal.
	Opening string `json:"learner_opening,omitempty"`
	// AnswerEarned is whether the learner has produced the worked answer
	// themselves — given the solution, or answered a question keyed to it
	// right — so the tutor may state it.
	AnswerEarned bool `json:"answer_earned,omitempty"`
	// LastQuestion is, by objective id, the question that objective was asked
	// last. One asked again has to be a new situation (see SameQuestion).
	LastQuestion map[string]string `json:"last_question,omitempty"`
	// ContinuedFrom is the route this one goes on from: the path id of the
	// route the learner asked to leave behind and have what comes after it
	// designed — a route of its own, which stands as it was. Empty on every
	// other route.
	ContinuedFrom string `json:"continued_from,omitempty"`
	// CoveredBefore are the wiki pages the routes before this one already put
	// on a route, each once: what this one's design left out, and what a route
	// designed on from this one leaves out as well — so asking to go on again
	// and again keeps moving forward. Empty on a first route.
	CoveredBefore []string `json:"covered_before,omitempty"`
	// RoutePlan is what the routes of a program were cut for — the pages the
	// goal is met by, the one of them the mainline leads to, and whether the
	// learner asked for the material's own order — on a route cut from a
	// learning graph: the route designed on from this one is the next stretch
	// of the same program. Nil on every other route.
	RoutePlan *RoutePlan `json:"route_plan,omitempty"`
	Version   int        `json:"version"`
	CreatedAt float64    `json:"created_at"`
	UpdatedAt float64    `json:"updated_at"`
}

// NewLearningProgress builds an aggregate with the upstream defaults; now
// stamps created/updated.
func NewLearningProgress(bookID string, now float64) *LearningProgress {
	progress := &LearningProgress{
		BookID:           bookID,
		CurrentStage:     StageDiagnostic,
		DesiredRetention: defaultDesiredRetention,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	progress.EnsureMaps()
	return progress
}

// MarshalJSON emits the aggregate the way model_dump does: every collection is
// an object or an array, never null, whichever way the value was built.
func (p LearningProgress) MarshalJSON() ([]byte, error) {
	normalized := p
	normalized.EnsureMaps()
	type alias LearningProgress
	return json.Marshal(alias(normalized))
}

// UnmarshalJSON loads a stored path the way the upstream model does. Keys a
// snapshot predates take the upstream defaults (the stage, the retention
// target, non-nil collections), and a bound strategy is validated again. A
// document the upstream model would reject is an error here as well rather
// than half a path: a missing book, a retention target outside [0.7, 0.99],
// or a null standing where a module, an attempt or any other record belongs —
// encoding/json would leave a nil pointer there instead. Pydantic's lax scalar
// coercions are not replicated (a number has to be a number), and an absent
// created/updated stamp stays zero because nothing here reads the clock.
func (p *LearningProgress) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return errors.New("a learning progress must be a JSON object")
	}
	if _, ok := fields["book_id"]; !ok {
		return errors.New("book_id is required")
	}
	type alias LearningProgress
	var plain alias
	if err := json.Unmarshal(trimmed, &plain); err != nil {
		return err
	}
	progress := LearningProgress(plain)
	progress.EnsureMaps()
	if _, ok := fields["current_stage"]; !ok {
		progress.CurrentStage = StageDiagnostic
	}
	if _, ok := fields["desired_retention"]; !ok {
		progress.DesiredRetention = defaultDesiredRetention
	}
	if _, err := ValidateDesiredRetention(progress.DesiredRetention); err != nil {
		return err
	}
	if progress.ReviewStrategy != nil {
		if err := progress.ReviewStrategy.Validate(); err != nil {
			return fmt.Errorf("review_strategy: %w", err)
		}
	}
	if err := validateLoadedRecords(&progress); err != nil {
		return err
	}
	*p = progress
	return nil
}

// validateLoadedRecords rejects every null that stands where the upstream
// model requires a record.
func validateLoadedRecords(progress *LearningProgress) error {
	if profile := progress.LearnerProfile; profile != nil {
		if err := nullValues("learner_profile.teaching_preferences",
			profile.TeachingPreferences); err != nil {
			return err
		}
		if err := nullValues("learner_profile.teaching_observations",
			profile.TeachingObservations); err != nil {
			return err
		}
	}
	for i, module := range progress.Modules {
		if module == nil {
			return fmt.Errorf("modules[%d]: null is not a module", i)
		}
		if err := nullItems(fmt.Sprintf("modules[%d].knowledge_points", i),
			module.KnowledgePoints); err != nil {
			return err
		}
	}
	for i, record := range progress.ErrorRecords {
		if record == nil {
			return fmt.Errorf("error_records[%d]: null is not a record", i)
		}
		if err := nullItems(fmt.Sprintf("error_records[%d].retry_history", i),
			record.RetryHistory); err != nil {
			return err
		}
	}
	for i, task := range progress.ReviewQueue {
		if task == nil {
			return fmt.Errorf("review_queue[%d]: null is not a task", i)
		}
		if task.State == nil {
			return fmt.Errorf("review_queue[%d].state: null is not a state", i)
		}
	}
	if err := nullItems("source_exposures", progress.SourceExposures); err != nil {
		return err
	}
	if err := nullItems("quiz_attempts", progress.QuizAttempts); err != nil {
		return err
	}
	if err := nullItems("learning_evidence", progress.LearningEvidence); err != nil {
		return err
	}
	if err := nullValues("lesson_evidence", progress.LessonEvidence); err != nil {
		return err
	}
	if err := nullValues("assessment_evidence", progress.AssessmentEvidence); err != nil {
		return err
	}
	if err := nullValues("learner_mastery_overrides",
		progress.LearnerMasteryOverrides); err != nil {
		return err
	}
	if err := nullValues("deferred_objectives", progress.DeferredObjectives); err != nil {
		return err
	}
	if err := nullValues("pending_verifications", progress.PendingVerifications); err != nil {
		return err
	}
	return nullValues("explained_objectives", progress.ExplainedObjectives)
}

// nullItems reports the first null standing where a record belongs in a list.
// Items are pointers or maps, the two shapes encoding/json leaves nil.
func nullItems[T any](path string, items []T) error {
	for i, item := range items {
		if reflect.ValueOf(item).IsNil() {
			return fmt.Errorf("%s[%d]: null is not a record", path, i)
		}
	}
	return nil
}

// nullValues reports the first null standing where a record belongs in a map.
func nullValues[T any](path string, table map[string]T) error {
	for key, value := range table {
		if reflect.ValueOf(value).IsNil() {
			return fmt.Errorf("%s[%s]: null is not a record", path, key)
		}
	}
	return nil
}

// ── record serialization ────────────────────────────────────────────────────
//
// The upstream model writes every collection as an object or an array, never
// null, whichever way the value was built, and fills a default for every key
// a stored snapshot predates. The record types do the same: they marshal
// through a copy whose nil collections are empty, and they load with the
// defaults of the scalar fields whose zero is not the default.

// recordKeys lists the keys a record's document carries, so a loader can tell
// an absent key from a zero that was written down.
func recordKeys(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return nil, errors.New("a record must be a JSON object, not null")
	}
	return fields, nil
}

// listOf is items, or an empty list for nil.
func listOf[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// tableOf is table, or an empty map for nil.
func tableOf[K comparable, V any](table map[K]V) map[K]V {
	if table == nil {
		return map[K]V{}
	}
	return table
}

// UnmarshalJSON reads a module: a snapshot that predates the pass threshold
// gets the default one.
func (m *LearningModule) UnmarshalJSON(data []byte) error {
	type alias LearningModule
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	*m = LearningModule(plain)
	if _, ok := fields["pass_threshold"]; !ok {
		m.PassThreshold = 0.7
	}
	m.KnowledgePoints = listOf(m.KnowledgePoints)
	return nil
}

// UnmarshalJSON reads an error record: one written without a status is active.
func (r *ErrorRecord) UnmarshalJSON(data []byte) error {
	type alias ErrorRecord
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	*r = ErrorRecord(plain)
	if _, ok := fields["status"]; !ok {
		r.Status = "active"
	}
	r.RetryHistory = listOf(r.RetryHistory)
	return nil
}

// UnmarshalJSON reads an evidence row with the defaults of one written before
// its fields existed: a quiz row from the mastery path, incorrect, one attempt.
func (e *LearningEvidence) UnmarshalJSON(data []byte) error {
	type alias LearningEvidence
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	*e = LearningEvidence(plain)
	if _, ok := fields["source"]; !ok {
		e.Source = "mastery_path"
	}
	if _, ok := fields["assessment_type"]; !ok {
		e.AssessmentType = "quiz"
	}
	if _, ok := fields["result"]; !ok {
		e.Result = "incorrect"
	}
	if _, ok := fields["attempt_count"]; !ok {
		e.AttemptCount = 1
	}
	e.VisualContext = tableOf(e.VisualContext)
	return nil
}

// UnmarshalJSON reads a learner profile: one written without a teaching
// strategy probes first.
func (p *LearnerProfile) UnmarshalJSON(data []byte) error {
	type alias LearnerProfile
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	fields, err := recordKeys(data)
	if err != nil {
		return err
	}
	*p = LearnerProfile(plain)
	if _, ok := fields["teaching_strategy"]; !ok {
		p.TeachingStrategy = "probe_first"
	}
	p.TeachingPreferences = tableOf(p.TeachingPreferences)
	p.TeachingObservations = tableOf(p.TeachingObservations)
	return nil
}

// The MarshalJSON methods write each record's collections as empty rather
// than null, the way the records load.

// MarshalJSON writes the knowledge point's lists as empty rather than null.
func (k KnowledgePoint) MarshalJSON() ([]byte, error) {
	type alias KnowledgePoint
	record := alias(k)
	record.PrerequisiteIDs = listOf(k.PrerequisiteIDs)
	record.TopicSourceIDs = listOf(k.TopicSourceIDs)
	record.RequiredVisualTasks = listOf(k.RequiredVisualTasks)
	return json.Marshal(record)
}

// MarshalJSON writes the module's knowledge points as empty rather than null.
func (m LearningModule) MarshalJSON() ([]byte, error) {
	type alias LearningModule
	record := alias(m)
	record.KnowledgePoints = listOf(m.KnowledgePoints)
	return json.Marshal(record)
}

// MarshalJSON writes the diagnostic's mastery table as empty rather than null.
func (r DiagnosticResult) MarshalJSON() ([]byte, error) {
	type alias DiagnosticResult
	record := alias(r)
	record.ModuleMastery = tableOf(r.ModuleMastery)
	return json.Marshal(record)
}

// MarshalJSON writes the attempt's visual context as empty rather than null.
func (a QuizAttempt) MarshalJSON() ([]byte, error) {
	type alias QuizAttempt
	record := alias(a)
	record.VisualContext = tableOf(a.VisualContext)
	return json.Marshal(record)
}

// MarshalJSON writes the error record's retry history as empty rather than null.
func (r ErrorRecord) MarshalJSON() ([]byte, error) {
	type alias ErrorRecord
	record := alias(r)
	record.RetryHistory = listOf(r.RetryHistory)
	return json.Marshal(record)
}

// MarshalJSON writes the evidence's visual context as empty rather than null.
func (e LearningEvidence) MarshalJSON() ([]byte, error) {
	type alias LearningEvidence
	record := alias(e)
	record.VisualContext = tableOf(e.VisualContext)
	return json.Marshal(record)
}

// MarshalJSON writes the profile's tables as empty rather than null.
func (p LearnerProfile) MarshalJSON() ([]byte, error) {
	type alias LearnerProfile
	record := alias(p)
	record.TeachingPreferences = tableOf(p.TeachingPreferences)
	record.TeachingObservations = tableOf(p.TeachingObservations)
	return json.Marshal(record)
}

// MarshalJSON writes the question's lists and tables as empty rather than null.
func (q PendingQuestion) MarshalJSON() ([]byte, error) {
	type alias PendingQuestion
	record := alias(q)
	record.Options = listOf(q.Options)
	record.SourceEvidence = tableOf(q.SourceEvidence)
	record.AssistanceContext = tableOf(q.AssistanceContext)
	record.VisualContext = tableOf(q.VisualContext)
	record.AcceptedAnswers = listOf(q.AcceptedAnswers)
	record.Questions = listOf(q.Questions)
	return json.Marshal(record)
}

// EnsureMaps initializes the nil maps and lists of a zero-value construction,
// so mutations never panic on lazily built aggregates.
func (p *LearningProgress) EnsureMaps() {
	if p.MasteryLevels == nil {
		p.MasteryLevels = map[string]float64{}
	}
	if p.QualitativeMastery == nil {
		p.QualitativeMastery = map[string]bool{}
	}
	if p.KnowledgeTypes == nil {
		p.KnowledgeTypes = map[string]KnowledgeType{}
	}
	if p.LessonEvidence == nil {
		p.LessonEvidence = map[string]map[string]any{}
	}
	if p.AssessmentEvidence == nil {
		p.AssessmentEvidence = map[string]map[string]any{}
	}
	if p.FeynmanRetries == nil {
		p.FeynmanRetries = map[string]int{}
	}
	if p.FeynmanExplanations == nil {
		p.FeynmanExplanations = map[string]string{}
	}
	if p.StageFailureCounts == nil {
		p.StageFailureCounts = map[string]int{}
	}
	if p.StageFailureNotes == nil {
		p.StageFailureNotes = map[string]string{}
	}
	if p.LearnerMasteryOverrides == nil {
		p.LearnerMasteryOverrides = map[string]*LearnerMasteryOverride{}
	}
	if p.DeferredObjectives == nil {
		p.DeferredObjectives = map[string]*DeferredObjective{}
	}
	if p.PendingVerifications == nil {
		p.PendingVerifications = map[string]*PendingVerification{}
	}
	if p.ExplainedObjectives == nil {
		p.ExplainedObjectives = map[string]map[string]any{}
	}
	if p.Modules == nil {
		p.Modules = []*LearningModule{}
	}
	if p.SourceExposures == nil {
		p.SourceExposures = []map[string]any{}
	}
	if p.QuizAttempts == nil {
		p.QuizAttempts = []*QuizAttempt{}
	}
	if p.ErrorRecords == nil {
		p.ErrorRecords = []*ErrorRecord{}
	}
	if p.LearningEvidence == nil {
		p.LearningEvidence = []*LearningEvidence{}
	}
	if p.ReviewQueue == nil {
		p.ReviewQueue = []*ReviewTask{}
	}
}
