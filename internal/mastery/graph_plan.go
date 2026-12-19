package mastery

import (
	"context"
	"errors"
	"sort"
)

// Cutting routes from a learning graph. Which pages a goal is met by is the
// model's one say about a route — on a first design — and everything after it
// is read off the graph: the program of everything to learn for that goal (see
// graph_program.go), the stretch of it a route holds, the milestones the
// stretch is split into, the modules they are cut into and the objectives each
// page is cut into. A model is asked no more than what to call the route and
// what each of its milestones is done by. A route that goes on from one the
// learner already has is the next stretch of the same program, and is not asked
// which pages it is for; only one designed again is, to choose among what comes
// next.

// MaxGraphCandidates is how many pages a goal is put to the model beside the
// search's findings: every page the wiki can teach, for a goal may be as
// large as the whole material.
const MaxGraphCandidates = 200

// MaxGraphFallbackTargets is how many of a search's findings stand for a goal
// the model named no page for.
const MaxGraphFallbackTargets = 3

// ErrGraphNoTargets is a goal no page of the wiki was found to be on.
var ErrGraphNoTargets = errors.New("no page of this wiki is on the goal")

// RouteBefore is the route a design goes on from, as choosing the route's
// pages is told of it: what the learner already has.
type RouteBefore struct {
	// Name and Progress are the route the conversation is on, as its digest
	// renders them: Digest, left empty here, is rendered from them over the
	// pages of the graph.
	Name     string
	Progress *LearningProgress
	// Digest is that route and the routes before it, as RouteDigest renders
	// them.
	Digest string
	// Covered are the pages of those routes, by slug.
	Covered []string
	// Plan is what the route was cut for (see RoutePlan), where it was cut
	// from a learning graph: the route that goes on from it is the next
	// stretch of the same program. Nil for a route cut before there were
	// programs, and for one designed from a skeleton.
	Plan *RoutePlan
	// Continue says the route goes on from where they end — the learner asked
	// to skip them — rather than changing the route itself.
	Continue bool
	// Redesign says a route that goes on is designed again: its own pages are
	// this design's to lay out again, so what comes next is put to the model to
	// choose from, where a route that simply goes on takes the next stretch.
	Redesign bool
	// Revised says the route shown is the one being changed in place: its own
	// pages are this design's to lay out again — had is only what the routes
	// before it covered — and may be picked again.
	Revised bool
}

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
	// Before is the route the conversation is on and the routes before it,
	// when there are any; nil on a first design.
	Before *RouteBefore
	// Candidates are the pages the goal may be met by, best first, as a search
	// found them.
	Candidates []string
	// Syllabus weighs pages against the standard syllabus of the goal, found
	// on the web where the learner allowed the search; nil without. It draws
	// the program's mainline and order toward the pages at its heart.
	Syllabus map[string]float64
	// Weigh is how the pages of a program are weighed against a syllabus where
	// none is had (see Syllabus): asked once the pages the goal is met by are
	// chosen — with those pages, and the pages to weigh (see
	// ProgramPlanner.Scope) — and giving their weights; nil where there is no
	// syllabus to weigh by. Nil where there is nowhere to ask.
	Weigh func(targets, scope []string) map[string]float64
	// NotRequired names pages the learner said they do not need — by slug or by
	// title. No route goes on to them, and the route designed shows them as
	// left out on purpose.
	NotRequired []string
	// AskTargets is asked which pages the goal is met by on a first design —
	// and which of what comes next a route designed again is for — and then
	// what to call the route and what its milestones are done by. It may be
	// nil: the search's findings then stand for the goal, and the pages name
	// the route.
	AskTargets func(ctx context.Context, prompt string) (string, error)
}

// GraphPlan is a route cut from a learning graph.
type GraphPlan struct {
	// Targets are the pages the route is for: those of the program it holds —
	// the pages the goal is met by, and the stops of the mainline, which are
	// where the route is going.
	Targets []string
	Plan    *LearningPlan
	Modules []*LearningModule
	// Name and Description are what a model called the route; empty where it
	// did not.
	Name        string
	Description string
	// Replies is how many replies the plan took.
	Replies int
	// SkipCovered says the pages were chosen to go on from the routes before:
	// their pages are left out, and the route starts after them.
	SkipCovered bool
	// Route is what this route and the ones that go on from it are cut for;
	// the path keeps it with its progress.
	Route *RoutePlan
	// Milestones is how many milestones the route was split into.
	Milestones int
	// LeadsTo is the title of the page the program leads to, and Reaches the
	// titles of the stops of the mainline this route holds, in their order —
	// for the tutor to say where the route is going. Empty where the program
	// leads to no page.
	LeadsTo string
	Reaches []RoutePage
	// LeftOut are the pages the learner said they do not need, which the route
	// shows as left out on purpose.
	LeftOut []RoutePage
	// Weighed is how many pages the program was weighed by a syllabus on; 0
	// where it was cut by the graph alone.
	Weighed int
}

// PlanGraphRoute cuts a route from a learning graph for a goal: the first
// stretch of the program for it. On a first design the pages the goal may be
// met by are put to the model — the search's findings first, then every other
// page that can be learned while there is room — and a model that cannot be
// asked, or names nothing, leaves the search's findings to stand for the goal.
// The program is then read off the graph (see ProgramPlanner): a mainline to
// the page the goal is most carried by, what each of its stops still needs
// first before it, then the other pages the goal is met by, then the rest of
// the wiki; this route is its first stretch (see CutSegment), split into
// milestones and cut into modules without a model. One reply names the route.
//
// On a route that goes on from one the learner already has (see RouteBefore)
// no page is put to the model: it is the next stretch of the same program,
// taken up where the routes before ended, and every page they covered is left
// out. Only a route designed again is asked which of what comes next it is for.
// A page the learner said they do not need is on no stretch; it is shown at the
// end of the route designed, as left out on purpose.
func PlanGraphRoute(ctx context.Context, request GraphPlanRequest) (*GraphPlan, error) {
	if request.Graph == nil {
		return nil, ErrNoLearningTargets
	}
	learnable := request.Graph.Teachable()
	pages := map[string]*LearningPage{}
	known := map[string]bool{}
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
	if request.Before != nil && request.Before.Digest == "" && request.Before.Progress != nil {
		// The digest is rendered here, where the graph names the pages.
		titles := make(map[string]string, len(pages))
		for slug, page := range pages {
			titles[slug] = page.Title
		}
		shown := *request.Before
		shown.Digest = RouteDigest(request.Language, request.Before.Name, request.Before.Progress, titles)
		request.Before = &shown
	}
	planner := NewProgramPlanner(learnable, request.Graph.Relations)
	// Had is what no page is scheduled for the sake of: the pages the routes
	// before covered, and those the learner said they do not need.
	covered := coveredPages(request.Before)
	unrequired := planner.unrequiredPages(request.NotRequired)
	had := map[string]bool{}
	for slug := range covered {
		had[slug] = true
	}
	for slug := range unrequired {
		had[slug] = true
	}
	plan := &GraphPlan{}
	var keeps RoutePlan
	// chosen is the pages the model chose of what comes next, on a route
	// designed again that goes on from the ones before it.
	var chosen []string
	switch {
	case len(learnable) == 1:
		// One page to learn is the route, whatever the goal says of it.
		keeps = RoutePlan{Targets: []string{learnable[0].Slug}}
	case request.Before != nil && request.Before.Continue:
		// The route goes on from the ones before it: the next stretch of the
		// program they were cut for.
		plan.SkipCovered = true
		keeps = keptPlan(request.Before)
	default:
		targets, materialOrder, goingOn := graphTargets(ctx, request, learnable, pages, known, found, had, &plan.Replies)
		// The learner's own words may ask to go on without the tutor saying so:
		// what the model read of them stands, on a route there is to go on from.
		plan.SkipCovered = request.Before != nil && goingOn
		if plan.SkipCovered && request.Before.Revised {
			// A draft the learner asked to leave behind was never studied, but
			// they asked to skip what it holds: it is had like a route studied.
			for _, page := range RoutePages(request.Before.Progress) {
				had[page.Slug] = true
			}
		}
		keeps = RoutePlan{Targets: withoutSlugs(targets, had), MaterialOrder: materialOrder}
	}
	plan.Route = &keeps
	// The pages of the program are weighed against a syllabus where there is
	// one to weigh by: those the goal is met by are known by now, and so what
	// to weigh (see ProgramPlanner.Scope). The material's own order is the
	// learner's, and weighs nothing.
	syllabus := request.Syllabus
	if syllabus == nil && request.Weigh != nil && !keeps.MaterialOrder {
		if scope := planner.Scope(keeps.Targets, had, SyllabusScope); len(scope) > 0 {
			syllabus = request.Weigh(keeps.Targets, scope)
		}
	}
	plan.Weighed = len(syllabus)
	whole := planner.Program(keeps, had, syllabus)
	program := whole
	if keeps.Goal == "" {
		// The page the routes lead to is kept with the plan, so that the route
		// designed on from this one leads to the same.
		keeps.Goal = program.Goal
	}
	if request.Before == nil || !request.Before.Continue {
		if len(keeps.Targets) == 0 {
			// Nothing the goal is met by was named, and nothing was found.
			return nil, ErrGraphNoTargets
		}
	}
	if request.Before != nil && request.Before.Continue && request.Before.Redesign && request.AskTargets != nil &&
		len(program.Order) > 0 {
		// Its own pages are this design's to lay out again: of what comes next
		// the model chooses the pages, and the route is cut down to them.
		window := program.Order[:minInt(len(program.Order), RedesignWindow)]
		plan.Replies++
		reply, err := request.AskTargets(ctx,
			TargetsPrompt(request.Language, request.Goal, request.Request, pagesOf(window, pages), request.Before))
		switch {
		case err != nil || reply == "":
		case NamedNoTargets(reply):
			return nil, ErrGraphNoTargets
		default:
			if named := ReadLearningTargets(reply, known); len(named) > 0 {
				if chosen = onlySlugs(named, stringSet(window)); len(chosen) > 0 {
					program = planner.Restrict(whole, chosen, SegmentMinPages)
				}
			}
		}
	}
	segment := CutSegmentEnding(program, pages, revisedEnding(request.Before, plan.SkipCovered))
	if len(segment) == 0 {
		return nil, ErrGraphNoTargets
	}
	// The pages the route is for, in its order.
	destination := append(append(append([]string{}, program.Targets...), program.Stops...), chosen...)
	plan.Targets = []string{}
	for _, slug := range segment {
		if containsString(destination, slug) {
			plan.Targets = append(plan.Targets, slug)
		}
	}
	if len(plan.Targets) == 0 {
		// What is left once the goal is met — the rest of the wiki — is for the
		// pages of the route that the most stand on.
		most := planner.weigh(append([]string{}, segment...), syllabus)
		plan.Targets = onlySlugs(segment, stringSet(most[:minInt(3, len(most))]))
	}
	if program.Goal != "" && pages[program.Goal] != nil {
		plan.LeadsTo = pages[program.Goal].Title
	}
	for _, slug := range segment {
		if program.IsStop(slug) && pages[slug] != nil {
			plan.Reaches = append(plan.Reaches, RoutePage{Slug: slug, Title: pages[slug].Title})
		}
	}
	// What the learner said they do not need and no route before covered is
	// shown at the end of this one.
	for _, slug := range planner.byMaterial(slugsOfPages(learnable)) {
		if unrequired[slug] && !covered[slug] {
			plan.LeftOut = append(plan.LeftOut, RoutePage{Slug: slug, Title: pages[slug].Title})
			program.Roles[slug] = RoleNone
			segment = append(segment, slug)
		}
	}

	// Milestones are the graph's to cut, and the model's to say what each is
	// done by — with the route.
	taught := segment[:len(segment)-len(plan.LeftOut)]
	milestones := planner.Milestones(program, taught)
	learning := &LearningPlan{
		Modules: []PlannedModule{}, Layers: LearningLayers(segment, planner.needs), Targets: plan.Targets,
		Relations: []LearningRelation{}, Omitted: []string{}, Roles: program.Roles,
	}
	if len(milestones) < 2 {
		milestones = nil
		learning.Modules = programModules(taught, program, pages)
	}
	if request.AskTargets != nil {
		plan.Replies++
		if len(milestones) >= 2 {
			if reply, err := request.AskTargets(ctx, MilestoneNamingPrompt(request.Language, request.Goal, request.Request,
				milestones, pages, request.Before, plan.LeadsTo)); err == nil {
				naming := ReadMilestoneNaming(reply)
				plan.Name, plan.Description = naming.Name, naming.Description
				milestones = ReadMilestoneGoals(reply, milestones)
			}
		} else if reply, err := request.AskTargets(ctx,
			RouteNamingPrompt(request.Language, request.Goal, learning, pages, request.Before)); err == nil {
			naming := ReadRouteNaming(reply, len(learning.Modules))
			plan.Name, plan.Description = naming.Name, naming.Description
			learning.Names = naming.Modules
		}
	}
	if len(milestones) >= 2 {
		for _, milestone := range milestones {
			for _, module := range programModules(milestone.Pages, program, pages) {
				module.Stage, module.StageGoal = milestone.Name, milestone.Goal
				learning.Modules = append(learning.Modules, module)
			}
		}
	}
	learning.Modules = leftOutModules(learning.Modules, segment[len(taught):], pages)
	onRoute := stringSet(segment)
	for _, slug := range segment {
		if unrequired[slug] {
			continue
		}
		for _, edge := range planner.needs[slug] {
			if onRoute[edge.Target] && !unrequired[edge.Target] {
				learning.Relations = append(learning.Relations, edge)
			}
		}
	}
	plan.Plan, plan.Milestones = learning, len(milestones)
	modules, err := MaterializePlan(request.PathID, learning, pages, learning.Names)
	if err != nil {
		return nil, err
	}
	plan.Modules = modules
	return plan, nil
}

// keptPlan is what a route that goes on from the ones before it is cut for:
// the plan of the route before it where it has one; else — a route cut before
// there were programs — the pages the goal is met by are that route's own.
func keptPlan(before *RouteBefore) RoutePlan {
	if before.Plan != nil {
		return *before.Plan
	}
	keeps := RoutePlan{Targets: []string{}}
	for _, page := range RoutePages(before.Progress) {
		keeps.Targets = append(keeps.Targets, page.Slug)
	}
	return keeps
}

// graphTargets is the pages the goal is met by — the model's choice among the
// pages shown, else what the search found — whether the learner asked to
// follow the material's own order, and to go on from the route they already
// have. learnable is every page that can be learned; had the pages no route is
// for — those the routes before covered, and those the learner said they do not
// need — which are neither shown nor stood in by the search's findings;
// replies counts the reply asked here. The pages shown are the search's
// findings first, then every other page that can be learned in the material's
// order, which lets the model widen the goal.
//
// A route changed in place keeps leading where its plan had it lead: the
// model is told those pages (see currentTargets) and its answer is followed
// only where it says others; an answer that says nothing readable leaves them
// standing, as does what the search found.
func graphTargets(ctx context.Context, request GraphPlanRequest, learnable []*LearningPage,
	pages map[string]*LearningPage, known map[string]bool, found []string, had map[string]bool, replies *int,
) (targets []string, materialOrder, skipCovered bool) {
	found = withoutSlugs(found, had)
	var kept *RoutePlan
	if request.Before != nil && request.Before.Revised {
		kept = request.Before.Plan
	}
	if request.AskTargets != nil {
		shown := make([]*LearningPage, 0, MaxGraphCandidates)
		for _, slug := range found {
			if pages[slug] != nil && !had[slug] {
				shown = append(shown, pages[slug])
			}
		}
		for _, page := range inMaterialOrder(learnable) {
			if containsString(found, page.Slug) || had[page.Slug] {
				continue
			}
			shown = append(shown, page)
		}
		shown = shown[:minInt(len(shown), MaxGraphCandidates)]
		*replies++
		if reply, err := request.AskTargets(ctx,
			TargetsPrompt(request.Language, request.Goal, request.Request, shown, request.Before)); err == nil {
			if targets := ReadLearningTargets(reply, known); len(targets) > 0 {
				targets = withoutSlugs(targets, had)
				if kept != nil && sameSlugs(targets, withoutSlugs(kept.Targets, had)) {
					// Where the route leads was not asked to change: the order its
					// routes were cut by is not either.
					return targets, kept.MaterialOrder, ReadSkipCovered(reply)
				}
				return targets, ReadMaterialOrder(reply), ReadSkipCovered(reply)
			}
		}
	}
	if kept != nil {
		return withoutSlugs(kept.Targets, had), kept.MaterialOrder, false
	}
	if len(found) > MaxGraphFallbackTargets {
		return found[:MaxGraphFallbackTargets], false, false
	}
	return found, false, false
}

// unrequiredPages is the pages the learner said they do not need, by slug: each
// of named is a slug, or a title, of the graph's; a name that is neither names
// no page.
func (p *ProgramPlanner) unrequiredPages(named []string) map[string]bool {
	unrequired := map[string]bool{}
	for _, name := range named {
		name = PyStrip(name)
		if name == "" {
			continue
		}
		if p.pages[name] != nil {
			unrequired[name] = true
			continue
		}
		for slug, page := range p.pages {
			if titleText(page.Title) == titleText(name) {
				unrequired[slug] = true
			}
		}
	}
	return unrequired
}

// roleRequirement is what the objectives of a page ask of the learner by what
// the page is in a program: a page learned for the sake of one the goal is met
// by has to be made sense of, the rest of the wiki only heard of, and a page
// the learner does not need is not required at all. A stop of the mainline asks
// for nothing less than mastery, as every objective says by carrying no
// requirement.
func roleRequirement(role string) (Requirement, bool) {
	switch role {
	case RoleBranch:
		return RequirementUnderstand, true
	case RoleRest:
		return RequirementFamiliar, true
	case RoleNone:
		return RequirementNone, true
	}
	return "", false
}

// leftOutModules is modules with the pages the learner said they do not need at
// their end: a module to themselves while the route has one to spare, each page
// with its first idea as an objective, asking nothing. A page past what the
// modules hold is left without an objective, and off the route.
func leftOutModules(modules []PlannedModule, leftOut []string, pages map[string]*LearningPage) []PlannedModule {
	if len(leftOut) == 0 {
		return modules
	}
	module := PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
	for _, slug := range leftOut {
		if len(module.Ideas) == MaxObjectivesPerModule {
			if len(modules) >= MaxModuleLimit {
				break
			}
			modules = append(modules, module)
			module = PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
		}
		if ideas := pageIdeas(pages[slug]); pages[slug] != nil && len(ideas) > 0 {
			module.Pages = append(module.Pages, slug)
			module.Ideas = append(module.Ideas, PlannedIdea{Page: slug, Idea: ideas[0]})
		}
	}
	if len(module.Ideas) > 0 {
		if len(modules) < MaxModuleLimit {
			modules = append(modules, module)
		} else {
			// The route has no module to spare: they close its last one.
			last := modules[len(modules)-1]
			for len(last.Ideas) < MaxObjectivesPerModule && len(module.Ideas) > 0 {
				last.Ideas = append(last.Ideas, module.Ideas[0])
				last.Pages = append(last.Pages, module.Ideas[0].Page)
				module.Ideas = module.Ideas[1:]
			}
			modules[len(modules)-1] = last
		}
	}
	return modules
}

// inMaterialOrder is the pages as the material takes them: by where their
// earliest source appears, then by slug.
func inMaterialOrder(pages []*LearningPage) []*LearningPage {
	ordered := append([]*LearningPage{}, pages...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Order != ordered[j].Order {
			return ordered[i].Order < ordered[j].Order
		}
		return ordered[i].Slug < ordered[j].Slug
	})
	return ordered
}

// pagesOf is slugs as their pages, where the graph holds them.
func pagesOf(slugs []string, pages map[string]*LearningPage) []*LearningPage {
	held := make([]*LearningPage, 0, len(slugs))
	for _, slug := range slugs {
		if page := pages[slug]; page != nil {
			held = append(held, page)
		}
	}
	return held
}

// slugsOfPages is the pages by their slugs, in their order.
func slugsOfPages(pages []*LearningPage) []string {
	slugs := make([]string, 0, len(pages))
	for _, page := range pages {
		slugs = append(slugs, page.Slug)
	}
	return slugs
}

// coveredPages is the set of the pages the routes before a design covered.
func coveredPages(before *RouteBefore) map[string]bool {
	if before == nil {
		return map[string]bool{}
	}
	return stringSet(before.Covered)
}

// withoutSlugs is slugs without those in drop, in their order.
func withoutSlugs(slugs []string, drop map[string]bool) []string {
	kept := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		if !drop[slug] {
			kept = append(kept, slug)
		}
	}
	return kept
}

// revisedEnding is where a route changed in place ended — the last page it
// taught — for the route designed for the change to end with too (see
// CutSegmentEnding). Empty on any other design, and on a change read as going
// on from the route, which is another stretch.
func revisedEnding(before *RouteBefore, goingOn bool) string {
	if before == nil || !before.Revised || goingOn || before.Progress == nil {
		return ""
	}
	ending := ""
	for _, module := range before.Progress.Modules {
		for _, knowledge := range module.KnowledgePoints {
			if knowledge.Page != nil && knowledge.Page.Slug != "" && knowledge.MasteryRequirement != RequirementNone {
				ending = knowledge.Page.Slug
			}
		}
	}
	return ending
}

// sameSlugs says whether slugs and other name the same pages, whatever their
// order.
func sameSlugs(slugs, other []string) bool {
	if len(slugs) != len(other) {
		return false
	}
	seen := make(map[string]bool, len(other))
	for _, slug := range other {
		seen[slug] = true
	}
	for _, slug := range slugs {
		if !seen[slug] {
			return false
		}
	}
	return true
}

// onlySlugs is slugs that are in keep, in their order.
func onlySlugs(slugs []string, keep map[string]bool) []string {
	kept := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		if keep[slug] {
			kept = append(kept, slug)
		}
	}
	return kept
}
