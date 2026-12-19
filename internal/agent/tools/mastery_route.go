package tools

// The tutor's two tools for a route itself: designing one from the material
// the conversation bound, and starting it once the learner agrees. A designed
// route travels on its own card — this is this repository's own; upstream
// builds its outline outside the tutor's loop.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const masteryDesignDescription = "Design a learning route for what the learner wants to master, and put it " +
	"on their card to confirm. The server designs it from the material bound to this conversation — a " +
	"knowledge base, a file, an uploaded attachment or an image — and from nothing else: with nothing " +
	"bound there is no route. Call it when the learner states what they want to master, with their words " +
	"copied into goal; when, on a route already on their card, they ask to change it, with what they asked " +
	"in instructions; to design that route again from scratch, with restart; or — when they ask to skip " +
	"what that route covers and go on from where it ends — with continue_route, which designs what comes " +
	"after it as a route of its own and leaves that one as it is. From a knowledge base the route is one " +
	"stretch of everything there is to learn for the goal: design the next stretch only when the learner " +
	"asks for it, with continue_route — never on your own. When the learner says they do not need some " +
	"page, name it in not_required. THE TURN ENDS HERE once a " +
	"route is on the card: what you wrote before the call is all the learner reads, and the route waits " +
	"for them to confirm it or ask for a change."

const masteryConfirmDescription = "Start the route on the learner's card once they agree to it in the " +
	"conversation — a reply such as “好的” or “开始”. The card's own start button does this without you. " +
	"Nothing on a route is studied before it is confirmed, so do not pose, grade or assess until then. " +
	"Once confirmed, begin at once: follow mastery_status.next in this same reply — its result carries " +
	"the status to continue from — with a short word on where the route begins, then the question or " +
	"the teaching that next asks for."

var masteryDesignSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "goal": {
      "type": "string",
      "description": "What the learner wants to master, in their own words, copied from their message. Required on a first design. On a route already on their card, omit it unless they restated the goal."
    },
    "instructions": {
      "type": "string",
      "description": "What the learner asked to change on the route already on their card, as they wrote it. Omit on a first design."
    },
    "restart": {
      "type": "boolean",
      "description": "Design the route again from its goal and material, as it was never designed before. Default false."
    },
    "continue_route": {
      "type": "boolean",
      "description": "The learner asked to skip what the route on their card covers and go on from where it ends: a new route is designed from what comes after it, and the one on the card stands as it is. Their words still go in instructions. Default false."
    },
    "must_cover": {
      "type": "array",
      "items": { "type": "string" },
      "maxItems": 40,
      "description": "Names of documents the learner asked to see covered in the route, copied exactly as written — the files the previous route's card says it left out. Omit on a first design, and when they asked for nothing of the kind."
    },
    "not_required": {
      "type": "array",
      "items": { "type": "string" },
      "maxItems": 40,
      "description": "Wiki pages the learner said they do not need to learn, copied by the title the route's card shows for each. They are left out of this route and of every route that goes on from it, and the card shows them as not required. Omit when they asked for nothing of the kind."
    }
  }
}`)

// masteryDesignTimeout is how long designing a route may take: it reads the
// material and waits on the model — asked twice for a route cut in one pass,
// and for a large one once to name it and its milestones, then once more per
// milestone, a few of those at a time.
const masteryDesignTimeout = 5 * time.Minute

// ExecutionTimeout is how long this tool may run. Designing a route takes
// longer than a call that only reads a path; zero keeps the engine's default.
func (t *MasteryTool) ExecutionTimeout() time.Duration {
	if t.Name() == ToolMasteryDesignPath {
		return masteryDesignTimeout
	}
	return 0
}

// design is mastery_design_path: the route is designed off what the turn
// bound, for the session the turn is on, and put on the learner's card. A
// route that cannot be designed is a failed result carrying the reason the
// card reads — never an error, so the card can say what went wrong.
func (t *MasteryTool) design(ctx context.Context, tenantID uint64, userID string,
	exec *ToolExecContext, args mastery.ToolArgs,
) (*types.ToolResult, error) {
	request := types.MasteryDesignRequest{
		Goal:         strings.TrimSpace(masteryArgText(args, "goal")),
		Instructions: strings.TrimSpace(masteryArgText(args, "instructions")),
		Restart:      args["restart"] == true,
		Continue:     args["continue_route"] == true,
		MustCover:    masteryArgList(args, "must_cover"),
		NotRequired:  masteryArgList(args, "not_required"),
		Materials:    exec.MasteryMaterials,
		Models:       t.models,
		// The learner's own words, beside the tutor's summary of them: a route
		// cut from a problem is cut from the attempt they wrote.
		LearnerMessage: exec.UserQuery,
	}
	if request.Goal == "" && !request.Continue {
		// A first design is named by its goal; only a route already on the
		// card can be revised or designed again without one.
		binding, err := t.service.SessionPath(ctx, tenantID, exec.SessionID)
		if err != nil {
			return nil, fmt.Errorf("%s: read the session's path: %w", t.Name(), err)
		}
		if binding == nil {
			return masteryFailure("mastery_design_path needs the learner's goal — what they want to " +
				"master, in their own words. Ask them for it; do not invent one."), nil
		}
	}
	design, err := t.service.DesignPath(ctx, tenantID, userID, exec.SessionID, request)
	if err != nil {
		if reason := masteryDesignFailureReason(err); reason != "" {
			return MasteryRouteFailure(reason), nil
		}
		return nil, fmt.Errorf("%s: design the route: %w", t.Name(), err)
	}
	return MasteryDesignResult(design), nil
}

// confirm is mastery_confirm_path: the route on the learner's card is started,
// and the tutor is handed the status it carries on from.
func (t *MasteryTool) confirm(ctx context.Context, tenantID uint64, exec *ToolExecContext,
) (*types.ToolResult, error) {
	binding, err := t.service.SessionPath(ctx, tenantID, exec.SessionID)
	if err != nil {
		return nil, fmt.Errorf("%s: read the session's path: %w", t.Name(), err)
	}
	if binding == nil {
		return masteryFailure(mastery.NoPathMessage), nil
	}
	path, err := t.service.ConfirmPath(ctx, tenantID, "", exec.SessionID)
	if err != nil {
		// What stopped the start is the path's own standing — archived, or
		// with nothing to teach — which the learner is told in general terms.
		return MasteryRouteFailure(mastery.RouteActionFailed), nil
	}
	outcome, err := t.service.Status(ctx, tenantID, path.ID, mastery.StatusOptions{SessionID: exec.SessionID})
	if err != nil {
		return nil, fmt.Errorf("%s: read the started path's status: %w", t.Name(), err)
	}
	var status map[string]any
	if payload, ok := outcome.Metadata["mastery_status"].(map[string]any); ok {
		status = mastery.CompactStatus(payload)
	}
	return MasteryConfirmResult(mastery.ConfirmPayload(path.ID, path.Revision), status), nil
}

// masteryArgText is a string argument as the design tools read it: only a
// string is one, and absent, null or another type is "".
func masteryArgText(args mastery.ToolArgs, key string) string {
	text, _ := args[key].(string)
	return text
}

// masteryArgList is a list argument as the design tools read it: only the
// strings in it count, each without its blanks, and anything else — absent,
// null or another type — is nothing.
func masteryArgList(args mastery.ToolArgs, key string) []string {
	items, _ := args[key].([]any)
	var names []string
	for _, item := range items {
		if name, isText := item.(string); isText && strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}
	return names
}

// masteryDesignKey is where a designed route's summary travels in a
// mastery_design_path result, beside the card.
const masteryDesignKey = "mastery_design"

// masteryDesignNote is what the tutor reads beside the route it designed.
const masteryDesignNote = "The route is on the learner's card and awaits their confirmation there. THE TURN " +
	"ENDS HERE: do not pose, grade or assess, and do not call mastery_design_path again."

// masteryNamedLimit is how many files a summary names when a route leaves
// several out: the rest are counted, as its card counts them.
const masteryNamedLimit = 8

// MasteryDesignResult is a designed route as mastery_design_path returns it:
// the card beside a summary for the tutor, which says that the turn ends here,
// and what the design left out or could not read — the tutor's to tell the
// learner, as upstream's wizard tells them on the card alone.
func MasteryDesignResult(design *types.MasteryPathDesign) *types.ToolResult {
	summary := map[string]any{
		"status": design.Status, "path_id": design.ID, "path_name": design.Name, "goal": design.Goal,
		"module_count": len(design.Modules), "unplaced_themes": design.UnplacedThemes,
	}
	if continuation := design.Continuation; continuation != nil {
		summary["goes_on_from"] = map[string]any{
			"path_id": continuation.FromPathID, "path_name": continuation.FromName,
			"pages_left_out": continuation.CoveredPages,
		}
	}
	if notes := masteryDesignNotes(design); len(notes) > 0 {
		summary["design_notes"] = notes
	}
	return &types.ToolResult{
		Success: true,
		Output: masteryJSON(map[string]any{
			masteryDesignKey: summary,
			"note":           masteryDesignNote,
		}),
		Data: MasteryToolData(ToolMasteryDesignPath, map[string]any{
			mastery.RouteCardKey: design, masteryDesignKey: summary,
		}),
	}
}

// masteryDesignNotes is what this design asks of the tutor beyond the route
// itself: the files it left out, the material it could not read, the regions
// that could not be used, and — for a route cut from a learning graph — where
// the route came from and what came of the graph. It travels in the summary, so
// a later turn reads the same of it. Empty when the design leaves nothing to say.
func masteryDesignNotes(design *types.MasteryPathDesign) []string {
	var notes []string
	if continuation := design.Continuation; continuation != nil {
		note := fmt.Sprintf("This route goes on from where the learner's route %q ends: it leaves out the %d page(s) "+
			"that route and the routes before it already covered, and those stand as they are — any progress on them "+
			"stays there. Say in a sentence where this route picks up.", continuation.FromName,
			continuation.CoveredPages)
		notes = append(notes, note)
	}
	if coverage := design.Coverage; coverage != nil && coverage.Reported && len(coverage.Missing) > 0 {
		shown := make([]string, 0, min(len(coverage.Missing), masteryNamedLimit))
		for _, missing := range coverage.Missing[:min(len(coverage.Missing), masteryNamedLimit)] {
			shown = append(shown, missing.Document)
		}
		note := fmt.Sprintf("%d of the learner's %d files have no region in this route: %s.", len(coverage.Missing),
			coverage.Documents, strings.Join(shown, ", "))
		if more := len(coverage.Missing) - len(shown); more > 0 {
			note += fmt.Sprintf(" … and %d more (the card lists them).", more)
		}
		note += " Name the ones you name, and say they can have them covered — the card offers it — or leave " +
			"them out. Do not describe what those files hold."
		notes = append(notes, note)
	}
	if len(design.UnavailableSources) > 0 {
		labels := make([]string, 0, len(design.UnavailableSources))
		for _, source := range design.UnavailableSources {
			labels = append(labels, source.Label)
		}
		notes = append(notes, "These materials could not be read, so the route is not built from what they hold: "+
			strings.Join(labels, ", ")+". Tell the learner, and do not describe or cite their contents.")
	}
	if len(design.DiscardedModules) > 0 {
		notes = append(notes, fmt.Sprintf("%d drafted region(s) could not be used and are not in the route; "+
			"do not promise them.", len(design.DiscardedModules)))
	}
	if route := design.Learning; route != nil {
		notes = append(notes, "This route was cut from the knowledge base's learning graph: each objective is one "+
			"idea of a wiki page, the card names the pages, and what a page needs first comes before it. Say so "+
			"in a sentence when you present the route.")
		if route.LeadsTo != "" || len(route.Stops) > 0 {
			note := "The route is one stretch of a longer path through the wiki, which runs from what is needed " +
				"first to what needs it"
			if stops := pageTitles(route.Stops, masteryNamedLimit); stops != "" {
				note += ": this stretch reaches " + stops
			}
			if route.LeadsTo != "" {
				note += fmt.Sprintf(", on the way to %q", route.LeadsTo)
			}
			note += ". The card marks what each page asks for: the stops of the path are to be mastered, the pages " +
				"learned for their sake understood, the rest only heard of. Design the stretch that goes on from " +
				"this one only when the learner asks for it — mastery_design_path with continue_route — and never " +
				"on your own."
			notes = append(notes, note)
		}
		if len(route.LeftOut) > 0 {
			notes = append(notes, fmt.Sprintf("%d page(s) the learner said they do not need are on the card as not "+
				"required, and no route goes on to them: %s. Do not teach them.", len(route.LeftOut),
				pageTitles(route.LeftOut, masteryNamedLimit)))
		}
		if len(route.Omitted) > 0 {
			notes = append(notes, fmt.Sprintf("%d page(s) the goal needs first had no room in this route — the card "+
				"lists them: do not teach them as though they were on it.", len(route.Omitted)))
		}
		if route.Weighed > 0 {
			notes = append(notes, "The pages of the path were weighed against the syllabus of the goal, looked up on "+
				"the web as the learner's search is on: the path runs through what the syllabus treats as the core of "+
				"the goal first, and the rest follows by how much it bears on it. Say so in a sentence.")
		}
		switch design.LearningGraph {
		case types.MasteryLearningGraphStale:
			notes = append(notes, "The wiki changed since that graph was built, so the route was cut from the graph "+
				"as it was last built; it is being brought up to date in the background. Say so in a sentence.")
		case types.MasteryLearningGraphPending:
			notes = append(notes, "That graph is still being built, so this route was designed from the wiki's "+
				"skeleton rather than cut from its pages. Say so in a sentence: once the graph is built, asking for "+
				"the route again gives one that follows the wiki pages and what each needs first.")
		}
	}
	return notes
}

// pageTitles is pages by their titles, as many as limit names, the rest counted.
func pageTitles(pages []types.MasteryPageRef, limit int) string {
	titles := make([]string, 0, min(len(pages), limit))
	for _, page := range pages[:min(len(pages), limit)] {
		titles = append(titles, page.Title)
	}
	if more := len(pages) - len(titles); more > 0 {
		return fmt.Sprintf("%s … and %d more", strings.Join(titles, ", "), more)
	}
	return strings.Join(titles, ", ")
}

// MasteryDesignFailure is a route that could not be designed, as
// mastery_design_path returns it: the reason the card reads it by, and what
// the tutor is to do about it.
func MasteryDesignFailure(err error) *types.ToolResult {
	reason := masteryDesignFailureReason(err)
	if reason == "" {
		reason = mastery.DesignUnavailable
	}
	return MasteryRouteFailure(reason)
}

// masteryDesignFailureReason is which of the reasons a card knows a failed
// design is; "" when the error is none of the design's own refusals.
func masteryDesignFailureReason(err error) string {
	switch {
	case errors.Is(err, interfaces.ErrMasterySourcesRequired):
		return mastery.DesignSourcesMissing
	case errors.Is(err, interfaces.ErrMasterySourcesUnreadable):
		return mastery.DesignSourcesUnreadable
	case errors.Is(err, interfaces.ErrMasterySourceNotFound):
		return mastery.DesignSourceNotFound
	case errors.Is(err, interfaces.ErrMasteryNoOutlineModel):
		return mastery.DesignNoModel
	case errors.Is(err, interfaces.ErrMasteryOutlineUnavailable):
		return mastery.DesignUnavailable
	case errors.Is(err, interfaces.ErrMasteryNothingToContinue):
		return mastery.DesignNothingToContinue
	}
	return ""
}

// MasteryConfirmResult is a route the learner confirmed, as
// mastery_confirm_path returns it: the payload the card reads, and — in the
// text alone — the path's status, so the tutor carries on without asking.
func MasteryConfirmResult(confirmed, status map[string]any) *types.ToolResult {
	shown := map[string]any{ToolMasteryConfirmPath: confirmed}
	if len(status) > 0 {
		shown["mastery_status"] = status
	}
	return &types.ToolResult{
		Success: true,
		Output:  masteryJSON(shown),
		Data:    map[string]any{ToolMasteryConfirmPath: confirmed},
	}
}

// MasteryRouteFailure is a route that could not be designed or started, as
// the tutor's call returns it: what the tutor is told, and for the card the
// reason and the display type it is drawn by.
func MasteryRouteFailure(reason string) *types.ToolResult {
	message := mastery.RouteFailureMessage(reason)
	return &types.ToolResult{
		Success: false,
		Output:  message,
		Error:   message,
		Data: map[string]any{
			mastery.RouteFailureKey: map[string]any{"reason": reason},
			"display_type":          mastery.DisplayTypeMasteryRoute,
		},
	}
}

// masteryJSON is a payload as the tutor reads it: JSON with its characters as
// they are.
func masteryJSON(payload map[string]any) string {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return ""
	}
	return strings.TrimSuffix(text.String(), "\n")
}
