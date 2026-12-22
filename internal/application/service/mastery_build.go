package service

// Building a path: the model that designs a route, and what a knowledge base
// offers one. Designing a route inside the conversation — from whatever the
// learner bound — is in mastery_design.go.

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// masteryOutlinePurpose names the call where model usage is recorded.
	masteryOutlinePurpose = "mastery_outline"
	// masteryOutlineTokens bounds one designed route.
	masteryOutlineTokens = 8192
	// masteryOutlineTemperature keeps a route close to the material it was
	// designed from.
	masteryOutlineTemperature = 0.3
	// masteryOutlinePassages is how many passages are retrieved for the goal
	// across every source, and masteryOutlineThreshold is low enough to let in
	// what merely bears on it: the passages say what the material holds on the
	// goal, and are not an answer to it.
	masteryOutlinePassages  = 16
	masteryOutlineThreshold = 0.2
	// masteryLearningCandidates is how many pages the wiki's search is asked
	// for on a goal.
	masteryLearningCandidates = 20
)

// masteryOutlineCall is how a route is asked of its model as shipped: what an
// agent's own settings are read over (types.MasteryModels.OutlineCall).
var masteryOutlineCall = types.MasteryCall{
	Temperature: masteryOutlineTemperature, MaxTokens: masteryOutlineTokens,
}

// DraftPath builds a path on a knowledge base around a goal and returns the
// draft with its outline. The base is the whole of the material; a route from
// what a conversation bound instead is DesignPath. mustCover names documents a
// previous route left out, for this one to give a region to.
func (s *masteryService) DraftPath(ctx context.Context, tenantID uint64, userID,
	knowledgeBaseID, name, goal string, mustCover []string,
) (*types.MasteryPathDesign, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, ErrMasteryGoalRequired
	}
	knowledgeBaseID = strings.TrimSpace(knowledgeBaseID)
	if knowledgeBaseID == "" {
		return nil, ErrMasteryKnowledgeBaseRequired
	}
	return s.DesignPath(ctx, tenantID, userID, "", types.MasteryDesignRequest{
		Goal: goal, Name: name, MustCover: mustCover,
		Materials: &types.MasteryMaterials{KnowledgeBaseIDs: []string{knowledgeBaseID}},
	})
}

// outlineAsk is how a route is asked of the model: the exchange's turns as one
// conversation, a rejected reply left in it for the model to repair, asked of
// it as the agent's settings say.
func outlineAsk(model chat.Chat, models types.MasteryModels) func(context.Context, mastery.OutlineExchange) (string, error) {
	call := models.OutlineCall(masteryOutlineCall)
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
		return completeJSON(ctx, model, masteryOutlinePurpose, call, messages)
	}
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

// goalExcerpts is what a knowledge base holds on the goal: the passages
// retrieval finds for it, best first, at most matchCount of them. Only the
// documents named are searched when any is. None is required of a base — one
// with nothing on the goal is designed from without. A base retrieval cannot
// answer at all is reported: the error says so, as upstream's grounding fails
// a source it could not read.
func (s *masteryService) goalExcerpts(ctx context.Context, base *types.KnowledgeBase, goal string,
	knowledgeIDs []string, matchCount int,
) ([]mastery.OutlineExcerpt, error) {
	if !base.IsVectorEnabled() && !base.IsKeywordEnabled() {
		return nil, nil
	}
	params := types.SearchParams{
		QueryText: goal, KnowledgeBaseIDs: []string{base.ID}, MatchCount: matchCount,
		VectorThreshold: masteryOutlineThreshold, KeywordThreshold: masteryOutlineThreshold,
		DisableVectorMatch: !base.IsVectorEnabled(), DisableKeywordsMatch: !base.IsKeywordEnabled(),
		// The passages are read as they are stored: the chunks around them
		// would only repeat what another passage already says.
		SkipContextEnrichment: true,
	}
	if len(knowledgeIDs) > 0 {
		params.KnowledgeIDs = knowledgeIDs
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
		return nil, err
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
	return excerpts, nil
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
	sources := path.SourceList()
	if sources == nil {
		sources = []types.MasterySource{}
	}
	view := &types.MasteryPathView{
		ID: path.ID, Name: path.Name, Goal: path.Goal, Status: path.Status,
		KnowledgeBaseID: path.KnowledgeBaseID, Sources: sources,
		Modules: []types.MasteryModuleView{}, Revision: path.Revision,
		CreatedAt: path.CreatedAt, UpdatedAt: path.UpdatedAt,
	}
	if progress == nil {
		view.Description = path.Description
		return view
	}
	// What the learner reads of a route is read against the keys it keeps
	// private, here as everywhere: a stored text that states one is shown
	// without the sentences that say it (see mastery.SafeText).
	view.Description = progress.SafeText(path.Description)
	for _, module := range progress.Modules {
		shown := types.MasteryModuleView{
			ID: module.ID, Name: progress.SafeName(module.Name, progress.ModuleFallback()),
			Order: module.Order, Objective: progress.SafeText(module.Objective),
			Layer: module.Layer, Stage: progress.SafeText(module.Stage),
			StageGoal:       progress.SafeText(module.StageGoal),
			KnowledgePoints: []types.MasteryObjectiveView{},
		}
		seen := map[string]bool{}
		for _, point := range module.KnowledgePoints {
			// As it was before objectives had pages: nothing is added to an
			// objective that needs none first.
			objective := types.MasteryObjectiveView{
				ID: point.ID, Name: progress.SafeName(point.Name, progress.ObjectiveFallback()),
				Type:          string(point.Type),
				Evidence:      point.Evidence,
				Prerequisites: append([]string(nil), point.PrerequisiteIDs...),
			}
			if requirement := point.Requirement(); requirement != mastery.RequirementMaster {
				objective.Requirement = string(requirement)
			}
			if point.Page != nil {
				objective.Page = &types.MasteryObjectivePage{
					Slug: point.Page.Slug, Title: point.Page.Title, Idea: progress.SafeText(point.Page.Idea),
				}
				if !seen[point.Page.Slug] {
					seen[point.Page.Slug] = true
					shown.Pages = append(shown.Pages,
						types.MasteryPageRef{Slug: point.Page.Slug, Title: point.Page.Title})
				}
			}
			shown.KnowledgePoints = append(shown.KnowledgePoints, objective)
		}
		view.Modules = append(view.Modules, shown)
	}
	return view
}
