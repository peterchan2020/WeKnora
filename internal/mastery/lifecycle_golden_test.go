package mastery

// Replay of the question lifecycle against the fixtures the upstream engine
// produced: register, await, answer, grade, abandon and defer, over an
// in-memory store that keeps the upstream store's rules.

import (
	"context"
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

// replayStore is an in-memory path store shaped like the upstream one: one
// revision per change, interaction rows that refuse an impossible transition,
// the explanations clarification requests wait for, and an event log. A unit
// of work that fails leaves nothing behind.
type replayStore struct {
	progress     *LearningProgress
	interactions []*Interaction
	pending      []*PendingClarification
	events       []replayEvent
	now          float64
	// ids is where the question ids a tool draws stand: the fixture says
	// where each script's start.
	ids int

	savedProgress     *LearningProgress
	savedInteractions []*Interaction
	savedPending      []*PendingClarification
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
func (s *replayStore) mutate(work func(tx InteractionTx) error) error {
	s.savedProgress = replayCopy(s.progress)
	s.savedInteractions = make([]*Interaction, 0, len(s.interactions))
	for _, row := range s.interactions {
		s.savedInteractions = append(s.savedInteractions, replayCopy(row))
	}
	s.savedEventCount = len(s.events)
	s.savedPending = append([]*PendingClarification(nil), s.pending...)
	tx := &replayTx{store: s}
	if err := work(tx); err != nil {
		s.progress, s.interactions = s.savedProgress, s.savedInteractions
		s.pending, s.events = s.savedPending, s.events[:s.savedEventCount]
		return err
	}
	if tx.changed {
		s.progress.Version++
		s.progress.UpdatedAt = s.now
		for _, event := range tx.pending {
			event.Revision = s.progress.Version
			s.events = append(s.events, event)
		}
	} else {
		// A clarification kept alone moves nothing: its event carries the
		// revision the path already has.
		s.events = append(s.events, tx.pending...)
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
	// What the upstream store reads back from its event log, for every
	// objective and session a clarification was ever requested in.
	pending := map[string]any{}
	seen := map[string]bool{}
	for _, record := range s.pending {
		key := record.KnowledgePointID + "@" + record.SessionID
		if seen[key] {
			continue
		}
		seen[key] = true
		pending[key] = map[string]any{
			"explanation": pendingExplanation(s.pending, s.now, record.KnowledgePointID, record.SessionID, ""),
			"base": pendingExplanation(s.pending, s.now, record.KnowledgePointID, record.SessionID,
				s.latestClarification(record.KnowledgePointID, record.SessionID).TurnID),
		}
	}
	return map[string]any{
		"progress":             path,
		"interactions":         recent,
		"pending_explanations": pending,
	}
}

// latestClarification is the last explanation recorded for the objective in
// the session.
func (s *replayStore) latestClarification(knowledgePointID, sessionID string) *PendingClarification {
	var latest *PendingClarification
	for _, record := range s.pending {
		if record.KnowledgePointID == knowledgePointID && record.SessionID == sessionID {
			latest = record
		}
	}
	return latest
}

func (t *replayTx) Progress() *LearningProgress { return t.store.progress }

func (t *replayTx) Now() float64 { return t.store.now }

func (t *replayTx) Touch() { t.changed = true }

func (t *replayTx) Emit(eventType string, payload map[string]any, sessionID, turnID string) {
	EmitEvent(t, eventType, payload, sessionID, turnID)
	t.pending = append(t.pending, replayEvent{
		Type: eventType, Payload: payload, SessionID: sessionID, TurnID: turnID,
	})
}

func (t *replayTx) PendingExplanations() []*PendingClarification {
	return t.store.pending
}

// SetPendingExplanations replaces the explanations, and logs the upstream
// store's event for each one newly kept.
func (t *replayTx) SetPendingExplanations(records []*PendingClarification) {
	for _, record := range records {
		known := false
		for _, before := range t.store.pending {
			known = known || before == record
		}
		if !known {
			t.pending = append(t.pending, replayEvent{
				Revision: t.store.progress.Version, Type: "qualitative.clarification_requested",
				Payload: map[string]any{
					"knowledge_point_id": record.KnowledgePointID,
					"explanation":        record.Explanation,
					"base":               record.Base,
				},
				SessionID: record.SessionID, TurnID: record.TurnID,
			})
		}
	}
	t.store.pending = records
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
			return &TransitionError{From: row.Status, To: interaction.Status}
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
	if op == "grade" {
		// Judging runs outside any unit of work, so the pipeline opens its
		// own through the store.
		interaction, replayed, err := GradeInteractionSemantic(context.Background(),
			replaySemanticStore{s}, replayGradeParams(t, step), replayJudge(t, step))
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"replayed": replayed, "status": string(interaction.Status), "result": interaction.Result,
		}, nil
	}

	if op == "given" {
		// The premise a repair script opens with. It ran as recorded, and the
		// lifecycle fixture holds these steps' own results.
		for _, raw := range step["steps"].([]any) {
			if _, err := s.run(t, raw.(map[string]any)); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	if op == "tool" {
		// Through the tool itself, as the tutor calls it.
		outcome, err := s.runTool(t, step)
		if err != nil {
			return nil, err
		}
		result := map[string]any{"success": outcome.Success, "metadata": outcome.Metadata}
		if !outcome.Success {
			result["content"] = outcome.Content
		}
		return result, nil
	}

	var result map[string]any
	err := s.mutate(func(tx InteractionTx) error {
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

// replaySemanticStore is the replay store as the semantic pipelines see it.
type replaySemanticStore struct{ store *replayStore }

func (s replaySemanticStore) Mutate(fn func(tx InteractionTx) error) error {
	return s.store.mutate(fn)
}

// replayJudge is the judge a fixture step scripts: a verdict per row for the
// item it names, or the failure it names.
func replayJudge(t *testing.T, step map[string]any) Judge {
	t.Helper()
	return func(_ context.Context, items []JudgeItem) (map[string]*Verdict, error) {
		if message, ok := step["judge_error"].(string); ok {
			return nil, &AssessmentUnavailableError{Reason: message}
		}
		verdicts := map[string]*Verdict{}
		rows, _ := step["judge"].([]any)
		for _, raw := range rows {
			row := raw.(map[string]any)
			questionID := row["question_id"].(string)
			// The row is the verdict it names, minus the name.
			fields := map[string]any{}
			for key, value := range row {
				if key != "question_id" {
					fields[key] = value
				}
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				return nil, err
			}
			verdict := &Verdict{}
			if err := verdict.UnmarshalJSON(encoded); err != nil {
				return nil, err
			}
			for _, item := range items {
				if item["question_id"] == questionID {
					verdicts[questionID] = verdict
				}
			}
		}
		return verdicts, nil
	}
}

// assessTool is the one tool that takes the turn's explanation to the judge.
const assessTool = "mastery_assess"

// runTool replays a tool call through the tool itself. What a tool scripts
// besides its arguments is its randomness: the ids new questions take, from
// where the fixture says they start, and the shuffle's draws, in order.
func (s *replayStore) runTool(t *testing.T, step map[string]any) (*ToolOutcome, error) {
	t.Helper()
	tool := step["tool"].(string)
	args := ToolArgs{}
	for key, value := range step["kwargs"].(map[string]any) {
		args[key] = value
	}
	draws, _ := step["rng"].([]any)
	source := ToolSource{
		NewQuestionID: func() string {
			s.ids++
			return fmt.Sprintf("%032x", s.ids)
		},
		Randbelow: func(n int) int {
			if len(draws) == 0 {
				t.Fatalf("%s: the shuffle drew with no scripted draw left", tool)
			}
			draw := int(draws[0].(float64))
			draws = draws[1:]
			if draw < 0 || draw >= n {
				t.Fatalf("%s: scripted draw %d is out of range for %d", tool, draw, n)
			}
			return draw
		},
	}
	store := replaySemanticStore{s}
	ctx := context.Background()
	identity := StatusIdentity{PathID: s.progress.BookID, PathName: "Demo path"}
	switch tool {
	case "mastery_status":
		return StatusTool(store, identity, StatusOptions{
			Now: s.now, SessionID: replayString(args, "_session_id"),
		})
	case "mastery_quiz":
		return QuizTool(store, args, source)
	case "mastery_grade":
		return GradeTool(ctx, store, args, replayJudge(t, step))
	case assessTool:
		return AssessTool(ctx, store, args, replayJudge(t, step))
	case "mastery_skip_question":
		return SkipTool(store)
	case "mastery_defer_objective":
		return DeferTool(store, args)
	case "mastery_repair_question":
		return RepairTool(ctx, store, args, replayJudge(t, step), source)
	}
	t.Fatalf("lifecycle tool %q is not replayed here", tool)
	return nil, nil
}

// requireToolOutcome checks a tool step against what upstream recorded of the
// same call: whether it succeeded, and — for a success — every payload it
// handed back, under its key. A failure's text is recorded only where what it
// tells the tutor matters, as a repair's refusals do.
func requireToolOutcome(t *testing.T, path string, recorded, result map[string]any) {
	t.Helper()
	reported := recorded["result"].(map[string]any)
	require.Equal(t, reported["success"] == true, result["success"] == true, path+" success")
	if text, recordedText := reported["content"].(string); recordedText {
		require.Equal(t, text, result["content"], path+" refusal")
	}
	metadata, _ := reported["metadata"].(map[string]any)
	got, _ := result["metadata"].(map[string]any)
	if quiz, ok := got["mastery_quiz"].(map[string]any); ok && quiz["status"] == "already_pending" {
		if _, sent := got[QuestionCardKey]; !sent {
			// This build sends no second card for a question the learner
			// already has on their card in this conversation; upstream
			// re-presents it.
			metadata = withoutKeys(metadata, QuestionCardKey)
		}
	}
	require.Len(t, got, len(metadata), path+" payloads")
	for key, value := range metadata {
		actual := toComparableDocument(t, got[key])
		switch key {
		case "mastery_status":
			// No learner profile and no visual tasks in this build.
			value = withoutProfile(value)
		case "mastery_repair_question":
			value, actual = repairAsCompared(t, value, actual)
		}
		requireJSONEqual(t, path+"."+key, value, actual)
	}
}

// withoutKeys is a document without the named keys.
func withoutKeys(document map[string]any, dropped ...string) map[string]any {
	kept := map[string]any{}
	for key, value := range document {
		skip := false
		for _, name := range dropped {
			if key == name {
				skip = true
				break
			}
		}
		if !skip {
			kept[key] = value
		}
	}
	return kept
}

// repairAsCompared reads a repair's reported payload as the two builds agree
// on it. This build sends the corrected explanation with the repair, and
// whether a stored reply was re-graded; the feedback of a re-grade is read
// off the corrected standard, which upstream leaves as the old key's; and a
// question nobody answered is reported with no verdict at all, where upstream
// reports the reason as the feedback of an incorrect answer.
func repairAsCompared(t *testing.T, expected, actual any) (any, any) {
	t.Helper()
	recorded, isRecorded := expected.(map[string]any)
	repair, isActual := actual.(map[string]any)
	if !isRecorded || !isActual {
		return expected, actual
	}
	recorded = withoutKeys(recorded, "explanation", "feedback")
	actual = withoutKeys(repair, "explanation", "regraded", "feedback")
	if repair["action"] != "correct" {
		return recorded, actual
	}
	if regraded, _ := repair["regraded"].(bool); !regraded {
		require.Contains(t, repair["instruction"], "still open",
			"a question nobody answered is still open")
		recorded = withoutKeys(recorded, "result", "instruction")
		actual = withoutKeys(repair, "explanation", "regraded", "feedback", "result", "instruction")
	}
	return recorded, actual
}

// isCorrectionStep reports a step that corrects a question's answer key.
func isCorrectionStep(step map[string]any) bool {
	kwargs, ok := step["kwargs"].(map[string]any)
	return ok && step["tool"] == "mastery_repair_question" && kwargs["action"] == "correct"
}

// keyDecided are the fields of a verdict the answer key decides, which a
// re-grade settles again.
var keyDecided = []string{"result", "is_correct", "feedback", "missing", "reference_answer",
	"confidence", "final", "needs_clarification"}

// correctionStateAsCompared reads the state a correction leaves as the two
// builds agree on it. What the key decides — the verdict, its feedback, the
// gap it found, the reference answer, and the standard on the card — is
// settled again by the re-grade, and is this build's own; a question nobody
// answered is left with no verdict at all.
func correctionStateAsCompared(state any) any {
	document, ok := state.(map[string]any)
	if !ok {
		return state
	}
	compared := map[string]any{}
	for key, value := range document {
		compared[key] = value
	}
	if progress, ok := document["progress"].(map[string]any); ok {
		if pending, ok := progress["pending_question"].(map[string]any); ok {
			kept := map[string]any{}
			for key, value := range progress {
				kept[key] = value
			}
			kept["pending_question"] = withoutKeys(pending, "explanation")
			compared["progress"] = kept
		}
	}
	rows, ok := document["interactions"].([]any)
	if !ok {
		return compared
	}
	keptRows := make([]any, 0, len(rows))
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			keptRows = append(keptRows, raw)
			continue
		}
		kept := map[string]any{}
		for key, value := range row {
			kept[key] = value
		}
		if result, ok := row["result"].(map[string]any); ok {
			kept["result"] = withoutKeys(result, keyDecided...)
		}
		if question, ok := row["question"].(map[string]any); ok {
			kept["question"] = withoutKeys(question, "explanation")
		}
		keptRows = append(keptRows, kept)
	}
	compared["interactions"] = keptRows
	return compared
}

// correctionEventsAsCompared reads the events a correction emits as the two
// builds agree on them: the verdict before the correction is the one this
// build's own last re-grade left, where upstream's is its own.
func correctionEventsAsCompared(events any) any {
	rows, ok := events.([]any)
	if !ok {
		return events
	}
	kept := make([]any, 0, len(rows))
	for _, raw := range rows {
		event, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		payload, ok := event["payload"].(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		previous, ok := payload["previous_result"].(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		clone, keptPayload := map[string]any{}, map[string]any{}
		for key, value := range event {
			clone[key] = value
		}
		for key, value := range payload {
			keptPayload[key] = value
		}
		keptPayload["previous_result"] = withoutKeys(previous, keyDecided...)
		clone["payload"] = keptPayload
		kept = append(kept, clone)
	}
	return kept
}

// withoutProfile drops the status fields this build does not carry.
func withoutProfile(value any) any {
	status, ok := value.(map[string]any)
	if !ok {
		return value
	}
	kept := map[string]any{}
	for key, field := range status {
		switch key {
		case "learner_profile", "intake_needed", "intake_instruction", "visual_requirements":
		default:
			kept[key] = field
		}
	}
	return kept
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
		var transition *TransitionError
		require.ErrorAs(t, err, &transition)
	default:
		t.Fatalf("no Go type for %s", doc["error"])
	}
	require.EqualError(t, err, doc["message"].(string))
}

func TestLifecycleGolden(t *testing.T) {
	replayLifecycleFixture(t, goldenObject(t, "lifecycle_cases.json"))
}

func TestRepairGolden(t *testing.T) {
	replayLifecycleFixture(t, goldenObject(t, "repair_cases.json"))
}

// replayLifecycleFixture runs every script of a lifecycle fixture through the
// port, step by recorded step: the outcome, the events, and the state each one
// left behind.
func replayLifecycleFixture(t *testing.T, fixture map[string]any) {
	t.Helper()
	// The fixtures record upstream's paths, which bind no strategy and are
	// scheduled by upstream's own default. A path of this build's own that
	// binds none is scheduled by Ebbinghaus's curve instead
	// (TestEbbinghausCurveIsTheScheduleOfAPathWithNoStrategy), so the replay
	// finds the scheduler upstream does for as long as it runs.
	schedulerFor = func(*LearningProgress) *SpacedRepetitionScheduler { return NewScheduler() }
	t.Cleanup(func() { schedulerFor = SchedulerForProgress })
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			steps := entry["steps"].([]any)

			store := newReplayStore(t, entry)
			if start, ok := entry["uuid_start"].(float64); ok {
				// The first id a tool draws is the start itself.
				store.ids = int(start) - 1
			}
			requireJSONEqual(t, "initial", entry["initial"], toComparableDocument(t, store.state()))
			previous := toComparableDocument(t, store.state())

			for index, raw := range steps {
				recorded := raw.(map[string]any)
				step := recorded["step"].(map[string]any)
				// A premise step records no outcome of its own.
				var expected map[string]any
				if recorded["result"] != nil {
					expected = recorded["result"].(map[string]any)
				}
				path := fmt.Sprintf("steps[%d] %s", index, step["op"])
				if tool, ok := step["tool"].(string); ok {
					path += " " + tool
				}
				seen := len(store.events)
				result, err := store.run(t, step)
				switch {
				case step["op"] == "given":
					// Ran, and trusted to the lifecycle fixture.
					require.NoError(t, err)
				case step["op"] == "tool":
					// A tool's refusals are its result; only a store failure
					// is an error here.
					require.NoError(t, err)
					requireToolOutcome(t, path, recorded, result)
				case expected["error"] != nil:
					requireReplayError(t, expected, err)
				default:
					require.NoError(t, err)
					requireJSONEqual(t, path+".result", expected, toComparableDocument(t, result))
				}
				if step["op"] != "given" {
					expectedEvents, actualEvents := recorded["events"], toComparableDocument(t, store.events[seen:])
					if isCorrectionStep(step) {
						expectedEvents = correctionEventsAsCompared(expectedEvents)
						actualEvents = correctionEventsAsCompared(actualEvents)
					}
					requireJSONEqual(t, path+".events", expectedEvents, actualEvents)
				}
				current := toComparableDocument(t, store.state())
				switch {
				case step["op"] == "given":
				case recorded["state"] == nil:
					// Nothing moved upstream: the path is exactly as before.
					if mismatches := compareValues(path, previous, current); len(mismatches) > 0 {
						t.Fatalf("a step that changed nothing upstream moved the path:\n%s",
							mismatches[0])
					}
				default:
					expectedState, actualState := recorded["state"], current
					if isCorrectionStep(step) {
						expectedState = correctionStateAsCompared(expectedState)
						actualState = correctionStateAsCompared(actualState)
					}
					requireJSONEqual(t, path+".state", expectedState, actualState)
				}
				previous = current
			}
		})
	}
}
