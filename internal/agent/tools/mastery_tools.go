package tools

/*
The tutor's tools on a mastery path as the agent registry runs them. Each one
resolves the path from the chat session itself — no argument of the model's can
point it at another — hands the engine the turn's own facts (the session, the
turn and the learner's message) and returns what the engine reported.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/tools.py — MasteryStatusTool,
MasteryQuizTool, MasteryGradeTool, MasteryAssessTool,
MasterySkipQuestionTool, MasteryDeferObjectiveTool, MasteryRepairQuestionTool:
their names, descriptions
and parameters, _no_path_result, and the arguments MasteryLoopCapability's
augment_kwargs adds to a call. This build poses one question per card with no
visual task, has one session mode and no learner profile, so the parameters
and passages for those are not offered.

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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const masteryStatusDescription = "Read the learner's mastery path: the next objective to work on " +
	"(decided by a hard mastery gate), any question awaiting an answer, due reviews, and a map " +
	"of every objective's status (new / learning / mastered). Use the current-turn status " +
	"snapshot when supplied; otherwise call this FIRST. Refresh after changing the path or its " +
	"progress when updated state is needed. Never guess the next objective or reuse an earlier " +
	"turn's snapshot. The automatic working brief omits unrelated outline details; call this " +
	"tool for the full map before selecting another lesson. The next objective comes with how " +
	"the engine would have it taught and checked: follow its `method` (`teach`, `ask`), and " +
	"start the lesson where `evidence` says the learner's own attempt went wrong."

const masteryQuizDescription = "Pose a practice question for any objective type: MEMORY, PROCEDURE, " +
	"CONCEPT, or DESIGN. This one call registers the expected answer with the engine for exact or " +
	"semantic grading (you never re-state the answer later) AND puts the question in front of the " +
	"learner on its own answer card — do not call ask_user for it. THE TURN ENDS HERE: it does not " +
	"wait for a reply, so call it last. Teach before you quiz: on an objective the learner has not " +
	"been taught yet, or has just missed, a question is posed only from a reply that explains it " +
	"first — the explanation written in this same reply, before the call — and is sent back otherwise. " +
	"Not on an objective whose `requirement` is `familiar` or `none`: no question is asked on those " +
	"— teach the first and go on — and never in the prose of a reply, which shows the learner a " +
	"stem with nothing to answer on. " +
	"A question asked again on one objective comes in a new situation — other numbers or another " +
	"case that still asks for that step: the stem asked last on it is refused. Where the learner's " +
	"own attempt took a wrong way on the step, one of the wrong options is theirs. The final " +
	"answer of the learner's own problem is theirs to work out: not in a stem, an option or an " +
	"explanation before they have it. " +
	"The answer arrives as the next message: sent from the " +
	"card, the engine grades it as that turn begins; written as an ordinary message, you grade " +
	"it with mastery_grade. CONCEPT / DESIGN cards are practice only: their qualitative gate " +
	"still requires the learner's own explanation assessed through mastery_assess; quiz " +
	"correctness cannot open it. A pending item is retained unless the learner explicitly " +
	"requests replacement. To show the CURRENT pending card again, use " +
	"pending_action='resume' and its exact resume_question_id only; do not regenerate " +
	"questions or keys."

const masteryGradeDescription = "Grade the learner's answer to the question you registered with " +
	"mastery_quiz. Exact answers use the stored key and other answers receive semantic assessment " +
	"against the stored expected answer; this updates mastery, advances spaced repetition, and " +
	"tells you whether the objective's gate is now cleared. Then give the learner feedback."

const masteryAssessDescription = "Assess a CONCEPT or DESIGN objective after the " +
	"learner explains it in their own words (a Feynman-style check). " +
	"The server evaluates the actual learner explanation against the objective and current sources; " +
	"a model-supplied pass flag cannot grant mastery. This is the gate for these " +
	"objective types. For MEMORY / PROCEDURE objectives use " +
	"mastery_quiz + mastery_grade instead. " +
	"A non-passing result may carry `next_step`: ask for exactly the missing element " +
	"it names (explain it first if it was not taught yet), not other sub-questions. " +
	"A result that is not final records no verdict: follow its `instruction`, and tell " +
	"the learner when it says their answer was not recorded."

const masterySkipDescription = "Abandon the currently open mastery question without grading " +
	"it. This keeps every attempt and mastery level already earned, " +
	"but gives no credit for the abandoned question. The objective the question was on is " +
	"set aside with it: go on to the next objective mastery_status.next names, and do not " +
	"pose another question on the skipped objective right away. Use it only " +
	"when the learner explicitly asks to skip this question or the " +
	"question is unrecoverably stuck; if mastery_status reports an " +
	"answered interaction, retry mastery_grade first."

const masteryDeferDescription = "Temporarily defer the current (or named) objective and continue " +
	"with the next eligible one. This does not mark the objective " +
	"mastered and does not write a learner override. Use it only when " +
	"the learner explicitly asks to move on for now. Skipping a " +
	"question is still mastery_skip_question."

// masteryRepairDescription is upstream's, without the question bank's
// wrong-answer set: this build has no question bank to remove an attempt from.
const masteryRepairDescription = "Repair an invalid mastery question or an incorrect answer key. " +
	"action='void' removes the attempt from mastery, errors, and review. " +
	"action='correct' writes the true expected answer and re-grades the stored reply; pass the " +
	"corrected explanation as well — the one written for the old key is dropped, so the card shows " +
	"no standard that the corrected key does not hold to. " +
	"Use this when the learner reports a bad question; do not keep " +
	"quizzing the same objective on a known-wrong key."

// Every parameter of mastery_quiz is optional, as upstream's are: a resume
// carries none of the question's fields. What a new question needs is the
// engine's own contract to say, in its own words.
var masteryQuizSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "knowledge_point_id": {
      "type": "string",
      "description": "Objective id from mastery_status (verbatim)."
    },
    "question": {
      "type": "string",
      "description": "The question stem shown to the learner — the ask only. For a choice question do NOT list the options here: the card renders 'options' as its own labelled, clickable list, so a stem that repeats them shows every choice twice. Naming one option to ask about it is fine. Make the stem self-contained for later practice: include all required code, data, scenario details and diagrams (Markdown or Mermaid). Do not refer only to a figure or example in an earlier message."
    },
    "expected_answer": {
      "type": "string",
      "description": "The correct answer, used only server-side for grading. For choice questions, pass the exact full body text of the correct option, never its letter."
    },
    "question_type": {
      "type": "string",
      "enum": ["choice", "short", "open"],
      "description": "'choice' (exact match), 'short' (exact / fuzzy for ≤30 chars), or 'open' (keyword overlap). When omitted, options infer 'choice'; otherwise the default is 'short'."
    },
    "options": {
      "type": "array",
      "description": "The choices in label order, as {'label': 'A', 'body': 'the full answer text'} objects; passing options infers question_type='choice' when the type is omitted. Labels run A, B, C…, one option each. Every option needs its own 'body': the card renders the label itself, so a label with no answer text leaves the learner nothing to read, and two options with the same body are unanswerable. Never pass options for 'short'/'open'. The order is shuffled before the learner sees the card, so never reference an option letter in question or explanation — reason about the answer's content, not its position.",
      "items": {
        "type": "object",
        "properties": {
          "label": {
            "type": "string",
            "description": "A, B, C… in order, one per option."
          },
          "body": {
            "type": "string",
            "description": "The answer text this choice offers."
          }
        },
        "required": ["label", "body"]
      }
    },
    "explanation": {
      "type": "string",
      "description": "Why the expected answer is right, in one or two sentences. Held server-side like expected_answer — never shown on the card the learner is answering — and released with the verdict, so a wrong answer can be reviewed instead of being just a score."
    },
    "difficulty": {
      "type": "string",
      "enum": ["easy", "medium", "hard"],
      "description": "How hard this question is for this learner right now. Shown as a badge when they review the attempt later."
    },
    "pending_action": {
      "type": "string",
      "enum": ["retain", "replace", "resume"],
      "description": "Retain by default; replace only on an explicit learner request; resume re-presents the exact existing card without a new contract."
    },
    "resume_question_id": {
      "type": "string",
      "description": "Exact CURRENT pending parent question_id from mastery_status, only with pending_action='resume'. Omit all new-question and replacement parameters."
    },
    "replace_question_id": {
      "type": "string",
      "description": "Exact currently pending parent question_id when replacing; a stale id cannot retire a newer card."
    },
    "replacement_request": {
      "type": "string",
      "description": "Literal quote from the current learner message requesting replacement, not a paraphrase."
    }
  }
}`)

var masteryGradeSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "answer": {
      "type": "string",
      "description": "The learner's answer, verbatim."
    },
    "question_id": {
      "type": "string",
      "description": "Stable question_id from mastery_status. Pass it whenever you have it: without one the engine can only grade the question it is still holding open, and a question already ruled on is not that."
    }
  }
}`)

var masteryAssessSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "knowledge_point_id": {
      "type": "string",
      "description": "Objective id from mastery_status (verbatim)."
    },
    "passed": {
      "type": "boolean",
      "description": "Deprecated compatibility hint; ignored. The actual learner explanation is assessed by the server."
    },
    "feedback": {
      "type": "string",
      "description": "Optional teaching note; does not replace the actual learner explanation or the server verdict."
    }
  },
  "required": ["knowledge_point_id"]
}`)

var masteryDeferSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "knowledge_point_id": {
      "type": "string",
      "description": "Objective to defer. Defaults to the current next objective."
    },
    "reason": {
      "type": "string",
      "description": "Optional note for why this objective is deferred."
    }
  }
}`)

var masteryEmptySchema = json.RawMessage(`{"type": "object", "properties": {}}`)

var masteryRepairSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "action": {
      "type": "string",
      "enum": ["void", "correct"],
      "description": "void | correct"
    },
    "reason": {
      "type": "string",
      "description": "Why this question or answer key is being repaired."
    },
    "question_id": {
      "type": "string",
      "description": "Question to repair. Defaults to the active or latest question."
    },
    "expected_answer": {
      "type": "string",
      "description": "The corrected answer key. Required when action is correct. For choice questions, pass the exact full body text of the correct option, never its letter."
    },
    "explanation": {
      "type": "string",
      "description": "The corrected standard explanation shown on the card, for action correct. The one written for the old key is replaced by this, or by nothing when it is not given."
    }
  },
  "required": ["action", "reason"]
}`)

// masteryToolDefinitions are the tutor's tools, by name. The MasteryTool
// built from one carries the same name.
var masteryToolDefinitions = map[string]BaseTool{
	ToolMasteryDesignPath: NewBaseTool(ToolMasteryDesignPath, masteryDesignDescription, masteryDesignSchema),
	ToolMasteryConfirmPath: NewBaseTool(
		ToolMasteryConfirmPath, masteryConfirmDescription, masteryEmptySchema),
	ToolMasteryStatus:         NewBaseTool(ToolMasteryStatus, masteryStatusDescription, masteryEmptySchema),
	ToolMasteryQuiz:           NewBaseTool(ToolMasteryQuiz, masteryQuizDescription, masteryQuizSchema),
	ToolMasteryGrade:          NewBaseTool(ToolMasteryGrade, masteryGradeDescription, masteryGradeSchema),
	ToolMasteryAssess:         NewBaseTool(ToolMasteryAssess, masteryAssessDescription, masteryAssessSchema),
	ToolMasterySkipQuestion:   NewBaseTool(ToolMasterySkipQuestion, masterySkipDescription, masteryEmptySchema),
	ToolMasteryDeferObjective: NewBaseTool(ToolMasteryDeferObjective, masteryDeferDescription, masteryDeferSchema),
	ToolMasteryRepairQuestion: NewBaseTool(
		ToolMasteryRepairQuestion, masteryRepairDescription, masteryRepairSchema),
}

// MasteryTool is one of the tutor's tools on a mastery path.
type MasteryTool struct {
	BaseTool
	service interfaces.MasteryService
	// models is how the path's side calls reach a model, as the tutoring
	// agent holds them: the tutor's own chat model judges what a stored key
	// cannot settle and designs a route, unless the agent chose another.
	models types.MasteryModels
	// checked is the schema ValidateArguments reads; nil means the advertised
	// one. See ValidateArguments.
	checked json.RawMessage
}

// NewMasteryTool builds the named tutor tool on a mastery path, nil for a name
// that is not one.
func NewMasteryTool(name string, service interfaces.MasteryService, models types.MasteryModels) types.Tool {
	definition, ok := masteryToolDefinitions[name]
	if !ok {
		return nil
	}
	tool := &MasteryTool{BaseTool: definition, service: service, models: models}
	if name == ToolMasteryQuiz {
		tool.checked = masteryQuizCheckedSchema()
	}
	return tool
}

// Execute runs the tool on the path the chat session is bound to. Designing a
// route needs no path yet — it is what puts the session on one — and
// confirming one finds the path the same way the others do.
func (t *MasteryTool) Execute(ctx context.Context, raw json.RawMessage) (*types.ToolResult, error) {
	exec, _ := ToolExecFromContext(ctx)
	if t.service == nil || exec == nil || strings.TrimSpace(exec.SessionID) == "" {
		return masteryFailure(mastery.NoPathMessage), nil
	}
	tenantID, _ := types.TenantIDFromContext(ctx)
	args, err := masteryArgs(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t.Name(), err)
	}
	if t.Name() == ToolMasteryDesignPath {
		userID, _ := types.UserIDFromContext(ctx)
		return t.design(ctx, tenantID, userID, exec, args)
	}
	if t.Name() == ToolMasteryConfirmPath {
		return t.confirm(ctx, tenantID, exec)
	}

	binding, err := t.service.SessionPath(ctx, tenantID, exec.SessionID)
	if err != nil {
		return nil, fmt.Errorf("%s: read the session's path: %w", t.Name(), err)
	}
	if binding == nil || strings.TrimSpace(binding.PathID) == "" {
		return masteryFailure(mastery.NoPathMessage), nil
	}

	// The turn's own facts override anything the model wrote. The learner's
	// message especially: a replacement must quote what they actually asked,
	// and an answer graded is the one they wrote — never a text the model
	// authored in their name.
	args["_session_id"], args["_turn_id"] = exec.SessionID, exec.AssistantMessageID
	delete(args, "_learner_message")
	if t.readsLearnerMessage() {
		args["_learner_message"] = exec.UserQuery
	}
	if t.Name() == ToolMasteryQuiz {
		// What the tutor taught in this turn before posing the question: kept
		// on the question for the ruling to read (see mastery/verification.go),
		// never shown to the learner and never a model-authored substitute
		// for the learner's own words. Nothing is handed in where the tutor
		// wrote nothing before the call.
		delete(args, "_teaching")
		if exec.TutorText != "" {
			args["_teaching"] = exec.TutorText
		}
	}

	pathID := binding.PathID
	var outcome *mastery.ToolOutcome
	switch t.Name() {
	case ToolMasteryStatus:
		outcome, err = t.service.Status(ctx, tenantID, pathID, mastery.StatusOptions{
			SessionID: exec.SessionID,
		})
	case ToolMasteryQuiz:
		outcome, err = t.service.Pose(ctx, tenantID, pathID, args)
	case ToolMasteryGrade:
		outcome, err = t.service.Grade(ctx, tenantID, pathID, args, t.models)
	case ToolMasteryAssess:
		outcome, err = t.service.Assess(ctx, tenantID, pathID, args, t.models)
	case ToolMasterySkipQuestion:
		outcome, err = t.service.Skip(ctx, tenantID, pathID)
	case ToolMasteryDeferObjective:
		outcome, err = t.service.Defer(ctx, tenantID, pathID, args)
	case ToolMasteryRepairQuestion:
		outcome, err = t.service.Repair(ctx, tenantID, pathID, args, t.models)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t.Name(), err)
	}
	if outcome == nil {
		return nil, fmt.Errorf("%s: the engine reported nothing", t.Name())
	}
	// What an assessment came to is the turn's to keep: its answer ends with
	// the notice the outcome calls for. An assessment refused before any
	// explanation was submitted reports nothing, as upstream's does.
	if t.Name() == ToolMasteryAssess && exec.AssessmentOutcome != nil &&
		mastery.ReportsAssessmentOutcome(outcome.AssessmentOutcome) {
		exec.AssessmentOutcome(outcome.AssessmentOutcome)
	}
	return masteryToolResult(t.Name(), outcome), nil
}

// readsLearnerMessage reports whether the tool is handed the turn's user
// message, as upstream's augment_kwargs hands it to the quiz, the grade and
// the assessment: a replacement must quote the actual request, and what is
// graded or assessed is the explanation the learner actually gave.
func (t *MasteryTool) readsLearnerMessage() bool {
	switch t.Name() {
	case ToolMasteryQuiz, ToolMasteryGrade, ToolMasteryAssess:
		return true
	}
	return false
}

// ReadArguments reads a quiz call's arguments the way its contract does. The
// registry's cast is kept for everything but options: it follows the
// advertised array, and would turn choices a model sent as a JSON-encoded
// object into one string inside an array. Text that holds an array or an
// object is unwrapped here, as the engine unwraps it; any other text is left
// as it came, for the engine's reader to name.
func (t *MasteryTool) ReadArguments(raw json.RawMessage) json.RawMessage {
	if t.checked == nil {
		return CastParams(raw, t.Parameters())
	}
	args := CastParams(raw, t.checked)
	var fields struct {
		Options json.RawMessage `json:"options"`
	}
	if json.Unmarshal(raw, &fields) != nil {
		return args
	}
	var text string
	if json.Unmarshal(fields.Options, &text) != nil {
		return args
	}
	options, err := mastery.DecodeJSONOptions(text)
	if err != nil {
		return args
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		return args
	}
	var cast map[string]json.RawMessage
	if json.Unmarshal(args, &cast) != nil {
		return args
	}
	cast["options"] = encoded
	read, err := json.Marshal(cast)
	if err != nil {
		return args
	}
	return read
}

// ValidateArguments checks a mastery call the way its contract reads it.
// Strings have to be strings and pending_action one of its values; everything
// else is the engine's own contract to decide, and it names the actual
// mistake in its result. So a difficulty the engine does not recognise is
// dropped there rather than costing the call a retry, and options are read by
// the engine's own reader — in every shape it takes, a list of {label, body}
// objects, a label-to-body object, a list of plain strings, or any of those
// sent as JSON text — and refused only where that reader refuses them, in its
// words.
func (t *MasteryTool) ValidateArguments(raw json.RawMessage) error {
	if t.checked == nil {
		return validationError(ValidateParams(raw, t.schema))
	}
	if err := validationError(ValidateParams(raw, t.checked)); err != nil {
		return err
	}
	var args struct {
		Options json.RawMessage `json:"options"`
	}
	if json.Unmarshal(raw, &args) != nil || len(args.Options) == 0 || string(args.Options) == "null" {
		return nil
	}
	var options any
	if json.Unmarshal(args.Options, &options) != nil {
		return nil
	}
	if _, err := mastery.ReadChoiceOptions(options); err != nil {
		return err
	}
	return nil
}

// validationError is the registry's frame around a tool's own argument
// errors: the messages alone, which FormatValidationErrors then joins.
func validationError(errs []ValidationError) error {
	if len(errs) == 0 {
		return nil
	}
	messages := make([]string, len(errs))
	for i, e := range errs {
		messages[i] = e.Message
	}
	return errors.New(strings.Join(messages, "; "))
}

// masteryQuizCheckedSchema is the quiz's schema reduced to its string
// parameters, with the question_type and difficulty enumerations dropped and
// options left out: see ValidateArguments.
func masteryQuizCheckedSchema() json.RawMessage {
	var schema map[string]any
	if json.Unmarshal(masteryQuizSchema, &schema) != nil {
		return nil
	}
	properties, _ := schema["properties"].(map[string]any)
	for name, raw := range properties {
		property, _ := raw.(map[string]any)
		if property["type"] != "string" {
			delete(properties, name)
			continue
		}
		if name != "pending_action" {
			delete(property, "enum")
		}
	}
	checked, err := json.Marshal(schema)
	if err != nil {
		return nil
	}
	return checked
}

// masteryArgs are a call's arguments as the model wrote them: absent, null
// and empty all read as no arguments.
func masteryArgs(raw json.RawMessage) (mastery.ToolArgs, error) {
	args := mastery.ToolArgs{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, nil
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("parse arguments: %w", err)
	}
	if args == nil {
		args = mastery.ToolArgs{}
	}
	return args, nil
}

// masteryFailure is a mastery tool's result when it did nothing: the engine's
// own message, and no card drawn from it.
func masteryFailure(content string) *types.ToolResult {
	return &types.ToolResult{Success: false, Output: content, Error: content}
}

// masteryToolResult is what the engine reported, as the registry returns it:
// the text the model reads, and for the tools a card is drawn from, the
// payload under the tool's name.
func masteryToolResult(toolName string, outcome *mastery.ToolOutcome) *types.ToolResult {
	if !outcome.Success {
		return masteryFailure(outcome.Content)
	}
	return &types.ToolResult{
		Success: true,
		Output:  outcome.Content,
		Data:    MasteryToolData(toolName, outcome.Metadata),
	}
}
