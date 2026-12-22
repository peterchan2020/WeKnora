package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/service.py (grade_interaction_semantic,
assess_qualitative_semantic, record_qualitative_for_path) and
deeptutor/learning/lesson_evidence.py (_first_json_value).

Not ported, as nowhere in this build: question groups, visual practice, and
the source evidence packets — so a question is never bound to a source here,
and the evidence packet an assessment is judged against is empty.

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
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dlclark/regexp2"
)

// ── the judge ────────────────────────────────────────────────────────────────

// Judge rules on answered questions outside the transaction: one verdict per
// item, keyed by its question id. An error grades nothing: an infrastructure
// failure is not a learner verdict.
type Judge func(ctx context.Context, items []JudgeItem) (map[string]*Verdict, error)

// JudgeRequest is one bounded request to the model: the instruction as its
// system message, the payload as JSON for its user message. It returns the
// reply's JSON value.
type JudgeRequest func(ctx context.Context, instruction string, payload any) (any, error)

// JudgeAnswers is the judge the tutor's tools use: one bounded request, and a
// reply read back strictly.
func JudgeAnswers(ctx context.Context, request JudgeRequest, items []JudgeItem,
) (map[string]*Verdict, error) {
	if err := CheckJudgeItems(items); err != nil {
		return nil, err
	}
	public := PublicJudgeItems(items)
	data, err := request(ctx, JudgeInstruction(public), public)
	if err != nil {
		return nil, assessmentUnavailable("Assessment is unavailable; retry. No grade was saved.")
	}
	switch data.(type) {
	case map[string]any, *OrderedObject:
	default:
		return nil, assessmentUnavailable("Assessment is unavailable; retry. No grade was saved.")
	}
	return ParseJudgeVerdicts(data, items)
}

var (
	// A reasoning model puts drafts, often with JSON in them, inside
	// <think> blocks before its answer.
	reasoningBlock = lazyPattern(`<\s*think(?:ing)?\b[^>]*>.*?<\s*/\s*think(?:ing)?\s*>`,
		regexp2.Singleline, regexp2.IgnoreCase)
	// A reply that still opens with reasoning was cut off before its answer.
	openReasoning = lazyPattern(`\s*<\s*think(?:ing)?\b`, regexp2.IgnoreCase)
)

// FirstJSONValue is the JSON value a model's reply carries: the whole text
// when that parses, else the first object in it once its reasoning blocks are
// gone — or, failing an object, the first value of any kind. The second
// result is false when the reply holds none.
func FirstJSONValue(text string) (any, bool) {
	text = PyStrip(text)
	if value, err := DecodeJSONOrdered(text); err == nil {
		return value, true
	}
	withoutReasoning, _ := reasoningBlock.Replace(text, "", -1, -1)
	if opensWithReasoning, _ := openReasoning.MatchString(withoutReasoning); opensWithReasoning {
		return nil, false
	}
	text = withoutReasoning
	var found any
	foundJSON := false
	for index := 0; index < len(text); {
		at := strings.IndexAny(text[index:], "[{")
		if at < 0 {
			break
		}
		start := index + at
		value, end, err := decodeJSONValue(text[start:])
		if err != nil {
			// Resume past the failure: an opener inside a truncated value
			// would only yield a fragment of it, never the reply.
			index = resumeAfter(text, start, err)
			continue
		}
		if _, isObject := value.(*OrderedObject); isObject {
			return value, true
		}
		if !foundJSON {
			found, foundJSON = value, true
		}
		index = start + end
	}
	return found, foundJSON
}

// resumeAfter is where the scan resumes once the value at start failed to
// read: the character that broke it, or, for a reply cut off mid-value, the
// start of the string it was cut off in — and the end of the reply anywhere
// else, since what a truncated container holds is not the answer.
func resumeAfter(text string, start int, err error) int {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		// The position is counted after the offending character.
		if at := start + int(syntax.Offset) - 1; at > start {
			return at
		}
		return start + 1
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		return start + 1
	}
	depth, inString, escaped, stringStart := 0, false, false, -1
	for at := start; at < len(text); at++ {
		switch c := text[at]; {
		case inString:
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
		case c == '"':
			inString, stringStart = true, at
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		}
		if !inString && depth <= 0 {
			return len(text)
		}
	}
	if inString {
		return stringStart
	}
	return len(text)
}

// decodeJSONValue reads the one JSON value text starts with, and reports how
// many bytes it takes.
func decodeJSONValue(text string) (value any, end int, err error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err = decodeOrdered(decoder, &value); err != nil {
		return nil, 0, err
	}
	return value, int(decoder.InputOffset()), nil
}

// ── storage the pipelines run on ─────────────────────────────────────────────

// SemanticStore is what the pipelines need of a path's storage: one path,
// worked on in units of work. Judging happens between them, never inside one.
type SemanticStore interface {
	// Mutate runs fn in one unit of work over the path. What fn changed
	// commits when fn returns nil, and nothing does when it returns an error.
	Mutate(fn func(tx InteractionTx) error) error
}

// ── grading a question ───────────────────────────────────────────────────────

// interactionToGrade is the interaction a grading call names: the one by its
// id, or the open one.
func interactionToGrade(tx InteractionTx, questionID string) *Interaction {
	if questionID != "" {
		return tx.GetInteraction(questionID)
	}
	return tx.ActiveInteraction()
}

// judgedFailure is a judge failure as the lifecycle reports it: an assessment
// that could not be made is an interaction error carrying its reason, and the
// card that sent the answer reads it as one that could not be graded.
func judgedFailure(err error) error {
	var unavailable *AssessmentUnavailableError
	if errors.As(err, &unavailable) {
		return &InteractionError{Message: err.Error(), Rejection: RejectionGradeUnavailable}
	}
	return err
}

// GradeInteractionSemantic grades the open question, or the one named. What
// will be judged is read in one unit of work, the exact grader and the judge
// rule on it outside any, and the verdict is committed in another under the
// fence: the question, the answer and the objective have to be what they were
// when judged. It reports whether the stored result was replayed.
func GradeInteractionSemantic(ctx context.Context, store SemanticStore,
	params GradeInteractionParams, judge Judge,
) (*Interaction, bool, error) {
	return GradeInteractionSemanticJudged(ctx, store, params, judge, nil)
}

// GradeInteractionSemanticJudged is GradeInteractionSemantic with the judge
// that rules on whether a right answer showed independent understanding (see
// verification.go). That ruling is asked for only of a final, correct answer
// that carries a reason of the learner's or teaching of the tutor's beside
// it; a judge that cannot be reached rules nothing, and the answer keeps the
// grade the gate gave it.
func GradeInteractionSemanticJudged(ctx context.Context, store SemanticStore,
	params GradeInteractionParams, judge Judge, reasoningJudge ReasoningJudge,
) (*Interaction, bool, error) {
	var (
		// settled is set when there was nothing to judge.
		settled   *Interaction
		replayed  bool
		state     string
		kpID      string
		objective string
		verdicts  map[string]map[string]any
		items     []JudgeItem
		question  *PendingQuestion
		// reasonItem is the right answer whose independence is to be ruled on,
		// nil when nothing about it needs a ruling.
		reasonItem JudgeItem
	)
	err := store.Mutate(func(tx InteractionTx) error {
		interaction := interactionToGrade(tx, params.QuestionID)
		if interaction == nil {
			legacy := tx.Progress().PendingQuestion
			if legacy != nil && (params.QuestionID == "" || legacy.QuestionID == params.QuestionID) {
				var err error
				if interaction, err = RecordQuestionAnswer(tx, params.Answer, params.QuestionID,
					params.SessionID, params.TurnID); err != nil {
					return err
				}
			}
		}
		if interaction == nil || interaction.Status == InteractionGraded ||
			interaction.Status == InteractionAbandoned {
			// Nothing to judge: the exact grader's own transaction returns
			// what was stored, or the error.
			var err error
			settled, replayed, err = GradeInteraction(tx, params)
			return err
		}
		var err error
		if state, err = Fingerprint(interaction); err != nil {
			return err
		}
		question = interaction.Question
		// An answer already committed is the one judged.
		answer := params.Answer
		if interaction.Status == InteractionAnswered {
			answer = interaction.UserAnswer
		}
		if len([]rune(answer)) > MaxAnswerRunes {
			return &InteractionError{
				Message: "An assessment answer must be at most 10000 characters.",
			}
		}
		kpID = question.KnowledgePointID
		if objective, err = ObjectiveFingerprint(tx.Progress(), kpID); err != nil {
			return err
		}
		verdicts = map[string]map[string]any{}
		exact, err := ExactVerdict(question, answer)
		if err != nil {
			return err
		}
		if exact != nil {
			verdicts[question.QuestionID] = exact.Receipt()
		} else {
			items = []JudgeItem{NewJudgeItem(question, answer)}
		}
		if reasoningJudge != nil && NeedsReasoningCheck(question, params.Rationale) {
			reasonItem = NewReasoningItem(question, answer, params.Rationale)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if settled != nil {
		return settled, replayed, nil
	}

	if len(items) > 0 {
		decisions, err := judge(ctx, items)
		if err != nil {
			return nil, false, judgedFailure(err)
		}
		for questionID, decision := range decisions {
			verdicts[questionID] = decision.Receipt()
		}
	}
	var reasoning *ReasoningVerdict
	if reasonItem != nil {
		if receipt, ok := verdicts[question.QuestionID]; ok &&
			receipt["result"] == string(VerdictCorrect) && receipt["final"] != false {
			if decision, err := reasoningJudge(ctx, reasonItem); err == nil {
				reasoning = decision
			}
		}
	}
	assessed := params
	assessed.Assessment = &Assessment{
		State: state, Objectives: map[string]string{kpID: objective}, Verdicts: verdicts,
		Reasoning: reasoning,
	}
	var graded *Interaction
	err = store.Mutate(func(tx InteractionTx) error {
		var err error
		graded, replayed, err = GradeInteraction(tx, assessed)
		return err
	})
	return graded, replayed, err
}

// ── the qualitative gate ─────────────────────────────────────────────────────

// QualitativeParams is how one qualitative assessment is recorded.
type QualitativeParams struct {
	KnowledgePointID string
	Passed           bool
	// Evidence is the learner's explanation.
	Evidence  string
	Scheduler *SpacedRepetitionScheduler
	SessionID string
	TurnID    string
	// Assessment is what a round of judging produced outside the
	// transaction; nil records the outcome on its own.
	Assessment *QualitativeAssessment
}

// QualitativeAssessment fences a qualitative verdict at commit: the objective
// as it was judged, the evidence packet it was judged against, and the
// receipt. No evidence packet exists in this build, so the packet is empty.
type QualitativeAssessment struct {
	Objective string
	Source    string
	Receipt   map[string]any
}

// RecordQualitativeForPath records the qualitative (CONCEPT / DESIGN) gate on
// the objective, with what judging produced fenced at commit. It is a no-op
// when the same session and turn already produced this verdict.
func RecordQualitativeForPath(tx InteractionTx, params QualitativeParams) error {
	kp, _, _ := FindKnowledgePoint(tx.Progress(), params.KnowledgePointID)
	if kp == nil {
		return &InteractionError{Message: fmt.Sprintf(
			"Unknown objective %s; refresh mastery_status", pyReprOf(params.KnowledgePointID))}
	}
	if !qualitativeTypes[kp.Type] {
		return &InteractionError{Message: fmt.Sprintf(
			"Objective %s must be graded with mastery_quiz + mastery_grade", pyReprOf(kp.Name))}
	}
	if params.Assessment != nil {
		objective, err := ObjectiveFingerprint(tx.Progress(), params.KnowledgePointID)
		if err != nil {
			return err
		}
		if source, err := Fingerprint(emptyEvidencePacket); err != nil {
			return err
		} else if objective != params.Assessment.Objective || source != params.Assessment.Source {
			return &InteractionError{
				Message: "Objective or source changed during assessment; retry.",
			}
		}
	}
	applied, err := RecordQualitativeInMemory(tx.Progress(), params.KnowledgePointID, params.Passed,
		params.Evidence, params.Scheduler, params.SessionID, params.TurnID,
		verdictOfReceipt(params.Assessment), tx.Now())
	if err != nil {
		return err
	}
	if !applied {
		return nil
	}
	tx.Touch()
	tx.Emit("mastery.assessed", map[string]any{
		"knowledge_point_id": params.KnowledgePointID,
		"passed":             params.Passed,
	}, params.SessionID, params.TurnID)
	if evidence := tx.Progress().LearningEvidence; len(evidence) > 0 {
		if latest := evidence[len(evidence)-1]; latest.KnowledgePointID == params.KnowledgePointID {
			tx.Emit("evidence.recorded", map[string]any{
				"knowledge_point_id": latest.KnowledgePointID,
				"assessment_type":    latest.AssessmentType,
				"result":             latest.Result,
				"quality":            latest.Quality,
			}, params.SessionID, params.TurnID)
		}
	}
	return nil
}

// emptyEvidencePacket is the evidence packet of a build without lesson
// evidence: nothing is supplied to the judge, and nothing is fenced but the
// objective.
var emptyEvidencePacket = map[string]any{}

// verdictOfReceipt is the verdict a receipt stands for, as the evidence row
// reads it: the receipt's result (a verdict below the confidence bar has
// already become ungraded there), and its missing element only when it
// carries one.
func verdictOfReceipt(assessment *QualitativeAssessment) *Verdict {
	if assessment == nil {
		return nil
	}
	receipt := assessment.Receipt
	confidence, _ := receipt["confidence"].(float64)
	return &Verdict{
		Result:          VerdictResult(asString(receipt["result"])),
		Confidence:      confidence,
		Feedback:        asString(receipt["feedback"]),
		ReferenceAnswer: asString(receipt["reference_answer"]),
		Missing:         asString(receipt["missing"]),
		AssessmentScope: asString(receipt["assessment_scope"]),
	}
}

// AssessQualitativeParams is how one objective's qualitative assessment is
// asked for.
type AssessQualitativeParams struct {
	KnowledgePointID string
	LearnerAnswer    string
	Scheduler        *SpacedRepetitionScheduler
	SessionID        string
	TurnID           string
}

// qualitativeExpected is what a complete explanation of an objective is
// measured against when no source packet narrows it.
const qualitativeExpected = "A complete, accurate explanation of the objective and its relationships; " +
	"do not infer mastery from acknowledgements or requests."

// AssessQualitativeSemantic is the qualitative gate on a CONCEPT or DESIGN
// objective. The learner explains the objective in their own words, the judge
// rules on the explanation outside the transaction, and a final verdict is
// recorded under the fence. A verdict that is not final keeps the
// explanation for the reply that completes it, and so does a judge that could
// not rule. The returned receipt is the verdict as the tutor consumes it.
func AssessQualitativeSemantic(ctx context.Context, store SemanticStore,
	params AssessQualitativeParams, judge Judge,
) (map[string]any, error) {
	answer := PyStrip(params.LearnerAnswer)
	if answer == "" || len([]rune(answer)) > MaxAnswerRunes {
		return nil, &InteractionError{
			Message: "Assessment needs the actual learner explanation, at most 10000 characters.",
		}
	}
	var (
		kp         *KnowledgePoint
		moduleID   string
		replayed   map[string]any
		pending    string
		prior      string
		objective  string
		outOfScope = []string{}
	)
	err := store.Mutate(func(tx InteractionTx) error {
		progress := tx.Progress()
		kp, moduleID, _ = FindKnowledgePoint(progress, params.KnowledgePointID)
		if kp == nil {
			return &InteractionError{Message: "Unknown objective"}
		}
		if params.SessionID != "" || params.TurnID != "" {
			// The same session and turn asking again gets the verdict it
			// already produced.
			evidenceID := uuid5Hex("deeptutor:qualitative:" + params.SessionID + ":" +
				params.TurnID + ":" + params.KnowledgePointID)
			for _, item := range progress.LearningEvidence {
				if item.EvidenceID == evidenceID {
					replayed = receiptOfEvidence(item)
					return nil
				}
			}
		}
		// A reply to a clarification request or to a partial grade completes
		// the earlier explanation in this session; grading it alone would
		// mark a full answer partial.
		if params.SessionID != "" {
			pending = PendingExplanation(tx, params.KnowledgePointID, params.SessionID, params.TurnID)
		}
		// What the learner said about this objective before, for the judge to
		// read a correction against: a later explanation that says the
		// earlier claim does not hold is the correction, and is not asked to
		// restate the whole thing.
		if earlier := PyStrip(progress.FeynmanExplanations[params.KnowledgePointID]); earlier != "" {
			prior = earlier
		}
		var err error
		if objective, err = ObjectiveFingerprint(progress, params.KnowledgePointID); err != nil {
			return err
		}
		// Sibling objectives are graded on their own: a broad rubric must not
		// demand their content here.
		for _, module := range progress.Modules {
			if module.ID != moduleID {
				continue
			}
			for _, other := range module.KnowledgePoints {
				if other.ID != params.KnowledgePointID && len(outOfScope) < 12 {
					outOfScope = append(outOfScope, other.Name)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if replayed != nil {
		return replayed, nil
	}

	// keep holds the explanation for the reply that completes it.
	keep := func() error {
		return store.Mutate(func(tx InteractionTx) error {
			RecordPendingExplanation(tx, params.KnowledgePointID, answer, pending,
				params.SessionID, params.TurnID)
			return nil
		})
	}
	if pending != "" && len([]rune(pending))+len([]rune(answer))+2 <= MaxAnswerRunes {
		answer = pending + "\n\n" + answer
	} else {
		pending = ""
	}

	item := JudgeItem{
		"question_id":     params.KnowledgePointID,
		"assessment_type": "qualitative",
		"prompt":          "Explain this objective in your own words: " + kp.Name,
		"expected_answer": qualitativeExpected + " Require only what this objective itself states.",
		"out_of_scope":    outOfScope,
		"objective":       objectiveDump(kp),
		"module_id":       moduleID,
		"answer":          answer,
		"source_evidence": map[string]any{},
	}
	// Only where there was something before: a first explanation is graded
	// as it stands.
	if prior != "" {
		item["prior_explanation"] = prior
	}
	decisions, err := judge(ctx, []JudgeItem{item})
	if err != nil {
		// An infrastructure failure is not a learner verdict. Keep the actual
		// explanation for a later clarification or retry.
		if params.SessionID != "" {
			if kept := keep(); kept != nil {
				return nil, kept
			}
		}
		return nil, judgedFailure(err)
	}
	verdict := decisions[params.KnowledgePointID]
	if verdict == nil {
		return nil, &InteractionError{Message: "Invalid assessment response; retry. No grade was saved."}
	}
	receipt := verdict.Receipt()
	result := asString(receipt["result"])
	if receipt["final"] != true {
		if params.SessionID != "" {
			if err := keep(); err != nil {
				return nil, err
			}
		}
		return receipt, nil
	}
	source, err := Fingerprint(emptyEvidencePacket)
	if err != nil {
		return nil, err
	}
	err = store.Mutate(func(tx InteractionTx) error {
		return RecordQualitativeForPath(tx, QualitativeParams{
			KnowledgePointID: params.KnowledgePointID,
			Passed:           result == string(VerdictCorrect),
			Evidence:         answer,
			Scheduler:        params.Scheduler,
			SessionID:        params.SessionID,
			TurnID:           params.TurnID,
			Assessment:       &QualitativeAssessment{Objective: objective, Source: source, Receipt: receipt},
		})
	})
	if err != nil {
		return nil, err
	}
	if result == string(VerdictPartial) && params.SessionID != "" {
		// The learner usually answers a partial grade with the missing part
		// only. Keep what was graded so that reply completes it instead of
		// being graded alone, and found partial again.
		if err := keep(); err != nil {
			return nil, err
		}
	}
	return receipt, nil
}

// receiptOfEvidence is the receipt a saved assessment hands back when the
// same session and turn asks again.
func receiptOfEvidence(existing *LearningEvidence) map[string]any {
	confidence := 1.0
	if existing.Confidence != nil {
		confidence = *existing.Confidence
	}
	feedback := existing.Feedback
	if feedback == "" {
		feedback = "Previously saved assessment."
	}
	verdict := &Verdict{
		Result:          VerdictResult(existing.Result),
		Confidence:      confidence,
		Feedback:        feedback,
		ReferenceAnswer: existing.ReferenceAnswer,
		Missing:         existing.Missing,
	}
	receipt := verdict.Receipt()
	if existing.AssessmentScope != "" {
		receipt["assessment_scope"] = existing.AssessmentScope
	}
	return receipt
}

// objectiveDump is the objective as the judge is shown it.
func objectiveDump(kp *KnowledgePoint) map[string]any {
	return map[string]any{
		"id":                    kp.ID,
		"name":                  kp.Name,
		"type":                  string(kp.Type),
		"module_id":             kp.ModuleID,
		"prerequisite_ids":      stringsOrEmpty(kp.PrerequisiteIDs),
		"topic_source_ids":      stringsOrEmpty(kp.TopicSourceIDs),
		"required_visual_tasks": stringsOrEmpty(kp.RequiredVisualTasks),
	}
}

func stringsOrEmpty(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
