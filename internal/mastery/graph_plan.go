package mastery

import (
	"context"
	"errors"
	"sort"
)

// Cutting a route from a learning graph. Which pages a goal is met by is the
// model's one say about a small route — everything after it is read off the
// graph: what those pages need first, the order they come in, the modules they
// are cut into and the objectives each page is cut into. A route that covers a
// great deal is planned the way a project is broken down, milestones first
// (see planByMilestones).

// MaxGraphCandidates is how many pages a goal is put to the model beside the
// search's findings: every page the wiki can teach, for a goal may be as
// large as the whole material.
const MaxGraphCandidates = 200

// MaxGraphFallbackTargets is how many of a search's findings stand for a goal
// the model named no page for.
const MaxGraphFallbackTargets = 3

// ErrGraphNoTargets is a goal no page of the wiki was found to be on.
var ErrGraphNoTargets = errors.New("no page of this wiki is on the goal")

// GraphPlanRequest is a route to cut from a learning graph: the goal, the
// graph, and how to reach the model for the replies that plan it.
type GraphPlanRequest struct {
	PathID string
	Goal   string
	// Request is what the learner asked to change on a route they were shown;
	// empty on a first design.
	Request  string
	Language string
	Graph    *LearningGraph
	// Candidates are the pages the goal may be met by, best first, as a search
	// found them.
	Candidates []string
	// AskTargets is asked what plans the route: which pages the goal is met by
	// and, on a route that covers a great deal, its milestones and the series
	// of each. AskNaming is asked what a route cut in one pass and its modules
	// are called. Either may be nil: the search's findings then stand for the
	// goal, a great deal is cut like any other route, and the pages name the
	// modules.
	AskTargets func(ctx context.Context, prompt string) (string, error)
	AskNaming  func(ctx context.Context, prompt string) (string, error)
}

// GraphPlan is a route cut from a learning graph.
type GraphPlan struct {
	// Targets are the pages the route is for.
	Targets []string
	Plan    *LearningPlan
	Modules []*LearningModule
	// Name and Description are what a model called the route; empty where it
	// did not.
	Name        string
	Description string
	// Replies is how many replies the plan took.
	Replies int
}

// PlanGraphRoute cuts a route from a learning graph for a goal. The pages the
// goal may be met by are put to the model — the search's findings first, then
// every other page that can be learned while there is room — and the route is
// then planned to the pages it chose: by milestones when it covers a great
// deal, in one pass otherwise. A model that cannot be asked, or names
// nothing, leaves the search's findings to stand for the goal.
func PlanGraphRoute(ctx context.Context, request GraphPlanRequest) (*GraphPlan, error) {
	if request.Graph == nil {
		return nil, ErrNoLearningTargets
	}
	pages := map[string]*LearningPage{}
	known := map[string]bool{}
	learnable := request.Graph.Teachable()
	for _, page := range learnable {
		pages[page.Slug] = page
		known[page.Slug] = true
	}
	found := []string{}
	for _, slug := range request.Candidates {
		if pages[slug] != nil && !containsString(found, slug) {
			found = append(found, slug)
		}
	}
	plan := &GraphPlan{Targets: found}
	var materialOrder bool
	// One page to learn is the route, whatever the goal says of it.
	if len(learnable) == 1 {
		plan.Targets = []string{learnable[0].Slug}
	} else {
		plan.Targets, materialOrder = graphTargets(ctx, request, learnable, pages, known, found, &plan.Replies)
	}
	if len(plan.Targets) == 0 {
		return nil, ErrGraphNoTargets
	}
	// A route that covers a great deal is split into milestones first, and
	// planned inside them; its series name its modules, and its split the route.
	if byMilestones := planByMilestones(ctx, request, plan.Targets, pages, &plan.Replies); byMilestones != nil {
		plan.Plan, plan.Name, plan.Description = byMilestones.Plan, byMilestones.Naming.Name, byMilestones.Naming.Description
		modules, err := MaterializePlan(request.PathID, plan.Plan, pages, byMilestones.Modules)
		if err != nil {
			return nil, err
		}
		plan.Modules = modules
		return plan, nil
	}
	route, err := PlanLearningRoute(learnable, request.Graph.Relations,
		PlanOptions{Targets: plan.Targets, MaterialOrder: materialOrder})
	if err != nil {
		return nil, err
	}
	plan.Plan = route
	var naming RouteNaming
	if request.AskNaming != nil {
		if reply, err := request.AskNaming(ctx,
			RouteNamingPrompt(request.Language, request.Goal, route, pages)); err == nil {
			plan.Replies++
			naming = ReadRouteNaming(reply, len(route.Modules))
		}
	}
	plan.Name, plan.Description = naming.Name, naming.Description
	if plan.Modules, err = MaterializePlan(request.PathID, route, pages, naming.Modules); err != nil {
		return nil, err
	}
	return plan, nil
}

// graphTargets is the pages the goal is met by — the model's choice among the
// pages shown, else what the search found — and whether the learner asked to
// follow the material's own order. learnable is every page that can be
// learned; replies counts the reply asked here.
func graphTargets(ctx context.Context, request GraphPlanRequest, learnable []*LearningPage,
	pages map[string]*LearningPage, known map[string]bool, found []string, replies *int,
) ([]string, bool) {
	if request.AskTargets != nil {
		// What the search found comes first; the rest of what can be learned,
		// in the material's order, lets the model widen the goal.
		shown := make([]*LearningPage, 0, MaxGraphCandidates)
		for _, slug := range found {
			shown = append(shown, pages[slug])
		}
		ordered := append([]*LearningPage{}, learnable...)
		sort.SliceStable(ordered, func(i, j int) bool {
			if ordered[i].Order != ordered[j].Order {
				return ordered[i].Order < ordered[j].Order
			}
			return ordered[i].Slug < ordered[j].Slug
		})
		for _, page := range ordered {
			if len(shown) == MaxGraphCandidates {
				break
			}
			if !containsString(found, page.Slug) {
				shown = append(shown, page)
			}
		}
		*replies++
		if reply, err := request.AskTargets(ctx,
			TargetsPrompt(request.Language, request.Goal, request.Request, shown)); err == nil {
			if targets := ReadLearningTargets(reply, known); len(targets) > 0 {
				return targets, ReadMaterialOrder(reply)
			}
		}
	}
	if len(found) > MaxGraphFallbackTargets {
		return found[:MaxGraphFallbackTargets], false
	}
	return found, false
}
