package mastery

// A declined question takes its objective out of the learner's way.
//
// This is the repository's own, not the port's. Upstream's mastery_skip_question
// abandons the question and leaves the objective exactly where it stood, under
// the same gate; its result then says to continue that objective with a
// different question. A learner who declined a question was asked another on
// the same objective in the same breath — declined once, examined again at
// once — which reads as the tutor not taking no for an answer.

// SkippedNote is what the deferral of a declined question's objective says.
const SkippedNote = "The learner declined a question on this objective."

// skippedReviewDelay is how far a review the learner declined is put off.
const skippedReviewDelay = 24 * 60 * 60

// SetAsideSkipped takes the objective of a declined question out of the
// learner's way. One that is not mastered is deferred, as the tutor's own
// defer tool defers it: it comes back once nothing else is left, or as soon
// as the learner answers for it. One already mastered was being reviewed, and
// its review is put off by a day. Nothing is marked, and nothing already
// earned is touched. The flags say which of the two was done.
func SetAsideSkipped(tx InteractionTx, kpID string) (deferred, postponed bool) {
	if kpID == "" {
		return false, false
	}
	progress := tx.Progress()
	kp, _, _ := FindKnowledgePoint(progress, kpID)
	if kp == nil {
		return false, false
	}
	if !IsMastered(progress, kp) {
		progress.EnsureMaps()
		progress.DeferredObjectives[kpID] = &DeferredObjective{
			KnowledgePointID: kpID, Note: SkippedNote, CreatedAt: tx.Now(),
		}
		tx.Touch()
		return true, false
	}
	if state, ok := progress.RepetitionStates.Get(kpID); ok {
		state.NextReviewAt = tx.Now() + skippedReviewDelay
		progress.ReviewQueue = SchedulerForProgress(progress).BuildReviewQueue(progress, tx.Now())
		tx.Touch()
		return false, true
	}
	return false, false
}

// SkipSettingAsidePayload is the skip payload with what setting the objective
// aside came to said in its place: objectiveID is the objective the declined
// question was on, and the flags are SetAsideSkipped's. The next step is read
// again, as the path now stands.
func SkipSettingAsidePayload(payload map[string]any, objectiveID string, deferred, postponed bool,
) map[string]any {
	next, _ := payload["next"].(map[string]any)
	switch {
	case deferred && next["knowledge_point_id"] == objectiveID:
		// The next objective is the one just set aside: nothing else is left.
		payload["instruction"] = "The question was abandoned without an attempt or mastery credit, " +
			"and the learner declined it. No other objective is left to work on, so its objective " +
			"is still the one to continue with: teach what the question was asking, then pose a " +
			"different question with mastery_quiz."
	case deferred:
		payload["instruction"] = "The question was abandoned without an attempt or mastery credit, " +
			"and the learner declined it: its objective is set aside for later — do not pose " +
			"another question on it now. Continue with the next objective in mastery_status.next."
	case postponed:
		payload["instruction"] = "The question was abandoned without an attempt or mastery credit, " +
			"and the learner declined it. Its objective is mastered and this was a review, which " +
			"is put off: do not pose it again now. Continue with mastery_status.next."
	}
	if objectiveID != "" {
		payload["knowledge_point_id"] = objectiveID
	}
	if deferred {
		payload["objective_deferred"] = true
	}
	if postponed {
		payload["review_postponed"] = true
	}
	return payload
}
