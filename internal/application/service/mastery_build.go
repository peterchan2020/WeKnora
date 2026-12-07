package service

// Building a path: what a knowledge base offers a route, the model that
// designs it, and the draft — the path with its outline — that comes out.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

var (
	// ErrMasteryNoOutlineModel is a workspace with no chat model to design a
	// route with.
	ErrMasteryNoOutlineModel = errors.New("no chat model is available to design a learning route")
	// ErrMasteryOutlineUnavailable is a knowledge base no route could be
	// designed for: the model was asked, and never answered a valid one.
	ErrMasteryOutlineUnavailable = errors.New("no learning route could be designed for this knowledge base")
)

const (
	// masteryOutlinePurpose names the call where model usage is recorded.
	masteryOutlinePurpose = "mastery_outline"
	// masteryOutlineTokens bounds one designed route.
	masteryOutlineTokens = 8192
	// masteryOutlineTemperature keeps a route close to the material it was
	// designed from.
	masteryOutlineTemperature = 0.3
	// masteryOutlinePassages is how many passages are retrieved for the goal,
	// and masteryOutlineThreshold is low enough to let in what merely bears
	// on it: the passages say what the base holds on the goal, and are not
	// an answer to it.
	masteryOutlinePassages  = 16
	masteryOutlineThreshold = 0.2
)

// DraftPath builds a path on a knowledge base around a goal: what the base
// holds is read off it, the model designs a route, and only then is the draft
// created with that route as its outline. A design that comes to nothing
// leaves no path behind.
func (s *masteryService) DraftPath(ctx context.Context, tenantID uint64, userID,
	knowledgeBaseID, name, goal string,
) (*types.MasteryPathDesign, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, ErrMasteryGoalRequired
	}
	knowledgeBaseID = strings.TrimSpace(knowledgeBaseID)
	if knowledgeBaseID == "" {
		return nil, ErrMasteryKnowledgeBaseRequired
	}
	base, err := s.knowledgeBases.GetKnowledgeBaseByID(ctx, knowledgeBaseID)
	if errors.Is(err, repository.ErrKnowledgeBaseNotFound) || (err == nil && base == nil) {
		return nil, ErrMasteryKnowledgeBaseNotFound
	}
	if err != nil {
		return nil, err
	}
	// A path pins its sessions to its knowledge base, so the base has to be
	// this tenant's own.
	if base.TenantID != tenantID {
		return nil, ErrMasteryKnowledgeBaseNotFound
	}

	// The model that designs routes is the one that judges answers: the
	// workspace's utility model.
	model, err := s.judgeModel(ctx, "")
	if errors.Is(err, ErrMasteryNoJudgeModel) {
		return nil, ErrMasteryNoOutlineModel
	}
	if err != nil {
		return nil, err
	}
	topic := mastery.ProvisionalName(goal)
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		topic = trimmed
	}
	pathID := s.newID()
	design, err := mastery.DesignOutline(ctx, pathID, mastery.OutlineRequest{
		Name: topic, Goal: goal, Language: types.LanguageFromContextOrDefault(ctx),
		Materials: s.outlineMaterials(ctx, base, goal), Ask: outlineAsk(model),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMasteryOutlineUnavailable, err)
	}

	path, err := s.createPath(ctx, tenantID, userID, base.ID, name, goal, design,
		func() string { return pathID })
	if err != nil {
		return nil, err
	}
	s.recordOutline(ctx, tenantID, pathID, design)
	view, err := s.DescribePath(ctx, tenantID, userID, path.ID)
	if err != nil {
		return nil, err
	}
	unplaced := design.UnplacedThemes
	if unplaced == nil {
		unplaced = []string{}
	}
	return &types.MasteryPathDesign{MasteryPathView: view, UnplacedThemes: unplaced}, nil
}

// outlineAsk is how a route is asked of the model: the exchange's turns as one
// conversation, a rejected reply left in it for the model to repair.
func outlineAsk(model chat.Chat) func(context.Context, mastery.OutlineExchange) (string, error) {
	return func(ctx context.Context, exchange mastery.OutlineExchange) (string, error) {
		messages := []chat.Message{
			{Role: "system", Content: exchange.System},
			{Role: "user", Content: exchange.User},
		}
		switch {
		case exchange.Retry == "":
		case exchange.Reply != "":
			messages = append(messages,
				chat.Message{Role: "assistant", Content: exchange.Reply},
				chat.Message{Role: "user", Content: exchange.Retry})
		default:
			// Nothing came back to repair: the request is made again, told why.
			messages[len(messages)-1].Content += "\n\n" + exchange.Retry
		}
		return completeJSON(ctx, model, masteryOutlinePurpose, masteryOutlineTemperature,
			masteryOutlineTokens, messages)
	}
}

// outlineMaterials is what the knowledge base offers a route for the goal.
// Every part of it is optional: a base that cannot be read one way is still
// designed from in the others.
func (s *masteryService) outlineMaterials(ctx context.Context, base *types.KnowledgeBase, goal string,
) mastery.OutlineMaterials {
	materials := mastery.OutlineMaterials{
		KnowledgeBaseName: base.Name, KnowledgeBaseDescription: base.Description,
	}
	if s.knowledge != nil {
		documents, err := s.knowledge.ListKnowledgeByKnowledgeBaseID(ctx, base.ID)
		if err != nil {
			logger.Warnf(ctx, "[Mastery] the documents of knowledge base %s could not be listed: %v",
				base.ID, err)
		} else {
			materials.Documents = documentNames(documents)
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
			materials.Themes = conceptThemes(graph)
		}
	}
	materials.Excerpts = s.goalExcerpts(ctx, base, goal)
	return materials
}

// documentNames is the library as a route is handed it: the documents in
// use, each by its title.
func documentNames(documents []*types.Knowledge) []string {
	names := []string{}
	for _, document := range documents {
		// A document is enabled once it is parsed; one that is not is not
		// in the library a tutor can teach from.
		if document == nil || document.EnableStatus != "enabled" {
			continue
		}
		if name := strings.TrimSpace(document.Title); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// conceptThemes is the skeleton a concept-page graph makes. Its links are
// read as undirected, the way the graph view reads them, and its pages are
// the ones the graph view shows: every concept page that is not archived.
func conceptThemes(graph *types.WikiGraphData) []mastery.OutlineTheme {
	if graph == nil {
		return nil
	}
	slugs := make([]string, 0, len(graph.Nodes))
	adjacency := make(map[string][]string, len(graph.Nodes))
	pages := make(map[string]mastery.GraphPage, len(graph.Nodes))
	for _, node := range graph.Nodes {
		slugs = append(slugs, node.Slug)
		adjacency[node.Slug] = []string{}
		pages[node.Slug] = mastery.GraphPage{PageType: node.PageType, Title: node.Title}
	}
	for _, edge := range graph.Edges {
		if edge.Source == edge.Target {
			continue
		}
		if _, linked := adjacency[edge.Source]; !linked {
			continue
		}
		if _, linked := adjacency[edge.Target]; !linked {
			continue
		}
		adjacency[edge.Source] = append(adjacency[edge.Source], edge.Target)
		adjacency[edge.Target] = append(adjacency[edge.Target], edge.Source)
	}
	return mastery.OutlineThemes(slugs, adjacency, pages)
}

// goalExcerpts is what the knowledge base holds on the goal: the passages
// retrieval finds for it, best first. None is required of a base — one with
// no retrievable index, or whose embedding is down, is designed from without.
func (s *masteryService) goalExcerpts(ctx context.Context, base *types.KnowledgeBase, goal string,
) []mastery.OutlineExcerpt {
	if !base.IsVectorEnabled() && !base.IsKeywordEnabled() {
		return nil
	}
	params := types.SearchParams{
		QueryText: goal, KnowledgeBaseIDs: []string{base.ID}, MatchCount: masteryOutlinePassages,
		VectorThreshold: masteryOutlineThreshold, KeywordThreshold: masteryOutlineThreshold,
		DisableVectorMatch: !base.IsVectorEnabled(), DisableKeywordsMatch: !base.IsKeywordEnabled(),
		// The passages are read as they are stored: the chunks around them
		// would only repeat what another passage already says.
		SkipContextEnrichment: true,
	}
	results, err := s.knowledgeBases.HybridSearch(ctx, base.ID, params)
	if err != nil && !params.DisableVectorMatch && base.IsKeywordEnabled() {
		// The goal could not be embedded, or the vector index did not
		// answer: a keyword pass still says what the base holds on it.
		logger.Warnf(ctx, "[Mastery] nothing was retrieved by vector from knowledge base %s, "+
			"trying keywords alone: %v", base.ID, err)
		params.DisableVectorMatch = true
		results, err = s.knowledgeBases.HybridSearch(ctx, base.ID, params)
	}
	if err != nil {
		logger.Warnf(ctx, "[Mastery] nothing could be retrieved from knowledge base %s: %v", base.ID, err)
		return nil
	}
	excerpts := []mastery.OutlineExcerpt{}
	for _, result := range results {
		if result == nil || strings.TrimSpace(result.Content) == "" {
			continue
		}
		excerpts = append(excerpts, mastery.OutlineExcerpt{
			Title: result.KnowledgeTitle, Text: result.Content,
		})
	}
	return excerpts
}

// recordOutline commits the outline as its own revision, the way a route
// revised later on is: path.modules_revision_committed. The route itself went
// in with the path, so a store that refuses to record the commit keeps it.
func (s *masteryService) recordOutline(ctx context.Context, tenantID uint64, pathID string,
	design *mastery.DesignedOutline,
) {
	objectives := 0
	for _, module := range design.Modules {
		objectives += len(module.KnowledgePoints)
	}
	err := s.paths.Mutate(ctx, tenantID, pathID, func(tx interfaces.MasteryPathTx) error {
		tx.Emit("path.modules_revision_committed", map[string]any{
			"mode": "replace", "module_count": len(design.Modules), "knowledge_point_count": objectives,
		}, "", "")
		return nil
	})
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the outline of path %s was stored but its commit was not recorded: %v",
			pathID, err)
	}
}

// DescribePath reads one of the user's paths with its outline.
func (s *masteryService) DescribePath(ctx context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPathView, error) {
	path, err := s.GetPath(ctx, tenantID, userID, pathID)
	if err != nil {
		return nil, err
	}
	progress, err := s.paths.LoadState(ctx, tenantID, pathID)
	if err != nil {
		return nil, err
	}
	return masteryPathView(path, progress), nil
}

// DescribePaths reads the user's paths with their outlines, newest first. A
// path whose aggregate does not decode is listed without its outline: one
// damaged row does not hide the rest.
func (s *masteryService) DescribePaths(ctx context.Context, tenantID uint64, userID string,
) ([]*types.MasteryPathView, error) {
	paths, err := s.ListPaths(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	views := make([]*types.MasteryPathView, 0, len(paths))
	for _, path := range paths {
		progress := &mastery.LearningProgress{}
		if err := json.Unmarshal([]byte(path.State), progress); err != nil {
			logger.Warnf(ctx, "[Mastery] the outline of path %s does not decode: %v", path.ID, err)
			progress = nil
		}
		views = append(views, masteryPathView(path, progress))
	}
	return views, nil
}

// masteryPathView is a path as the learner reads it: its row, with the
// outline its aggregate holds and none of the progress on it.
func masteryPathView(path *types.MasteryPath, progress *mastery.LearningProgress) *types.MasteryPathView {
	view := &types.MasteryPathView{
		ID: path.ID, Name: path.Name, Goal: path.Goal, Description: path.Description,
		Status: path.Status, KnowledgeBaseID: path.KnowledgeBaseID,
		Modules: []types.MasteryModuleView{}, Revision: path.Revision,
		CreatedAt: path.CreatedAt, UpdatedAt: path.UpdatedAt,
	}
	if progress == nil {
		return view
	}
	for _, module := range progress.Modules {
		shown := types.MasteryModuleView{
			ID: module.ID, Name: module.Name, Order: module.Order, Objective: module.Objective,
			KnowledgePoints: []types.MasteryObjectiveView{},
		}
		for _, point := range module.KnowledgePoints {
			shown.KnowledgePoints = append(shown.KnowledgePoints, types.MasteryObjectiveView{
				ID: point.ID, Name: point.Name, Type: string(point.Type),
			})
		}
		view.Modules = append(view.Modules, shown)
	}
	return view
}
