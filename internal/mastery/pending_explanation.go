package mastery

/*
Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/learning/storage.py (record_pending_explanation,
pending_explanation and the events that cancel one).

Where the upstream store keeps the requests as events and works out at read
time whether the path moved on after one, they are kept here as a list whose
records are marked cancelled when the moving-on event is emitted. The two
agree: an event orders after the requests recorded before it and before
those recorded after.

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

import "strings"

// PendingExplanationTTL is how long a clarification request waits for the
// reply that completes it, in seconds.
const PendingExplanationTTL = 24 * 3600.0

// PendingClarification is an explanation a clarification request is waiting
// to have completed. Graded alone, the reply would be found partial again, so
// the next assessment in the session reads it back and grades the two
// together. A request the path moved on after stays on record, cancelled.
type PendingClarification struct {
	KnowledgePointID string `json:"knowledge_point_id"`
	Explanation      string `json:"explanation"`
	// Base is what was already pending before the turn this was recorded
	// in: a retried turn rebuilds its answer instead of appending twice.
	Base      string  `json:"base"`
	SessionID string  `json:"session_id"`
	TurnID    string  `json:"turn_id"`
	CreatedAt float64 `json:"created_at"`
	// Cancelled marks a request the path moved on after.
	Cancelled bool `json:"cancelled,omitempty"`
}

// RecordPendingExplanation keeps an explanation that needs a clarification.
// It is no change to the path: no event, no revision.
func RecordPendingExplanation(tx InteractionTx, knowledgePointID, explanation, base,
	sessionID, turnID string,
) {
	records := tx.PendingExplanations()
	kept := make([]*PendingClarification, 0, len(records)+1)
	kept = append(kept, records...)
	tx.SetPendingExplanations(append(kept, &PendingClarification{
		KnowledgePointID: knowledgePointID,
		Explanation:      explanation,
		Base:             base,
		SessionID:        sessionID,
		TurnID:           turnID,
		CreatedAt:        tx.Now(),
	}))
}

// PendingExplanation is the explanation still awaiting clarification for the
// objective in this session, "" when there is none. Nothing is pending once
// the request expired, or once the path moved on after it: a final
// assessment, a deferral, a reset or a revision of the outline, or a question
// posed on another objective. Read in the turn that recorded it, it is the
// base rather than the explanation, so that turn's reply completes what was
// pending before it rather than the request the turn goes on to make.
func PendingExplanation(tx InteractionTx, knowledgePointID, sessionID, turnID string) string {
	return pendingExplanation(tx.PendingExplanations(), tx.Now(), knowledgePointID, sessionID, turnID)
}

func pendingExplanation(records []*PendingClarification, now float64,
	knowledgePointID, sessionID, turnID string,
) string {
	var latest *PendingClarification
	for _, record := range records {
		if record.KnowledgePointID == knowledgePointID && record.SessionID == sessionID {
			latest = record
		}
	}
	if latest == nil || latest.Cancelled {
		return ""
	}
	if now-latest.CreatedAt > PendingExplanationTTL {
		return ""
	}
	if turnID != "" && latest.TurnID == turnID {
		return latest.Base
	}
	return latest.Explanation
}

// EmitEvent is what a transaction's Emit does: the event marks the path
// changed, and an event that moves the path on cancels the clarifications
// recorded before it, whichever session they belong to.
func EmitEvent(tx InteractionTx, eventType string, payload map[string]any, _, _ string) {
	tx.Touch()
	if !movesPathOn(eventType) {
		return
	}
	records := tx.PendingExplanations()
	cancelled := false
	for _, record := range records {
		if eventType == "interaction.registered" &&
			record.KnowledgePointID == asString(payload["knowledge_point_id"]) {
			// A question on the same objective carries on from the request.
			continue
		}
		cancelled = cancelled || !record.Cancelled
		record.Cancelled = true
	}
	if cancelled {
		tx.SetPendingExplanations(records)
	}
}

// movesPathOn reports whether an event leaves every pending clarification
// behind.
func movesPathOn(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "mastery.assessed", "objective.deferred", "path.reset",
		"path.modules_revision_committed", "interaction.registered":
		return true
	}
	return false
}
