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
	"github.com/Tencent/WeKnora/internal/types"
)

// The tutor's tools on a mastery path. mastery_design_path puts a route on
// the learner's card and mastery_quiz poses a question; both end the turn. The
// others act on what the path holds.
const (
	ToolMasteryDesignPath     = "mastery_design_path"
	ToolMasteryConfirmPath    = "mastery_confirm_path"
	ToolMasteryStatus         = "mastery_status"
	ToolMasteryQuiz           = "mastery_quiz"
	ToolMasteryGrade          = "mastery_grade"
	ToolMasteryAssess         = "mastery_assess"
	ToolMasterySkipQuestion   = "mastery_skip_question"
	ToolMasteryDeferObjective = "mastery_defer_objective"
	ToolMasteryRepairQuestion = "mastery_repair_question"
	// ToolGroupMastery is the agent editor's section for the tutor's tools.
	ToolGroupMastery = "mastery"
)

// masteryTools lists the tutor's tools in the order they are offered.
var masteryTools = []string{
	ToolMasteryDesignPath, ToolMasteryConfirmPath,
	ToolMasteryStatus, ToolMasteryQuiz, ToolMasteryGrade, ToolMasteryAssess,
	ToolMasterySkipQuestion, ToolMasteryDeferObjective, ToolMasteryRepairQuestion,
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
	case ToolMasteryDesignPath:
		return mastery.DisplayTypeMasteryRoute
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

// NextStepOf is the route's next step as a mastery tool's result reports it:
// the action it asks for, the objective it names, and the gate that objective
// has to clear, from the "next" of the payload the tool carries under its own
// name — the grade, the assessment and the status all end on what the route
// wants done next. "", "", "" from a result that says nothing of it: a failed
// call, or a tool that rules on nothing.
func NextStepOf(toolName string, result *types.ToolResult) (string, string, string) {
	if result == nil || !result.Success {
		return "", "", ""
	}
	payload, _ := result.Data[toolName].(map[string]any)
	next, _ := payload["next"].(map[string]any)
	action, _ := next["action"].(string)
	objective, _ := next["knowledge_point_id"].(string)
	gate, _ := next["gate"].(string)
	return action, objective, gate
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

// IsMasteryAssessTool reports whether the call assesses an explanation, the
// one whose outcome the turn keeps: its notices ride on the turn's answer.
func IsMasteryAssessTool(name string) bool {
	return strings.EqualFold(name, ToolMasteryAssess)
}

// TeachFirstKey is where a mastery_quiz call's refusal waits in its result:
// the engine held the question back because the objective had to be taught
// first, and nothing the reply said teaches it.
const TeachFirstKey = "mastery_teach_first"

// IsTeachFirstRefusal reports whether a mastery_quiz call's result is the
// engine holding its question back for teaching. Such a call posed nothing
// and selected nothing: the tutor is free to end its turn with the explanation
// alone, rather than owing the card a question.
func IsTeachFirstRefusal(result *types.ToolResult) bool {
	if result == nil || result.Success {
		return false
	}
	_, held := result.Data[TeachFirstKey]
	return held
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
// user — a page button, a designed mastery route or a posed mastery question.
// Its result tells the model nothing that continues the turn, so text written
// before it in the same reply is the answer rather than a preamble to further
// work: posing a question ends the turn instead of suspending it, and a failed
// registration lets the next round revise the call.
func IsTerminalCardTool(name string) bool {
	return IsPageButtonTool(name) || IsMasteryCardTool(name)
}

// IsMasteryCardTool reports whether a call puts a mastery card in front of the
// learner: a designed route or a posed question. The turn ends on that card
// however the reply was shaped — the learner's answer to a question is the
// next message, so nothing the tutor goes on to say belongs to this turn.
func IsMasteryCardTool(name string) bool {
	return IsMasteryQuizTool(name) || strings.EqualFold(name, ToolMasteryDesignPath)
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
