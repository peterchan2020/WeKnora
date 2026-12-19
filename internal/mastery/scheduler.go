package mastery

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

/*
Spaced-repetition scheduling for mastery paths: an exponential forgetting
curve with type-specific cold-start priors, per-round interval sequences, and
the review queue built from them.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/scheduler.py, commit a3bbcc70b (v1.7.5). Every entry takes
an explicit `now` (Unix seconds) — the port never reads the clock. States are
mutated in place like the upstream objects, and the review queue keeps the
insertion order of repetition states for tied sort keys.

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

// DefaultIntervalSequences is the per-round interval sequence (days) per
// knowledge type — the historical fixed template.
var DefaultIntervalSequences = map[KnowledgeType][]float64{
	KnowledgeMemory:    {0, 1, 3, 7, 14, 30, 60},
	KnowledgeConcept:   {3, 7, 14, 30},
	KnowledgeProcedure: {3, 7, 14},
	KnowledgeDesign:    {14, 28},
}

var (
	typePriority = map[KnowledgeType]int{
		KnowledgeMemory:    2,
		KnowledgeConcept:   3,
		KnowledgeProcedure: 4,
		KnowledgeDesign:    5,
	}
	typeDifficulty = map[KnowledgeType]float64{
		KnowledgeMemory:    0.3,
		KnowledgeConcept:   0.4,
		KnowledgeProcedure: 0.5,
		KnowledgeDesign:    0.6,
	}
)

const (
	defaultDesiredRetention = 0.9
	minDesiredRetention     = 0.7
	maxDesiredRetention     = 0.99
	minStabilityDays        = 0.5
	failQuality             = 0.5
	eps                     = 1e-6
	// Short-interval practice is not another durable retrieval. The threshold
	// uses a fixed baseline interval, not the learner's configurable recall
	// target, so changing that target cannot alter replayed transitions.
	sameSessionDays = 0.25
)

var evidenceSourceLabels = map[string]string{
	"deep_question":     "Question Bank",
	"immersive_reading": "Reading",
	"book":              "Book",
	"partner_chat":      "Study Partner",
	"import":            "Imported",
}

// ValidateDesiredRetention checks the recall target range.
func ValidateDesiredRetention(value float64) (float64, error) {
	if !isFinite(value) || value < minDesiredRetention || value > maxDesiredRetention {
		return 0, fmt.Errorf(
			"desired_retention must be between %v and %v", minDesiredRetention, maxDesiredRetention)
	}
	return value, nil
}

// SpacedRepetitionScheduler schedules reviews with an exponential forgetting
// baseline.
type SpacedRepetitionScheduler struct {
	// DebugMode makes intervals count in seconds instead of days (tests only).
	DebugMode bool
	// desiredRetention is the scheduler's default recall target.
	desiredRetention float64
	// intervalSequences holds the per-round intervals each knowledge type
	// schedules with.
	intervalSequences map[KnowledgeType][]float64
	// byRounds makes the rounds the whole schedule: every review is set one
	// round on, by the intervals as written — where the stability estimate
	// would otherwise say how long to wait, and a target would scale it. A
	// path with no strategy of its own is scheduled this way, by Ebbinghaus's
	// curve (NewEbbinghausScheduler).
	byRounds bool
}

// SchedulerOptions customizes a scheduler beyond the defaults.
type SchedulerOptions struct {
	DesiredRetention  float64
	IntervalSequences map[KnowledgeType][]int
}

// NewScheduler builds the default scheduler.
func NewScheduler() *SpacedRepetitionScheduler {
	return newScheduler(defaultDesiredRetention, nil)
}

// NewSchedulerWithOptions builds a scheduler with a bound strategy snapshot.
// A zero DesiredRetention is the default target, as an omitted one is upstream.
func NewSchedulerWithOptions(options SchedulerOptions) (*SpacedRepetitionScheduler, error) {
	desired := options.DesiredRetention
	if desired == 0 {
		desired = defaultDesiredRetention
	}
	desired, err := ValidateDesiredRetention(desired)
	if err != nil {
		return nil, err
	}
	return newScheduler(desired, options.IntervalSequences), nil
}

// newScheduler assembles a scheduler from a target that is already in range.
func newScheduler(desired float64, sequences map[KnowledgeType][]int) *SpacedRepetitionScheduler {
	return &SpacedRepetitionScheduler{
		desiredRetention:  desired,
		intervalSequences: normalizeIntervalSequences(sequences),
	}
}

// normalizeIntervalSessions merges custom per-round intervals over the
// defaults.
func normalizeIntervalSequences(intervalSequences map[KnowledgeType][]int) map[KnowledgeType][]float64 {
	sequences := make(map[KnowledgeType][]float64, len(DefaultIntervalSequences))
	for kt, rounds := range DefaultIntervalSequences {
		copied := make([]float64, len(rounds))
		copy(copied, rounds)
		sequences[kt] = copied
	}
	for kt, rounds := range intervalSequences {
		floats := make([]float64, len(rounds))
		for i, days := range rounds {
			floats[i] = float64(days)
		}
		sequences[kt] = floats
	}
	return sequences
}

// DesiredRetention exposes the scheduler's default recall target.
func (s *SpacedRepetitionScheduler) DesiredRetention() float64 { return s.desiredRetention }

// IntervalSequences returns the per-round interval sequences this scheduler
// schedules with, as day counts.
func (s *SpacedRepetitionScheduler) IntervalSequences() map[KnowledgeType][]float64 {
	copied := make(map[KnowledgeType][]float64, len(s.intervalSequences))
	for kt, rounds := range s.intervalSequences {
		value := make([]float64, len(rounds))
		copy(value, rounds)
		copied[kt] = value
	}
	return copied
}

// rounds returns the interval sequence for kt. Every type the engine knows is
// always present (see normalizeIntervalSequences), so a missing one is a
// caller passing a knowledge type that never went through ParseKnowledgeType
// or the JSON decoder; it fails here by name instead of as an index out of
// range further on. The entry points that return an error report it first.
func (s *SpacedRepetitionScheduler) rounds(kt KnowledgeType) []float64 {
	rounds, ok := s.intervalSequences[kt]
	if !ok {
		panic("mastery: no interval sequence for knowledge type " + strconv.Quote(string(kt)))
	}
	return rounds
}

// checkKnowledgeType reports a knowledge type that has no interval sequence.
func (s *SpacedRepetitionScheduler) checkKnowledgeType(kt KnowledgeType) error {
	if _, ok := s.intervalSequences[kt]; !ok {
		return fmt.Errorf("unknown knowledge type %q", kt)
	}
	return nil
}

func (s *SpacedRepetitionScheduler) usesCustomIntervals(kt KnowledgeType) bool {
	defaults := DefaultIntervalSequences[kt]
	rounds := s.rounds(kt)
	if len(rounds) != len(defaults) {
		return true
	}
	for i, day := range defaults {
		if rounds[i] != day {
			return true
		}
	}
	return false
}

func (s *SpacedRepetitionScheduler) secondsPerUnit() float64 {
	if s.DebugMode {
		return 1.0
	}
	return 86400.0
}

func stabilityFromInterval(intervalDays, desiredRetention float64) float64 {
	retention := math.Min(math.Max(desiredRetention, eps), 1.0-eps)
	if intervalDays <= 0 {
		return minStabilityDays
	}
	return math.Max(minStabilityDays, intervalDays/-math.Log(retention))
}

func intervalFromStability(stability, desiredRetention float64) float64 {
	retention := math.Min(math.Max(desiredRetention, eps), 1.0-eps)
	return math.Max(eps, math.Max(stability, eps)*-math.Log(retention))
}

func (s *SpacedRepetitionScheduler) scheduledIntervalDays(
	state *RepetitionState, kt KnowledgeType,
) float64 {
	rounds := s.rounds(kt)
	if s.byRounds {
		return rounds[s.round(state, kt)]
	}
	if state.ReviewCount == 0 && rounds[0] == 0 {
		return 0.0
	}
	intervalDays := intervalFromStability(state.Stability, state.DesiredRetention)
	if s.usesCustomIntervals(kt) {
		configured := rounds[minInt(state.ReviewCount, len(rounds)-1)]
		target := intervalFromStability(
			stabilityFromInterval(configured, defaultDesiredRetention),
			state.DesiredRetention,
		)
		if !state.ScheduledAfterFailure {
			return target
		}
		intervalDays = math.Min(intervalDays, target)
	}
	if state.ScheduledAfterFailure {
		intervalDays = math.Min(
			intervalDays,
			math.Max(intervalDays*0.5, minStabilityDays*0.2),
		)
	}
	return intervalDays
}

// Hydrate fills retention fields from a legacy interval-index snapshot. It
// does not change NextReviewAt: the stored due time remains the source of
// truth for already-scheduled items.
func (s *SpacedRepetitionScheduler) Hydrate(
	state *RepetitionState, kt KnowledgeType,
) *RepetitionState {
	if state.Stability > 0 {
		if state.Difficulty <= 0 {
			state.Difficulty = typeDifficultyDefault(kt)
		}
		return state
	}
	intervals := s.rounds(kt)
	maxIndex := len(intervals) - 1
	state.IntervalIndex = maxInt(0, minInt(state.IntervalIndex, maxIndex))
	if state.DesiredRetention == 0 {
		state.DesiredRetention = defaultDesiredRetention
	}
	state.Stability = stabilityFromInterval(
		intervals[state.IntervalIndex], state.DesiredRetention)
	state.Difficulty = typeDifficultyDefault(kt)
	if state.Retrievability <= 0 {
		state.Retrievability = 1.0
	}
	return state
}

func typeDifficultyDefault(kt KnowledgeType) float64 {
	if difficulty, ok := typeDifficulty[kt]; ok {
		return difficulty
	}
	return 0.3
}

// GetInitialState builds the cold-start state for a knowledge point. Pass the
// recall target explicitly (the scheduler default via DesiredRetention(), or
// a path's target); now is the scheduling moment.
func (s *SpacedRepetitionScheduler) GetInitialState(
	kt KnowledgeType, now float64, desiredRetention float64,
) (*RepetitionState, error) {
	if err := s.checkKnowledgeType(kt); err != nil {
		return nil, err
	}
	desired, err := ValidateDesiredRetention(desiredRetention)
	if err != nil {
		return nil, err
	}
	intervals := s.rounds(kt)
	firstInterval := intervals[0]
	stability := stabilityFromInterval(firstInterval, defaultDesiredRetention)
	initialInterval := firstInterval
	if firstInterval != 0 && !s.byRounds {
		initialInterval = intervalFromStability(stability, desired)
	}
	return &RepetitionState{
		IntervalIndex:      0,
		ConsecutiveCorrect: 0,
		ConsecutiveWrong:   0,
		NextReviewAt:       now + initialInterval*s.secondsPerUnit(),
		Difficulty:         typeDifficulty[kt],
		Stability:          stability,
		Retrievability:     1.0,
		DesiredRetention:   desired,
		ReviewCount:        0,
		LapseCount:         0,
		LastReviewAt:       nil,
		LastScheduledAt:    &now,
	}, nil
}

// ScheduleNext applies one bare correct/incorrect review at now.
func (s *SpacedRepetitionScheduler) ScheduleNext(
	state *RepetitionState, kt KnowledgeType, isCorrect bool, now float64,
) *RepetitionState {
	result := "correct"
	quality := 1.0
	if !isCorrect {
		result = "incorrect"
		quality = 0.0
	}
	evidence := NewLearningEvidence("")
	evidence.AssessmentType = "review"
	evidence.Result = result
	evidence.Quality = &quality
	return s.ScheduleReview(state, kt, evidence, now)
}

// ScheduleReview folds one durable review event into the state, mutating it
// in place and returning it. now is the review moment when the evidence
// carries no timestamp of its own.
func (s *SpacedRepetitionScheduler) ScheduleReview(
	state *RepetitionState, kt KnowledgeType, evidence *LearningEvidence, now float64,
) *RepetitionState {
	s.Hydrate(state, kt)
	// Read before the review moves them: whether the objective was reviewed
	// before, and whether this review came due.
	hadReview, fellDue := state.LastReviewAt != nil, state.NextReviewAt <= now
	// A delayed cross-surface write keeps its source timestamp for audit, but
	// cannot move the learner's last review backwards in time.
	moment := now
	if state.LastReviewAt != nil && *state.LastReviewAt > moment {
		moment = *state.LastReviewAt
	}
	quality := resolvedQuality(evidence)
	intervals := s.rounds(kt)
	maxIndex := len(intervals) - 1

	// A successful delayed retrieval is stronger evidence than an immediate
	// repetition. Measure the state before applying the review; replay uses
	// the event timestamp and therefore follows this exact transition
	// deterministically.
	previousStability := math.Max(state.Stability, eps)
	previousRetrievability := s.Retrievability(state, moment)
	elapsedDays := 0.0
	if state.LastReviewAt != nil {
		elapsedDays = math.Max(0.0, moment-*state.LastReviewAt) / s.secondsPerUnit()
	}
	sessionDays := math.Min(
		sameSessionDays,
		intervalFromStability(previousStability, defaultDesiredRetention)*0.5,
	)
	if state.LastReviewAt != nil && elapsedDays < sessionDays {
		if quality >= failQuality {
			// Repeated practice refreshes recall, but must not repeatedly
			// multiply stability or postpone the original review deadline.
			state.ReviewCount++
			state.LastReviewAt = &moment
			state.Retrievability = 1.0
			state.ConsecutiveWrong = 0
			return state
		}
		if state.ScheduledAfterFailure &&
			(evidence.Result == "partial" || evidence.AssessmentType == "qualitative") {
			// Formative follow-ups within an active repair episode do not
			// count as repeated independent lapses or compound stability loss.
			state.ReviewCount++
			state.LastReviewAt = &moment
			state.Retrievability = math.Max(quality, 0.2)
			return state
		}
	}
	spacingRatio := math.Min(elapsedDays/previousStability, 4.0)

	// Difficulty is an item/learner estimate, not the knowledge-type
	// category. Surprising failures raise it; strong retrieval lowers it.
	outcomeError := (1.0 - quality) - state.Difficulty
	surprise := previousRetrievability - quality
	state.Difficulty = math.Min(0.95, math.Max(0.05,
		state.Difficulty+0.12*outcomeError+0.08*surprise))

	if quality < failQuality {
		state.ConsecutiveWrong++
		state.ConsecutiveCorrect = 0
		state.LapseCount++
		// Forgetting something that was predicted to be retrievable is a
		// stronger negative update. A hard item also recovers less of its
		// prior stability after a lapse.
		retentionFactor := 0.55 - 0.25*previousRetrievability
		difficultyFactor := 1.0 - 0.25*state.Difficulty
		state.Stability = math.Max(
			minStabilityDays*0.1,
			previousStability*retentionFactor*difficultyFactor,
		)
		state.Retrievability = math.Max(quality, 0.2)
		if state.ConsecutiveWrong >= 2 {
			state.ConsecutiveWrong = 0
		}
	} else {
		state.ConsecutiveWrong = 0
		state.ConsecutiveCorrect++
		retrievalEffort := 1.0 + (1.0-previousRetrievability)*1.5
		spacingBonus := 1.0 + spacingRatio*0.15
		learnability := 1.35 - 0.6*state.Difficulty
		qualityStrength := math.Max(0.0, (quality-failQuality)/(1.0-failQuality))
		growth := 1.0 + qualityStrength*learnability*retrievalEffort*spacingBonus
		if quality >= 0.8 && state.ConsecutiveCorrect >= 2 {
			growth *= 1.15
		}
		state.Stability = math.Max(minStabilityDays, previousStability*growth)
		state.Retrievability = 1.0
		if state.ConsecutiveCorrect >= 2 {
			state.ConsecutiveCorrect = 0
		}
	}

	state.ReviewCount++
	state.LastReviewAt = &moment
	state.LastScheduledAt = &moment
	state.ScheduledAfterFailure = quality < failQuality
	var intervalDays float64
	if s.byRounds {
		state.IntervalIndex = s.roundAfter(state, kt, hadReview, fellDue, quality >= failQuality)
		intervalDays = s.rounds(kt)[s.round(state, kt)]
	} else {
		intervalDays = s.scheduledIntervalDays(state, kt)
		state.IntervalIndex = snapIntervalIndex(intervals, intervalDays, maxIndex)
	}
	state.NextReviewAt = moment + intervalDays*s.secondsPerUnit()
	return state
}

// round is the round a state is on: where its interval is read. One past the
// last round — an objective whose rounds are complete — reads as the last.
func (s *SpacedRepetitionScheduler) round(state *RepetitionState, kt KnowledgeType) int {
	return minInt(maxInt(0, state.IntervalIndex), len(s.rounds(kt))-1)
}

// roundAfter is the round a review leaves a state on, where the rounds are
// the schedule. A review that came due and went right passes its round: the
// next one is a round on, and past the last round nothing more is scheduled
// (complete). One that went wrong starts over at the first round. An answer
// that came before its round fell due — practice on an objective still being
// learnt, or a retrieval tried early — passes nothing: the round stands and
// is counted again from this answer, as is the first answer that put the
// objective on its rounds at all.
func (s *SpacedRepetitionScheduler) roundAfter(
	state *RepetitionState, kt KnowledgeType, hadReview, fellDue, correct bool,
) int {
	last := len(s.rounds(kt)) - 1
	switch {
	case !correct:
		return 0
	case hadReview && fellDue:
		return minInt(s.round(state, kt)+1, last+1)
	default:
		return s.round(state, kt)
	}
}

// complete reports whether an objective's rounds are done — it was reviewed
// right at the last of them — so that nothing schedules it any more, until a
// wrong answer puts it back on the first round.
func (s *SpacedRepetitionScheduler) complete(state *RepetitionState, kt KnowledgeType) bool {
	return s.byRounds && state.IntervalIndex >= len(s.rounds(kt))
}

// Retrievability estimates recall probability at now.
func (s *SpacedRepetitionScheduler) Retrievability(state *RepetitionState, now float64) float64 {
	stability := math.Max(state.Stability, eps)
	anchor := state.NextReviewAt
	if state.LastReviewAt != nil {
		anchor = *state.LastReviewAt
	}
	elapsedDays := math.Max(0.0, (now-anchor)/s.secondsPerUnit())
	return math.Min(1.0, math.Max(0.0, math.Exp(-elapsedDays/stability)))
}

// errorKpIDs collects knowledge points with active or retrying error records.
func errorKpIDs(progress *LearningProgress) map[string]bool {
	ids := map[string]bool{}
	for _, rec := range progress.ErrorRecords {
		if rec.Status == "active" || rec.Status == "retrying" {
			ids[rec.KnowledgePointID] = true
		}
	}
	return ids
}

// reviewSortOrder is the sort key: higher forgetting risk, then more
// overdue, then lower type/error priority.
type reviewSortOrder struct {
	risk     float64
	overdue  float64
	priority int
}

func reviewSortKey(task *ReviewTask, now float64) reviewSortOrder {
	overdue := math.Max(0.0, now-task.DueAt)
	return reviewSortOrder{-task.ForgettingRisk, -overdue, task.Priority}
}

func lessReviewSort(a, b reviewSortOrder) bool {
	if a.risk != b.risk {
		return a.risk < b.risk
	}
	if a.overdue != b.overdue {
		return a.overdue < b.overdue
	}
	return a.priority < b.priority
}

// knowledgeTypeOf is the type an objective is scheduled as: its own, else
// memory.
func knowledgeTypeOf(progress *LearningProgress, kpID string) KnowledgeType {
	if value, ok := progress.KnowledgeTypes[kpID]; ok {
		return value
	}
	return KnowledgeMemory
}

// ForgettingRisk estimates the chance the learner forgot this objective.
func (s *SpacedRepetitionScheduler) ForgettingRisk(
	state *RepetitionState, progress *LearningProgress, kpID string, now float64,
) float64 {
	recall := s.Retrievability(state, now)
	risk := 1.0 - recall
	if now > state.NextReviewAt {
		overdueDays := (now - state.NextReviewAt) / s.secondsPerUnit()
		risk += math.Min(overdueDays/7.0, 0.25)
	}
	if errorKpIDs(progress)[kpID] {
		risk += 0.2
	}
	if state.LapseCount > 0 {
		risk += math.Min(0.1*float64(state.LapseCount), 0.2)
	}
	return math.Min(1.0, math.Max(0.0, risk))
}

// ReviewReason renders a human-readable explanation for scheduling.
func (s *SpacedRepetitionScheduler) ReviewReason(
	state *RepetitionState, progress *LearningProgress, kpID string, now float64,
	latestEvidence *LearningEvidence,
) string {
	if s.complete(state, knowledgeTypeOf(progress, kpID)) {
		return "reviewed right through its last round; nothing more is scheduled."
	}
	unit := s.secondsPerUnit()
	recall := s.Retrievability(state, now)
	parts := []string{}
	delta := now - state.NextReviewAt
	if delta >= unit {
		parts = append(parts, fmt.Sprintf("due %s ago", formatSpan(delta/unit)))
	} else if delta >= 0 {
		parts = append(parts, "due now")
	} else {
		parts = append(parts, fmt.Sprintf("due in %s", formatSpan(-delta/unit)))
	}
	desired := state.DesiredRetention
	if desired == 0 {
		desired = defaultDesiredRetention
	}
	if recall+1e-9 < desired {
		parts = append(parts, fmt.Sprintf("retrievability %.0f%% below %.0f%% target",
			recall*100, desired*100))
	} else {
		parts = append(parts, fmt.Sprintf("retrievability %.0f%%", recall*100))
	}
	failures := state.ConsecutiveWrong
	if errorKpIDs(progress)[kpID] {
		failures++
	}
	if state.LapseCount > 0 {
		if state.LapseCount == 1 {
			parts = append(parts, "1 lapse")
		} else {
			parts = append(parts, fmt.Sprintf("%d lapses", state.LapseCount))
		}
	} else if failures > 0 {
		parts = append(parts, "recent failure")
	}
	if latestEvidence != nil {
		if source, ok := evidenceSourceLabels[latestEvidence.Source]; ok {
			parts = append(parts, fmt.Sprintf("latest %s assessment: %s",
				source, latestEvidence.Result))
		}
	}
	return strings.Join(parts, "; ") + "."
}

// GetDueTasks returns due review tasks, highest risk first, at most maxTasks.
// The cap slices like Python does: zero yields none, and a negative count
// drops that many from the end of the sorted list.
func (s *SpacedRepetitionScheduler) GetDueTasks(
	progress *LearningProgress, now float64, maxTasks int,
) []*ReviewTask {
	due := make([]*ReviewTask, 0, len(progress.ReviewQueue))
	for _, task := range progress.ReviewQueue {
		if task.DueAt <= now {
			due = append(due, task)
		}
	}
	sort.SliceStable(due, func(i, j int) bool {
		return lessReviewSort(reviewSortKey(due[i], now), reviewSortKey(due[j], now))
	})
	if maxTasks < 0 {
		maxTasks = maxInt(len(due)+maxTasks, 0)
	}
	if len(due) > maxTasks {
		due = due[:maxTasks]
	}
	return due
}

// BuildReviewQueue rebuilds the whole review queue from repetition states,
// sorted by reviewSortKey (stable, so ties keep insertion order).
func (s *SpacedRepetitionScheduler) BuildReviewQueue(
	progress *LearningProgress, now float64,
) []*ReviewTask {
	errorKps := errorKpIDs(progress)
	latestEvidence := map[string]*LearningEvidence{}
	for _, event := range progress.LearningEvidence {
		// The newest applied event is the last durable append, even if a
		// cross-surface assessment carried an earlier source timestamp.
		latestEvidence[event.KnowledgePointID] = event
	}
	tasks := make([]*ReviewTask, 0, progress.RepetitionStates.Len())
	for _, kpID := range progress.RepetitionStates.Keys() {
		state, _ := progress.RepetitionStates.Get(kpID)
		kpType := KnowledgeMemory
		if value, ok := progress.KnowledgeTypes[kpID]; ok {
			kpType = value
		}
		s.Hydrate(state, kpType)
		if s.complete(state, kpType) {
			// Its rounds are done: nothing schedules it, so it is no task.
			continue
		}
		priority := typePriority[kpType]
		if errorKps[kpID] {
			priority = 1
		}
		risk := s.ForgettingRisk(state, progress, kpID, now)
		evidence := latestEvidence[kpID]
		task := &ReviewTask{
			ID:               "review_" + kpID,
			KnowledgePointID: kpID,
			KnowledgeType:    kpType,
			DueAt:            state.NextReviewAt,
			Priority:         priority,
			State:            state,
			ForgettingRisk:   PyRound(risk, 4),
			Reason:           s.ReviewReason(state, progress, kpID, now, evidence),
		}
		if evidence != nil {
			task.EvidenceSource = evidence.Source
			task.EvidenceID = evidence.EvidenceID
		}
		tasks = append(tasks, task)
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		return lessReviewSort(reviewSortKey(tasks[i], now), reviewSortKey(tasks[j], now))
	})
	return tasks
}

// SetDesiredRetention changes one path's target without rewriting its
// evidence history, rescaling the already scheduled interval (including a
// shorter failure retry). A settings edit never counts as an assessment.
func (s *SpacedRepetitionScheduler) SetDesiredRetention(
	progress *LearningProgress, desiredRetention, now float64,
) error {
	desired, err := ValidateDesiredRetention(desiredRetention)
	if err != nil {
		return err
	}
	if err := validateStateTargets(progress); err != nil {
		return err
	}
	for _, kpID := range progress.RepetitionStates.Keys() {
		state, _ := progress.RepetitionStates.Get(kpID)
		kpType := KnowledgeMemory
		if value, ok := progress.KnowledgeTypes[kpID]; ok {
			kpType = value
		}
		s.Hydrate(state, kpType)
		if s.byRounds {
			// The rounds are the schedule, an objective done with them
			// included: the target moves the interval of a review set by the
			// stability model, and none here.
			state.DesiredRetention = desired
			continue
		}
		// Validated for every state before the loop started.
		oldDesired, _ := ValidateDesiredRetention(state.DesiredRetention)
		anchor := state.LastScheduledAt
		state.DesiredRetention = desired
		switch {
		case anchor != nil:
			interval := s.scheduledIntervalDays(state, kpType)
			state.NextReviewAt = *anchor + interval*s.secondsPerUnit()
			interval = (state.NextReviewAt - *anchor) / s.secondsPerUnit()
			intervals := s.rounds(kpType)
			state.IntervalIndex = snapIntervalIndex(intervals, interval, len(intervals)-1)
		case state.LastReviewAt != nil:
			// Pre-#1541 states have no schedule anchor. Preserve their
			// existing interval until the next actual review establishes it.
			ratio := -math.Log(desired) / -math.Log(oldDesired)
			state.NextReviewAt = *state.LastReviewAt +
				(state.NextReviewAt-*state.LastReviewAt)*ratio
		case state.NextReviewAt > now:
			// Legacy snapshots may lack a review anchor; preserve their
			// overdue position and only scale remaining future time.
			ratio := -math.Log(desired) / -math.Log(oldDesired)
			state.NextReviewAt = now + (state.NextReviewAt-now)*ratio
		}
	}
	progress.DesiredRetention = desired
	progress.ReviewQueue = s.BuildReviewQueue(progress, now)
	return nil
}

// validateStateTargets checks every repetition state's own retention target
// before SetDesiredRetention starts rewriting them: upstream raises on the
// first bad one after the states before it already changed (and saves none of
// it), here the error comes first and nothing changes. A state that hydration
// would reset — no stability and a zero target — passes, as it does upstream,
// because hydration runs before that check.
func validateStateTargets(progress *LearningProgress) error {
	for _, kpID := range progress.RepetitionStates.Keys() {
		state, _ := progress.RepetitionStates.Get(kpID)
		target := state.DesiredRetention
		if !(state.Stability > 0) && target == 0 {
			target = defaultDesiredRetention
		}
		if _, err := ValidateDesiredRetention(target); err != nil {
			return fmt.Errorf("repetition_states[%s].desired_retention: %w", kpID, err)
		}
	}
	return nil
}

// RebuildFromEvidence replays retention states under this scheduler without
// new evidence. Strategy switches use it so an immediately projected queue
// matches what replaying the same durable evidence produces later.
func (s *SpacedRepetitionScheduler) RebuildFromEvidence(
	progress *LearningProgress, now float64,
) error {
	desired, err := ValidateDesiredRetention(progress.DesiredRetention)
	if err != nil {
		return err
	}
	evidenceByKp := map[string][]*LearningEvidence{}
	for _, evidence := range progress.LearningEvidence {
		evidenceByKp[evidence.KnowledgePointID] = append(
			evidenceByKp[evidence.KnowledgePointID], evidence)
	}
	for _, kpID := range progress.RepetitionStates.Keys() {
		knowledgeType := KnowledgeMemory
		if value, ok := progress.KnowledgeTypes[kpID]; ok {
			knowledgeType = value
		}
		kpEvidence := evidenceByKp[kpID]
		state, _ := progress.RepetitionStates.Get(kpID)
		if len(kpEvidence) > 0 {
			replayed, err := s.Replay(knowledgeType, kpEvidence, ReplayOptions{
				Now:              &now,
				DesiredRetention: &desired,
			})
			if err != nil {
				return err
			}
			progress.RepetitionStates.Set(kpID, replayed)
		} else {
			// Legacy imports can have review history without durable
			// evidence. A settings edit must not turn those reviews into a
			// fresh item.
			s.Hydrate(state, knowledgeType)
			state.DesiredRetention = desired
			anchor := state.LastScheduledAt
			if anchor == nil {
				anchor = state.LastReviewAt
			}
			if anchor != nil && !s.complete(state, knowledgeType) {
				interval := s.scheduledIntervalDays(state, knowledgeType)
				state.NextReviewAt = *anchor + interval*s.secondsPerUnit()
				rounds := s.rounds(knowledgeType)
				state.IntervalIndex = snapIntervalIndex(rounds, interval, len(rounds)-1)
			}
			// Without any historical anchor, retain the stored due time.
		}
	}
	progress.ReviewQueue = s.BuildReviewQueue(progress, now)
	return nil
}

// ReplayOptions parameterizes Replay; nil fields mean "scheduler default".
type ReplayOptions struct {
	// Now anchors a fresh state when the evidence list is empty.
	Now *float64
	// DesiredRetention overrides the replayed target.
	DesiredRetention *float64
	// InitialState replays onto a copy of the given state; it cannot be
	// combined with DesiredRetention.
	InitialState *RepetitionState
}

// Replay rebuilds a repetition state by folding evidence through the same
// transitions the live path used.
func (s *SpacedRepetitionScheduler) Replay(
	kt KnowledgeType, evidence []*LearningEvidence, options ReplayOptions,
) (*RepetitionState, error) {
	if err := s.checkKnowledgeType(kt); err != nil {
		return nil, err
	}
	if options.InitialState != nil {
		if options.DesiredRetention != nil {
			return nil, errReplayConflictingOptions
		}
		state := options.InitialState.Clone()
		for _, event := range evidence {
			s.ScheduleReview(state, kt, event, event.Timestamp)
		}
		return state, nil
	}
	desired := s.desiredRetention
	if options.DesiredRetention != nil {
		validated, err := ValidateDesiredRetention(*options.DesiredRetention)
		if err != nil {
			return nil, err
		}
		desired = validated
	}
	if len(evidence) == 0 {
		if options.Now == nil {
			return nil, errReplayNeedsNow
		}
		return s.GetInitialState(kt, *options.Now, desired)
	}
	state, err := s.GetInitialState(kt, evidence[0].Timestamp, desired)
	if err != nil {
		return nil, err
	}
	for _, event := range evidence {
		s.ScheduleReview(state, kt, event, event.Timestamp)
	}
	return state, nil
}

func resolvedQuality(evidence *LearningEvidence) float64 {
	quality := 0.0
	if evidence.Quality != nil {
		quality = *evidence.Quality
	} else if evidence.Result == "correct" {
		quality = 1.0
	} else if evidence.Result == "partial" {
		quality = 0.4
	}
	if evidence.Quality == nil {
		quality -= math.Min(0.25, float64(evidence.HintsUsed)*0.08)
		extra := float64(evidence.AttemptCount - 1)
		if extra < 0 {
			extra = 0
		}
		quality -= math.Min(0.2, extra*0.05)
	}
	return math.Max(0.0, math.Min(1.0, quality))
}

// snapIntervalIndex picks the nearest configured interval, earliest on ties,
// clamped to maxIndex.
func snapIntervalIndex(intervals []float64, intervalDays float64, maxIndex int) int {
	nearest := 0
	for i := 1; i < len(intervals); i++ {
		if math.Abs(intervals[i]-intervalDays) < math.Abs(intervals[nearest]-intervalDays) {
			nearest = i
		}
	}
	return maxInt(0, minInt(nearest, maxIndex))
}

// formatSpan renders a day count the way the upstream reason strings do.
func formatSpan(days float64) string {
	if days < 1.0/24.0 {
		return "moments"
	}
	if days < 1 {
		hours := maxInt(1, PyRoundToInt(days*24))
		if hours == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", hours)
	}
	if days < 1.5 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", PyRoundToInt(days))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type schedulerError string

func (e schedulerError) Error() string { return string(e) }

const (
	errReplayConflictingOptions = schedulerError(
		"initial_state already contains desired_retention")
	errReplayNeedsNow = schedulerError("replay with empty evidence needs an explicit now")
)
