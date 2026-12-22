package mastery

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

/*
Mastery Path policy — pure decisions over a LearningProgress. No model calls,
no I/O. This is the engine the chat-loop tutor consults each turn. It answers
three questions:

  - is this objective mastered? (a HARD, per-type gate)
  - what should the learner work on next?
  - what does the whole map look like?

The gate is the heart of mastery-based learning. An objective only counts as
mastered when the evidence clears its threshold, and next_objective keeps
returning the same objective until it does — advancement is computed from
what is mastered, never tracked by a stage counter.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/policy.py, commit a3bbcc70b (v1.7.5).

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

// QuantitativeGate is the quantitative gate for objective knowledge types:
// the learner must reach this mastery (recency-weighted accuracy) before the
// objective unlocks (~0.9 mirrors "90% before you advance").
var QuantitativeGate = map[KnowledgeType]float64{
	KnowledgeMemory:    0.9,
	KnowledgeProcedure: 0.9,
}

// qualitativeTypes are gated qualitatively — a Feynman-style explanation
// judged by the tutor — rather than by string-graded accuracy, because there
// is rarely a single canonical right answer to match against.
var qualitativeTypes = map[KnowledgeType]bool{
	KnowledgeConcept: true,
	KnowledgeDesign:  true,
}

// qualitativePassDisplay is the display mastery a qualitative pass maps to,
// so the map's colours agree with the gate even though qualitative mastery is
// a boolean, not a score.
const qualitativePassDisplay = 1.0

// PathDisplayName is what to call this path, everywhere it is named. A
// path's own name wins; without one the first module's name stands in, and
// failing that the storage id. Derivation is the fallback, never the record.
func PathDisplayName(progress *LearningProgress) string {
	named := strings.TrimSpace(progress.Name)
	if named != "" {
		return named
	}
	if len(progress.Modules) > 0 {
		if first := strings.TrimSpace(progress.Modules[0].Name); first != "" {
			return first
		}
	}
	return progress.BookID
}

// GateThreshold is the quantitative mastery bar for kpType (qualitative
// types report their pass-display value so callers have a single number to
// show). It is the bar of an objective that asks for mastery; an objective's
// own bar is ObjectiveThreshold.
func GateThreshold(kpType KnowledgeType) float64 {
	if qualitativeTypes[kpType] {
		return qualitativePassDisplay
	}
	if threshold, ok := QuantitativeGate[kpType]; ok {
		return threshold
	}
	return 0.9
}

// understandGate is the quantitative bar of an objective that asks only to be
// understood: what one right answer comes to under ComputeMastery's confidence
// cap. Two objectives of the same type are read against different bars once
// one is the goal's core and the other background the learner has to make
// sense of.
const understandGate = 0.5

// ObjectiveThreshold is the bar an objective is read against, by its type and
// its requirement. An objective that asks only for familiarity or for nothing
// has no bar to reach: 0, which any mastery clears.
func ObjectiveThreshold(kp *KnowledgePoint) float64 {
	if kp == nil {
		return 0
	}
	switch kp.Requirement() {
	case RequirementNone, RequirementFamiliar:
		return 0
	case RequirementUnderstand:
		if !qualitativeTypes[kp.Type] {
			return understandGate
		}
	}
	return GateThreshold(kp.Type)
}

// VisualAchievements lists independent source-verified visual tasks,
// separate from generic text scores.
func VisualAchievements(progress *LearningProgress, kpID string) []string {
	tasks := map[string]bool{}
	for _, event := range progress.LearningEvidence {
		if event.KnowledgePointID != kpID || event.Result != "correct" ||
			event.HintsUsed != 0 {
			continue
		}
		taskValue, _ := event.VisualContext["task"].(string)
		if taskValue == "" {
			continue
		}
		if keyStatus, _ := event.VisualContext["key_status"].(string); keyStatus != "verified" {
			continue
		}
		tasks[taskValue] = true
	}
	achieved := make([]string, 0, len(tasks))
	for task := range tasks {
		achieved = append(achieved, task)
	}
	sort.Strings(achieved)
	return achieved
}

// IsAssessedMastered reports whether kp clears its mastery gate:
// MEMORY / PROCEDURE by recency-weighted accuracy, CONCEPT / DESIGN by a
// recorded qualitative pass, with required visual tasks as a precondition.
// The gate is read against what the objective asks for (see Requirement): one
// that asks only for familiarity is cleared by having been taught, and one
// the route does not require is never in the way.
func IsAssessedMastered(progress *LearningProgress, kp *KnowledgePoint) bool {
	switch kp.Requirement() {
	case RequirementNone:
		return true
	case RequirementFamiliar:
		return IsTaught(progress, kp.ID)
	}
	// An objective whose last right answer did not show independent
	// understanding is not mastered, whatever its score says, until an
	// independent right answer clears it (see verification.go).
	if VerificationPending(progress, kp.ID) != nil {
		return false
	}
	required := map[string]bool{}
	for _, task := range kp.RequiredVisualTasks {
		required[task] = true
	}
	for _, achieved := range VisualAchievements(progress, kp.ID) {
		delete(required, achieved)
	}
	if len(required) > 0 {
		return false
	}
	if qualitativeTypes[kp.Type] {
		return progress.QualitativeMastery[kp.ID]
	}
	return progress.MasteryLevels[kp.ID] >= ObjectiveThreshold(kp)
}

// LearningStageFor names how far the learner got with one objective.
func LearningStageFor(progress *LearningProgress, kpID string) string {
	attempts := make([]*QuizAttempt, 0, len(progress.QuizAttempts))
	for _, item := range progress.QuizAttempts {
		if item.KnowledgePointID == kpID && !item.Voided {
			attempts = append(attempts, item)
		}
	}
	evidence := make([]*LearningEvidence, 0, len(progress.LearningEvidence))
	for _, item := range progress.LearningEvidence {
		if item.KnowledgePointID == kpID {
			evidence = append(evidence, item)
		}
	}
	for _, item := range attempts {
		if item.Independent && item.IsCorrect {
			return "independently_demonstrated"
		}
	}
	for _, item := range evidence {
		if item.AssessmentType == "qualitative" && item.Result == "correct" &&
			item.HintsUsed == 0 {
			return "independently_demonstrated"
		}
	}
	for _, item := range attempts {
		if !item.Independent {
			return "practiced_with_help"
		}
	}
	for _, item := range evidence {
		if item.HintsUsed != 0 {
			return "practiced_with_help"
		}
	}
	if len(attempts) > 0 || len(evidence) > 0 {
		return "practiced_not_demonstrated"
	}
	explained := progress.ExplainedObjectives[kpID]
	// Python's `not explained`: a missing and an empty record both count.
	if len(explained) == 0 {
		return "not_yet_covered"
	}
	coverage, _ := explained["coverage"].(string)
	quote, _ := explained["explanation_quote"].(string)
	delivery, _ := explained["delivery"].(map[string]any)
	turnID, _ := delivery["turn_id"].(string)
	if coverage == "partial" && quote != "" && turnID != "" {
		return "partially_explained"
	}
	// Keep historical notes, but do not invent proof of published teaching or
	// imply that a summary covered every part of a composite objective.
	return "teaching_record_unverified"
}

// SourceOfMastery returns "system" or "learner" provenance for a cleared
// waypoint, "requirement" for one the route never required, or "" when it is
// not cleared.
func SourceOfMastery(progress *LearningProgress, kp *KnowledgePoint) string {
	if kp.Requirement() == RequirementNone {
		return "requirement"
	}
	if IsAssessedMastered(progress, kp) {
		return "system"
	}
	if _, ok := progress.LearnerMasteryOverrides[kp.ID]; ok {
		return "learner"
	}
	return ""
}

// IsMastered reports whether the route may advance past kp. The deterministic
// assessed gate remains available through IsAssessedMastered. An explicit
// learner claim may advance the route, but every public report exposes that
// different provenance.
func IsMastered(progress *LearningProgress, kp *KnowledgePoint) bool {
	return SourceOfMastery(progress, kp) != ""
}

// DisplayMastery is a 0..1 number for the map UI. Qualitatively-mastered
// points show full; otherwise the recency-weighted accuracy stands in. An
// objective no question is asked on reads full once its gate cleared and
// empty before, whatever its attempts: there is no accuracy to show.
func DisplayMastery(progress *LearningProgress, kp *KnowledgePoint) float64 {
	if !kp.IsExamined() {
		if IsMastered(progress, kp) {
			return 1.0
		}
		return 0
	}
	if qualitativeTypes[kp.Type] && progress.QualitativeMastery[kp.ID] {
		return qualitativePassDisplay
	}
	return progress.MasteryLevels[kp.ID]
}

// ObjectiveStatus is "mastered" | "learning" | "new" for one knowledge point.
func ObjectiveStatus(progress *LearningProgress, kp *KnowledgePoint) string {
	if IsMastered(progress, kp) {
		return "mastered"
	}
	seen := false
	for _, attempt := range progress.QuizAttempts {
		if attempt.KnowledgePointID == kp.ID {
			seen = true
			break
		}
	}
	if _, ok := progress.QualitativeMastery[kp.ID]; ok {
		seen = true
	}
	if seen {
		return "learning"
	}
	return "new"
}

// ReviewableTasks lists scheduled items for objectives that have cleared the
// mastery gate. Failed attempts can also carry retry schedules, but review
// mode is limited to work the learner has already mastered.
func ReviewableTasks(progress *LearningProgress) []*ReviewTask {
	mastered := map[string]bool{}
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			if IsMastered(progress, kp) {
				mastered[kp.ID] = true
			}
		}
	}
	tasks := make([]*ReviewTask, 0, len(progress.ReviewQueue))
	for _, task := range progress.ReviewQueue {
		if mastered[task.KnowledgePointID] {
			tasks = append(tasks, task)
		}
	}
	return tasks
}

// DueReviews lists mastered spaced-repetition tasks whose due time has
// passed, highest forgetting risk first. A pure read over the review queue
// built by the scheduler.
func DueReviews(progress *LearningProgress, now float64) []*ReviewTask {
	due := make([]*ReviewTask, 0, len(progress.ReviewQueue))
	for _, task := range ReviewableTasks(progress) {
		if task.DueAt <= now {
			due = append(due, task)
		}
	}
	sort.SliceStable(due, func(i, j int) bool {
		return lessReviewSort(reviewSortKey(due[i], now), reviewSortKey(due[j], now))
	})
	return due
}

// NextStep is what the tutor should do next, decided by the gate — not a
// stage cursor. Action is advisory for the model's pedagogy; the binding fact
// is the objective and whether it is mastered.
type NextStep struct {
	Action             string
	ModuleID           string
	ModuleName         string
	KnowledgePointID   string
	KnowledgePointName string
	KnowledgePointType string
	Status             string
	Gate               string
	Mastery            float64
	Threshold          float64
	Reason             string
	ForgettingRisk     float64
	PendingPrompt      string
	PendingQuestion    *PublicPendingQuestion
	SessionID          string
	// Requirement is what the objective asks of the learner, as its
	// requirement says. It is said only where that is not mastery, the way
	// every objective asked before requirements existed.
	Requirement Requirement
	// Page is the wiki page the objective teaches, when it teaches one.
	Page *PageRef
	// UnblocksID and UnblocksName name the objective a step clears the way
	// for: set only when the objective is next because it is a prerequisite of
	// one that is not mastered.
	UnblocksID, UnblocksName string
	// Evidence is what the learner's own attempt showed of the objective as
	// the route was designed, and LearnerError what they got wrong on it (see
	// KnowledgePoint). Both empty on a route designed with no attempt to read.
	Evidence, LearnerError string
	// Method is how the objective is taught and checked, by its kind of
	// knowledge and where the learner stands on it (see TeachingMethod).
	Method *Method
	// FamiliarRun are the objectives a reply may teach with this one, when it
	// asks for nothing but teaching (see FamiliarRun). Empty on any other
	// step.
	FamiliarRun []FamiliarObjective
	// AfterRun is the step that follows the run: what the reply goes on to
	// once it has taught them. Nil when nothing is examined after the run, or
	// when this step asks for more than teaching.
	AfterRun *NextStep
}

// withFamiliarRun names, on a step that asks for nothing but teaching, the
// objectives a reply may teach with it and what the reply goes on to after
// them. Every other step is left as it is.
func (n *NextStep) withFamiliarRun(progress *LearningProgress, modules []*LearningModule) *NextStep {
	if n.Requirement != RequirementFamiliar {
		return n
	}
	run := FamiliarRun(progress, n.KnowledgePointID)
	if len(run) < 2 {
		return n
	}
	n.FamiliarRun = run
	n.Reason += " The objectives `familiar_run` lists ask for the same and nothing else, and nothing " +
		"else stands between them: teach them in this same reply, one short section each. The turn " +
		"records each one your reply teaches; one you leave out is taught next turn."
	switch after := firstUnmasteredStep(progress, modules, run[len(run)-1].ID); {
	case after == nil:
		n.Reason += " That leaves nothing else on the route."
	case after.Requirement != RequirementFamiliar:
		n.AfterRun = after
		n.Reason += " Then go on in this same reply to what `after_run` names, as its action asks."
	}
	return n
}

// ToDict renders the payload the tutor's tools and the dashboard consume.
func (n *NextStep) ToDict() map[string]any {
	var pending any
	if n.PendingQuestion != nil {
		pending = n.PendingQuestion.ToDict()
	}
	step := map[string]any{
		"action":               n.Action,
		"module_id":            n.ModuleID,
		"module_name":          n.ModuleName,
		"knowledge_point_id":   n.KnowledgePointID,
		"knowledge_point_name": n.KnowledgePointName,
		"knowledge_point_type": n.KnowledgePointType,
		"status":               n.Status,
		"gate":                 n.Gate,
		"mastery":              PyRound(n.Mastery, 3),
		"threshold":            PyRound(n.Threshold, 3),
		"reason":               n.Reason,
		"forgetting_risk":      PyRound(n.ForgettingRisk, 3),
		"pending_prompt":       n.PendingPrompt,
		"pending_question":     pending,
		"session_id":           n.SessionID,
	}
	if page := PageDict(n.Page); page != nil {
		step["page"] = page
	}
	if n.Requirement != "" && n.Requirement != RequirementMaster {
		step["requirement"] = string(n.Requirement)
	}
	if n.UnblocksID != "" {
		step["unblocks"] = map[string]any{"id": n.UnblocksID, "name": n.UnblocksName}
	}
	if n.Evidence != "" {
		step["evidence"] = n.Evidence
		if n.LearnerError != "" {
			step["learner_error"] = n.LearnerError
		}
	}
	if method := n.Method.ToDict(); method != nil {
		step["method"] = method
	}
	if len(n.FamiliarRun) > 1 {
		run := make([]map[string]any, 0, len(n.FamiliarRun))
		for _, objective := range n.FamiliarRun {
			run = append(run, map[string]any{
				"knowledge_point_id": objective.ID, "knowledge_point_name": objective.Name,
			})
		}
		step["familiar_run"] = run
	}
	if n.AfterRun != nil {
		step["after_run"] = n.AfterRun.ToDict()
	}
	return step
}

// PageDict is a page reference as the step on it carries it, nil for none:
// the page and the idea, what counts as having the idea, and the
// misconceptions a question on it has to tell apart.
func PageDict(page *PageRef) map[string]any {
	shown := PageRefDict(page)
	if shown == nil {
		return nil
	}
	if page.Summary != "" {
		shown["summary"] = page.Summary
	}
	if len(page.Misconceptions) > 0 {
		shown["misconceptions"] = page.Misconceptions
	}
	return shown
}

// PageRefDict is a page reference as a map of objectives carries it — the page
// and the idea alone, kept short as every objective is listed — nil for none.
func PageRefDict(page *PageRef) map[string]any {
	if page == nil {
		return nil
	}
	shown := map[string]any{"slug": page.Slug}
	if page.Title != "" {
		shown["title"] = page.Title
	}
	if page.Idea != "" {
		shown["idea"] = page.Idea
	}
	return shown
}

// FindKnowledgePoint returns (kp, module id, module name) for kpID.
func FindKnowledgePoint(progress *LearningProgress, kpID string) (*KnowledgePoint, string, string) {
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			if kp.ID == kpID {
				return kp, module.ID, module.Name
			}
		}
	}
	return nil, "", ""
}

// GateKind is which gate kp has to clear — "qualitative" or "quantitative"
// for one that is examined, "taught" for one that only has to be taught, and
// "none" for one the route does not require.
func GateKind(kp *KnowledgePoint) string {
	switch kp.Requirement() {
	case RequirementNone:
		return "none"
	case RequirementFamiliar:
		return "taught"
	}
	if qualitativeTypes[kp.Type] {
		return "qualitative"
	}
	return "quantitative"
}

// NextObjective decides the next thing to work on. Order of precedence:
//  1. an outstanding posed question (grade it before moving on);
//  2. a due spaced-repetition review (don't let mastered ground decay);
//  3. the first not-yet-mastered objective in module/KP order (the gate IS
//     the cursor — mastered objectives are skipped);
//  4. otherwise the path is complete.
func NextObjective(progress *LearningProgress, now float64, pendingSessionID string) *NextStep {
	if pending := progress.PendingQuestion; pending != nil {
		kp, moduleID, moduleName := FindKnowledgePoint(progress, pending.KnowledgePointID)
		step := &NextStep{
			Action:           "answer_pending",
			ModuleID:         pending.ModuleID,
			ModuleName:       progress.SafeName(moduleName, progress.ModuleFallback()),
			KnowledgePointID: pending.KnowledgePointID,
			Status:           "learning",
			Reason:           "A posed question is awaiting the learner's answer; grade it with mastery_grade.",
			PendingPrompt:    pending.Prompt,
			PendingQuestion:  PublicPendingQuestionOf(pending),
			SessionID:        pendingSessionID,
		}
		if moduleID != "" {
			step.ModuleID = moduleID
		}
		if kp != nil {
			step.KnowledgePointName = progress.SafeName(kp.Name, progress.ObjectiveFallback())
			step.KnowledgePointType = string(kp.Type)
			step.Status = ObjectiveStatus(progress, kp)
			step.Gate = GateKind(kp)
			step.Mastery = DisplayMastery(progress, kp)
			step.Threshold = ObjectiveThreshold(kp)
			step.Requirement = kp.Requirement()
		}
		return step
	}

	deferred := progress.DeferredObjectives
	due := make([]*ReviewTask, 0, len(progress.ReviewQueue))
	for _, task := range DueReviews(progress, now) {
		if _, ok := deferred[task.KnowledgePointID]; !ok {
			due = append(due, task)
		}
	}
	if len(due) > 0 {
		kp, moduleID, moduleName := FindKnowledgePoint(progress, due[0].KnowledgePointID)
		if kp != nil {
			task := due[0]
			reason := task.Reason
			if reason == "" {
				reason = "This objective is due for spaced-repetition review."
			}
			step := &NextStep{
				Action:             "review",
				ModuleID:           moduleID,
				ModuleName:         progress.SafeName(moduleName, progress.ModuleFallback()),
				KnowledgePointID:   kp.ID,
				KnowledgePointName: progress.SafeName(kp.Name, progress.ObjectiveFallback()),
				KnowledgePointType: string(kp.Type),
				Status:             ObjectiveStatus(progress, kp),
				Gate:               GateKind(kp),
				Mastery:            DisplayMastery(progress, kp),
				Threshold:          ObjectiveThreshold(kp),
				Requirement:        kp.Requirement(),
				Reason:             reason,
				ForgettingRisk:     task.ForgettingRisk,
				Evidence:           kp.Evidence,
				LearnerError:       kp.LearnerError,
			}
			step.Method = TeachingMethod(progress, step)
			return step
		}
	}

	modules := orderedModules(progress)
	if step := firstUnmasteredStep(progress, modules, ""); step != nil {
		return step.withFamiliarRun(progress, modules)
	}
	return &NextStep{
		Action: "complete",
		Reason: "All objectives are mastered and no reviews are due.",
	}
}

// orderedModules is the route's modules in the order the route runs them.
func orderedModules(progress *LearningProgress) []*LearningModule {
	modules := make([]*LearningModule, len(progress.Modules))
	copy(modules, progress.Modules)
	sort.SliceStable(modules, func(i, j int) bool {
		return modules[i].Order < modules[j].Order
	})
	return modules
}

// firstUnmasteredStep is the first objective in route order, from the one
// after afterID, that the route has yet to master: the step it is worked on
// by, with what its prerequisites need first where they are gates. An
// objective the learner set aside for later is passed over for one that is
// not, and is the step only when nothing else is left. nil when the route
// has nothing left to master after afterID.
func firstUnmasteredStep(progress *LearningProgress, modules []*LearningModule, afterID string) *NextStep {
	var deferredFallback *NextStep
	passed := afterID == ""
	for _, module := range modules {
		for _, kp := range module.KnowledgePoints {
			if !passed {
				if kp.ID == afterID {
					passed = true
				}
				continue
			}
			if IsMastered(progress, kp) {
				continue
			}
			step := objectiveStep(progress, module, kp)
			if _, isDeferred := progress.DeferredObjectives[kp.ID]; isDeferred {
				if deferredFallback == nil {
					deferredFallback = step
				}
				continue
			}
			if progress.PrerequisiteGating {
				// What this objective needs first is its gate: an objective
				// reached ahead of its prerequisites is left for after them.
				if first := prerequisiteStep(progress, kp, modules); first != nil {
					return first
				}
			}
			return step
		}
	}
	return deferredFallback
}

// objectiveStep is one objective as the next thing to work on: its action and
// reason read off its state. An objective that asks only for familiarity is
// one to teach whatever the route's strategy and whatever it has behind it —
// no question is ever asked on it — and one the route does not require is
// never next, its gate being already cleared.
func objectiveStep(progress *LearningProgress, module *LearningModule, kp *KnowledgePoint) *NextStep {
	status := ObjectiveStatus(progress, kp)
	gate := GateKind(kp)
	action := "practice"
	reason := "Objective is below its mastery gate; keep working it until it clears."
	requirement := kp.Requirement()
	switch {
	case requirement == RequirementFamiliar:
		action = "teach"
		reason = "The learner only needs to be familiar with this objective: teach it and move on. " +
			"No question is asked on it — being taught is all its gate asks."
	case status == "new":
		if progress.LearnerProfile != nil &&
			progress.LearnerProfile.TeachingStrategy == StrategyTeachFirst {
			action = "teach"
			reason = "Untouched objective — teach before assessing, as the learner requested."
		} else {
			action = "probe"
			reason = "Untouched objective — probe first to let the learner test out."
		}
	case gate == "qualitative":
		action = "assess"
		if pending := VerificationPending(progress, kp.ID); pending != nil {
			reason = "The last right answer did not show independent understanding (" + pending.Reason +
				"): the score stands and the gate stays shut. Ask them to explain the idea in their own " +
				"words, in a new situation, and record that with mastery_assess — a passed explanation " +
				"is what clears it."
		}
	case VerificationPending(progress, kp.ID) != nil:
		action = "verify"
		reason = "The last right answer did not show independent understanding (" +
			VerificationPending(progress, kp.ID).Reason + "): the score stands and the gate stays shut. " +
			"Pose a verification question with mastery_quiz — the same objective in a new situation, " +
			"with no answer given and none of its key steps worked through in your reply."
	case requirement == RequirementUnderstand:
		reason = "The learner only needs to understand this objective, and has not shown it yet: " +
			"one right answer clears it."
	}
	step := &NextStep{
		Action:             action,
		ModuleID:           module.ID,
		ModuleName:         progress.SafeName(module.Name, progress.ModuleFallback()),
		KnowledgePointID:   kp.ID,
		KnowledgePointName: progress.SafeName(kp.Name, progress.ObjectiveFallback()),
		KnowledgePointType: string(kp.Type),
		Status:             status,
		Gate:               gate,
		Mastery:            DisplayMastery(progress, kp),
		Threshold:          ObjectiveThreshold(kp),
		Requirement:        requirement,
		Reason:             reason,
		Page:               kp.Page,
		Evidence:           kp.Evidence,
		LearnerError:       kp.LearnerError,
	}
	step.Method = TeachingMethod(progress, step)
	return step
}

// prerequisiteStep is the objective to clear before kp, when prerequisites are
// gates. It is the first, in route order, of everything kp needs that is not
// mastered — or, once kp has been missed twice running, the first that is
// mastered but no longer solid, as a route's order can bring the learner to an
// objective that stands on ground gone soft under it. The step says what it
// unblocks. Nil when each of them holds, or is one the learner chose to leave
// for later.
func prerequisiteStep(progress *LearningProgress, kp *KnowledgePoint, modules []*LearningModule) *NextStep {
	needed := prerequisiteClosure(progress, kp)
	repeating := missedTwiceRunning(progress, kp.ID)
	for _, module := range modules {
		for _, point := range module.KnowledgePoints {
			if !needed[point.ID] {
				continue
			}
			if _, isDeferred := progress.DeferredObjectives[point.ID]; isDeferred {
				continue
			}
			mastered := IsMastered(progress, point)
			if mastered && !(repeating && !solidMastery(progress, point)) {
				continue
			}
			step := objectiveStep(progress, module, point)
			step.UnblocksID, step.UnblocksName = kp.ID, progress.SafeName(kp.Name, progress.ObjectiveFallback())
			if mastered {
				step.Reason += " " + kp.Name + " has been missed twice running, and it stands on this: " +
					"make it solid before going back to it."
			} else {
				step.Reason += " It comes first: " + kp.Name + " needs it, and is not mastered until it is."
			}
			return step
		}
	}
	return nil
}

// prerequisiteClosure is every objective kp needs, directly or through
// another of its prerequisites.
func prerequisiteClosure(progress *LearningProgress, kp *KnowledgePoint) map[string]bool {
	needed := map[string]bool{}
	todo := append([]string{}, kp.PrerequisiteIDs...)
	for len(todo) > 0 {
		id := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if needed[id] {
			continue
		}
		needed[id] = true
		if point, _, _ := FindKnowledgePoint(progress, id); point != nil {
			todo = append(todo, point.PrerequisiteIDs...)
		}
	}
	return needed
}

// solidMastery reports whether a mastered objective is still held firmly: a
// qualitative one that has not been answered wrongly since it passed, a
// quantitative one a clear margin above its gate, and whatever the learner
// claimed for themselves, which no margin of the engine's may overrule.
func solidMastery(progress *LearningProgress, kp *KnowledgePoint) bool {
	if !IsMastered(progress, kp) {
		return false
	}
	if SourceOfMastery(progress, kp) == "learner" {
		return true
	}
	if qualitativeTypes[kp.Type] {
		return !hasActiveError(progress, kp.ID)
	}
	return DisplayMastery(progress, kp) >= ObjectiveThreshold(kp)+SolidMasteryMargin
}

// SolidMasteryMargin is how far above its gate a quantitative objective's
// mastery has to be for the objective to count as solid.
const SolidMasteryMargin = 0.05

// hasActiveError reports an error record of kpID that a right answer has not
// yet closed.
func hasActiveError(progress *LearningProgress, kpID string) bool {
	for _, record := range progress.ErrorRecords {
		if record.KnowledgePointID == kpID && (record.Status == "active" || record.Status == "retrying") {
			return true
		}
	}
	return false
}

// missedTwiceRunning reports whether the last two answers on kpID were both
// wrong: a slip is one answer, a gap shows twice.
func missedTwiceRunning(progress *LearningProgress, kpID string) bool {
	missed := 0
	for index := len(progress.QuizAttempts) - 1; index >= 0; index-- {
		attempt := progress.QuizAttempts[index]
		if attempt.KnowledgePointID != kpID || attempt.Voided {
			continue
		}
		if attempt.IsCorrect {
			break
		}
		missed++
		if missed == 2 {
			return true
		}
	}
	return false
}

// MapSummary is a compact, render-ready snapshot of the whole path for the
// tutor's mastery_status tool and the dashboard.
func MapSummary(progress *LearningProgress, now float64) map[string]any {
	counts := map[string]int{"mastered": 0, "learning": 0, "new": 0, "total": 0}
	modulesOut := []any{}
	modules := make([]*LearningModule, len(progress.Modules))
	copy(modules, progress.Modules)
	sort.SliceStable(modules, func(i, j int) bool {
		return modules[i].Order < modules[j].Order
	})
	// An objective the route does not require is on the map but in no count:
	// nothing is asked of the learner for it, so it is neither done nor owed.
	notRequired := 0
	for _, module := range modules {
		kpsOut := []any{}
		mastered := 0
		for _, kp := range module.KnowledgePoints {
			status := ObjectiveStatus(progress, kp)
			if kp.Requirement() == RequirementNone {
				notRequired++
				status = "not_required"
			} else {
				counts[status]++
				counts["total"]++
				if status == "mastered" {
					mastered++
				}
			}
			overrideNote := ""
			if override, ok := progress.LearnerMasteryOverrides[kp.ID]; ok && override != nil {
				overrideNote = override.Note
			}
			_, isDeferred := progress.DeferredObjectives[kp.ID]
			point := map[string]any{
				"id":               kp.ID,
				"name":             progress.SafeName(kp.Name, progress.ObjectiveFallback()),
				"type":             string(kp.Type),
				"prerequisite_ids": copyStrings(kp.PrerequisiteIDs),
				"topic_source_ids": copyStrings(kp.TopicSourceIDs),
				"status":           status,
				"mastery":          PyRound(DisplayMastery(progress, kp), 3),
				"mastery_source":   SourceOfMastery(progress, kp),
				"override_note":    overrideNote,
				"deferred":         isDeferred,
			}
			if requirement := kp.Requirement(); requirement != RequirementMaster {
				point["requirement"] = string(requirement)
			}
			if pending := VerificationPending(progress, kp.ID); pending != nil {
				point["verification_pending"] = true
				point["verification_reason"] = pending.Reason
			}
			if page := PageRefDict(kp.Page); page != nil {
				point["page"] = page
			}
			kpsOut = append(kpsOut, point)
		}
		modulesOut = append(modulesOut, map[string]any{
			"id":               module.ID,
			"name":             progress.SafeName(module.Name, progress.ModuleFallback()),
			"objective":        progress.SafeText(module.Objective),
			"order":            module.Order,
			"mastered":         mastered,
			"total":            len(module.KnowledgePoints) - countUnrequired(module),
			"knowledge_points": kpsOut,
		})
	}
	if notRequired > 0 {
		counts["not_required"] = notRequired
	}
	return map[string]any{
		"name":        PathDisplayName(progress),
		"counts":      counts,
		"due_reviews": len(DueReviews(progress, now)),
		// A route of nothing but unrequired objectives is whole from the start.
		"complete": (counts["total"] > 0 && counts["mastered"] == counts["total"]) ||
			(counts["total"] == 0 && notRequired > 0),
		"modules": modulesOut,
	}
}

// countUnrequired is how many of a module's objectives the route does not
// require.
func countUnrequired(module *LearningModule) int {
	count := 0
	for _, kp := range module.KnowledgePoints {
		if kp.Requirement() == RequirementNone {
			count++
		}
	}
	return count
}

// reviewReport renders the whole retention picture behind one objective, or
// nil when the objective has no state.
func reviewReport(progress *LearningProgress, kpID string, state *RepetitionState,
	dueAt *float64, now float64,
) map[string]any {
	if state == nil {
		return nil
	}
	var task *ReviewTask
	for _, item := range progress.ReviewQueue {
		if item.KnowledgePointID == kpID {
			task = item
			break
		}
	}
	scheduler := schedulerFor(progress)
	recall := scheduler.Retrievability(state, now)
	risk := 0.0
	reason := ""
	if task != nil {
		risk = task.ForgettingRisk
		reason = task.Reason
	} else {
		risk = scheduler.ForgettingRisk(state, progress, kpID, now)
		reason = scheduler.ReviewReason(state, progress, kpID, now, nil)
	}
	recentFailure := state.ConsecutiveWrong != 0
	for _, record := range progress.ErrorRecords {
		if record.KnowledgePointID == kpID &&
			(record.Status == "active" || record.Status == "retrying") {
			recentFailure = true
			break
		}
	}
	var dueValue any
	if dueAt != nil {
		dueValue = *dueAt
	}
	return map[string]any{
		"due_at":              dueValue,
		"interval_index":      state.IntervalIndex,
		"consecutive_correct": state.ConsecutiveCorrect,
		"consecutive_wrong":   state.ConsecutiveWrong,
		"stability":           PyRound(state.Stability, 3),
		"retrievability":      PyRound(recall, 3),
		"desired_retention":   state.DesiredRetention,
		"lapse_count":         state.LapseCount,
		"forgetting_risk":     PyRound(risk, 3),
		"reason":              reason,
		"recent_failure":      recentFailure,
	}
}

// ObjectiveReport is everything the engine knows about one objective, for
// review. MapSummary stays deliberately thin because the tutor reads it on
// every turn; this is the opposite trade. Nil when kpID is not on the path.
func ObjectiveReport(progress *LearningProgress, kpID string, now float64) map[string]any {
	kp, moduleID, moduleName := FindKnowledgePoint(progress, kpID)
	if kp == nil {
		return nil
	}

	attemptsOut := []any{}
	correctCount := 0
	for _, attempt := range progress.QuizAttempts {
		if attempt.KnowledgePointID != kpID {
			continue
		}
		errorType := ""
		if attempt.ErrorType != nil {
			errorType = string(*attempt.ErrorType)
		}
		attemptsOut = append(attemptsOut, map[string]any{
			"question_id": attempt.QuestionID,
			"is_correct":  attempt.IsCorrect,
			"independent": attempt.Independent,
			"answer":      pyStr(attempt.UserAnswer),
			"error_type":  errorType,
			"at":          attempt.Timestamp,
		})
		if attempt.IsCorrect {
			correctCount++
		}
	}
	state, _ := progress.RepetitionStates.Get(kpID)
	var dueAt *float64
	for _, task := range progress.ReviewQueue {
		if task.KnowledgePointID == kpID {
			value := task.DueAt
			dueAt = &value
			break
		}
	}
	overrideNote := ""
	if override, ok := progress.LearnerMasteryOverrides[kpID]; ok && override != nil {
		overrideNote = override.Note
	}
	explanation := progress.FeynmanExplanations[kpID]
	explained, hasExplained := progress.ExplainedObjectives[kpID]
	var explainedValue any
	if hasExplained {
		explainedValue = explained
	}
	errorsOut := []any{}
	for _, record := range progress.ErrorRecords {
		if record.KnowledgePointID != kpID {
			continue
		}
		errorsOut = append(errorsOut, map[string]any{
			"id":               record.ID,
			"error_type":       string(record.ErrorType),
			"status":           record.Status,
			"self_attribution": record.SelfAttribution,
			"retries":          len(record.RetryHistory),
			"created_at":       record.CreatedAt,
		})
	}
	report := map[string]any{
		"id":                kp.ID,
		"name":              kp.Name,
		"type":              string(kp.Type),
		"module_id":         moduleID,
		"module_name":       moduleName,
		"status":            ObjectiveStatus(progress, kp),
		"gate":              GateKind(kp),
		"mastered":          IsMastered(progress, kp),
		"assessed_mastered": IsAssessedMastered(progress, kp),
		"mastery_source":    SourceOfMastery(progress, kp),
		"override_note":     overrideNote,
		"mastery":           PyRound(DisplayMastery(progress, kp), 3),
		"threshold":         PyRound(ObjectiveThreshold(kp), 3),
		"attempts":          attemptsOut,
		"correct_count":     correctCount,
		// The learner's own words, kept as the evidence behind a qualitative
		// pass.
		"explanation":               explanation,
		"explained":                 explainedValue,
		"required_visual_tasks":     copyStrings(kp.RequiredVisualTasks),
		"demonstrated_visual_tasks": VisualAchievements(progress, kpID),
		"review":                    reviewReport(progress, kpID, state, dueAt, now),
		"errors":                    errorsOut,
	}
	// What the objective asks is said where it is not mastery, the way every
	// objective asked before requirements existed.
	if requirement := kp.Requirement(); requirement != RequirementMaster {
		report["requirement"] = string(requirement)
	}
	if page := PageRefDict(kp.Page); page != nil {
		report["page"] = page
	}
	return report
}

// copyStrings copies a string slice, keeping it a JSON array: the upstream
// models default these lists to empty, so they never serialize as null.
func copyStrings(values []string) []string {
	copied := make([]string, len(values))
	copy(copied, values)
	return copied
}

// pyStr replicates str(attempt.user_answer or ""): every falsy value (None,
// "", False, zero, an empty container) collapses to "", a string passes
// through, and anything else renders the way Python's str() does.
func pyStr(value any) string {
	if !pyTruthy(value) {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case bool:
		return "True"
	case float64:
		return pyFloatStr(typed)
	case int:
		return strconv.Itoa(typed)
	case json.Number:
		return pyNumberLiteral(typed)
	case []any:
		var b strings.Builder
		pyRepr(&b, typed)
		return b.String()
	case map[string]any:
		var b strings.Builder
		pyRepr(&b, typed)
		return b.String()
	case *OrderedObject:
		var b strings.Builder
		pyRepr(&b, typed)
		return b.String()
	default:
		return fmt.Sprint(value)
	}
}

// pyRepr writes Python's repr of a decoded JSON value: containers use
// brackets or braces with ", " separators, strings take single quotes, and
// numbers follow str(). An object keeps the order it was written in; a Go
// map, which carries none, has its keys sorted.
func pyRepr(b *strings.Builder, value any) {
	switch typed := value.(type) {
	case nil:
		b.WriteString("None")
	case bool:
		if typed {
			b.WriteString("True")
		} else {
			b.WriteString("False")
		}
	case string:
		b.WriteString(pyReprString(typed))
	case float64:
		b.WriteString(pyFloatStr(typed))
	case int:
		b.WriteString(strconv.Itoa(typed))
	case json.Number:
		b.WriteString(pyNumberLiteral(typed))
	case []any:
		b.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				b.WriteString(", ")
			}
			pyRepr(b, item)
		}
		b.WriteByte(']')
	case []string:
		b.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(pyReprString(item))
		}
		b.WriteByte(']')
	case *OrderedObject:
		b.WriteByte('{')
		typed.Range(func(key string, item any) {
			if key != typed.Keys[0] {
				b.WriteString(", ")
			}
			b.WriteString(pyReprString(key))
			b.WriteString(": ")
			pyRepr(b, item)
		})
		b.WriteByte('}')
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(pyReprString(key))
			b.WriteString(": ")
			pyRepr(b, typed[key])
		}
		b.WriteByte('}')
	default:
		fmt.Fprint(b, value)
	}
}

// pyNumberLiteral renders a JSON number literal the way Python renders the
// value it decodes to: an integer literal as its digits (a negative zero is
// the integer 0), any other as str(float) — a literal beyond float64's range
// included, which is inf or 0.0 there.
func pyNumberLiteral(literal json.Number) string {
	text := literal.String()
	if !strings.ContainsAny(text, ".eE") {
		if text == "-0" {
			return "0"
		}
		return text
	}
	value, err := literal.Float64()
	if err != nil && !math.IsInf(value, 0) && value != 0 {
		return text
	}
	return pyFloatStr(value)
}

// pyReprString quotes a string the way Python's repr does: single quotes
// unless the text holds a single quote and no double quote; backslashes,
// the quote and control characters are escaped.
func pyReprString(value string) string {
	quote := byte('\'')
	if strings.ContainsRune(value, '\'') && !strings.ContainsRune(value, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte(quote)
	for _, r := range value {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// pyFloatStr renders a float like Python str(): the shortest round-trip
// digits in fixed notation with a trailing ".0" for integral values, and
// exponent notation ("1e+16", "1e-05") only beyond 1e16 or below 1e-4.
func pyFloatStr(value float64) string {
	if math.IsNaN(value) {
		return "nan"
	}
	if math.IsInf(value, 0) {
		if value > 0 {
			return "inf"
		}
		return "-inf"
	}
	scientific := strconv.FormatFloat(value, 'e', -1, 64)
	at := strings.IndexByte(scientific, 'e')
	mantissa, expText := scientific[:at], scientific[at+1:]
	exponent, err := strconv.Atoi(expText)
	if err != nil {
		return scientific
	}
	// Go's exponent form already matches Python's; only the cut-over differs.
	if exponent < -4 || exponent > 15 {
		return scientific
	}
	negative := strings.HasPrefix(mantissa, "-")
	digits := strings.Replace(strings.TrimPrefix(mantissa, "-"), ".", "", 1)
	var b strings.Builder
	if negative {
		b.WriteByte('-')
	}
	switch {
	case exponent >= len(digits)-1:
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", exponent-len(digits)+1))
		b.WriteString(".0")
	case exponent >= 0:
		b.WriteString(digits[:exponent+1])
		b.WriteByte('.')
		b.WriteString(digits[exponent+1:])
	default:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -exponent-1))
		b.WriteString(digits)
	}
	return b.String()
}
