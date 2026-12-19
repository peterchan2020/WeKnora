package service

// Designing a path inside the conversation. A route is read off whatever the
// learner bound to the turn — knowledge bases, single documents, uploaded
// files and images — and put in front of them to confirm before anything is
// studied. The session the route was designed in is bound to it, so the turn
// that confirms it, and every study turn after, finds it without being told.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

const (
	// masteryAttachmentExcerpts is how many passages a file is cut into and
	// masteryAttachmentExcerptRunes how long each may be. What a design is
	// shown is bounded in the engine besides; these keep one long file from
	// being the whole of it.
	masteryAttachmentExcerpts     = 6
	masteryAttachmentExcerptRunes = 3000
	// masteryImagePurpose names the call where an image is read for a design.
	masteryImagePurpose = "mastery_image"
)

// masteryImageCall is how an image is read as shipped, and keeps a reading to
// what the image shows: what an agent's own settings are read over
// (types.MasteryModels.ImageCall).
var masteryImageCall = types.MasteryCall{Temperature: 0.2, MaxTokens: 1500}

// designMaterials is a design's sources resolved: the knowledge bases and the
// documents they name, checked to be the tenant's own; what the uploads said;
// and the list the learner reads on the card.
type designMaterials struct {
	// Sources is the materials as the card names them.
	Sources []types.MasterySource
	Bases   []*types.KnowledgeBase
	// Documents are the ones the learner named one by one, none of a base
	// they bound whole.
	Documents []*types.Knowledge
	// Passages is what the uploads said, one passage each: as the design is
	// shown them and as the path keeps them.
	Passages []types.MasteryText
	// baseAt and documentAt are where each base's and each document's source
	// stands in Sources, and uploadAt where the uploads' sources begin: what
	// grounding a material fails on is marked on its own source.
	baseAt, documentAt []int
	uploadAt           int
}

// Empty reports whether nothing a route could be read off was bound.
func (m *designMaterials) Empty() bool {
	return len(m.Bases) == 0 && len(m.Documents) == 0 && len(m.Passages) == 0
}

// DesignPath designs a route for the session the turn is on. A session on no
// path gets a new draft and is bound to it. One on a draft has that draft's
// outline replaced: by a revision of it when the learner said what to change,
// by a fresh design otherwise. One on a path already being studied is never
// touched: the revision is a new draft beside it, and the session moves there,
// so the path studied keeps its progress. A design that comes to nothing
// leaves nothing behind.
func (s *masteryService) DesignPath(ctx context.Context, tenantID uint64, userID, sessionID string,
	request types.MasteryDesignRequest,
) (*types.MasteryPathDesign, error) {
	current, err := s.sessionPath(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	// Whatever is designed in a session belongs to whoever the session does.
	if current != nil {
		userID = current.UserID
	}
	// A route goes on from the one the session is on; with none, there is
	// nowhere to go on from.
	if request.Continue && current == nil {
		return nil, interfaces.ErrMasteryNothingToContinue
	}
	instructions := strings.TrimSpace(request.Instructions)
	if request.Continue && instructions == "" {
		// Asked from a card's button, there are no words of the learner's: the
		// design is told what the button asked.
		instructions = mastery.ContinueRequest(types.LanguageFromContextOrDefault(ctx))
	}
	revise := current != nil && !request.Restart && instructions != ""
	// A draft has its outline replaced in place: nothing was studied on it. A
	// route that goes on from it is a route of its own, draft or not.
	inPlace := current != nil && current.Status == types.MasteryPathDraft && !request.Continue

	goal := strings.TrimSpace(request.Goal)
	if current != nil && goal == "" {
		goal = current.Goal
	}
	if goal == "" {
		return nil, ErrMasteryGoalRequired
	}
	name := strings.TrimSpace(request.Name)
	if current != nil && name == "" && inPlace {
		name = current.Name
	}

	// The route the session is on and the routes before it, as this design is
	// told of them and leaves their pages out. A route designed again goes on
	// from where its last design did — from the routes before it, not from its
	// own pages, which it designs again.
	var progress *mastery.LearningProgress
	var before *mastery.RouteBefore
	if current != nil {
		var err error
		if progress, err = s.LoadState(ctx, tenantID, current.ID); err != nil {
			logger.Warnf(ctx, "[Mastery] the route of path %s could not be read for the design that goes on "+
				"from it: %v", current.ID, err)
			progress = nil
		}
		if !request.Restart || len(progressCoveredBefore(progress)) > 0 {
			// A change asked in the learner's words is not going on by itself:
			// that is for the model the words are put to to read. Designed
			// again, a route still goes on from the routes before it — and
			// is laid out again: what comes next is put to the model to
			// choose from, where a route that simply goes on takes the next
			// stretch of the same program.
			goOn := request.Continue || request.Restart
			before = &mastery.RouteBefore{Name: current.Name, Progress: progress, Continue: goOn,
				Redesign: request.Restart, Revised: inPlace}
			if progress != nil {
				before.Plan = progress.RoutePlan
			}
			before.Covered = mastery.RouteCoverage(progress)
			switch {
			case request.Restart:
				// Only what the routes before it covered: its own pages are
				// this design's to lay out again.
				before.Covered, before.Progress = progressCoveredBefore(progress), nil
			case inPlace:
				// A draft revised in place was never studied: its own pages are
				// this design's to lay out again too, and only what the routes
				// before it covered is had.
				before.Covered = progressCoveredBefore(progress)
			}
		}
	}

	// A session on no path has nothing to fall back on: what the turn bound is
	// all the material there is. A route already on the card re-reads its own.
	if current == nil && request.Materials.Empty() {
		return nil, interfaces.ErrMasterySourcesRequired
	}

	// The model that designs routes is the agent's own choice for it, else the
	// one tutoring the turn — the same model that judges what a stored key
	// cannot settle. A design asked from no conversation has neither, and takes
	// the workspace's utility model.
	model, err := s.judgeModel(ctx, request.Models.Outline())
	if errors.Is(err, ErrMasteryNoJudgeModel) {
		return nil, interfaces.ErrMasteryNoOutlineModel
	}
	if err != nil {
		return nil, err
	}
	materials, err := s.designMaterials(ctx, tenantID, current, inPlace,
		s.readImages(ctx, model, request.Models, request.Materials))
	if err != nil {
		return nil, err
	}
	if materials.Empty() {
		if len(materials.Sources) > 0 {
			// Material was bound — uploads — and said nothing a route could be
			// read off.
			return nil, interfaces.ErrMasterySourcesUnreadable
		}
		return nil, interfaces.ErrMasterySourcesRequired
	}

	// A draft that is revised keeps its id, and so the ids its objectives are
	// made from; anything else is a path of its own.
	pathID := ""
	if inPlace {
		pathID = current.ID
	} else {
		pathID = s.newID()
	}
	topic := mastery.ProvisionalName(goal)
	if name != "" {
		topic = name
	}
	// A knowledge base whose wiki has a learning graph has its route cut from
	// the graph; whatever else is bound, or a graph not there to cut from,
	// has the route designed from a skeleton as before.
	design, learningGraph, onGraph, err := s.designFromLearning(ctx, model, request.Models, pathID, goal,
		instructions, materials, before, request.NotRequired)
	if err != nil {
		return nil, err
	}
	if design != nil {
		// The route was named with its modules, unless the learner named it.
		if name == "" && design.Name != "" {
			name = design.Name
		}
	} else if request.Continue && onGraph {
		// The graph was there to cut from, and nothing was left after the routes
		// before: a skeleton would only lay their beginning out again.
		return nil, interfaces.ErrMasteryNothingToContinue
	} else {
		outline := s.groundMaterials(ctx, tenantID, materials, goal)
		if len(outline.Documents) == 0 && len(outline.Themes) == 0 && len(outline.Excerpts) == 0 {
			// Material was bound, and nothing of it could be read.
			return nil, interfaces.ErrMasterySourcesUnreadable
		}
		// What the learner wrote when they asked for the route: the tutor's
		// goal is its summary, and a route cut from a problem is cut from the
		// attempt itself. The learner's own words say their language the surest.
		opening := s.opening(ctx, tenantID, current, request.LearnerMessage)
		written := goal
		if opening != "" {
			written = opening
		}
		designRequest := mastery.OutlineRequest{
			Name: topic, Goal: goal, LearnerMessage: opening,
			// The route is the learner's to read: in their language, when
			// their goal is written in the other one than the interface's.
			Language:  mastery.RouteLanguage(written, types.LanguageFromContextOrDefault(ctx)),
			Materials: outline, MustCover: types.MasteryCoverDocuments(request.MustCover),
			Ask: outlineAsk(model, request.Models),
		}
		if revise {
			designRequest.Revision = &mastery.OutlineRevision{
				Request: instructions, Route: s.routeBrief(ctx, tenantID, current.ID),
				Continue: request.Continue,
			}
		}
		design, err = mastery.DesignOutline(ctx, pathID, designRequest)
		if err != nil {
			// The tutor is told only that no route came of it; what the model said
			// or failed with is kept here, as nothing else records it.
			logger.Warnf(ctx, "[Mastery] no route could be designed, session %s, model %s: %v",
				sessionID, model.GetModelID(), err)
			return nil, fmt.Errorf("%w: %w", interfaces.ErrMasteryOutlineUnavailable, err)
		}
		design.Continued = design.Continued || request.Continue
	}

	// A route of its own goes on from the one the session is on: asked for as
	// such, or read as going on by the model the learner's words were put to.
	// The latter was designed under the draft's id before that was read, and is
	// given the ids of the path it is filed at instead.
	own := design.Continued && !request.Restart
	// A draft the learner asked, in their own words, to leave behind was never
	// studied; the route that goes on from it leaves its pages out as though it
	// had been, so the routes that go on from that one leave them out too.
	skippedDraft := own && inPlace
	if own && inPlace {
		pathID = s.newID()
		mastery.ReidentifyModules(design.Modules, pathID)
		inPlace = false
	}
	var path *types.MasteryPath
	if inPlace {
		path, err = s.replaceOutline(ctx, tenantID, current.ID, goal, instructions, materials, design)
	} else {
		lineage := routeLineage{}
		if current != nil {
			switch {
			case own:
				covered := before.Covered
				if skippedDraft {
					covered = mastery.RouteCoverage(progress)
				}
				lineage = routeLineage{continuedFrom: current.ID, coveredBefore: covered}
			default:
				// Designed again, or revised beside the one studied: it goes on
				// from where that one did.
				lineage = progressLineage(progress)
			}
		}
		// A route cut from a learning graph was cut for a program of its own,
		// which its routes go on from.
		lineage.plan = design.Route
		path, err = s.createPath(ctx, tenantID, userID, materials, name, goal, design,
			func() string { return pathID }, lineage)
		if err == nil {
			s.recordOutline(ctx, tenantID, path.ID, design)
		}
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(sessionID) != "" {
		// Should the binding then fail, the path stays as a draft of its own,
		// on no session.
		if err := s.paths.BindSession(ctx, &types.MasteryPathSession{
			SessionID: sessionID, TenantID: tenantID, UserID: userID, PathID: path.ID,
		}); err != nil {
			return nil, err
		}
	}
	return s.pathDesign(ctx, tenantID, userID, path, design, learningGraph)
}

// designFromLearning cuts the route from the learning graph of the knowledge
// base the turn bound: when the turn bound one base and nothing else, and its
// wiki has pages to learn. The route is cut from the graph as it stands —
// built when the base's files last changed — and learningGraph says how it
// stands, for its card: stale when the pages changed since it was built, and
// pending while nothing was built whole yet, whether the route was cut from
// what the build in flight has written or — no page of the graph being there
// to cut from — from the base's outline. Nothing is built or waited for here:
// a route is never designed from a base's files because its graph was not
// ready. The design is nil — with no error — when the route is to be designed
// from a skeleton instead: other material is bound, the wiki holds no page to
// learn, or no route came off the graph. onGraph says whether a graph was
// there to cut from at all. before is the route the conversation is on and the
// routes before it, whose pages the route leaves out (see PlanGraphRoute);
// notRequired names pages the learner said they do not need.
func (s *masteryService) designFromLearning(ctx context.Context, model chat.Chat, models types.MasteryModels,
	pathID, goal, instructions string, materials *designMaterials, before *mastery.RouteBefore, notRequired []string,
) (design *mastery.DesignedOutline, learningGraph string, onGraph bool, err error) {
	if s.learning == nil || len(materials.Bases) != 1 || len(materials.Sources) != 1 {
		return nil, "", false, nil
	}
	base := materials.Bases[0]
	graph, standing, err := s.learning.RouteGraph(ctx, base.ID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the learning graph of knowledge base %s could not be read, so the route "+
			"will be designed from its skeleton: %v", base.ID, err)
		return nil, "", false, nil
	}
	if graph == nil {
		return nil, standing, false, nil
	}
	candidates, _ := s.learning.Candidates(ctx, base.ID, goal, graph, masteryLearningCandidates)
	pages := map[string]*mastery.LearningPage{}
	for _, page := range graph.Teachable() {
		pages[page.Slug] = page
	}
	language := types.LanguageFromContextOrDefault(ctx)
	plan, err := mastery.PlanGraphRoute(ctx, mastery.GraphPlanRequest{
		PathID: pathID, Goal: goal, Request: instructions,
		Language: language, Graph: graph, Candidates: candidates,
		NotRequired: notRequired, AskTargets: learningAsk(model, models), Before: before,
		// Where the turn's web search is on, the pages are weighed against the
		// syllabus of the goal, looked up on the web once for it.
		Weigh: s.syllabusWeigher(ctx, base, goal, language, pages, masteryAsk(model, models), models.Search),
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", true, ctx.Err()
		}
		logger.Warnf(ctx, "[Mastery] no route could be cut from the learning graph of knowledge base %s, "+
			"model %s: %v", base.ID, model.GetModelID(), err)
		return nil, "", true, nil
	}
	return &mastery.DesignedOutline{
		Modules: plan.Modules, Name: plan.Name, Description: plan.Description, Replies: plan.Replies,
		Learning: plan.Plan, Pages: pages, Continued: plan.SkipCovered,
		Route: plan.Route, LeadsTo: plan.LeadsTo, Reaches: plan.Reaches, LeftOut: plan.LeftOut,
		Weighed: plan.Weighed,
	}, standing, true, nil
}

// routeLineage is where a new route stands to the routes before it: what a
// route designed on from another carries, empty on every other.
type routeLineage struct {
	continuedFrom string
	coveredBefore []string
	// plan is what the routes of a program were cut for, on a route cut from a
	// learning graph.
	plan *mastery.RoutePlan
}

// progressCoveredBefore is the pages the routes before a route covered, as its
// progress keeps them; none on a route that could not be read.
func progressCoveredBefore(progress *mastery.LearningProgress) []string {
	if progress == nil {
		return nil
	}
	return progress.CoveredBefore
}

// progressLineage is a route's standing to the routes before it, for the route
// designed again or revised beside it to carry on.
func progressLineage(progress *mastery.LearningProgress) routeLineage {
	if progress == nil {
		return routeLineage{}
	}
	return routeLineage{continuedFrom: progress.ContinuedFrom, coveredBefore: progress.CoveredBefore, plan: progress.RoutePlan}
}

// learningAsk is how the replies that plan a route cut from a learning graph
// are asked of the model that designs routes: which pages the goal is met by,
// and — on a route that covers a great deal — its milestones and the series of
// each, a few of the last at the same time.
func learningAsk(model chat.Chat, models types.MasteryModels) func(context.Context, string) (string, error) {
	ask := masteryAsk(model, models)
	return func(ctx context.Context, prompt string) (string, error) {
		return ask(ctx, masteryOutlinePurpose, prompt)
	}
}

// ConfirmPath makes the route the session is on studiable: the draft the
// learner confirmed on its card. A route that is already being studied is
// confirmed again harmlessly — a card pressed twice starts nothing twice — and
// anything else is reported as not found rather than started.
func (s *masteryService) ConfirmPath(ctx context.Context, tenantID uint64, _, sessionID string,
) (*types.MasteryPath, error) {
	path, err := s.sessionPath(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if path == nil {
		return nil, ErrMasteryPathNotFound
	}
	if path.Status == types.MasteryPathActive {
		return path, nil
	}
	if path.Status != types.MasteryPathDraft {
		return nil, ErrMasteryPathNotDraft
	}
	return s.ActivatePath(ctx, tenantID, path.UserID, path.ID)
}

// sessionPath is the path the session is bound to: nil when the session is on
// no path, or on one that is gone. Only a session names the path — nothing the
// caller wrote can point at another — so the path is read as the binding's
// own, and its owner is whoever the binding says.
func (s *masteryService) sessionPath(ctx context.Context, tenantID uint64, sessionID string,
) (*types.MasteryPath, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	binding, err := s.paths.GetSessionBinding(ctx, tenantID, sessionID)
	if err != nil || binding == nil {
		return nil, err
	}
	path, err := s.paths.GetPath(ctx, tenantID, binding.PathID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return path, nil
}

// designMaterials resolves what a design reads off. Knowledge bases and
// documents come from what the turn bound; a turn that bound none re-reads the
// path's own. An upload is gone from the conversation by the next turn, so a
// route revised in place keeps the ones it was designed from, read again from
// what they said. A knowledge base or document that is not the tenant's own is
// reported as not found.
func (s *masteryService) designMaterials(ctx context.Context, tenantID uint64,
	path *types.MasteryPath, inPlace bool, bound *types.MasteryMaterials,
) (*designMaterials, error) {
	if bound == nil {
		bound = &types.MasteryMaterials{}
	}
	materials := &designMaterials{Sources: []types.MasterySource{}}
	var storedBases, storedDocuments []string
	// kinds is the kind of each upload by the name it goes under, and kept the
	// uploads the path keeps.
	kinds, kept := map[string]string{}, []types.MasteryText{}
	if path != nil {
		for _, source := range path.SourceList() {
			switch source.Kind {
			case types.MasterySourceKnowledgeBase:
				storedBases = append(storedBases, strings.TrimSpace(source.ID))
			case types.MasterySourceKnowledge:
				storedDocuments = append(storedDocuments, strings.TrimSpace(source.ID))
			case types.MasterySourceAttachment, types.MasterySourceImage:
				if inPlace {
					kinds[source.Label] = source.Kind
					kept = append(kept, types.MasteryText{Name: source.Label})
				}
			}
		}
		if inPlace {
			kept = append(kept, path.PassageList()...)
		}
	}
	bases, documents := bound.KnowledgeBaseIDs, bound.KnowledgeIDs
	if len(bases) == 0 && len(documents) == 0 {
		bases, documents = storedBases, storedDocuments
	}

	seen := map[string]bool{}
	for _, raw := range bases {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		base, err := s.knowledgeBases.GetKnowledgeBaseByID(ctx, id)
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) || (err == nil && base == nil) ||
			(err == nil && base.TenantID != tenantID) {
			return nil, interfaces.ErrMasterySourceNotFound
		}
		if err != nil {
			return nil, err
		}
		seen[id] = true
		materials.Bases = append(materials.Bases, base)
		materials.baseAt = append(materials.baseAt, len(materials.Sources))
		materials.Sources = append(materials.Sources, types.MasterySource{
			Kind: types.MasterySourceKnowledgeBase, ID: base.ID, Label: base.Name,
		})
	}
	for _, raw := range documents {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] || s.knowledge == nil {
			continue
		}
		document, err := s.knowledge.GetKnowledgeByID(ctx, id)
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && document == nil) {
			return nil, interfaces.ErrMasterySourceNotFound
		}
		if err != nil {
			return nil, err
		}
		seen[id] = true
		materials.Documents = append(materials.Documents, document)
		materials.documentAt = append(materials.documentAt, len(materials.Sources))
		materials.Sources = append(materials.Sources, types.MasterySource{
			Kind: types.MasterySourceKnowledge, ID: document.ID, Label: documentTitle(document),
			KnowledgeBaseID: strings.TrimSpace(document.KnowledgeBaseID),
		})
	}

	// The uploads of this turn: a file by the name it was sent under, an image
	// by the name the turn gave it.
	bind := func(kind, name, content string) {
		name = strings.TrimSpace(name)
		// What the path already knows a name as stays that.
		if _, known := kinds[name]; !known {
			kinds[name] = kind
		}
		kept = append(kept, types.MasteryText{Name: name, Content: content})
	}
	for _, file := range bound.Attachments {
		bind(types.MasterySourceAttachment, file.Name, file.Content)
	}
	for _, image := range bound.Images {
		bind(types.MasterySourceImage, image.Name, image.Content)
	}
	files := joinUploads(kept)
	materials.uploadAt = len(materials.Sources)
	for _, file := range files {
		kind := kinds[file.Name]
		if kind == "" {
			kind = types.MasterySourceAttachment
		}
		materials.Sources = append(materials.Sources, types.MasterySource{Kind: kind, Label: file.Name})
	}
	materials.Passages = cutPassages(files)
	return materials, nil
}

// readImages is the turn's material with its images read: one that no vision
// model has described is shown to the model that designs the route, when that
// one can see. An image nobody can read stays as it is — the design goes on
// without what it shows, and a route from such images alone is refused as
// unreadable.
func (s *masteryService) readImages(ctx context.Context, model chat.Chat,
	models types.MasteryModels, bound *types.MasteryMaterials,
) *types.MasteryMaterials {
	if bound == nil || len(bound.Images) == 0 || !s.seesImages(ctx, model) {
		return bound
	}
	read := *bound
	read.Images = append([]types.MasteryImage{}, bound.Images...)
	call := models.ImageCall(masteryImageCall)
	for i := range read.Images {
		if read.Images[i].Content != "" || read.Images[i].URL == "" {
			continue
		}
		reply, err := model.Chat(types.WithLLMCallMetadata(ctx, masteryImagePurpose, ""), []chat.Message{{
			Role: "user", Content: masteryImagePrompt(types.LanguageFromContextOrDefault(ctx)),
			Images: []string{read.Images[i].URL},
		}}, &chat.ChatOptions{Temperature: call.Temperature, MaxTokens: call.MaxTokens})
		if err != nil || reply == nil {
			logger.Warnf(ctx, "[Mastery] image %d could not be read by the model that designs routes: %v", i, err)
			continue
		}
		read.Images[i].Content = strings.TrimSpace(reply.Content)
	}
	return &read
}

// seesImages reports whether the model can be shown an image.
func (s *masteryService) seesImages(ctx context.Context, model chat.Chat) bool {
	info, err := s.models.GetModelByID(ctx, model.GetModelID())
	return err == nil && info != nil && info.Parameters.SupportsVision
}

// masteryImagePrompt asks for what an image holds as material a route is
// designed from, written in the language of the request.
func masteryImagePrompt(language string) string {
	if strings.HasPrefix(strings.ToLower(language), "zh") {
		return "请如实、完整地描述这张图片里可供学习的内容：文字、公式、表格、图示各自说了什么。只输出描述，用简体中文。"
	}
	return "Describe faithfully and completely what this image holds that someone could study: the text, formulas, " +
		"tables and diagrams, and what each of them says. Write the description only, in English."
}

// documentTitle is a document as the learner knows it: its title, else the
// file it was uploaded as.
func documentTitle(document *types.Knowledge) string {
	if title := strings.TrimSpace(document.Title); title != "" {
		return title
	}
	return strings.TrimSpace(document.FileName)
}

// joinUploads is uploads by the name they went under: a file the path keeps as
// several passages, and the same file bound again, read as one.
func joinUploads(uploads []types.MasteryText) []types.MasteryText {
	joined := []types.MasteryText{}
	at := map[string]int{}
	for _, upload := range uploads {
		name := strings.TrimSpace(upload.Name)
		if index, ok := at[name]; ok {
			joined[index].Content = strings.TrimSpace(joined[index].Content + "\n\n" + upload.Content)
			continue
		}
		at[name] = len(joined)
		joined = append(joined, types.MasteryText{Name: name, Content: strings.TrimSpace(upload.Content)})
	}
	return joined
}

// cutPassages is what a design is shown of the files the learner uploaded:
// each cut into passages spread from its first to its last, so a route is read
// off the whole of a document and not only its opening. The engine's excerpt
// count and rune total are split evenly between the files, so one long file
// does not take all of it. Nothing comes of a file that said nothing.
func cutPassages(files []types.MasteryText) []types.MasteryText {
	if len(files) == 0 {
		return nil
	}
	perFile := max(1, min(masteryAttachmentExcerpts, mastery.OutlineMaxExcerpts/len(files)))
	runesPerFile := max(1, mastery.OutlineMaxTotalRunes/len(files))
	limit := max(1, min(masteryAttachmentExcerptRunes, runesPerFile/perFile))
	passages := []types.MasteryText{}
	for _, file := range files {
		for _, text := range spreadPassages(file.Content, perFile, limit) {
			passages = append(passages, types.MasteryText{Name: file.Name, Content: text})
		}
	}
	return passages
}

// spreadPassages cuts text into passages of at most limit runes and keeps up
// to count of them. What fits is cut consecutively; what does not keeps its
// first passage, its last, and the rest evenly between.
func spreadPassages(text string, count, limit int) []string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 || count < 1 || limit < 1 {
		return nil
	}
	if len(runes) <= limit*count {
		passages := []string{}
		for start := 0; start < len(runes); start += limit {
			passages = append(passages, passageAt(runes, start, limit))
		}
		return passages
	}
	passages := make([]string, 0, count)
	for i := 0; i < count; i++ {
		start := 0
		if count > 1 {
			start = (len(runes) - limit) * i / (count - 1)
		}
		passages = append(passages, passageAt(runes, start, limit))
	}
	return passages
}

// passageAt is the passage that starts at start. One that ends before the text
// does ends at its last line break, so a passage stops between lines rather
// than in the middle of one.
func passageAt(runes []rune, start, limit int) string {
	end := min(len(runes), start+limit)
	if tail := max(start, end-limit/4); end < len(runes) && tail < end {
		if cut := strings.LastIndex(string(runes[tail:end]), "\n"); cut >= 0 {
			end = tail + cut
		}
	}
	return strings.TrimSpace(string(runes[start:end]))
}

// groundMaterials is what the sources offer a route for the goal: what every
// knowledge base holds, the passages retrieval finds for the goal, and the
// text of what was uploaded. Every way of reading a material is optional, and
// no failure of one is the design's: a material that cannot be read is marked
// so on its source and left out of what the model is handed — the route is
// designed without it, and says so — as upstream marks a source unavailable
// when its grounding fails, rather than discarding the learner's other
// material. The documents the model is handed are the ones the route is
// measured against: each material's, under its name.
func (s *masteryService) groundMaterials(ctx context.Context, tenantID uint64,
	materials *designMaterials, goal string,
) mastery.OutlineMaterials {
	out := mastery.OutlineMaterials{}
	// unreadable marks the source at at as a material this design could not
	// read, and notes it for the design.
	unreadable := func(at int, reason string) {
		source := &materials.Sources[at]
		source.Unavailable, source.UnavailableReason = true, reason
		out.Unavailable = append(out.Unavailable, mastery.OutlineUnavailable{
			Kind: source.Kind, ID: source.ID, Label: source.Label, Reason: reason,
		})
	}
	// A library is a knowledge base bound whole: what it holds, where its
	// source stands, and — once read — whether it could be, why not, and
	// where its documents are among those the route accounts for.
	type library struct {
		base *types.KnowledgeBase
		at   int
		// names are the documents in use, each by its title; themes is the
		// skeleton its concept pages make.
		names  []string
		themes []mastery.OutlineTheme
		// readable says the route could be designed from it, and reason why
		// not; source is where its documents stand among the sources once it
		// is read, and -1 while they are nowhere.
		readable bool
		source   int
		reason   string
	}
	// A pick is a document the learner named one by one; a shelf is the ones
	// out of one knowledge base, searched together.
	type pick struct {
		id, title string
		at        int
		// held is the library it was named out of, when that was bound whole.
		held *library
	}
	type shelf struct {
		base  *types.KnowledgeBase
		picks []pick
	}

	whole := map[string]*library{}
	libraries := []*library{}
	for i, base := range materials.Bases {
		held := &library{base: base, at: materials.baseAt[i], source: -1}
		if s.knowledge != nil {
			documents, err := s.knowledge.ListKnowledgeByKnowledgeBaseID(ctx, base.ID)
			if err != nil {
				logger.Warnf(ctx, "[Mastery] the documents of knowledge base %s could not be listed: %v",
					base.ID, err)
			} else {
				held.names = documentNames(documents)
			}
		}
		if s.wikiPages != nil {
			graph, err := s.wikiPages.GetGraph(ctx, &types.WikiGraphRequest{
				KnowledgeBaseID: base.ID, Types: []string{types.WikiPageTypeConcept},
			})
			if err != nil {
				logger.Warnf(ctx, "[Mastery] the concept pages of knowledge base %s could not be read: %v",
					base.ID, err)
			} else {
				held.themes = conceptThemes(graph)
			}
		}
		whole[base.ID] = held
		libraries = append(libraries, held)
	}
	var shelves []*shelf
	byBase, inLibrary := map[string]*shelf{}, []pick{}
	for i, document := range materials.Documents {
		one := pick{id: document.ID, title: documentTitle(document), at: materials.documentAt[i]}
		// A base bound whole already reaches the documents it holds, so the ones
		// named out of it are not searched again on their own.
		if held, bound := whole[document.KnowledgeBaseID]; bound {
			one.held = held
			inLibrary = append(inLibrary, one)
			continue
		}
		found := byBase[document.KnowledgeBaseID]
		if found == nil {
			base, err := s.knowledgeBases.GetKnowledgeBaseByID(ctx, document.KnowledgeBaseID)
			if err != nil || base == nil || base.TenantID != tenantID {
				logger.Warnf(ctx, "[Mastery] the base of document %s could not be read: %v", document.ID, err)
				// Nothing is there to search for it, so nothing of it is read.
				unreadable(one.at, mastery.OutlineUnreadableReason)
				continue
			}
			found = &shelf{base: base}
			byBase[document.KnowledgeBaseID] = found
			shelves = append(shelves, found)
		}
		found.picks = append(found.picks, one)
	}

	// Every source gets its share of the passages, so the first one listed
	// does not take them all.
	share := max(1, masteryOutlinePassages/max(1, len(libraries)+len(shelves)))
	sources := []mastery.OutlineSource{}
	for _, held := range libraries {
		excerpts, err := s.goalExcerpts(ctx, held.base, goal, nil, share)
		switch {
		case err != nil:
			// Retrieval did not answer: nothing of it was read, so neither its
			// documents nor its concept pages are handed to the route.
			held.reason = mastery.OutlineUnreadableReason
			unreadable(held.at, held.reason)
		case len(excerpts) == 0 && len(held.names) == 0 && len(held.themes) == 0:
			held.reason = mastery.OutlineUnretrievedReason
			unreadable(held.at, held.reason)
		default:
			held.readable = true
			out.Excerpts = append(out.Excerpts, excerpts...)
			out.Themes = append(out.Themes, held.themes...)
			if out.KnowledgeBaseDescription == "" {
				out.KnowledgeBaseDescription = held.base.Description
			}
			if len(held.names) > 0 {
				held.source = len(sources)
				sources = append(sources, mastery.OutlineSource{Label: held.base.Name, Documents: held.names})
			}
		}
	}
	for _, found := range shelves {
		ids, titles := []string{}, []string{}
		for _, one := range found.picks {
			ids, titles = append(ids, one.id), append(titles, one.title)
		}
		excerpts, err := s.goalExcerpts(ctx, found.base, goal, ids, share)
		if err != nil {
			for _, one := range found.picks {
				unreadable(one.at, mastery.OutlineUnreadableReason)
			}
			continue
		}
		out.Excerpts = append(out.Excerpts, excerpts...)
		sources = append(sources, mastery.OutlineSource{Label: found.base.Name, Documents: titles})
	}
	// listed says whether a base's documents name one.
	listed := func(names []string, name string) bool {
		for _, candidate := range names {
			if candidate == name {
				return true
			}
		}
		return false
	}
	for _, one := range inLibrary {
		switch {
		case !one.held.readable:
			// Reading it was its base's to do, and the base could not be read.
			unreadable(one.at, one.held.reason)
		case !listed(one.held.names, one.title):
			// Off the base's list, and still a document the learner named: the
			// route accounts for it.
			sources[one.held.source].Documents = append(sources[one.held.source].Documents, one.title)
		}
	}

	// What was uploaded leads: it is the material the learner put in front of
	// the route themselves.
	uploaded := make([]mastery.OutlineExcerpt, 0, len(materials.Passages)+len(out.Excerpts))
	for _, passage := range materials.Passages {
		uploaded = append(uploaded, mastery.OutlineExcerpt{Title: passage.Name, Text: passage.Content})
	}
	out.Excerpts = append(uploaded, out.Excerpts...)
	said := func(name string) bool {
		for _, passage := range materials.Passages {
			if passage.Name == name {
				return true
			}
		}
		return false
	}
	for i, source := range materials.Sources[materials.uploadAt:] {
		if !said(source.Label) {
			// An upload nothing could be read of is not a document the route
			// accounts for.
			unreadable(materials.uploadAt+i, mastery.OutlineUnreadableReason)
			continue
		}
		if source.Kind == types.MasterySourceAttachment {
			sources = append(sources, mastery.OutlineSource{Label: source.Label, Documents: []string{source.Label}})
		}
	}

	// The route is designed from the bases that could be read; with none, it
	// is designed from what the learner bound, named as they bound it.
	known := []string{}
	for _, held := range libraries {
		if held.readable {
			known = append(known, held.base.Name)
		}
	}
	if len(known) == 0 {
		for _, source := range materials.Sources {
			if source.Kind != types.MasterySourceKnowledgeBase && !source.Unavailable {
				known = append(known, source.Label)
			}
		}
	}
	out.Sources = sources
	for _, source := range sources {
		out.Documents = append(out.Documents, source.Documents...)
	}
	out.KnowledgeBaseName = strings.Join(known, " / ")
	return out
}

// opening is the learner's own words a route is cut from: what they wrote in
// the turn that asked for it, when that carries a problem and their attempt;
// else the opening the path kept as it was designed — a route designed again
// from a card's button is still cut from that attempt. path is the route's
// session on, nil on a conversation that is on none.
func (s *masteryService) opening(ctx context.Context, tenantID uint64, path *types.MasteryPath, written string,
) string {
	if message := strings.TrimSpace(written); mastery.CarriesAttempt(message) {
		return message
	}
	if path == nil {
		return ""
	}
	progress, err := s.LoadState(ctx, tenantID, path.ID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the route could not be read for what the learner wrote, path %s: %v",
			path.ID, err)
		return ""
	}
	return progress.Opening
}

// replaceOutline installs a new route on a draft: the one revision of an
// outline the tutor's session can ask for. Nothing was studied on the path,
// so nothing of the previous route is kept. request is what the learner asked
// to have changed, read together with the goal for how they now want to be
// taught.
func (s *masteryService) replaceOutline(ctx context.Context, tenantID uint64, pathID, goal, request string,
	materials *designMaterials, design *mastery.DesignedOutline,
) (*types.MasteryPath, error) {
	objectives := 0
	for _, module := range design.Modules {
		objectives += len(module.KnowledgePoints)
	}
	err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		if tx.Path().Status != types.MasteryPathDraft {
			return ErrMasteryPathNotDraft
		}
		// The path opens on the first of the new route's modules, as a route
		// installed on a path that had none does.
		mastery.ReplaceModules(tx.Progress(), design.Modules)
		tx.Progress().CurrentModuleID, tx.Progress().CurrentKpIndex = design.Modules[0].ID, 0
		tx.Progress().PrerequisiteGating = design.Learning != nil
		// Laid out again, the route is cut for a program of its own again.
		tx.Progress().RoutePlan = design.Route
		if design.Opening != "" {
			tx.Progress().Opening = design.Opening
		}
		// What the new route learned of the problem and of the learner's try
		// at it; a route designed with no analysis keeps what the last one held.
		written := tx.Progress().Opening
		mastery.KeepWorkedAnswers(tx.Progress(), written, design.Analysis)
		tx.Progress().SetTeachingStrategyFrom(goal + "\n" + request)
		tx.Progress().SetLearnerLanguageFrom(written + "\n" + goal + "\n" + request)
		path := tx.Path()
		path.Goal, path.Description = goal, design.Description
		path.SetSources(materials.Sources)
		path.SetPassages(materials.Passages)
		tx.Emit("path.modules_revision_committed", map[string]any{
			"mode": "replace", "module_count": len(design.Modules), "knowledge_point_count": objectives,
		}, "", "")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.paths.GetPath(ctx, tenantID, pathID)
}

// routeBrief is the route a path holds, as a revision of it is shown it. A
// route that cannot be read is revised without it: the request still says
// what to change.
func (s *masteryService) routeBrief(ctx context.Context, tenantID uint64, pathID string) string {
	progress, err := s.paths.LoadState(ctx, tenantID, pathID)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the route of path %s could not be read for a revision: %v", pathID, err)
		return "[]"
	}
	return mastery.RouteBrief(progress)
}

// pathDesign is a designed path as its card reads it: the path with its
// outline, what the design could not place or read, and how the knowledge
// base's learning graph stood when the route was designed.
func (s *masteryService) pathDesign(ctx context.Context, tenantID uint64, userID string,
	path *types.MasteryPath, design *mastery.DesignedOutline, learningGraph string,
) (*types.MasteryPathDesign, error) {
	view, err := s.DescribePath(ctx, tenantID, userID, path.ID)
	if err != nil {
		return nil, err
	}
	unplaced := design.UnplacedThemes
	if unplaced == nil {
		unplaced = []string{}
	}
	discarded := make([]types.MasteryDiscardedModule, 0, len(design.Discarded))
	for _, module := range design.Discarded {
		discarded = append(discarded, types.MasteryDiscardedModule{Index: module.Index, Reason: module.Reason})
	}
	unavailable := []types.MasterySource{}
	for _, source := range path.SourceList() {
		if source.Unavailable {
			unavailable = append(unavailable, source)
		}
	}
	return &types.MasteryPathDesign{
		MasteryPathView: view, UnplacedThemes: unplaced,
		DiscardedModules: discarded, Coverage: masteryCoverage(design.Coverage),
		UnavailableSources: unavailable, Learning: masteryLearning(design),
		LearningGraph: learningGraph,
		Continuation:  s.continuationOf(ctx, tenantID, path.ID),
	}, nil
}

// continuationOf is how a path stands to the route it goes on from, as its
// card tells of it: nil on a route that goes on from none.
func (s *masteryService) continuationOf(ctx context.Context, tenantID uint64, pathID string,
) *types.MasteryContinuation {
	progress, err := s.LoadState(ctx, tenantID, pathID)
	if err != nil || progress == nil || progress.ContinuedFrom == "" {
		return nil
	}
	continuation := &types.MasteryContinuation{
		FromPathID: progress.ContinuedFrom, CoveredPages: len(progress.CoveredBefore),
	}
	if from, err := s.paths.GetPath(ctx, tenantID, progress.ContinuedFrom); err == nil && from != nil {
		continuation.FromName = from.Name
	}
	return continuation
}

// masteryLearning is a route's learning graph as its card reads it: nil for a
// route designed from a skeleton.
func masteryLearning(design *mastery.DesignedOutline) *types.MasteryLearningRoute {
	plan := design.Learning
	if plan == nil {
		return nil
	}
	page := func(slug string) types.MasteryPageRef {
		return types.MasteryPageRef{Slug: slug, Title: planTitle(design.Pages, slug)}
	}
	route := &types.MasteryLearningRoute{
		Targets: []types.MasteryPageRef{}, Layers: plan.Layers,
		Relations: []types.MasteryPageRelation{}, Omitted: []types.MasteryPageRef{},
	}
	for _, slug := range plan.Targets {
		route.Targets = append(route.Targets, page(slug))
	}
	for _, relation := range plan.Relations {
		route.Relations = append(route.Relations, types.MasteryPageRelation{
			Source: relation.Source, Target: relation.Target, Rationale: relation.Rationale,
		})
	}
	for _, slug := range plan.Omitted {
		route.Omitted = append(route.Omitted, page(slug))
	}
	// Where the route is going: the page the path leads to, the stops of the
	// mainline it reaches, and the pages the learner said they do not need.
	route.LeadsTo = design.LeadsTo
	for _, stop := range design.Reaches {
		route.Stops = append(route.Stops, types.MasteryPageRef{Slug: stop.Slug, Title: stop.Title})
	}
	for _, left := range design.LeftOut {
		route.LeftOut = append(route.LeftOut, types.MasteryPageRef{Slug: left.Slug, Title: left.Title})
	}
	route.Weighed = design.Weighed
	return route
}

// planTitle is a page's title as a route's card names it.
func planTitle(pages map[string]*mastery.LearningPage, slug string) string {
	if page := pages[slug]; page != nil && page.Title != "" {
		return page.Title
	}
	return slug
}

// masteryCoverage is a design's coverage as its card reads it: nil when the
// route was shown no document to account for.
func masteryCoverage(coverage *mastery.OutlineCoverage) *types.MasteryCoverage {
	if coverage == nil {
		return nil
	}
	shown := &types.MasteryCoverage{
		Documents: coverage.Documents, Covered: coverage.Covered, Reported: coverage.Reported,
		Missing: []types.MasteryMissingDocument{},
	}
	for _, missing := range coverage.Missing {
		shown.Missing = append(shown.Missing,
			types.MasteryMissingDocument{Label: missing.Label, Document: missing.Document})
	}
	return shown
}
