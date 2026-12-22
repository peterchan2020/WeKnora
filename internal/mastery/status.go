package mastery

/*
The mastery_status payload and its per-turn snapshot form.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/tools.py (MasteryStatusTool,
_working_brief and the fixed instructions it carries) and
deeptutor/capabilities/mastery/snapshot.py (compact_status, status_guide).
The learner profile is not part of this build, so its payload fields, its
compactor and its two guidance texts are not ported either.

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
	"encoding/json"
	"sort"
	"strings"
)

// SessionModeStudy is the only session mode this build mounts: a sitting
// that teaches and examines the path.
const SessionModeStudy = "study"

// Fixed guidance carried by mastery_status results. The per-turn snapshot
// leaves these out and the system prompt states them once instead (see
// StatusGuide), so each lives here only.
const (
	WorkingBriefInstruction = "This is the current working brief, not the full outline. " +
		"Counts describe the whole path; " +
		"only the current/focused objective, pending group, prerequisites and first three due " +
		"reviews are expanded. Call mastery_status for the full map before selecting an omitted " +
		"lesson or editing the outline. " +
		"Current learner requests and fresh corrections override historical summaries."
	GroupReplyInstruction = "Keep committed child replies verbatim. Grade only actual replies; " +
		"unanswered children remain open and earn no score. Continue at the requested " +
		"pace; explain reported gaps, but never infer confusion from an unanswered " +
		"item or invent a missing reply."
	OpenQuestionInstruction = "A question is already open. If the learner has answered it " +
		"anywhere in this conversation — on the card or in an ordinary " +
		"message — call mastery_grade with their answer and this " +
		"question_id. If they asked you something instead, answer that " +
		"first and leave the question open; re-posing it over their " +
		"question is how the same card came back four times while it " +
		"went unanswered. Call mastery_quiz to put it back in front of " +
		"them once they are ready — the engine holds the original and " +
		"re-poses it verbatim, so what you pass is ignored, and that " +
		"call ends the turn."
	EarlierConversationInstruction = "This pending card belongs to an earlier conversation. For fresh practice " +
		"in this conversation, submit a new source-supported mastery_quiz with " +
		"pending_action='retain'; once it validates the old card is archived. " +
		"Use resume only when the learner requests that previous card. " +
		"Previously committed answers must be assessed before archiving. " +
		"Never grade an unanswered question or copy its answer key as a reply."
)

// NoPathMessage is the result of every mastery tool on a turn that has no
// mastery path.
const NoPathMessage = "No mastery path is active on this turn; mastery tools are unavailable."

// StatusUnavailableNotice is what a turn on a mastery path opens with when
// the path's status could not be read: no snapshot, and nothing ruled on the
// learner's card. DeepTutor's loop goes on without its pre-pass when the read
// fails, its tutor falling back to the status tool. Here the absence of the
// block is what says a conversation is on no path — and has the tutor design
// one — so the turn opens on a block that says the status is unknown, and
// names the status tool as the way to know.
const StatusUnavailableNotice = "[Mastery] The path's status could not be read before this turn, so " +
	"no snapshot is given and nothing was ruled on the learner's card. Call mastery_status " +
	"first and go by what it reports: only when it says no path is active is this " +
	"conversation on none. If mastery_status fails too, tell the learner plainly that " +
	"their progress cannot be read right now and to try again shortly; do not design a " +
	"route, and do not quiz, grade or assess."

// NoBuiltPathMessage is the result of a mastery tool on a path that has no
// outline for the tool to act on.
func NoBuiltPathMessage(tool string) string {
	return "This conversation is not on a built mastery path yet, so " + tool +
		" has nothing to act on. Ask the learner to build its outline first."
}

// StatusIdentity names the path the way the learner knows it: the id, its
// display name, the goal in their own words, and the materials it draws on.
type StatusIdentity struct {
	PathID   string
	PathName string
	Goal     string
	// Sources are the path's materials, each with id, kind, label and
	// available.
	Sources []map[string]any
}

// StatusOptions is what one status read needs beyond the path itself.
type StatusOptions struct {
	Now float64
	// SessionID is the conversation asking. A question posed in another one
	// reads as an earlier conversation's card.
	SessionID string
	// WorkingBrief projects the payload to the current objective, its
	// prerequisites and the first due reviews.
	WorkingBrief bool
	// FocusID expands one more objective beside the next one.
	FocusID string
}

// HasObjectives reports whether the path has anything to teach yet.
func HasObjectives(progress *LearningProgress) bool {
	for _, module := range progress.Modules {
		if len(module.KnowledgePoints) > 0 {
			return true
		}
	}
	return false
}

// StatusPayload is the full mastery_status result for a path: the next
// objective, the map, each objective's learning stage and the open question.
// active is the path's active interaction, nil when none is open.
func StatusPayload(progress *LearningProgress, identity StatusIdentity, active *Interaction,
	options StatusOptions,
) map[string]any {
	sources := identity.Sources
	if sources == nil {
		sources = []map[string]any{}
	}
	if !HasObjectives(progress) {
		return map[string]any{
			"status":        "empty",
			"path_revision": progress.Version,
			"path_id":       identity.PathID,
			"path_name":     identity.PathName,
			"goal":          identity.Goal,
			"sources":       sources,
			"message": "This mastery path has no outline yet, so there is nothing to practise. " +
				"Ask the learner to build its outline first.",
		}
	}
	stages := map[string]any{}
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			stages[kp.ID] = LearningStageFor(progress, kp.ID)
		}
	}
	payload := map[string]any{
		"status":          "active",
		"path_revision":   progress.Version,
		"path_id":         identity.PathID,
		"path_name":       identity.PathName,
		"goal":            identity.Goal,
		"sources":         sources,
		"mode":            SessionModeStudy,
		"next":            NextObjective(progress, options.Now, "").ToDict(),
		"map":             MapSummary(progress, options.Now),
		"learning_stages": stages,
	}
	if active != nil {
		payload["pending_interaction"] = pendingInteraction(active, options.SessionID)
	}
	if options.WorkingBrief {
		payload = WorkingBrief(payload, progress, options.Now, options.FocusID)
	}
	return payload
}

func pendingInteraction(active *Interaction, sessionID string) map[string]any {
	pending := map[string]any{
		"question_id": active.InteractionID,
		"status":      string(active.Status),
	}
	switch {
	case len(active.Question.Questions) > 0:
		graded := map[string]bool{}
		for _, row := range asList(active.Result["results"]) {
			if record, ok := row.(map[string]any); ok {
				graded[asString(record["question_id"])] = true
			}
		}
		remaining := []string{}
		for _, question := range active.Question.Questions {
			if !graded[question.QuestionID] {
				remaining = append(remaining, question.QuestionID)
			}
		}
		pending["answers"] = copyStringMap(active.Answers)
		pending["remaining_question_ids"] = remaining
		pending["instruction"] = GroupReplyInstruction
	case active.Status == InteractionAnswered:
		// The answer is learner-authored state, not the hidden answer key.
		// Returning it lets a restart grade rather than ask twice.
		pending["learner_answer"] = active.UserAnswer
	default:
		// The card is not the only way in. A learner often answers the
		// question in the composer; without this the tutor re-posed the same
		// question forever.
		pending["instruction"] = OpenQuestionInstruction
	}
	pending["session_id"] = active.SessionID
	if sessionID != "" && active.SessionID != "" && active.SessionID != sessionID {
		pending["instruction"] = EarlierConversationInstruction
	}
	return pending
}

func copyStringMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

// WorkingBrief projects a status payload onto what this turn works on: the
// next objective (and the focused one), the open question's objectives, their
// prerequisite closure and the first three due reviews. The payload handed in
// is left as it was, and neither is the stored path.
func WorkingBrief(payload map[string]any, progress *LearningProgress, now float64, focusID string) map[string]any {
	payload = copyAnyMap(payload)
	selected := map[string]bool{}
	if next, ok := payload["next"].(map[string]any); ok {
		if id := asString(next["knowledge_point_id"]); id != "" {
			selected[id] = true
		}
		// What a reply is asked to teach with the next objective, and what it
		// goes on to after them.
		for _, item := range asList(next["familiar_run"]) {
			if entry, ok := item.(map[string]any); ok {
				if id := asString(entry["knowledge_point_id"]); id != "" {
					selected[id] = true
				}
			}
		}
		if after, ok := next["after_run"].(map[string]any); ok {
			if id := asString(after["knowledge_point_id"]); id != "" {
				selected[id] = true
			}
		}
	}
	if focusID != "" {
		selected[focusID] = true
	}
	reviews := DueReviews(progress, now)
	dueIDs := []string{}
	for index, task := range reviews {
		if index >= 3 {
			break
		}
		selected[task.KnowledgePointID] = true
		dueIDs = append(dueIDs, task.KnowledgePointID)
	}
	if pending := progress.PendingQuestion; pending != nil {
		selected[pending.KnowledgePointID] = true
		for _, question := range pending.Questions {
			selected[question.KnowledgePointID] = true
		}
	}
	points := map[string]*KnowledgePoint{}
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			points[kp.ID] = kp
		}
	}
	// Preserve the prerequisite closure, even across module boundaries.
	todo := sortedKeys(selected)
	for len(todo) > 0 {
		last := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if point := points[last]; point != nil {
			for _, prerequisite := range point.PrerequisiteIDs {
				if !selected[prerequisite] {
					selected[prerequisite] = true
					todo = append(todo, prerequisite)
				}
			}
		}
	}
	if overview, ok := payload["map"].(map[string]any); ok && isList(overview["modules"]) {
		compact := copyAnyMap(overview)
		modules := []any{}
		for _, item := range asList(overview["modules"]) {
			module, ok := item.(map[string]any)
			if !ok {
				continue
			}
			kept := []any{}
			for _, entry := range asList(module["knowledge_points"]) {
				if kp, ok := entry.(map[string]any); ok && selected[asString(kp["id"])] {
					kept = append(kept, kp)
				}
			}
			if len(kept) == 0 {
				continue
			}
			trimmed := copyAnyMap(module)
			trimmed["knowledge_points"] = kept
			modules = append(modules, trimmed)
		}
		compact["modules"] = modules
		payload["map"] = compact
	}
	for _, key := range []string{"learning_stages", "visual_requirements"} {
		table, ok := payload[key].(map[string]any)
		if !ok {
			continue
		}
		kept := map[string]any{}
		for kp, value := range table {
			if selected[kp] {
				kept[kp] = value
			}
		}
		payload[key] = kept
	}
	payload["due_review_ids"] = dueIDs
	payload["state_scope"] = "working_brief"
	payload["inspection_instruction"] = WorkingBriefInstruction
	return payload
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func copyAnyMap(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

// listOf reads a value as the list it would be in decoded JSON; nil when it
// is none.
func asList(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	case []map[string]any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = item
		}
		return out
	case []string:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = item
		}
		return out
	}
	return nil
}

func isList(value any) bool {
	switch value.(type) {
	case []any, []map[string]any, []string:
		return true
	}
	return false
}

func asString(value any) string {
	text, _ := value.(string)
	return text
}

// pointDefaults are the knowledge-point fields the snapshot leaves out while
// they hold their default.
var pointDefaults = map[string]any{
	"prerequisite_ids": []any{},
	"topic_source_ids": []any{},
	"status":           "new",
	"mastery":          float64(0),
	"mastery_source":   "",
	"override_note":    "",
	"deferred":         false,
}

// CompactStatus drops fixed guidance and default values from a
// mastery_status payload: a full status read repeats guidance that never
// changes and spells out every default value of every knowledge point, and
// whatever a snapshot carries is paid for once per turn and then kept. The
// fixed guidance is stated once in the system prompt (see StatusGuide), and
// empty or default values are simply omitted, which the same guide explains.
func CompactStatus(payload map[string]any) map[string]any {
	result := copyAnyMap(payload)
	if result["inspection_instruction"] == WorkingBriefInstruction {
		delete(result, "inspection_instruction")
	}
	if next, ok := result["next"].(map[string]any); ok {
		result["next"] = compactNextStep(next)
	}
	for _, field := range []string{"map", "learning_stages", "visual_requirements"} {
		if value, ok := result[field]; ok {
			result[field] = CompactField(field, value)
		}
	}
	if pending, ok := result["pending_interaction"].(map[string]any); ok {
		result["pending_interaction"] = compactPending(pending)
	}
	for _, key := range []string{"goal", "sources", "due_review_ids", "learning_stages", "visual_requirements"} {
		if value, ok := result[key]; ok && pyEmpty(value) {
			delete(result, key)
		}
	}
	return result
}

// CompactField is the snapshot form of one top-level mastery_status field; a
// field it does not know is returned as it is.
func CompactField(field string, value any) any {
	switch field {
	case "map":
		return compactMap(value)
	case "learning_stages":
		return compactStages(value)
	case "visual_requirements":
		return compactVisuals(value)
	}
	return value
}

// pyEmpty reports whether value is None, "", [] or {} — the snapshot's notion
// of empty. A false flag or a zero is not empty.
func pyEmpty(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case []map[string]any:
		return len(typed) == 0
	case []string:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	case map[string]string:
		return len(typed) == 0
	}
	return false
}

// pyEqual compares two in-process values the way Python's == compares the
// JSON types they stand for: numbers by value, containers element by element,
// and an empty list never equal to an empty dict.
func pyEqual(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	if isList(left) || isList(right) {
		if !isList(left) || !isList(right) {
			return false
		}
		l, r := asList(left), asList(right)
		if len(l) != len(r) {
			return false
		}
		for i := range l {
			if !pyEqual(l[i], r[i]) {
				return false
			}
		}
		return true
	}
	if pyNumber(left) != nil || pyNumber(right) != nil {
		l, r := pyNumber(left), pyNumber(right)
		if l == nil || r == nil {
			return false
		}
		return *l == *r
	}
	switch l := left.(type) {
	case string:
		r, ok := right.(string)
		return ok && l == r
	case bool:
		r, ok := right.(bool)
		return ok && l == r
	case map[string]any:
		r, ok := right.(map[string]any)
		if !ok || len(l) != len(r) {
			return false
		}
		for key, value := range l {
			other, ok := r[key]
			if !ok || !pyEqual(value, other) {
				return false
			}
		}
		return true
	}
	return false
}

func pyNumber(value any) *float64 {
	var number float64
	switch typed := value.(type) {
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case int64:
		number = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return nil
		}
		number = parsed
	default:
		return nil
	}
	return &number
}

func compactPoint(point any) any {
	record, ok := point.(map[string]any)
	if !ok {
		return point
	}
	out := make(map[string]any, len(record))
	for key, value := range record {
		if fallback, isDefault := pointDefaults[key]; isDefault && pyEqual(value, fallback) {
			continue
		}
		out[key] = value
	}
	return out
}

func compactMap(overview any) any {
	record, ok := overview.(map[string]any)
	if !ok || !isList(record["modules"]) {
		return overview
	}
	modules := []any{}
	for _, item := range asList(record["modules"]) {
		module, ok := item.(map[string]any)
		if !ok || !isList(module["knowledge_points"]) {
			modules = append(modules, item)
			continue
		}
		points := []any{}
		for _, point := range asList(module["knowledge_points"]) {
			points = append(points, compactPoint(point))
		}
		trimmed := copyAnyMap(module)
		trimmed["knowledge_points"] = points
		modules = append(modules, trimmed)
	}
	out := copyAnyMap(record)
	out["modules"] = modules
	return out
}

func compactNextStep(step map[string]any) map[string]any {
	out := copyAnyMap(step)
	if question, ok := out["pending_question"].(map[string]any); ok {
		if prompt, ok := out["pending_prompt"]; ok && pyEqual(prompt, question["prompt"]) {
			delete(out, "pending_prompt")
		}
	}
	for _, key := range []string{"pending_prompt", "pending_question", "session_id"} {
		if value, ok := out[key]; ok && pyEmpty(value) {
			delete(out, key)
		}
	}
	return out
}

func compactStages(stages any) any {
	table, ok := stages.(map[string]any)
	if !ok {
		return stages
	}
	out := map[string]any{}
	for key, value := range table {
		if text, isText := value.(string); !isText || text != "not_yet_covered" {
			out[key] = value
		}
	}
	return out
}

func compactVisuals(requirements any) any {
	table, ok := requirements.(map[string]any)
	if !ok {
		return requirements
	}
	out := map[string]any{}
	for key, value := range table {
		if record, isRecord := value.(map[string]any); isRecord {
			allEmpty := true
			for _, item := range record {
				if !pyEmpty(item) {
					allEmpty = false
					break
				}
			}
			if allEmpty {
				continue
			}
		}
		out[key] = value
	}
	return out
}

func compactPending(interaction map[string]any) map[string]any {
	out := copyAnyMap(interaction)
	delete(out, "session_id")
	if out["instruction"] == GroupReplyInstruction || out["instruction"] == OpenQuestionInstruction {
		delete(out, "instruction")
	}
	return out
}

// StateReferenceNotice says how a shared state value in a tool result is read.
// Ported from DeepTutor's STATE_REFERENCE_NOTICE
// (deeptutor/capabilities/mastery/history.py), without its snapshot locators:
// a snapshot is kept whole with the turn that read it. The engine that shares
// the state states it once in the system prompt of a run that does
// (AgentEngine.buildSystemPrompt).
const StateReferenceNotice = "\n\n[Historical mastery state sharing]\n" +
	`A {"$mastery_same_value": {"tool_call_id": "...", "pointer": "/..."}} ` +
	"inside a tool result means EXACTLY the same JSON value at that " +
	"pointer in the named tool result's full payload. " +
	"The referenced value is included in this request, not external memory. " +
	"Only repeated state is shared; unique past state and learner " +
	"exchanges are retained. Historical status is not current progress."

// StatusGuide fills the guide template with the fixed guidance the snapshot
// leaves out.
func StatusGuide(template string) string {
	return strings.NewReplacer(
		"{working_brief}", WorkingBriefInstruction,
		"{open_question}", OpenQuestionInstruction,
		"{group_reply}", GroupReplyInstruction,
	).Replace(template)
}
