package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/tools.py (MasteryRepairQuestionTool)
and deeptutor/learning/service.py (repair_question,
repair_question_semantic, _quiz_evidence_matches_attempt,
_drop_quiz_evidence_for_attempts, _update_quiz_evidence_for_attempts).

Not ported, as nowhere in this build: question groups, visual practice and
the source evidence packets a correction is validated against upstream. The
question bank the tool syncs a repair to does not exist here either.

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
	"context"
	"encoding/json"
	"math"
	"strings"
)

// ── the evidence a quiz attempt leaves ───────────────────────────────────────

// quizEvidenceTypes are the evidence rows a quiz attempt leaves: a first
// answer, or a review of one.
var quizEvidenceTypes = map[string]bool{"quiz": true, "review": true}

// quizEvidenceWindow is how close, in seconds, a legacy evidence row that
// carries no question id has to be to an attempt to be its own.
const quizEvidenceWindow = 2.0

// quizEvidenceMatchesAttempt reports whether an evidence row is one of an
// attempt's. A row that names its question matches by that id alone; one from
// before the linkage matches by objective and a narrow timestamp window, so
// old paths stay repairable without risking newer linked rows.
func quizEvidenceMatchesAttempt(event *LearningEvidence, attempt *QuizAttempt) bool {
	if event.KnowledgePointID != attempt.KnowledgePointID || !quizEvidenceTypes[event.AssessmentType] {
		return false
	}
	if event.QuestionID != "" {
		return event.QuestionID == attempt.QuestionID
	}
	return math.Abs(event.Timestamp-attempt.Timestamp) <= quizEvidenceWindow
}

// matchedAttempt is the first of the attempts the row is evidence of, or -1.
func matchedAttempt(event *LearningEvidence, unmatched []*QuizAttempt) int {
	for index, attempt := range unmatched {
		if quizEvidenceMatchesAttempt(event, attempt) {
			return index
		}
	}
	return -1
}

// withoutAt removes the attempt at index of the slice.
func withoutAt(attempts []*QuizAttempt, index int) []*QuizAttempt {
	return append(attempts[:index], attempts[index+1:]...)
}

// DropQuizEvidenceForAttempts takes the evidence of attempts off the path, as
// a voided question's must go. Each row is matched to one attempt only. When
// fewer rows name a question than there are attempts, the rest are taken to be
// legacy rows without an id, and as many of those are dropped for the
// objective, the latest first.
func DropQuizEvidenceForAttempts(progress *LearningProgress, attempts []*QuizAttempt) {
	if len(attempts) == 0 {
		return
	}
	unmatched := append([]*QuizAttempt{}, attempts...)
	kept := []*LearningEvidence{}
	for _, event := range progress.LearningEvidence {
		if index := matchedAttempt(event, unmatched); index >= 0 {
			unmatched = withoutAt(unmatched, index)
			continue
		}
		kept = append(kept, event)
	}
	leftover := map[string]int{}
	for _, attempt := range unmatched {
		leftover[attempt.KnowledgePointID]++
	}
	if len(leftover) > 0 {
		rebuilt := make([]*LearningEvidence, 0, len(kept))
		for index := len(kept) - 1; index >= 0; index-- {
			event := kept[index]
			if leftover[event.KnowledgePointID] > 0 && event.QuestionID == "" &&
				quizEvidenceTypes[event.AssessmentType] {
				leftover[event.KnowledgePointID]--
				continue
			}
			rebuilt = append(rebuilt, event)
		}
		kept = make([]*LearningEvidence, 0, len(rebuilt))
		for index := len(rebuilt) - 1; index >= 0; index-- {
			kept = append(kept, rebuilt[index])
		}
	}
	progress.LearningEvidence = kept
}

// UpdateQuizEvidenceForAttempts rewrites the evidence of attempts a corrected
// key re-graded: its result and quality follow the attempt's new verdict. A
// correct answer given with hints keeps at most the assisted quality.
func UpdateQuizEvidenceForAttempts(progress *LearningProgress, attempts []*QuizAttempt) {
	if len(attempts) == 0 {
		return
	}
	unmatched := append([]*QuizAttempt{}, attempts...)
	for _, event := range progress.LearningEvidence {
		index := matchedAttempt(event, unmatched)
		if index < 0 {
			continue
		}
		attempt := unmatched[index]
		unmatched = withoutAt(unmatched, index)
		result := "incorrect"
		if attempt.IsCorrect {
			result = "correct"
		}
		if attempt.Result != nil && *attempt.Result != "" {
			result = *attempt.Result
		}
		event.Result = result
		quality := map[string]float64{"correct": 1.0, "partial": 0.5, "incorrect": 0.0}[result]
		event.Quality = &quality
		if event.HintsUsed > 0 && attempt.IsCorrect {
			capQuality(event, 0.6)
		}
	}
}

// ── what a repair is ─────────────────────────────────────────────────────────

// RepairParams is one mastery_repair_question call: what to repair, how, and
// why — the reason is kept, so the repair can be audited.
type RepairParams struct {
	// QuestionID is the question to repair; empty takes the open one, else the
	// latest.
	QuestionID string
	// Action is "void" or "correct".
	Action string
	// ExpectedAnswer is the corrected answer key, for a correction.
	ExpectedAnswer string
	// Explanation is the corrected standard explanation shown on the card,
	// for a correction. One written for the old key contradicts the corrected
	// one, so a correction replaces it with this, or with nothing.
	Explanation string
	// Reason is why the question or its key is being repaired.
	Reason    string
	SessionID string
	TurnID    string
}

// RepairAssessment is what the semantic pass judged before a correction is
// committed: the question as corrected, the verdict's receipt, and what the
// commit is fenced on — the interaction and the objective have to be what they
// were when judged.
type RepairAssessment struct {
	State     string
	Objective string
	Question  *PendingQuestion
	// Receipt is the verdict on the stored answer; nil when there was none to
	// judge.
	Receipt map[string]any
}

// mergedMaps is base under overlays, each a shallow layer over the one before.
func mergedMaps(base map[string]any, overlays ...map[string]any) map[string]any {
	merged := map[string]any{}
	for key, value := range base {
		merged[key] = value
	}
	for _, overlay := range overlays {
		for key, value := range overlay {
			merged[key] = value
		}
	}
	return merged
}

// copyQuestion is a question as it stands, apart from it.
func copyQuestion(question *PendingQuestion) (*PendingQuestion, error) {
	data, err := json.Marshal(question)
	if err != nil {
		return nil, err
	}
	clone := &PendingQuestion{}
	if err := clone.UnmarshalJSON(data); err != nil {
		return nil, err
	}
	return clone, nil
}

// RepairQuestionIn voids or re-keys one question inside a unit of work, and
// rebuilds its objective's evidence. A void takes every attempt on the
// question off the path — out of mastery, the error records, review and the
// evidence rows — and closes the question if it is open. A correction writes
// the true key, re-grades each stored reply against it, and keeps the error
// records in step. assessment is what the semantic pass judged; a correction
// that owes its verdict to the judge cannot be committed without one.
// newRecordID is the id a newly opened error record takes. What the repair did
// is returned in the terms upstream's repair_question reports, and an event
// says it publicly.
func RepairQuestionIn(tx InteractionTx, params RepairParams, assessment *RepairAssessment,
	newRecordID func() string,
) (map[string]any, error) {
	action := strings.ToLower(PyStrip(params.Action))
	if action != "void" && action != "correct" {
		return nil, &InteractionError{Message: "action must be 'void' or 'correct'"}
	}
	note := clampRunes(PyStrip(params.Reason), 500)
	if note == "" {
		return nil, &InteractionError{Message: "A reason is required so the repair can be audited"}
	}
	if action == "correct" && PyStrip(params.ExpectedAnswer) == "" {
		return nil, &InteractionError{Message: "correcting a question requires the new expected_answer"}
	}

	progress := tx.Progress()
	// Which question: the one named, else the open one, else the one on the
	// card, else the latest attempted.
	requestedID := PyStrip(params.QuestionID)
	var interaction *Interaction
	if requestedID != "" {
		interaction = tx.GetInteraction(requestedID)
	}
	if interaction == nil && requestedID == "" {
		interaction = tx.ActiveInteraction()
	}
	pending := progress.PendingQuestion
	resolvedID := requestedID
	switch {
	case interaction != nil:
		resolvedID = interaction.InteractionID
	case requestedID != "":
	case pending != nil:
		resolvedID = pending.QuestionID
	default:
		for index := len(progress.QuizAttempts) - 1; index >= 0; index-- {
			if attempt := progress.QuizAttempts[index]; !attempt.Voided {
				resolvedID = attempt.QuestionID
				break
			}
		}
	}
	if resolvedID == "" {
		return nil, &NoPendingInteractionError{Message: "No question is available to repair"}
	}
	if interaction == nil {
		interaction = tx.GetInteraction(resolvedID)
	}
	if pending != nil && pending.QuestionID != resolvedID {
		pending = nil
	} else if pending == nil && progress.PendingQuestion != nil &&
		progress.PendingQuestion.QuestionID == resolvedID {
		pending = progress.PendingQuestion
	}

	attempts := []*QuizAttempt{}
	for _, attempt := range progress.QuizAttempts {
		if attempt.QuestionID == resolvedID {
			attempts = append(attempts, attempt)
		}
	}
	var question *PendingQuestion
	if interaction != nil {
		question = interaction.Question
	} else {
		question = pending
	}
	originalExpected := ""
	if question != nil {
		originalExpected = question.ExpectedAnswer
	}
	previousResult := map[string]any{}
	if interaction != nil {
		previousResult = mergedMaps(interaction.Result)
	}
	if confidence, set := previousResult["confidence"]; action == "correct" && set &&
		confidence != nil && assessment == nil {
		return nil, &InteractionError{
			Message: "A semantic verdict requires semantic re-evaluation; use repair_question_semantic.",
		}
	}
	if assessment != nil {
		// Judged between units of work: nothing may have changed since.
		changed := interaction == nil
		if !changed {
			state, err := Fingerprint(interaction)
			if err != nil {
				return nil, err
			}
			objective, err := ObjectiveFingerprint(progress, question.KnowledgePointID)
			if err != nil {
				return nil, err
			}
			changed = state != assessment.State || objective != assessment.Objective
		}
		if changed {
			return nil, &InteractionError{Message: "Question or answer changed during correction; retry."}
		}
		question = assessment.Question
		interaction.Question = question
	}
	if question != nil && len(question.Questions) > 0 {
		return nil, &InteractionError{
			Message: "A group has no aggregate answer key; review or challenge an individual child question_id",
		}
	}
	kpID, moduleID := "", ""
	if question != nil {
		kpID, moduleID = question.KnowledgePointID, question.ModuleID
	}
	if len(attempts) > 0 {
		if kpID == "" {
			kpID = attempts[0].KnowledgePointID
		}
		if moduleID == "" {
			moduleID = attempts[0].ModuleID
		}
	}
	questionType := "short"
	if question != nil {
		questionType = question.QuestionType
	}
	previousExpected := originalExpected
	var previousIsCorrect any
	if len(attempts) > 0 {
		previousIsCorrect = attempts[0].IsCorrect
	}
	userAnswer := ""
	if interaction != nil {
		userAnswer = interaction.UserAnswer
	}
	if userAnswer == "" && len(attempts) > 0 {
		userAnswer = pyTruthyDefault(attempts[0].UserAnswer, "")
	}

	repairedCorrect := previousIsCorrect
	newExpected := previousExpected
	if action == "void" {
		for _, attempt := range attempts {
			attempt.Voided, attempt.VoidReason = true, note
		}
		progress.ErrorRecords = filterSlice(progress.ErrorRecords, func(record *ErrorRecord) bool {
			return record.QuestionID != resolvedID
		})
		if pending != nil {
			progress.PendingQuestion = nil
		}
		if active := tx.ActiveInteraction(); active != nil && active.InteractionID == resolvedID {
			if _, err := tx.AbandonActiveInteractions(); err != nil {
				return nil, err
			}
		} else if interaction != nil && interaction.Status != InteractionAbandoned {
			interaction.Result = mergedMaps(interaction.Result, map[string]any{"voided": true, "reason": note})
			if err := tx.PutInteraction(interaction); err != nil {
				return nil, err
			}
		}
		DropQuizEvidenceForAttempts(progress, attempts)
		repairedCorrect = nil
	} else {
		newExpected = PyStrip(params.ExpectedAnswer)
		newExplanation := clampRunes(PyStrip(params.Explanation), 2000)
		if question != nil {
			question.ExpectedAnswer = newExpected
			question.Explanation = newExplanation
		}
		if interaction != nil {
			interaction.Question.ExpectedAnswer = newExpected
			interaction.Question.Explanation = newExplanation
		}
		if progress.PendingQuestion != nil && progress.PendingQuestion.QuestionID == resolvedID {
			progress.PendingQuestion.ExpectedAnswer = newExpected
			progress.PendingQuestion.Explanation = newExplanation
		}
		for _, attempt := range attempts {
			if attempt.Voided {
				continue
			}
			answer := pyTruthyDefault(attempt.UserAnswer, "")
			var receipt map[string]any
			if assessment != nil {
				receipt = assessment.Receipt
			}
			isCorrect := false
			if receipt != nil {
				isCorrect = receipt["result"] == "correct"
			} else {
				isCorrect = newExpected != "" && GradeAnswer(answer, newExpected, questionType)
			}
			attempt.IsCorrect = isCorrect
			result := "incorrect"
			if isCorrect {
				result = "correct"
			}
			if receipt != nil {
				result = pyStr(receipt["result"])
			}
			attempt.Result = &result
			attempt.ErrorType = nil
			if !isCorrect && result != "partial" {
				errorType := ClassifyError(answer)
				attempt.ErrorType = &errorType
			}
			repairedCorrect = isCorrect
			switch {
			case isCorrect:
				for _, record := range progress.ErrorRecords {
					if record.QuestionID == resolvedID {
						record.Status = "graduated"
					}
				}
			case result == "partial":
				progress.ErrorRecords = filterSlice(progress.ErrorRecords, func(record *ErrorRecord) bool {
					return record.QuestionID != resolvedID
				})
			default:
				known := false
				for _, record := range progress.ErrorRecords {
					known = known || record.QuestionID == resolvedID
				}
				if !known {
					errorType := ClassifyError(answer)
					if attempt.ErrorType != nil {
						errorType = *attempt.ErrorType
					}
					progress.ErrorRecords = append(progress.ErrorRecords, &ErrorRecord{
						ID: newRecordID(), QuestionID: resolvedID, KnowledgePointID: kpID, ModuleID: moduleID,
						ErrorType: errorType, RetryHistory: []*RetryAttempt{}, Status: "active",
						CreatedAt: tx.Now(),
					})
				}
			}
		}
		if interaction != nil {
			repaired := false
			if corrected, ok := repairedCorrect.(bool); ok {
				repaired = corrected
			}
			receipt := map[string]any{
				"result": "incorrect", "final": true, "needs_clarification": false,
				"feedback": note, "confidence": nil,
			}
			if repaired {
				receipt["result"] = "correct"
			}
			if assessment != nil && assessment.Receipt != nil {
				receipt = assessment.Receipt
				repairedCorrect = receipt["is_correct"]
			}
			// The re-grade settles again what the key decides: what the old
			// verdict said of the old key — a gap that is no longer a gap, a
			// feedback written to it, a reference answer for it — does not
			// stand beside it. What was said of the learner's own answer, and
			// not of the key, is kept. A question nobody answered has no
			// verdict to correct, and is left with none.
			kept := map[string]any{}
			for key, value := range interaction.Result {
				switch key {
				case "result", "is_correct", "feedback", "missing", "reference_answer", "confidence",
					"final", "needs_clarification":
				default:
					kept[key] = value
				}
			}
			interaction.Result = mergedMaps(kept, map[string]any{"corrected": true, "reason": note})
			if userAnswer != "" {
				interaction.Result = mergedMaps(kept, receipt, map[string]any{
					"is_correct": repairedCorrect, "corrected": true, "reason": note,
				})
			}
			if err := tx.PutInteraction(interaction); err != nil {
				return nil, err
			}
		}
		kept := filterSlice(attempts, func(attempt *QuizAttempt) bool { return !attempt.Voided })
		UpdateQuizEvidenceForAttempts(progress, kept)
	}

	if err := RecomputeObjectiveState(progress, kpID, schedulerFor(progress), tx.Now()); err != nil {
		return nil, err
	}
	tx.Touch()
	sessionID, turnID := params.SessionID, params.TurnID
	if sessionID == "" && interaction != nil {
		sessionID = interaction.SessionID
	}
	if turnID == "" && interaction != nil {
		turnID = interaction.TurnID
	}
	eventType := "assessment.corrected"
	if action == "void" {
		eventType = "assessment.voided"
	}
	tx.Emit(eventType, map[string]any{
		"question_id": resolvedID, "knowledge_point_id": kpID, "reason": note,
		"previous_expected": previousExpected, "expected_answer": newExpected,
		"previous_is_correct": previousIsCorrect, "previous_result": previousResult,
		"learner_answer": userAnswer, "is_correct": repairedCorrect,
	}, sessionID, turnID)

	details := map[string]any{
		"action": action, "question_id": resolvedID, "knowledge_point_id": kpID, "module_id": moduleID,
		"reason": note, "previous_expected": previousExpected, "expected_answer": newExpected,
		"previous_is_correct": previousIsCorrect, "is_correct": repairedCorrect,
		"result": "", "feedback": "", "user_answer": userAnswer, "question_type": questionType,
		"regraded": userAnswer != "",
		"prompt":   "", "options": map[string]string{}, "explanation": "", "difficulty": "",
		"session_id": sessionID, "turn_id": turnID,
	}
	if interaction != nil {
		if value, ok := interaction.Result["result"]; ok {
			details["result"] = value
		}
		if value, ok := interaction.Result["feedback"]; ok {
			details["feedback"] = value
		}
	}
	if question != nil {
		options := map[string]string{}
		for _, option := range question.ChoiceMap() {
			options[option.Label] = option.Body
		}
		details["prompt"] = question.Prompt
		details["options"] = options
		details["explanation"] = question.Explanation
		details["difficulty"] = question.Difficulty
	}
	return details, nil
}

// assessCorrection is the semantic half of a correction, as upstream's
// repair_question_semantic: the stored reply is judged again against the
// corrected key — by the exact grader where it settles the answer, by the
// judge where it does not — and only a final verdict is committed. It returns
// what the commit is fenced on, and the id of the interaction it judged.
// params carries the key onward: a choice is keyed by its label, so the key
// handed in is replaced by the label of the option it names.
func assessCorrection(ctx context.Context, store SemanticStore, params *RepairParams, judge Judge,
) (*RepairAssessment, string, error) {
	var (
		interaction *Interaction
		progress    *LearningProgress
		state       string
		objective   string
	)
	err := store.Mutate(func(tx InteractionTx) error {
		progress = tx.Progress()
		if params.QuestionID != "" {
			interaction = tx.GetInteraction(params.QuestionID)
		} else {
			interaction = tx.ActiveInteraction()
		}
		if interaction == nil && params.QuestionID == "" && len(progress.QuizAttempts) > 0 {
			interaction = tx.GetInteraction(progress.QuizAttempts[len(progress.QuizAttempts)-1].QuestionID)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if interaction == nil || len(interaction.Question.Questions) > 0 {
		return nil, "", &InteractionError{
			Message: "Correct an exact stored leaf question_id; otherwise void the unsupported record.",
		}
	}
	question, err := copyQuestion(interaction.Question)
	if err != nil {
		return nil, "", err
	}
	question.ExpectedAnswer = PyStrip(params.ExpectedAnswer)
	if question.ExpectedAnswer != interaction.Question.ExpectedAnswer {
		question.AcceptedAnswers = []string{}
	}
	// The explanation on the card was written for the key being corrected:
	// it goes with the correction, which brings its own or none.
	question.Explanation = clampRunes(PyStrip(params.Explanation), 2000)
	if question.ExpectedAnswer == "" {
		return nil, "", &InteractionError{Message: "Correcting a question requires its answer key."}
	}
	if question.QuestionType == "choice" && len(question.ChoiceMap()) > 0 {
		// A choice is keyed by its label: the key handed in names an option.
		label := ResolveChoiceSubmission(question.ExpectedAnswer, question.ChoiceMap())
		if label == "" {
			return nil, "", &InteractionError{Message: "The corrected key must identify one stored option."}
		}
		question.ExpectedAnswer, params.ExpectedAnswer = label, label
	}
	// The one answer on the question, as the attempts hold it; a question with
	// several distinct ones predates this, and is voided rather than regraded.
	answers := []string{}
	for _, attempt := range progress.QuizAttempts {
		if attempt.QuestionID != interaction.InteractionID || attempt.Voided {
			continue
		}
		answer := pyTruthyDefault(attempt.UserAnswer, "")
		if len(answers) == 0 {
			answers = append(answers, answer)
		} else if answers[0] != answer {
			answers = append(answers, answer)
		}
	}
	if len(answers) > 1 {
		return nil, "", &InteractionError{
			Message: "This legacy question has multiple distinct attempts; void it rather than " +
				"overwriting their independent decisions.",
		}
	}
	answer := interaction.UserAnswer
	if len(answers) == 1 {
		answer = answers[0]
	}
	var receipt map[string]any
	if answer != "" {
		exact, err := ExactVerdict(question, answer)
		if err != nil {
			// A value the grader refuses is the caller's to be told of.
			return nil, "", &InteractionError{Message: err.Error()}
		}
		if exact != nil {
			receipt = exact.Receipt()
		} else {
			decisions, err := judge(ctx, []JudgeItem{NewJudgeItem(question, answer)})
			if err != nil {
				return nil, "", judgedFailure(err)
			}
			verdict := decisions[question.QuestionID]
			if verdict == nil {
				return nil, "", judgedFailure(assessmentUnavailable(
					"Assessment is unavailable; retry. No grade was saved."))
			}
			receipt = verdict.Receipt()
		}
		if receipt["final"] != true {
			return nil, "", &InteractionError{
				Message: "The challenged grade remains uncertain; clarify or void it. " +
					"No correction was saved.",
			}
		}
	}
	if state, err = Fingerprint(interaction); err != nil {
		return nil, "", err
	}
	if objective, err = ObjectiveFingerprint(progress, question.KnowledgePointID); err != nil {
		return nil, "", err
	}
	return &RepairAssessment{
		State: state, Objective: objective, Question: question, Receipt: receipt,
	}, interaction.InteractionID, nil
}

// RepairTool is mastery_repair_question: an invalid question is voided, or
// its answer key corrected and the stored reply re-graded, so a bad question
// cannot keep counting against the learner. A void needs no model; a
// correction is judged again first, whatever gave the original verdict.
// source.NewQuestionID is the id a newly opened error record takes.
func RepairTool(ctx context.Context, store SemanticStore, args ToolArgs, judge Judge,
	source ToolSource,
) (*ToolOutcome, error) {
	params := RepairParams{
		QuestionID: argText(args, "question_id"), Action: argText(args, "action"),
		ExpectedAnswer: argText(args, "expected_answer"), Explanation: argText(args, "explanation"),
		Reason:    argText(args, "reason"),
		SessionID: argText(args, "_session_id"), TurnID: argText(args, "_turn_id"),
	}
	action := strings.ToLower(PyStrip(params.Action))
	// As the tutor's own call arrives: trimmed, or absent.
	params.QuestionID = PyStrip(params.QuestionID)
	var assessment *RepairAssessment
	if action == "correct" {
		var judged string
		var err error
		assessment, judged, err = assessCorrection(ctx, store, &params, judge)
		if err != nil {
			if outcome, refused := lifecycleFailure(err); refused {
				return outcome, nil
			}
			return nil, err
		}
		// The commit repairs the interaction that was judged, by its id.
		params.QuestionID = judged
	}
	newRecordID := source.NewQuestionID
	if newRecordID == nil {
		newRecordID = uuid4Hex
	}
	var details map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		var err error
		details, err = RepairQuestionIn(tx, params, assessment, newRecordID)
		return err
	}); err != nil {
		if outcome, refused := lifecycleFailure(err); refused {
			return outcome, nil
		}
		return nil, err
	}
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = RepairToolPayload(tx.Progress(), tx.Now(), details)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_repair_question": payload},
	}, nil
}

// RepairToolPayload is what mastery_repair_question reports.
func RepairToolPayload(progress *LearningProgress, now float64, details map[string]any,
) map[string]any {
	kpID, _ := details["knowledge_point_id"].(string)
	kp, _, _ := FindKnowledgePoint(progress, kpID)
	mastery, mastered := 0.0, false
	if kp != nil {
		mastery, mastered = PyRound(DisplayMastery(progress, kp), 3), IsMastered(progress, kp)
	}
	regraded, _ := details["regraded"].(bool)
	instruction := "The answer key was corrected and the stored reply was re-graded. " +
		"Continue from mastery_status.next."
	switch {
	case details["action"] == "void":
		instruction = "The invalid question no longer counts as learner error. Continue from mastery_status.next."
	case !regraded:
		instruction = "The answer key was corrected. No reply was stored on this question, so nothing was " +
			"re-graded and it is still open for the learner's answer. Continue from mastery_status.next."
	}
	return map[string]any{
		"status":             "repaired",
		"result":             details["result"],
		"feedback":           details["feedback"],
		"action":             details["action"],
		"question_id":        details["question_id"],
		"knowledge_point_id": details["knowledge_point_id"],
		"path_revision":      progress.Version,
		"is_correct":         details["is_correct"],
		"regraded":           details["regraded"],
		"mastery":            mastery,
		"mastered":           mastered,
		"explanation":        details["explanation"],
		"next":               NextObjective(progress, now, "").ToDict(),
		"instruction":        instruction,
	}
}
