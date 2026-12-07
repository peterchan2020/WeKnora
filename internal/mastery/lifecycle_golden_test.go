package mastery

// Replay of the question lifecycle against the fixtures the upstream engine
// produced: register, await, answer, grade, abandon and defer, over an
// in-memory store that keeps the upstream store's rules.

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

const replayFixtureNow = 1_800_000_000.0

// replayEvent is one committed path event.
type replayEvent struct {
	Revision  int            `json:"revision"`
	Type      string         `json:"event_type"`
	Payload   map[string]any `json:"payload"`
	SessionID string         `json:"session_id"`
	TurnID    string         `json:"turn_id"`
}

// replayTransitionError is the store refusing a status change the lifecycle
// does not allow.
type replayTransitionError struct{ Message string }

func (e *replayTransitionError) Error() string { return e.Message }

// replayStore is an in-memory path store shaped like the upstream one: one
// revision per change, interaction rows that refuse an impossible transition,
// and an event log. A unit of work that fails leaves nothing behind.
type replayStore struct {
	progress     *LearningProgress
	interactions []*Interaction
	events       []replayEvent
	now          float64

	savedProgress     *LearningProgress
	savedInteractions []*Interaction
	savedEventCount   int
}

// replayTx is one unit of work over the store.
type replayTx struct {
	store   *replayStore
	changed bool
	pending []replayEvent
}

// The lifecycle only ever sees the transaction.
var _ InteractionTx = (*replayTx)(nil)

// replayCopy is a value round-tripped through JSON, as a stored row is.
func replayCopy[T any](value T) T {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	var clone T
	if err := json.Unmarshal(data, &clone); err != nil {
		panic(err)
	}
	return clone
}

func newReplayStore(t *testing.T, doc map[string]any) *replayStore {
	t.Helper()
	progress := &LearningProgress{}
	decodeFixture(t, doc["initial"].(map[string]any)["progress"], progress)
	return &replayStore{
		progress: progress,
		events: []replayEvent{{
			Revision: progress.Version, Type: "path.created",
			Payload: map[string]any{},
		}},
		now: replayFixtureNow,
	}
}

// mutate runs one unit of work. When it fails, nothing it changed is kept;
// otherwise a touched path commits with one revision bump and its events.
func (s *replayStore) mutate(work func(tx *replayTx) error) error {
	s.savedProgress = replayCopy(s.progress)
	s.savedInteractions = make([]*Interaction, 0, len(s.interactions))
	for _, row := range s.interactions {
		s.savedInteractions = append(s.savedInteractions, replayCopy(row))
	}
	s.savedEventCount = len(s.events)
	tx := &replayTx{store: s}
	if err := work(tx); err != nil {
		s.progress, s.interactions = s.savedProgress, s.savedInteractions
		s.events = s.events[:s.savedEventCount]
		return err
	}
	if tx.changed {
		s.progress.Version++
		s.progress.UpdatedAt = s.now
		for _, event := range tx.pending {
			event.Revision = s.progress.Version
			s.events = append(s.events, event)
		}
	}
	return nil
}

// save writes the path as it stands: one revision, one path.saved event.
func (s *replayStore) save() {
	s.progress.Version++
	s.progress.UpdatedAt = s.now
	s.events = append(s.events, replayEvent{
		Revision: s.progress.Version, Type: "path.saved",
		Payload: map[string]any{},
	})
}

// replayDump is a value as the generic document JSON makes of it.
func replayDump(value any) map[string]any {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	dump := map[string]any{}
	if err := json.Unmarshal(data, &dump); err != nil {
		panic(err)
	}
	return dump
}

// state is what a fixture step records of the path: the aggregate without
// the empty containers a fresh path holds anyway (scalars stay, so the
// document loads back as the same path), the interaction rows most recent
// first, and the explanations awaiting clarification.
func (s *replayStore) state() map[string]any {
	path := replayDump(s.progress)
	fresh := replayDump(NewLearningProgress(s.progress.BookID, s.now))
	for key, value := range path {
		switch value.(type) {
		case []any, map[string]any:
			if pyEqual(value, fresh[key]) {
				delete(path, key)
			}
		}
	}
	recent := make([]*Interaction, 0, len(s.interactions))
	for index := len(s.interactions) - 1; index >= 0; index-- {
		recent = append(recent, s.interactions[index])
	}
	return map[string]any{
		"progress":             path,
		"interactions":         recent,
		"pending_explanations": map[string]any{},
	}
}

func (t *replayTx) Progress() *LearningProgress { return t.store.progress }

func (t *replayTx) Now() float64 { return t.store.now }

func (t *replayTx) Touch() { t.changed = true }

func (t *replayTx) Emit(eventType string, payload map[string]any, sessionID, turnID string) {
	t.changed = true
	t.pending = append(t.pending, replayEvent{
		Type: eventType, Payload: payload, SessionID: sessionID, TurnID: turnID,
	})
}

func (t *replayTx) GetInteraction(interactionID string) *Interaction {
	for _, row := range t.store.interactions {
		if row.InteractionID == interactionID {
			return replayCopy(row)
		}
	}
	return nil
}

// ActiveInteraction is the open row with the latest creation time.
func (t *replayTx) ActiveInteraction() *Interaction {
	var active *Interaction
	for _, row := range t.store.interactions {
		if IsActiveInteraction(row.Status) && (active == nil || row.CreatedAt > active.CreatedAt) {
			active = row
		}
	}
	if active == nil {
		return nil
	}
	return replayCopy(active)
}

// PutInteraction stores a copy of the row and stamps its update time.
func (t *replayTx) PutInteraction(interaction *Interaction) error {
	store := t.store
	if interaction.PathID != store.progress.BookID {
		return fmt.Errorf("interaction path_id does not match transaction path")
	}
	stored := replayCopy(interaction)
	stored.UpdatedAt = store.now
	for index, row := range store.interactions {
		if row.InteractionID != interaction.InteractionID {
			continue
		}
		if row.PathID != interaction.PathID {
			return fmt.Errorf("interaction_id %s already belongs to another path",
				pyReprOf(interaction.InteractionID))
		}
		if !CanTransition(row.Status, interaction.Status) {
			return &replayTransitionError{Message: fmt.Sprintf(
				"Invalid mastery interaction transition: %s -> %s", row.Status, interaction.Status)}
		}
		store.interactions[index] = stored
		t.changed = true
		return nil
	}
	store.interactions = append(store.interactions, stored)
	t.changed = true
	return nil
}

func (t *replayTx) AbandonActiveInteractions() (int, error) {
	count := 0
	for index, row := range t.store.interactions {
		if !IsActiveInteraction(row.Status) {
			continue
		}
		abandoned := replayCopy(row)
		abandoned.Status = InteractionAbandoned
		abandoned.UpdatedAt = t.store.now
		t.store.interactions[index] = abandoned
		count++
	}
	if count > 0 {
		t.changed = true
	}
	return count, nil
}

func replayString(step map[string]any, key string) string {
	value, _ := step[key].(string)
	return value
}

func replayInteractionRef(interaction *Interaction) map[string]any {
	if interaction == nil {
		return map[string]any{"interaction_id": nil, "status": nil}
	}
	return map[string]any{
		"interaction_id": interaction.InteractionID, "status": string(interaction.Status),
	}
}

func replayGradeParams(t *testing.T, step map[string]any) GradeInteractionParams {
	t.Helper()
	params := GradeInteractionParams{
		Answer:     replayString(step, "text"),
		QuestionID: replayString(step, "question_id"),
		Scheduler:  NewScheduler(),
		SessionID:  replayString(step, "session_id"),
		TurnID:     replayString(step, "turn_id"),
	}
	for _, field := range []struct {
		key    string
		target **string
	}{
		{"answer_for_grading", &params.AnswerForGrading},
		{"expected_answer", &params.ExpectedAnswer},
	} {
		if value, ok := step[field.key].(string); ok {
			*field.target = &value
		}
	}
	if step["resolved_choice_options"] != nil {
		params.ResolvedChoiceOptions = fixtureOptions(t, step["resolved_choice_options"])
	}
	return params
}

// run replays one fixture step and returns what the generator recorded of it.
func (s *replayStore) run(t *testing.T, step map[string]any) (map[string]any, error) {
	t.Helper()
	op := step["op"].(string)
	if op == "clock" {
		s.now = step["now"].(float64)
		return map[string]any{"now": s.now}, nil
	}
	if op == "set_pending" {
		// The legacy route: setting the pending question saves by itself.
		SetPendingQuestion(s.progress, fixtureQuestion(t, step["question"]), s.now)
		s.save()
		return map[string]any{"version": s.progress.Version}, nil
	}
	if op == "mastery" {
		UpdateMastery(s.progress, step["kp_id"].(string), step["level"].(float64), s.now)
		s.save()
		return map[string]any{"version": s.progress.Version}, nil
	}

	var result map[string]any
	err := s.mutate(func(tx *replayTx) error {
		switch op {
		case "register":
			var pending *PendingQuestion
			if step["question"] != nil {
				pending = fixtureQuestion(t, step["question"])
			}
			action := PendingRetain
			if value, ok := step["pending_action"].(string); ok {
				action = value
			}
			interaction, created, err := RegisterQuestion(tx, pending, RegisterParams{
				PendingAction:     action,
				ReplaceQuestionID: replayString(step, "replace_question_id"),
				ResumeQuestionID:  replayString(step, "resume_question_id"),
				SessionID:         replayString(step, "session_id"),
				TurnID:            replayString(step, "turn_id"),
			})
			if err != nil {
				return err
			}
			result = map[string]any{
				"created": created, "interaction_id": interaction.InteractionID,
				"status": string(interaction.Status),
			}
		case "mark":
			interaction, err := MarkQuestionAwaiting(tx, replayString(step, "question_id"),
				replayString(step, "session_id"), replayString(step, "turn_id"))
			if err != nil {
				return err
			}
			result = replayInteractionRef(interaction)
		case "answer":
			interaction, err := RecordQuestionAnswer(tx, replayString(step, "text"),
				replayString(step, "question_id"), replayString(step, "session_id"),
				replayString(step, "turn_id"))
			if err != nil {
				return err
			}
			result = replayInteractionRef(interaction)
		case "grade_direct":
			interaction, replayed, err := GradeInteraction(tx, replayGradeParams(t, step))
			if err != nil {
				return err
			}
			result = map[string]any{
				"replayed": replayed, "status": string(interaction.Status), "result": interaction.Result,
			}
		case "abandon":
			skipped, err := AbandonActiveQuestion(tx)
			if err != nil {
				return err
			}
			result = map[string]any{"skipped": skipped}
		case "defer":
			details, err := DeferObjectiveIn(tx, replayString(step, "kp_id"),
				replayString(step, "note"), replayString(step, "session_id"),
				replayString(step, "turn_id"))
			if err != nil {
				return err
			}
			result = map[string]any{"details": details}
		default:
			t.Fatalf("lifecycle op %q is not replayed here", op)
		}
		return nil
	})
	return result, err
}

// replayDeferred reports whether a step belongs to a part of the loop that is
// replayed where it is ported: judging outside the transaction, qualitative
// assessment, and the tools built on the lifecycle.
func replayDeferred(step map[string]any) bool {
	switch step["op"] {
	case "grade", "assess", "tool":
		return true
	}
	return false
}

func requireReplayError(t *testing.T, doc map[string]any, err error) {
	t.Helper()
	require.Error(t, err, "expected %q", doc["message"])
	switch doc["error"] {
	case "MasteryInteractionError":
		var lifecycle *InteractionError
		require.ErrorAs(t, err, &lifecycle)
	case "NoPendingInteractionError":
		var pending *NoPendingInteractionError
		require.ErrorAs(t, err, &pending)
	case "StaleInteractionError":
		var stale *StaleInteractionError
		require.ErrorAs(t, err, &stale)
	case "LearningStoreError":
		var transition *replayTransitionError
		require.ErrorAs(t, err, &transition)
	default:
		t.Fatalf("no Go type for %s", doc["error"])
	}
	require.EqualError(t, err, doc["message"].(string))
}

func TestLifecycleGolden(t *testing.T) {
	fixture := goldenObject(t, "lifecycle_cases.json")
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			steps := entry["steps"].([]any)
			deferred := false
			for _, raw := range steps {
				deferred = deferred || replayDeferred(raw.(map[string]any)["step"].(map[string]any))
			}
			if deferred {
				t.Skip("replayed with the judge and the tools")
			}

			store := newReplayStore(t, entry)
			requireJSONEqual(t, "initial", entry["initial"], toComparableDocument(t, store.state()))
			previous := toComparableDocument(t, store.state())

			for index, raw := range steps {
				recorded := raw.(map[string]any)
				step := recorded["step"].(map[string]any)
				expected := recorded["result"].(map[string]any)
				path := fmt.Sprintf("steps[%d] %s", index, step["op"])
				seen := len(store.events)
				result, err := store.run(t, step)
				if expected["error"] != nil {
					requireReplayError(t, expected, err)
				} else {
					require.NoError(t, err)
					requireJSONEqual(t, path+".result", expected, toComparableDocument(t, result))
				}
				requireJSONEqual(t, path+".events", recorded["events"],
					toComparableDocument(t, store.events[seen:]))
				current := toComparableDocument(t, store.state())
				if recorded["state"] == nil {
					// Nothing moved upstream: the path is exactly as before.
					if mismatches := compareValues(path, previous, current); len(mismatches) > 0 {
						t.Fatalf("a step that changed nothing upstream moved the path:\n%s",
							mismatches[0])
					}
				} else {
					requireJSONEqual(t, path+".state", recorded["state"], current)
				}
				previous = current
			}
		})
	}
}
