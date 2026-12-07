package mastery

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"unicode/utf8"

	"github.com/google/uuid"
)

/*
Pure aggregate mutations for a mastery path: what happens to one
LearningProgress when an answer is graded, a qualitative gate is recorded,
state is recomputed, the outline is replaced, an objective is deferred, or
the learner claims mastery. No I/O — persistence stays outside this package.
A function reports an error before it changes anything, where upstream raises
in the middle of the same change; the caller then persists nothing, exactly as
the upstream store does on an exception.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), the pure
in-memory changes of deeptutor/learning/service.py, commit a3bbcc70b
(v1.7.5). Everything that touched the store, emitted events, or read the
clock now takes explicit parameters instead. Two things the upstream store
does on every save are therefore left to the caller: stamping updated_at and
bumping version (deeptutor/learning/storage.py, save and mutate).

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

// ── source-assistance attribution ────────────────────────────────────────────

// sourcePageKey is a conservative physical-page identity, shared by native
// visual/lesson refs; "" when the source lacks one.
func sourcePageKey(source map[string]any) string {
	// source.get("source_ref") or source.get("ref") or source: the first
	// truthy one wins, and only a dict carries an identity — a truthy value of
	// any other shape ends the search without one.
	var ref map[string]any
	switch {
	case pyTruthy(source["source_ref"]):
		ref, _ = source["source_ref"].(map[string]any)
	case pyTruthy(source["ref"]):
		ref, _ = source["ref"].(map[string]any)
	default:
		ref = source
	}
	if ref == nil {
		return ""
	}
	kb := stringField(ref, "kb_ref")
	if kb == "" {
		kb = stringField(ref, "kb_name")
	}
	document := stringField(ref, "document_key")
	if document == "" {
		document = stringField(ref, "source_path")
	}
	digest := stringField(ref, "source_digest")
	if digest == "" {
		digest = stringField(ref, "source_hash")
	}
	page := -1
	hasPage := false
	if value, ok := numberField(ref, "page_index"); ok {
		page = int(value)
		hasPage = true
	} else if value, ok := numberField(ref, "page"); ok {
		page = int(value) - 1
		hasPage = true
	}
	if kb == "" || document == "" || digest == "" || !hasPage || page < 0 {
		return ""
	}
	// Crops do not establish that a nearby printed answer was absent.
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d", kb, document, digest, page)
}

func stringField(source map[string]any, key string) string {
	if value, ok := source[key].(string); ok {
		return value
	}
	return ""
}

// numberField reads an integral number the way upstream reads an int
// (type(x) is int): a JSON integer literal, never a "3.0" or "1e2" literal, a
// bool, or a string. A value decoded to float64 cannot tell 3 from 3.0 any
// more, so every integral float64 passes.
func numberField(source map[string]any, key string) (float64, bool) {
	switch value := source[key].(type) {
	case float64:
		return value, !math.IsInf(value, 0) && !math.IsNaN(value) && value == math.Trunc(value)
	case json.Number:
		integer, err := value.Int64()
		return float64(integer), err == nil
	}
	return 0, false
}

// questionSourcePages collects the physical pages a question draws from.
func questionSourcePages(question *PendingQuestion) map[string]bool {
	sources, _ := question.SourceEvidence["sources"].([]any)
	contract, _ := question.SourceEvidence["assessment_contract"].(map[string]any)
	citations, _ := contract["citations"].([]any)
	if len(citations) > 0 {
		indices := map[float64]bool{}
		for _, row := range citations {
			entry, _ := row.(map[string]any)
			if index, ok := numberField(entry, "index"); ok {
				indices[index] = true
			}
		}
		filtered := make([]any, 0, len(sources))
		for index, row := range sources {
			if indices[float64(index)] {
				filtered = append(filtered, row)
			}
		}
		sources = filtered
	}
	pages := map[string]bool{}
	all := append(append([]any{}, sources...), toAnySlice(question.VisualContext["sources"])...)
	for _, source := range all {
		entry, ok := source.(map[string]any)
		if !ok {
			continue
		}
		if key := sourcePageKey(entry); key != "" {
			pages[key] = true
		}
	}
	return pages
}

func toAnySlice(value any) []any {
	slice, _ := value.([]any)
	return slice
}

// ApplySourceAssistance attaches exposure to this attempt, never to lifelong
// knowledge of a page. Same-turn pre-card display may disclose the
// question/key; a later receipt can assist an already pending question only
// in its registration session. Legacy exposures without native identity are
// not inferred from history.
func ApplySourceAssistance(progress *LearningProgress, question *PendingQuestion) {
	sessionID := question.AssistanceContext["session_id"]
	turnID := question.AssistanceContext["turn_id"]
	if sessionID == "" || turnID == "" {
		return
	}
	exposed := map[string]bool{}
	for _, source := range progress.SourceExposures {
		key := sourcePageKey(source)
		if key == "" {
			continue
		}
		if stringField(source, "session_id") != sessionID {
			continue
		}
		turn, _ := source["turn_id"].(string)
		createdAt, _ := source["created_at"].(float64)
		if turn == turnID || createdAt >= question.CreatedAt {
			exposed[key] = true
		}
	}
	pages := questionSourcePages(question)
	// Without a source identity, independence after public source display is
	// unknown. Preserve practice without inventing independent credit.
	overlaps := len(pages) == 0
	for key := range exposed {
		if pages[key] {
			overlaps = true
			break
		}
	}
	if len(exposed) > 0 && overlaps {
		question.AssistanceUsed = true
	}
}

// QuestionIndependent reports whether a question was answered without
// assistance.
func QuestionIndependent(question *PendingQuestion) bool {
	return !question.AssistanceUsed && !pyTruthy(question.VisualContext["hints_used"])
}

// ── outline replacement ──────────────────────────────────────────────────────

// ReplaceModules replaces all modules and cleans stale knowledge-point state.
func ReplaceModules(progress *LearningProgress, modules []*LearningModule) {
	progress.EnsureMaps()
	newKpIDs := map[string]bool{}
	for _, module := range modules {
		for _, kp := range module.KnowledgePoints {
			newKpIDs[kp.ID] = true
		}
	}
	for key := range progress.MasteryLevels {
		if !newKpIDs[key] {
			delete(progress.MasteryLevels, key)
		}
	}
	for key := range progress.KnowledgeTypes {
		if !newKpIDs[key] {
			delete(progress.KnowledgeTypes, key)
		}
	}
	for key := range progress.QualitativeMastery {
		if !newKpIDs[key] {
			delete(progress.QualitativeMastery, key)
		}
	}
	progress.RepetitionStates = *dropStaleStates(&progress.RepetitionStates, newKpIDs)
	for key := range progress.LearnerMasteryOverrides {
		if !newKpIDs[key] {
			delete(progress.LearnerMasteryOverrides, key)
		}
	}
	for key := range progress.DeferredObjectives {
		if !newKpIDs[key] {
			delete(progress.DeferredObjectives, key)
		}
	}
	for key := range progress.ExplainedObjectives {
		if !newKpIDs[key] {
			delete(progress.ExplainedObjectives, key)
		}
	}
	progress.ErrorRecords = filterSlice(progress.ErrorRecords, func(r *ErrorRecord) bool {
		return newKpIDs[r.KnowledgePointID]
	})
	progress.QuizAttempts = filterSlice(progress.QuizAttempts, func(a *QuizAttempt) bool {
		return newKpIDs[a.KnowledgePointID]
	})
	progress.LearningEvidence = filterSlice(progress.LearningEvidence, func(e *LearningEvidence) bool {
		return newKpIDs[e.KnowledgePointID]
	})
	for key := range progress.FeynmanRetries {
		if !newKpIDs[key] {
			delete(progress.FeynmanRetries, key)
		}
	}
	for key := range progress.FeynmanExplanations {
		if !newKpIDs[key] {
			delete(progress.FeynmanExplanations, key)
		}
	}
	progress.ReviewQueue = filterSlice(progress.ReviewQueue, func(t *ReviewTask) bool {
		return newKpIDs[t.KnowledgePointID]
	})
	// Clear global stage failure records — different modules should not share
	// failure counts.
	progress.StageFailureCounts = map[string]int{}
	progress.StageFailureNotes = map[string]string{}

	// The aggregate keeps its own list, like list(modules): a slice the caller
	// appends to afterwards must not grow the path.
	progress.Modules = make([]*LearningModule, len(modules))
	copy(progress.Modules, modules)
	for _, module := range modules {
		for _, kp := range module.KnowledgePoints {
			progress.KnowledgeTypes[kp.ID] = kp.Type
		}
	}
}

func dropStaleStates(states *StateMap, keep map[string]bool) *StateMap {
	dropped := &StateMap{}
	for _, id := range states.Keys() {
		state, _ := states.Get(id)
		if keep[id] {
			dropped.Set(id, state)
		}
	}
	return dropped
}

func filterSlice[T any](items []T, keep func(T) bool) []T {
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if keep(item) {
			kept = append(kept, item)
		}
	}
	return kept
}

// AdvanceStage moves the current stage and stamps the aggregate.
func AdvanceStage(progress *LearningProgress, nextStage LearningStage, now float64) {
	progress.CurrentStage = nextStage
	progress.UpdatedAt = now
}

// SwitchModule points the session at moduleID and resets it to that module's
// first teaching stage. It reports whether the module exists; the caller is
// responsible for persisting.
func SwitchModule(progress *LearningProgress, moduleID string, now float64) bool {
	found := false
	for _, module := range progress.Modules {
		if module.ID == moduleID {
			found = true
			break
		}
	}
	if found {
		progress.CurrentModuleID = moduleID
		progress.CurrentKpIndex = 0
		progress.CurrentStage = StageExplain
		progress.UpdatedAt = now
	}
	return found
}

// ── quiz attempts and mastery ────────────────────────────────────────────────

// RecordQuizAttempt appends one attempt and maintains error records: a wrong
// answer opens or retries an error record, a correct answer graduates one.
// now stamps the retry history and the aggregate.
func RecordQuizAttempt(progress *LearningProgress, attempt *QuizAttempt, now float64) {
	progress.EnsureMaps()
	if !attempt.IsCorrect && attempt.ErrorType != nil {
		// Find existing error record for this question + knowledge point.
		existingIndex := -1
		for i, rec := range progress.ErrorRecords {
			if rec.QuestionID == attempt.QuestionID &&
				rec.KnowledgePointID == attempt.KnowledgePointID {
				existingIndex = i
				break
			}
		}
		if existingIndex >= 0 {
			existing := progress.ErrorRecords[existingIndex]
			existing.RetryHistory = append(existing.RetryHistory, &RetryAttempt{
				Timestamp:     now,
				IsCorrect:     false,
				AttemptNumber: len(existing.RetryHistory) + 1,
			})
			existing.Status = "retrying"
		} else {
			progress.ErrorRecords = append(progress.ErrorRecords, &ErrorRecord{
				ID:               uuid4Hex(),
				QuestionID:       attempt.QuestionID,
				KnowledgePointID: attempt.KnowledgePointID,
				ModuleID:         attempt.ModuleID,
				ErrorType:        *attempt.ErrorType,
				SelfAttribution:  attempt.SelfAttribution,
				RetryHistory:     []*RetryAttempt{},
				Status:           "active",
				CreatedAt:        now,
			})
		}
	} else if attempt.IsCorrect {
		// Graduate any active error record for this question + knowledge point.
		for _, rec := range progress.ErrorRecords {
			if rec.QuestionID == attempt.QuestionID &&
				rec.KnowledgePointID == attempt.KnowledgePointID &&
				(rec.Status == "active" || rec.Status == "retrying") {
				rec.RetryHistory = append(rec.RetryHistory, &RetryAttempt{
					Timestamp:     now,
					IsCorrect:     true,
					AttemptNumber: len(rec.RetryHistory) + 1,
				})
				rec.Status = "graduated"
				break
			}
		}
	}
	progress.QuizAttempts = append(progress.QuizAttempts, attempt)
	progress.UpdatedAt = now
}

// CalculateMastery is mastery 0..1 for kpID from its attempt history.
// Partial credit counts as 0.5; voided and assisted attempts are excluded.
func CalculateMastery(progress *LearningProgress, kpID string) float64 {
	correctness := make([]float64, 0, len(progress.QuizAttempts))
	for _, attempt := range progress.QuizAttempts {
		if attempt.KnowledgePointID != kpID || attempt.Voided || !attempt.Independent {
			continue
		}
		if attempt.Result != nil && *attempt.Result == "partial" {
			correctness = append(correctness, 0.5)
			continue
		}
		if attempt.IsCorrect {
			correctness = append(correctness, 1.0)
		} else {
			correctness = append(correctness, 0.0)
		}
	}
	return ComputeMastery(correctness)
}

// UpdateMastery stores one knowledge point's mastery and stamps the
// aggregate.
func UpdateMastery(progress *LearningProgress, kpID string, level, now float64) {
	progress.EnsureMaps()
	progress.MasteryLevels[kpID] = level
	progress.UpdatedAt = now
}

// GradeParams carries one graded answer into ApplyGrade.
type GradeParams struct {
	QuestionID       string
	KnowledgePointID string
	ModuleID         string
	UserAnswer       string
	ExpectedAnswer   string
	QuestionType     string
	SelfAttribution  string
	SessionID        string
	TurnID           string
	VisualContext    map[string]any
	AssistanceUsed   bool
	// Verdict, when present, replaces string grading; its Result decides
	// correctness and its fields enrich the recorded evidence.
	Verdict *Verdict
}

// ApplyGrade mutates one aggregate with a grade without performing I/O:
// record attempt -> recompute mastery -> advance the spaced-repetition state
// -> rebuild the review queue. Grading is fail-closed: with no stored expected
// answer, or with a question type that grades nothing, the attempt is
// recorded wrong, never right. The error reports what upstream raises on — an
// unusable hints count, a verdict with no recordable result, a retention
// target out of range — and leaves the aggregate untouched.
func ApplyGrade(progress *LearningProgress, params GradeParams,
	scheduler *SpacedRepetitionScheduler, now float64,
) (bool, error) {
	hints, err := assistedHints(params)
	if err != nil {
		return false, err
	}
	if params.Verdict != nil {
		if err := checkVerdictResult(params.Verdict.Result); err != nil {
			return false, err
		}
	}
	if err := checkSchedulable(progress, params.KnowledgePointID, scheduler); err != nil {
		return false, err
	}
	progress.EnsureMaps()
	isCorrect := false
	result := "incorrect"
	if params.Verdict != nil {
		isCorrect = params.Verdict.Result == VerdictCorrect
		result = string(params.Verdict.Result)
	} else {
		// The question type is taken as given: one that grades nothing fails
		// closed like a missing answer key.
		isCorrect = params.ExpectedAnswer != "" &&
			GradeAnswer(params.UserAnswer, params.ExpectedAnswer, params.QuestionType)
		if isCorrect {
			result = "correct"
		}
	}
	// Capture the active retry before recording this answer graduates it.
	// Past retries on this or another question must not weaken later reviews.
	retrying := false
	for _, rec := range progress.ErrorRecords {
		if rec.QuestionID == params.QuestionID &&
			rec.KnowledgePointID == params.KnowledgePointID &&
			(rec.Status == "active" || rec.Status == "retrying") {
			retrying = true
			break
		}
	}
	alreadyScheduled := false
	if _, ok := progress.RepetitionStates.Get(params.KnowledgePointID); ok {
		alreadyScheduled = true
	}
	visualContext := params.VisualContext
	if visualContext == nil {
		visualContext = map[string]any{}
	}
	attempt := NewQuizAttempt(params.QuestionID, params.KnowledgePointID, params.ModuleID,
		isCorrect, now)
	attempt.Result = &result
	attempt.UserAnswer = params.UserAnswer
	attempt.SelfAttribution = params.SelfAttribution
	if !isCorrect && (params.Verdict == nil || params.Verdict.Result != VerdictPartial) {
		errorType := ClassifyError(params.UserAnswer)
		attempt.ErrorType = &errorType
	}
	attempt.Independent = !params.AssistanceUsed && !pyTruthy(visualContext["hints_used"])
	attempt.VisualContext = visualContext
	RecordQuizAttempt(progress, attempt, now)

	if params.KnowledgePointID != "" {
		kpID := params.KnowledgePointID
		delete(progress.DeferredObjectives, kpID)
		evidence := recordQuizEvidence(progress, kpID, recordQuizEvidenceParams{
			questionID:     params.QuestionID,
			isCorrect:      isCorrect,
			retrying:       retrying,
			sessionID:      params.SessionID,
			turnID:         params.TurnID,
			assessmentType: "quiz",
			timestamp:      now,
		})
		if alreadyScheduled {
			evidence.AssessmentType = "review"
		}
		evidence.VisualContext = visualContext
		evidence.HintsUsed = hints
		if evidence.HintsUsed > 0 && isCorrect {
			capQuality(evidence, 0.6)
		}
		if params.Verdict != nil {
			evidence.Result = string(params.Verdict.Result)
			evidence.Quality = verdictQuality(params.Verdict.Result)
			confidence := params.Verdict.Confidence
			evidence.Confidence = &confidence
			evidence.LearnerAnswer = params.UserAnswer
			evidence.Feedback = params.Verdict.Feedback
			if evidence.HintsUsed > 0 && isCorrect {
				capQuality(evidence, 0.6)
			}
		}
		UpdateMastery(progress, kpID, CalculateMastery(progress, kpID), now)
		kpType, hasType := progress.KnowledgeTypes[kpID]
		if hasType && scheduler != nil {
			state, hasState := progress.RepetitionStates.Get(kpID)
			if !hasState {
				initial, err := scheduler.GetInitialState(kpType, now, progress.DesiredRetention)
				if err != nil {
					return isCorrect, err
				}
				state = initial
			}
			progress.RepetitionStates.Set(kpID, state)
			scheduler.ScheduleReview(state, kpType, evidence, evidence.Timestamp)
			progress.ReviewQueue = scheduler.BuildReviewQueue(progress, now)
		}
	}
	return isCorrect, nil
}

// assistedHints is the hint count an answer was given:
// max(int((visual_context or {}).get("hints_used") or 0), int(assistance_used)).
// The count is whatever truthy value the context carries, read as a whole
// number; assistance alone counts as one hint, and without it a negative
// count is still at least zero, as max with int(False) makes it.
func assistedHints(params GradeParams) (int, error) {
	hints := 0
	if value := params.VisualContext["hints_used"]; pyTruthy(value) {
		count, err := pyInt(value)
		if err != nil {
			return 0, fmt.Errorf("hints_used: %w", err)
		}
		hints = count
	}
	if params.AssistanceUsed {
		return maxInt(hints, 1), nil
	}
	return maxInt(hints, 0), nil
}

// checkVerdictResult accepts the three results a verdict can record: the
// quality table upstream indexes with the result has no other key.
func checkVerdictResult(result VerdictResult) error {
	switch result {
	case VerdictCorrect, VerdictPartial, VerdictIncorrect:
		return nil
	}
	return fmt.Errorf("verdict result %q cannot be recorded", result)
}

// checkSchedulable validates what scheduling under this aggregate would raise
// on: a knowledge point that has a type but no repetition state yet gets one
// under the path's retention target, which has to be in range.
func checkSchedulable(progress *LearningProgress, kpID string,
	scheduler *SpacedRepetitionScheduler,
) error {
	if kpID == "" || scheduler == nil {
		return nil
	}
	if _, hasType := progress.KnowledgeTypes[kpID]; !hasType {
		return nil
	}
	if _, scheduled := progress.RepetitionStates.Get(kpID); scheduled {
		return nil
	}
	_, err := ValidateDesiredRetention(progress.DesiredRetention)
	return err
}

// recordQuizEvidenceParams carries the optional fields of evidence recording.
type recordQuizEvidenceParams struct {
	questionID     string
	isCorrect      bool
	retrying       bool
	sessionID      string
	turnID         string
	assessmentType string
	timestamp      float64
}

// recordQuizEvidence appends one durable quiz evidence row.
func recordQuizEvidence(progress *LearningProgress, kpID string,
	params recordQuizEvidenceParams,
) *LearningEvidence {
	attemptCount := 0
	for _, attempt := range progress.QuizAttempts {
		if attempt.KnowledgePointID == kpID && !attempt.Voided {
			attemptCount++
		}
	}
	quality := 0.0
	if params.isCorrect {
		quality = 1.0
		if params.retrying {
			quality = 0.6
		}
	}
	evidence := NewLearningEvidence(kpID)
	evidence.QuestionID = params.questionID
	evidence.AssessmentType = params.assessmentType
	evidence.Result = "incorrect"
	if params.isCorrect {
		evidence.Result = "correct"
	}
	evidence.Quality = &quality
	evidence.AttemptCount = maxInt(1, attemptCount)
	evidence.SessionID = params.sessionID
	evidence.TurnID = params.turnID
	evidence.Timestamp = params.timestamp
	progress.LearningEvidence = append(progress.LearningEvidence, evidence)
	return evidence
}

func capQuality(evidence *LearningEvidence, capValue float64) {
	floor := 1.0
	if evidence.Quality != nil {
		floor = *evidence.Quality
	}
	capped := math.Min(floor, capValue)
	evidence.Quality = &capped
}

func verdictQuality(result VerdictResult) *float64 {
	quality := 0.0
	switch result {
	case VerdictCorrect:
		quality = 1.0
	case VerdictPartial:
		quality = 0.5
	}
	return &quality
}

// ── pending question ─────────────────────────────────────────────────────────

// SetPendingQuestion stores the question the tutor just posed so its expected
// answer can be graded deterministically on a later turn (never via the
// model).
func SetPendingQuestion(progress *LearningProgress, pending *PendingQuestion, now float64) {
	questions := pending.Questions
	if len(questions) == 0 {
		questions = []*PendingQuestion{pending}
	}
	for _, question := range questions {
		ApplySourceAssistance(progress, question)
	}
	progress.PendingQuestion = pending
	progress.UpdatedAt = now
}

// ClearPendingQuestion drops the outstanding question.
func ClearPendingQuestion(progress *LearningProgress, now float64) {
	progress.PendingQuestion = nil
	progress.UpdatedAt = now
}

// ── qualitative gate ─────────────────────────────────────────────────────────

// RecordQualitativeInMemory records the qualitative (CONCEPT / DESIGN) gate
// outcome. The boolean is the gate of record; mastery_levels is nudged only
// so the map's colour matches the gate (full on pass, capped on fail). Every
// assessment applies the same retention transition that evidence replay uses.
// It reports false when the same session/turn already produced this verdict.
// Like ApplyGrade, an error leaves the aggregate untouched.
func RecordQualitativeInMemory(progress *LearningProgress, kpID string, passed bool,
	evidenceText string, scheduler *SpacedRepetitionScheduler,
	sessionID, turnID string, verdict *Verdict, now float64,
) (bool, error) {
	evidenceID := ""
	if sessionID != "" || turnID != "" {
		evidenceID = uuid5Hex("deeptutor:qualitative:" + sessionID + ":" + turnID + ":" + kpID)
		for _, item := range progress.LearningEvidence {
			if item.EvidenceID == evidenceID {
				return false, nil
			}
		}
	}
	if verdict != nil {
		if err := checkVerdictResult(verdict.Result); err != nil {
			return false, err
		}
	}
	if err := checkSchedulable(progress, kpID, scheduler); err != nil {
		return false, err
	}
	progress.EnsureMaps()
	progress.QualitativeMastery[kpID] = passed
	delete(progress.DeferredObjectives, kpID)
	current := progress.MasteryLevels[kpID]
	if passed {
		progress.MasteryLevels[kpID] = math.Max(current, 1.0)
	} else {
		progress.MasteryLevels[kpID] = math.Min(current, 0.4)
	}
	if evidenceText != "" {
		progress.FeynmanExplanations[kpID] = evidenceText
	}
	reviewEvidence := NewLearningEvidence(kpID)
	reviewEvidence.EvidenceID = evidenceID
	reviewEvidence.Timestamp = now
	reviewEvidence.AssessmentType = "qualitative"
	if verdict != nil {
		reviewEvidence.Result = string(verdict.Result)
		reviewEvidence.Quality = verdictQuality(verdict.Result)
		confidence := verdict.Confidence
		reviewEvidence.Confidence = &confidence
		reviewEvidence.Feedback = verdict.Feedback
		reviewEvidence.ReferenceAnswer = verdict.ReferenceAnswer
		reviewEvidence.Missing = verdict.Missing
		// A verdict that graded only the sources covering part of the
		// objective says so on the evidence row.
		reviewEvidence.AssessmentScope = verdict.AssessmentScope
	} else {
		reviewEvidence.Result = "partial"
		if passed {
			reviewEvidence.Result = "correct"
		}
		quality := 0.2
		if passed {
			quality = 0.9
			if evidenceText != "" {
				quality = 1.0
			}
		}
		reviewEvidence.Quality = &quality
	}
	reviewEvidence.LearnerAnswer = evidenceText
	reviewEvidence.AttemptCount = 1
	reviewEvidence.SessionID = sessionID
	reviewEvidence.TurnID = turnID
	progress.LearningEvidence = append(progress.LearningEvidence, reviewEvidence)
	kpType, hasType := progress.KnowledgeTypes[kpID]
	if hasType && scheduler != nil {
		state, hasState := progress.RepetitionStates.Get(kpID)
		if !hasState {
			initial, err := scheduler.GetInitialState(kpType, reviewEvidence.Timestamp,
				progress.DesiredRetention)
			if err != nil {
				return true, err
			}
			state = initial
		}
		progress.RepetitionStates.Set(kpID, state)
		scheduler.ScheduleReview(state, kpType, reviewEvidence, reviewEvidence.Timestamp)
		progress.ReviewQueue = scheduler.BuildReviewQueue(progress, now)
	}
	progress.UpdatedAt = now
	return true, nil
}

// ── recompute ────────────────────────────────────────────────────────────────

// RecomputeObjectiveState re-derives mastery and the retention state for one
// objective from its durable history. An error leaves the aggregate untouched.
func RecomputeObjectiveState(progress *LearningProgress, kpID string,
	scheduler *SpacedRepetitionScheduler, now float64,
) error {
	if kpID == "" {
		return nil
	}
	progress.EnsureMaps()
	kpType, hasType := progress.KnowledgeTypes[kpID]
	attempts := filterSlice(progress.QuizAttempts, func(a *QuizAttempt) bool {
		return a.KnowledgePointID == kpID && !a.Voided
	})
	events := filterSlice(progress.LearningEvidence, func(e *LearningEvidence) bool {
		return e.KnowledgePointID == kpID
	})
	if hasType && scheduler != nil && len(events)+len(attempts) > 0 {
		// Both replay branches below run under the path's retention target.
		if _, err := ValidateDesiredRetention(progress.DesiredRetention); err != nil {
			return err
		}
	}
	UpdateMastery(progress, kpID, CalculateMastery(progress, kpID), now)
	if scheduler == nil {
		return nil
	}
	switch {
	case !hasType || (len(attempts) == 0 && len(events) == 0):
		progress.RepetitionStates.Delete(kpID)
	case len(events) > 0:
		// Live transitions follow durable append order. A linked assessment
		// can arrive after a newer one with an older source timestamp;
		// sorting it here would make repair diverge.
		replayed, err := scheduler.Replay(kpType, events, ReplayOptions{
			DesiredRetention: &progress.DesiredRetention,
		})
		if err != nil {
			return err
		}
		progress.RepetitionStates.Set(kpID, replayed)
	default:
		sorted := make([]*QuizAttempt, len(attempts))
		copy(sorted, attempts)
		sort.SliceStable(sorted, func(i, j int) bool {
			return sorted[i].Timestamp < sorted[j].Timestamp
		})
		synthesized := make([]*LearningEvidence, 0, len(sorted))
		for index, attempt := range sorted {
			result := "incorrect"
			if attempt.IsCorrect {
				result = "correct"
			}
			quality := 0.0
			if attempt.IsCorrect {
				quality = 1.0
			}
			event := NewLearningEvidence(kpID)
			event.QuestionID = attempt.QuestionID
			event.Timestamp = attempt.Timestamp
			event.AssessmentType = "quiz"
			event.Result = result
			event.Quality = &quality
			event.AttemptCount = index + 1
			synthesized = append(synthesized, event)
		}
		replayed, err := scheduler.Replay(kpType, synthesized, ReplayOptions{
			DesiredRetention: &progress.DesiredRetention,
		})
		if err != nil {
			return err
		}
		progress.RepetitionStates.Set(kpID, replayed)
	}
	progress.ReviewQueue = scheduler.BuildReviewQueue(progress, now)
	return nil
}

// ── defer and learner override ───────────────────────────────────────────────

// DeferObjective skips an objective for now without recording mastery. With
// an empty kpID the pending question's objective (or the next objective) is
// deferred. The returned payload is the upstream result: the objective and
// whether an outstanding question was abandoned by it. The note is stored on
// the objective, stripped and cut to 500 characters.
func DeferObjective(progress *LearningProgress, kpID, note string, now float64) (map[string]any, error) {
	progress.EnsureMaps()
	targetID := PyStrip(kpID)
	if targetID == "" {
		if pending := progress.PendingQuestion; pending != nil {
			targetID = pending.KnowledgePointID
		} else {
			targetID = NextObjective(progress, now, "").KnowledgePointID
		}
	}
	kp, _, _ := FindKnowledgePoint(progress, targetID)
	if kp == nil {
		return nil, fmt.Errorf("unknown objective %q", targetID)
	}
	if IsMastered(progress, kp) {
		return nil, fmt.Errorf("%q is already mastered, so there is nothing to defer", kp.Name)
	}
	abandoned := false
	if pending := progress.PendingQuestion; pending != nil {
		questions := pending.Questions
		if len(questions) == 0 {
			questions = []*PendingQuestion{pending}
		}
		for _, question := range questions {
			if question.KnowledgePointID == targetID {
				progress.PendingQuestion = nil
				abandoned = true
				break
			}
		}
	}
	storedNote := clampRunes(PyStrip(note), 500)
	progress.DeferredObjectives[targetID] = &DeferredObjective{
		KnowledgePointID: targetID,
		Note:             storedNote,
		CreatedAt:        now,
	}
	return map[string]any{
		"knowledge_point_id": targetID,
		"abandoned_question": abandoned,
	}, nil
}

// clampRunes cuts value to at most limit characters, like value[:limit].
func clampRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}

// SetLearnerMasteryOverride sets or clears an explicit learner claim without
// changing evidence.
func SetLearnerMasteryOverride(progress *LearningProgress, kpID string,
	mastered bool, note string, now float64,
) error {
	progress.EnsureMaps()
	kp, _, _ := FindKnowledgePoint(progress, kpID)
	if kp == nil {
		return fmt.Errorf("unknown objective %q", kpID)
	}
	if mastered {
		progress.LearnerMasteryOverrides[kpID] = &LearnerMasteryOverride{
			KnowledgePointID: kpID,
			Note:             clampRunes(PyStrip(note), 500),
			CreatedAt:        now,
		}
		delete(progress.DeferredObjectives, kpID)
		return nil
	}
	delete(progress.LearnerMasteryOverrides, kpID)
	return nil
}

// ── deterministic ids ────────────────────────────────────────────────────────

// uuid5Hex replicates uuid.uuid5(NAMESPACE_URL, name).hex: a SHA1-based id
// rendered as 32 lowercase hex characters, so qualitative evidence ids match
// what the upstream engine wrote.
func uuid5Hex(name string) string {
	value := uuid.NewSHA1(uuid.NameSpaceURL, []byte(name))
	return hex.EncodeToString(value[:])
}

// uuid4Hex renders a random id as 32 hex characters, like uuid.uuid4().hex.
// Nothing in this package reads the clock, so there is no time-based id to
// fall back to: crypto/rand has no failure to recover from on a supported
// Go toolchain, and a failed read is a broken runtime.
func uuid4Hex() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic("mastery: crypto/rand is unavailable: " + err.Error())
	}
	return hex.EncodeToString(id[:])
}
