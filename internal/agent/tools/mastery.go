package tools

/*
Mastery quiz tool constants shared by the engine, the stream pipeline, and
the persistence sanitizers. The tool itself is registered with the rest of
the mastery tool set; the terminal-card rule and the answer-key redaction
here are the contracts every other layer relies on.

The answer key must stay server-side: a posed question's expected answer,
its explanation, the visual contract that carries both, and grouped leaves
with their own keys are withheld from everything the learner can see —
matching DeepTutor's sensitive-parameter marking on mastery_quiz
(HKUDS/DeepTutor a3bbcc70b, Apache-2.0).
*/

import (
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/mastery"
)

// The tutor's tools on a mastery path. mastery_quiz poses a question and
// ends the turn; the others act on what the path holds.
const (
	ToolMasteryStatus         = "mastery_status"
	ToolMasteryQuiz           = "mastery_quiz"
	ToolMasteryGrade          = "mastery_grade"
	ToolMasteryAssess         = "mastery_assess"
	ToolMasterySkipQuestion   = "mastery_skip_question"
	ToolMasteryDeferObjective = "mastery_defer_objective"
	// ToolGroupMastery is the agent editor's section for the tutor's tools.
	ToolGroupMastery = "mastery"
)

// masteryTools lists the tutor's tools in the order they are offered.
var masteryTools = []string{
	ToolMasteryStatus, ToolMasteryQuiz, ToolMasteryGrade, ToolMasteryAssess,
	ToolMasterySkipQuestion, ToolMasteryDeferObjective,
}

// IsMasteryTool reports whether name is one of the tutor's tools.
func IsMasteryTool(name string) bool {
	return slices.Contains(masteryTools, name)
}

// MasteryDisplayType is the card a mastery tool's result draws, "" for the
// tools that draw none. It rides in the result's data as display_type, the
// way every other tool names its card.
func MasteryDisplayType(toolName string) string {
	switch toolName {
	case ToolMasteryQuiz:
		return mastery.DisplayTypeMasteryQuestion
	case ToolMasteryGrade:
		return mastery.DisplayTypeMasteryGrade
	case ToolMasteryStatus:
		return mastery.DisplayTypeMasteryStatus
	}
	return ""
}

// MasteryToolData is what a mastery tool's result carries besides its text:
// the engine's payloads and, for the tools that draw a card, the display type
// the client renders it by. The engine's own rulings on the learner's card
// are published through the same function, so a card reads one shape whether
// the tutor's call or the turn's opening produced it.
func MasteryToolData(toolName string, metadata map[string]any) map[string]any {
	data := make(map[string]any, len(metadata)+1)
	for key, value := range metadata {
		data[key] = value
	}
	if display := MasteryDisplayType(toolName); display != "" {
		data["display_type"] = display
	}
	return data
}

// rawCallArgsKey is where the engine keeps a provider's arguments that could
// not be parsed (cut off mid-emission, malformed JSON): the raw text itself,
// since nothing in it can be trusted to be well-formed.
const rawCallArgsKey = "_raw"

// IsMasteryQuizTool reports whether the call registers a mastery question.
// The comparison ignores case: a differently spelled name only earns the
// model an unknown-tool failure, and a failed call's arguments are streamed
// and stored like any other's, so the redaction has to recognise it too.
func IsMasteryQuizTool(name string) bool {
	return strings.EqualFold(name, ToolMasteryQuiz)
}

// masteryVisibleCallArgs lists what a learner sees of a mastery_quiz call: the
// fields the answer card renders. It is an allowlist on purpose. Upstream
// marks expected_answer, explanation, visual and the group leaves as
// sensitive because they hold the answer key; had this been a list of those
// four, a parameter added to the tool later would reach the learner on its
// own. Now anything unlisted stays server-side until someone decides the
// learner may see it. `options` is visible: the learner must see every
// choice on the card, so the key adds nothing the card does not already show.
var masteryVisibleCallArgs = map[string]bool{
	"knowledge_point_id": true,
	"question":           true,
	"question_type":      true,
	"options":            true,
	"difficulty":         true,
}

// IsTerminalCardTool reports whether a tool only puts a card in front of the
// user — a page button or a posed mastery question. Its result tells the
// model nothing that continues the turn, so text written before it in the
// same reply is the answer rather than a preamble to further work: posing a
// question ends the turn instead of suspending it, and a failed registration
// lets the next round revise the call.
func IsTerminalCardTool(name string) bool {
	return IsPageButtonTool(name) || IsMasteryQuizTool(name)
}

// SanitizeToolCallArgsForClient returns tool-call arguments as a client may
// see them: sandbox write bodies and the mastery answer key removed. Every
// site that publishes call arguments applies it, so no subscriber has to
// remember to re-sanitize what arrives on the event bus.
func SanitizeToolCallArgsForClient(toolName string, args map[string]any) map[string]any {
	return SanitizeMasteryCallArgs(toolName, SanitizeSandboxFileCallArgs(toolName, args))
}

// SanitizeMasteryCallArgs reduces mastery_quiz call arguments to what the
// learner may see. Applied wherever call arguments leave the server: the live
// event stream, the persisted steps, and any downstream rebuild. Other tools'
// arguments pass through unchanged; a mastery call keeps only its
// learner-visible fields (see masteryVisibleCallArgs) and drops the rest.
func SanitizeMasteryCallArgs(toolName string, args map[string]any) map[string]any {
	if !IsMasteryQuizTool(toolName) || args == nil {
		return args
	}
	out := make(map[string]any, len(args))
	for key, value := range args {
		if key == rawCallArgsKey {
			// A broken payload may hold the key under any spelling or none,
			// so it cannot be redacted selectively: the learner never sees it.
			// The model still gets its own error to retry from.
			out["_raw_redacted"] = true
			continue
		}
		if masteryVisibleCallArgs[key] {
			out[key] = value
		}
	}
	return out
}
