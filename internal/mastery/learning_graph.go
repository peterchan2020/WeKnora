package mastery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// A knowledge base's wiki as a learning graph: its pages are what can be
// learned, and a requires edge between two says which has to come first. The
// graph is built once per knowledge base — pages annotated with the ideas they
// teach, relations labelled by a model (see the wiki learning-graph service) —
// and a route is then cut from it here, with no model deciding the order. This
// is this repository's own: DeepTutor keeps prerequisite relations as metadata
// that nothing reads.

// The kinds of relation between two learning pages. A relation reads
// source → target.
const (
	// RelationRequires: source cannot be learned before target is.
	RelationRequires = "requires"
	// RelationExtends: source takes target further, and assumes it.
	RelationExtends = "extends"
	// RelationRelated: the two bear on each other, with neither first.
	RelationRelated = "related"
)

// Bounds of what is built around a page, so one page cannot hold the whole of
// a route or a call.
const (
	// MaxLearningIdeas is how many ideas one page is cut into.
	MaxLearningIdeas = 6
	// MaxIdeaRunes, MaxIdeaSummaryRunes, MaxPrerequisiteNoteRunes and
	// MaxMisconceptionRunes bound the texts of an annotation.
	MaxIdeaRunes             = 80
	MaxIdeaSummaryRunes      = 300
	MaxPrerequisiteNoteRunes = 500
	MaxMisconceptionRunes    = 200
	// MaxLearningMisconceptions is how many a page may list.
	MaxLearningMisconceptions = 6
	// MinRequiresWeight is what a labelled requires edge has to weigh to be
	// held to: below it the model was not sure, and a route must not be
	// ordered by a doubt.
	MinRequiresWeight = 0.5
	// planNameRunes and planTitleRunes bound a module named after its pages.
	planNameRunes  = 120
	planTitleRunes = 60
)

// ErrNoLearningTargets is a plan asked for pages the graph does not hold.
var ErrNoLearningTargets = errors.New("the learning graph holds none of the pages asked for")

// ErrLearningRouteEmpty is a plan that came to no objective: nothing the
// targets need is something to learn.
var ErrLearningRouteEmpty = errors.New("no learning objective could be planned from the learning graph")

// PageRef is the wiki page an objective teaches, and the idea of it the
// objective is.
type PageRef struct {
	Slug string `json:"slug"`
	// Title is the page's title as the route was planned.
	Title string `json:"title,omitempty"`
	// Idea is empty for an objective that is the page itself.
	Idea string `json:"idea,omitempty"`
	// Summary is what counts as having the idea, as the page was annotated.
	Summary string `json:"summary,omitempty"`
	// Misconceptions are the ones the page was annotated with, for a question
	// on the idea to tell apart.
	Misconceptions []string `json:"misconceptions,omitempty"`
}

// LearningIdea is one thing a page teaches, small enough to be asked about on
// its own.
type LearningIdea struct {
	// ID names the idea within its page.
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Summary string        `json:"summary,omitempty"`
	Type    KnowledgeType `json:"type,omitempty"`
}

// LearningPage is a wiki page as the learning graph holds it.
type LearningPage struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
	// Order is where the page's earliest source appears in the material: what
	// a textbook takes first comes first.
	Order int `json:"order"`
	// Version is the page version the ideas were read from.
	Version int `json:"version,omitempty"`
	// Ideas is empty for a page that has not been annotated, or is not
	// something to learn.
	Ideas []LearningIdea `json:"ideas,omitempty"`
	// Misconceptions are what learners most often get wrong about the page, as
	// it was annotated.
	Misconceptions []string `json:"misconceptions,omitempty"`
	// Teachable says the page is something to learn, as against something to
	// know of: a person, an organization or a product has a page and is not a
	// lesson.
	Teachable bool `json:"teachable"`
	// Documents are the titles of the source documents the page was built from.
	Documents []string `json:"documents,omitempty"`
}

// LearningRelation is a labelled edge between two pages.
type LearningRelation struct {
	Source    string  `json:"source"`
	Target    string  `json:"target"`
	Relation  string  `json:"relation"`
	Weight    float64 `json:"weight"`
	Rationale string  `json:"rationale,omitempty"`
}

// LearningGraph is a knowledge base's wiki as a route is cut from it: its
// pages with what each teaches, the relations between them, and what the set
// of pages was when it was built.
type LearningGraph struct {
	Pages []*LearningPage
	// Relations are the relations held on the pages, every kind there is.
	Relations []LearningRelation
	// Fingerprint is LearningFingerprint over the pages as they stand.
	Fingerprint string
}

// Teachable is the pages of the graph that can be learned, each once.
func (g *LearningGraph) Teachable() []*LearningPage {
	pages := make([]*LearningPage, 0, len(g.Pages))
	seen := map[string]bool{}
	for _, page := range g.Pages {
		if page != nil && page.Teachable && page.Slug != "" && !seen[page.Slug] {
			seen[page.Slug] = true
			pages = append(pages, page)
		}
	}
	return pages
}

// RequiresEdges is the requires relations of a graph as a lookup from a page to
// the pages it needs first: only between pages the graph holds and only those
// held with MinRequiresWeight, one edge per page and target — the strongest —
// and in target order.
func RequiresEdges(pages map[string]*LearningPage, relations []LearningRelation) map[string][]LearningRelation {
	strongest := map[string]map[string]LearningRelation{}
	for _, relation := range relations {
		if relation.Relation != RelationRequires || relation.Source == relation.Target ||
			relation.Weight < MinRequiresWeight {
			continue
		}
		if pages[relation.Source] == nil || pages[relation.Target] == nil {
			continue
		}
		if strongest[relation.Source] == nil {
			strongest[relation.Source] = map[string]LearningRelation{}
		}
		kept := strongest[relation.Source][relation.Target]
		if kept.Target == "" || relation.Weight > kept.Weight {
			strongest[relation.Source][relation.Target] = relation
		}
	}
	needs := make(map[string][]LearningRelation, len(strongest))
	for source, targets := range strongest {
		order := make([]string, 0, len(targets))
		for target := range targets {
			order = append(order, target)
		}
		sort.Strings(order)
		edges := make([]LearningRelation, 0, len(order))
		for _, target := range order {
			edges = append(edges, targets[target])
		}
		needs[source] = edges
	}
	return needs
}

// RemoveRequiresCycles is the requires edges with every cycle broken: in each,
// the weakest edge goes — the one a learner is least held by — and of equal
// weights the one read last. The result is the same for the same graph: the
// search starts from the first page and follows edges in target order.
func RemoveRequiresCycles(pages []string, needs map[string][]LearningRelation,
) (map[string][]LearningRelation, []LearningRelation) {
	adjacent := map[string][]string{}
	weights := map[string]float64{}
	for _, slug := range pages {
		targets := make([]string, 0, len(needs[slug]))
		for _, edge := range needs[slug] {
			targets = append(targets, edge.Target)
			weights[slug+"\x00"+edge.Target] = edge.Weight
		}
		sort.Strings(targets)
		adjacent[slug] = targets
	}
	order := append([]string{}, pages...)
	sort.Strings(order)
	kept := map[string][]LearningRelation{}
	dropped := []LearningRelation{}
	const (
		unseen = iota
		walking
		done
	)
	for {
		state, position := map[string]int{}, map[string]int{}
		path := []string{}
		cycle := []string{}
		var walk func(slug string) bool
		walk = func(slug string) bool {
			state[slug] = walking
			position[slug] = len(path)
			path = append(path, slug)
			for _, next := range adjacent[slug] {
				if state[next] == walking {
					cycle = append(append([]string{}, path[position[next]:]...), next)
					return true
				}
				if state[next] == unseen && walk(next) {
					return true
				}
			}
			path = path[:len(path)-1]
			state[slug] = done
			return false
		}
		found := false
		for _, slug := range order {
			if state[slug] == unseen && walk(slug) {
				found = true
				break
			}
		}
		if !found {
			break
		}
		weakest := 0
		for i := 1; i+1 < len(cycle); i++ {
			if weakerEdge(cycle[i], cycle[i+1], cycle[weakest], cycle[weakest+1], weights) {
				weakest = i
			}
		}
		from, to := cycle[weakest], cycle[weakest+1]
		dropped = append(dropped, LearningRelation{
			Source: from, Target: to, Relation: RelationRequires, Weight: weights[from+"\x00"+to],
		})
		targets := adjacent[from][:0]
		for _, target := range adjacent[from] {
			if target != to {
				targets = append(targets, target)
			}
		}
		adjacent[from] = targets
	}
	for slug, edges := range needs {
		if len(adjacent[slug]) == len(edges) {
			kept[slug] = edges
			continue
		}
		remaining := make([]LearningRelation, 0, len(adjacent[slug]))
		for _, edge := range edges {
			for _, target := range adjacent[slug] {
				if target == edge.Target {
					remaining = append(remaining, edge)
					break
				}
			}
		}
		kept[slug] = remaining
	}
	return kept, dropped
}

// weakerEdge reports whether the edge from→to is weaker than the edge
// of→unto: by weight, and of equal weights by reading last.
func weakerEdge(from, to, of, unto string, weights map[string]float64) bool {
	mine, theirs := weights[from+"\x00"+to], weights[of+"\x00"+unto]
	if mine != theirs {
		return mine < theirs
	}
	if from != of {
		return from > of
	}
	return to > unto
}

// LearningLayers is, for each page, how many generations of prerequisites stand
// before it: 0 for a page that needs none. Edges are walked in the given
// order, so the result is the same for the same graph; should an edge still
// run in a circle, it is not followed.
func LearningLayers(order []string, needs map[string][]LearningRelation) map[string]int {
	layers := make(map[string]int, len(order))
	walking := map[string]bool{}
	var layer func(slug string) int
	layer = func(slug string) int {
		if depth, known := layers[slug]; known {
			return depth
		}
		walking[slug] = true
		depth := 0
		for _, edge := range needs[slug] {
			if walking[edge.Target] {
				continue
			}
			if below := layer(edge.Target) + 1; below > depth {
				depth = below
			}
		}
		delete(walking, slug)
		layers[slug] = depth
		return depth
	}
	for _, slug := range order {
		layer(slug)
	}
	return layers
}

// PrerequisiteClosure is the pages a set of targets needs first, the targets
// among them, and how firmly each is held by them: reach is the weight of the
// weakest requires edge on the strongest chain from a target to the page, so 1
// is a target and less is further from certain.
func PrerequisiteClosure(targets []string, needs map[string][]LearningRelation,
) ([]string, map[string]float64) {
	reach := map[string]float64{}
	queue := make([]string, 0, len(targets))
	for _, target := range targets {
		if _, seen := reach[target]; seen {
			continue
		}
		reach[target] = 1
		queue = append(queue, target)
	}
	for index := 0; index < len(queue); index++ {
		for _, edge := range needs[queue[index]] {
			if _, seen := reach[edge.Target]; seen {
				continue
			}
			reach[edge.Target] = 0
			queue = append(queue, edge.Target)
		}
	}
	pages := append([]string{}, queue...)
	sort.Strings(pages)
	for {
		changed := false
		for _, slug := range pages {
			for _, edge := range needs[slug] {
				held := reach[slug] * edge.Weight
				if _, in := reach[edge.Target]; in && held > reach[edge.Target] {
					reach[edge.Target] = held
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	return pages, reach
}

// LearningFingerprint is what a built graph is known by: the pages of the
// graph with the versions their ideas were read from, so a page rewritten or
// added, or one annotated since, is a graph to build again.
func LearningFingerprint(pages []*LearningPage) string {
	order := make([]string, 0, len(pages))
	bySlug := make(map[string]*LearningPage, len(pages))
	for _, page := range pages {
		if page == nil {
			continue
		}
		order = append(order, page.Slug)
		bySlug[page.Slug] = page
	}
	sort.Strings(order)
	digest := sha256.New()
	for _, slug := range order {
		page := bySlug[slug]
		line := slug + "\x00" + strconv.Itoa(page.Version) + "\x00" + strconv.Itoa(page.Order) +
			"\x00" + strconv.Itoa(len(page.Ideas))
		for _, idea := range page.Ideas {
			line += "\x01" + idea.ID + "\x02" + idea.Name + "\x02" + idea.Summary + "\x02" + string(idea.Type)
		}
		digest.Write([]byte(line))
		digest.Write([]byte("\n"))
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// PlanOptions is what a route is cut for.
type PlanOptions struct {
	// Targets are the slugs of the pages the learner asked to learn.
	Targets []string
	// ModuleLimit and ObjectiveLimit bound the route; 0 is the engine's
	// ceiling for each.
	ModuleLimit, ObjectiveLimit int
	// MaterialOrder says the learner asked to follow the material's own order
	// (a book from its first page): the route then runs in that order, and
	// what a page needs first is not put before it.
	MaterialOrder bool
}

// PlannedIdea is one objective of a planned route: an idea, and the page it is
// from.
type PlannedIdea struct {
	Page string
	Idea LearningIdea
}

// PlannedModule is one teaching block of a planned route: whole pages, in
// learning order, and the objectives they are cut into.
type PlannedModule struct {
	Pages []string
	Ideas []PlannedIdea
	// Stage is the milestone the module is a series of, on a route planned by
	// milestones, and StageGoal what the learner can do once that milestone is
	// done; empty on any other route.
	Stage     string
	StageGoal string
}

// LearningPlan is a route cut from a learning graph: its modules in learning
// order, and what the order was read off.
type LearningPlan struct {
	Modules []PlannedModule
	// Layers is, for each page on the route, how many generations of
	// prerequisites stand before it.
	Layers map[string]int
	// Targets are the pages the learner asked for, as they were given.
	Targets []string
	// Relations are the requires edges between the route's pages, with the
	// reason each was held to.
	Relations []LearningRelation
	// Omitted are pages the targets need first that the route had no room
	// for: weakest first. Empty when every page of the closure is on the
	// route.
	Omitted []string
}

// PlanLearningRoute cuts a route from a learning graph for a set of target
// pages. The pages the targets need first are followed to the end, the
// weakest of them dropped only when the route has no room for every one, and
// the rest is read off the graph without a model: pages by layer, modules
// within a layer, one objective per idea.
func PlanLearningRoute(pages []*LearningPage, relations []LearningRelation, options PlanOptions,
) (*LearningPlan, error) {
	graph := map[string]*LearningPage{}
	slugs := make([]string, 0, len(pages))
	for _, page := range pages {
		if page == nil || !page.Teachable || page.Slug == "" {
			continue
		}
		if graph[page.Slug] == nil {
			slugs = append(slugs, page.Slug)
		}
		graph[page.Slug] = page
	}
	sort.Strings(slugs)
	targets := []string{}
	for _, slug := range options.Targets {
		if graph[slug] == nil {
			continue
		}
		targets = append(targets, slug)
	}
	if len(targets) == 0 {
		return nil, ErrNoLearningTargets
	}
	moduleLimit, objectiveLimit := options.ModuleLimit, options.ObjectiveLimit
	if moduleLimit <= 0 {
		moduleLimit = MaxModuleLimit
	}
	if objectiveLimit <= 0 {
		objectiveLimit = MaxObjectivesPerModule
	}
	needs, _ := RemoveRequiresCycles(slugs, RequiresEdges(graph, relations))
	layers := LearningLayers(slugs, needs)
	closure, reach := PrerequisiteClosure(targets, needs)

	// A target comes first, then what holds most firmly to one, then what is
	// nearest to it; the material's own order and the slug settle the rest. A
	// learner who asked for the material's order gets it before any of that.
	rank := map[string]int{}
	for index, slug := range targets {
		rank[slug] = index
	}
	isTarget := func(slug string) bool {
		_, asked := rank[slug]
		return asked
	}
	ordered := append([]string{}, closure...)
	byPriority := func(a, b string) bool {
		if options.MaterialOrder && graph[a].Order != graph[b].Order {
			return graph[a].Order < graph[b].Order
		}
		if isTarget(a) != isTarget(b) {
			return isTarget(a)
		}
		if reach[a] != reach[b] {
			return reach[a] > reach[b]
		}
		if layers[a] != layers[b] {
			return layers[a] > layers[b]
		}
		if graph[a].Order != graph[b].Order {
			return graph[a].Order < graph[b].Order
		}
		return a < b
	}
	sort.SliceStable(ordered, func(i, j int) bool { return byPriority(ordered[i], ordered[j]) })

	// Every page of the closure is on the route while the route has the ideas
	// for it; what comes after the room ran out is left out.
	budget := moduleLimit * objectiveLimit
	selected := []string{}
	ideas := 0
	for _, slug := range ordered {
		count := len(pageIdeas(graph[slug]))
		if !isTarget(slug) && ideas+count > budget {
			continue
		}
		selected = append(selected, slug)
		ideas += count
	}

	// Modules are cut inside a layer, so none teaches across a step the
	// learner has yet to take — unless the material's order was asked for, and
	// then the material says what comes first. A route with more modules than
	// it may hold gives up the page held least firmly, and whatever only it
	// still needed.
	if options.MaterialOrder {
		layers = map[string]int{}
		for _, slug := range selected {
			layers[slug] = 0
		}
	}
	var modules []PlannedModule
	for {
		modules = groupLearningPages(selected, graph, layers, objectiveLimit)
		if len(modules) <= moduleLimit {
			break
		}
		gave := ""
		for _, slug := range selected {
			if !isTarget(slug) && (gave == "" || byPriority(gave, slug)) {
				gave = slug
			}
		}
		if gave == "" {
			break
		}
		kept := make([]string, 0, len(selected))
		for _, slug := range selected {
			if slug != gave {
				kept = append(kept, slug)
			}
		}
		selected = pruneToTargets(targets, kept, needs)
	}
	if len(selected) == 0 {
		return nil, ErrLearningRouteEmpty
	}

	// What the targets need and the route left out reads weakest first.
	onRoute := map[string]bool{}
	omitted := []string{}
	for _, slug := range selected {
		onRoute[slug] = true
	}
	for _, slug := range closure {
		if !onRoute[slug] {
			omitted = append(omitted, slug)
		}
	}
	sort.SliceStable(omitted, func(i, j int) bool { return reach[omitted[i]] < reach[omitted[j]] })
	plan := &LearningPlan{
		Modules: modules, Layers: map[string]int{}, Targets: targets,
		Relations: []LearningRelation{}, Omitted: omitted,
	}
	for _, slug := range selected {
		plan.Layers[slug] = layers[slug]
		for _, edge := range needs[slug] {
			if onRoute[edge.Target] {
				plan.Relations = append(plan.Relations, edge)
			}
		}
	}
	return plan, nil
}

// pageIdeas is what a page is cut into: its ideas, or the page itself for one
// that has none to ask about.
func pageIdeas(page *LearningPage) []LearningIdea {
	if len(page.Ideas) == 0 {
		return []LearningIdea{{ID: "", Name: page.Title, Type: KnowledgeConcept}}
	}
	return page.Ideas
}

// groupLearningPages cuts pages into modules: by layer, then by the material's
// order, a module closing before it would hold more than objectiveLimit ideas.
// A page is never split; one with more ideas than a module holds is cut to
// them.
func groupLearningPages(selected []string, graph map[string]*LearningPage, layers map[string]int,
	objectiveLimit int,
) []PlannedModule {
	order := append([]string{}, selected...)
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if layers[a] != layers[b] {
			return layers[a] < layers[b]
		}
		if graph[a].Order != graph[b].Order {
			return graph[a].Order < graph[b].Order
		}
		return a < b
	})
	modules := []PlannedModule{}
	current := PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
	for _, slug := range order {
		ideas := pageIdeas(graph[slug])
		if len(ideas) > objectiveLimit {
			ideas = ideas[:objectiveLimit]
		}
		if len(current.Ideas) > 0 &&
			(len(current.Ideas)+len(ideas) > objectiveLimit || layers[current.Pages[0]] != layers[slug]) {
			modules = append(modules, current)
			current = PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
		}
		current.Pages = append(current.Pages, slug)
		for _, idea := range ideas {
			current.Ideas = append(current.Ideas, PlannedIdea{Page: slug, Idea: idea})
		}
	}
	if len(current.Ideas) > 0 {
		modules = append(modules, current)
	}
	return modules
}

// pruneToTargets is the pages of kept that a target still needs: a page let go
// takes with it whatever was on the route only for its sake.
func pruneToTargets(targets, kept []string, needs map[string][]LearningRelation) []string {
	allowed := map[string]bool{}
	for _, slug := range kept {
		allowed[slug] = true
	}
	reached := map[string]bool{}
	queue := []string{}
	for _, target := range targets {
		if allowed[target] && !reached[target] {
			reached[target] = true
			queue = append(queue, target)
		}
	}
	for index := 0; index < len(queue); index++ {
		for _, edge := range needs[queue[index]] {
			if allowed[edge.Target] && !reached[edge.Target] {
				reached[edge.Target] = true
				queue = append(queue, edge.Target)
			}
		}
	}
	pruned := []string{}
	for _, slug := range kept {
		if reached[slug] {
			pruned = append(pruned, slug)
		}
	}
	return pruned
}

// ModuleNaming is what a module of a planned route is called when a model
// named it: empty where it did not, and the pages name it.
type ModuleNaming struct {
	Name      string
	Objective string
}

// MaterializePlan is a plan as the engine's modules and knowledge points: one
// objective per idea, pointing at its page, and depending on the objectives of
// the pages its page needs first. names names the modules a model gave a name
// to, in order; the rest are named after their pages. pathID is the path the
// ids are made from.
func MaterializePlan(pathID string, plan *LearningPlan, pages map[string]*LearningPage,
	names []ModuleNaming,
) ([]*LearningModule, error) {
	modules := make([]*LearningModule, 0, len(plan.Modules))
	for index, planned := range plan.Modules {
		if len(planned.Ideas) == 0 {
			continue
		}
		moduleID := pathID + "_m" + strconv.Itoa(index)
		module := NewLearningModule(moduleID, planModuleName(planned, pages), len(modules))
		module.Objective = planModuleObjective(planned, pages)
		module.Stage, module.StageGoal = planned.Stage, planned.StageGoal
		// A module is cut inside one layer, so its pages stand on the same ground.
		if len(planned.Pages) > 0 {
			module.Layer = plan.Layers[planned.Pages[0]]
		}
		if index < len(names) {
			if name := clampRunes(PyStrip(names[index].Name), planNameRunes); name != "" {
				module.Name = name
			}
			if objective := clampRunes(PyStrip(names[index].Objective), MaxModuleObjectiveRunes); objective != "" {
				module.Objective = objective
			}
		}
		for kpIndex, item := range planned.Ideas {
			page := pages[item.Page]
			knowledge := &KnowledgePoint{
				ID: moduleID + "_kp" + strconv.Itoa(kpIndex), Type: KnowledgeConcept, ModuleID: moduleID,
				PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
				Page: &PageRef{Slug: item.Page},
			}
			if page != nil {
				knowledge.Name, knowledge.Page.Title = clampRunes(PyStrip(page.Title), MaxNameRunes), page.Title
				knowledge.Page.Misconceptions = append([]string(nil), page.Misconceptions...)
			}
			if name := clampRunes(PyStrip(item.Idea.Name), MaxNameRunes); name != "" {
				knowledge.Name = name
				knowledge.Page.Idea, knowledge.Page.Summary = item.Idea.Name, item.Idea.Summary
			}
			if allowedKnowledgeType(string(item.Idea.Type)) {
				knowledge.Type = item.Idea.Type
			}
			module.KnowledgePoints = append(module.KnowledgePoints, knowledge)
		}
		modules = append(modules, module)
	}

	// What a page needs first is every objective of the pages it requires.
	objectives := map[string][]string{}
	for _, module := range modules {
		for _, knowledge := range module.KnowledgePoints {
			objectives[knowledge.Page.Slug] = append(objectives[knowledge.Page.Slug], knowledge.ID)
		}
	}
	requires := map[string][]string{}
	for _, relation := range plan.Relations {
		requires[relation.Source] = append(requires[relation.Source], relation.Target)
	}
	for _, module := range modules {
		for _, knowledge := range module.KnowledgePoints {
			for _, page := range requires[knowledge.Page.Slug] {
				knowledge.PrerequisiteIDs = append(knowledge.PrerequisiteIDs, objectives[page]...)
			}
		}
	}
	if err := ValidateObjectiveRelations(modules, nil); err != nil {
		return nil, err
	}
	return modules, nil
}

// planModuleName is a module's name when no model gave it one: its pages, by
// title.
func planModuleName(planned PlannedModule, pages map[string]*LearningPage) string {
	titles := make([]string, 0, len(planned.Pages))
	for _, slug := range planned.Pages {
		if pages[slug] != nil {
			titles = append(titles, clampRunes(PyStrip(pages[slug].Title), planTitleRunes))
		}
	}
	return clampRunes(strings.Join(titles, " · "), planNameRunes)
}

// planModuleObjective is a module's objective when no model gave it one: what
// its first page says it is.
func planModuleObjective(planned PlannedModule, pages map[string]*LearningPage) string {
	for _, slug := range planned.Pages {
		if pages[slug] != nil {
			if summary := clampRunes(PyStrip(pages[slug].Summary), MaxModuleObjectiveRunes); summary != "" {
				return summary
			}
		}
	}
	return ""
}

// ── what the graph is built from ─────────────────────────────────────────────

// LearningCandidate is a pair of pages a relation may hold between, and what
// put them next to each other: "link", a link between the pages, or "order",
// their standing close in the material.
type LearningCandidate struct {
	A, B  string
	Hints []string
}

// LearningCandidates is the pairs of teachable pages a relation is asked
// about: pages linked to each other, and pages that stand within neighbours of
// each other in the material's order. links is a page's outbound links.
func LearningCandidates(pages []*LearningPage, links map[string][]string, neighbours int) []LearningCandidate {
	teachable := map[string]*LearningPage{}
	order := make([]*LearningPage, 0, len(pages))
	for _, page := range pages {
		if page == nil || !page.Teachable || page.Slug == "" {
			continue
		}
		if teachable[page.Slug] != nil {
			continue
		}
		teachable[page.Slug] = page
		order = append(order, page)
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].Order != order[j].Order {
			return order[i].Order < order[j].Order
		}
		return order[i].Slug < order[j].Slug
	})
	hints := map[string][]string{}
	pair := func(a, b, hint string) {
		if a == b || teachable[a] == nil || teachable[b] == nil {
			return
		}
		if a > b {
			a, b = b, a
		}
		key := a + "\x00" + b
		for _, known := range hints[key] {
			if known == hint {
				return
			}
		}
		hints[key] = append(hints[key], hint)
	}
	for index, page := range order {
		for back := 1; back <= neighbours && index-back >= 0; back++ {
			pair(page.Slug, order[index-back].Slug, "order")
		}
		for _, target := range links[page.Slug] {
			pair(page.Slug, target, "link")
		}
	}
	keys := make([]string, 0, len(hints))
	for key := range hints {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	candidates := make([]LearningCandidate, 0, len(keys))
	for _, key := range keys {
		a, b, _ := strings.Cut(key, "\x00")
		candidates = append(candidates, LearningCandidate{A: a, B: b, Hints: hints[key]})
	}
	return candidates
}

// LearningBatch is what one relation call is shown: pages that sit together,
// and the candidates between them.
type LearningBatch struct {
	Pages      []*LearningPage
	Candidates []LearningCandidate
}

// learningPairKey names a pair of pages, whichever way round it is given.
func learningPairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "\x00" + b
}

// LearningBatches is the teachable pages as calls are shown them, so that a
// relation can be asked of every pair it may hold between. Pages are grouped by
// the candidates that connect them and taken in the order of the material, and
// a call reads on from the one before with the pages a candidate of it still
// reaches back to: every candidate pair is shown together in at least one call.
// Pairs too far apart in the material for one call to hold beside the pages
// between are shown together in as few calls as hold them, around the pages
// that have the most of them, each grown from the pages it shows are candidates
// with. Pages connected to nothing are shown together, last. A call is asked
// only about the candidates between its own pages.
func LearningBatches(pages []*LearningPage, candidates []LearningCandidate, size int) []LearningBatch {
	teachable := map[string]*LearningPage{}
	slugs := []string{}
	for _, page := range pages {
		if page == nil || !page.Teachable || page.Slug == "" || teachable[page.Slug] != nil {
			continue
		}
		teachable[page.Slug] = page
		slugs = append(slugs, page.Slug)
	}
	if len(slugs) == 0 {
		return nil
	}
	size = maxInt(size, 1)
	byOrder := func(a, b string) bool {
		if teachable[a].Order != teachable[b].Order {
			return teachable[a].Order < teachable[b].Order
		}
		return a < b
	}
	// The pages stand in the material's order, and at says where.
	sort.SliceStable(slugs, func(i, j int) bool { return byOrder(slugs[i], slugs[j]) })
	at := map[string]int{}
	for index, slug := range slugs {
		at[slug] = index
	}
	// held are the candidates between two pages to learn, once each, and
	// neighbors the pages a candidate puts beside a page, in the material's order.
	held, neighbors := []LearningCandidate{}, map[string][]string{}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if teachable[candidate.A] == nil || teachable[candidate.B] == nil || candidate.A == candidate.B {
			continue
		}
		if key := learningPairKey(candidate.A, candidate.B); !seen[key] {
			seen[key] = true
			held = append(held, candidate)
		}
		neighbors[candidate.A] = append(neighbors[candidate.A], candidate.B)
		neighbors[candidate.B] = append(neighbors[candidate.B], candidate.A)
	}
	for _, beside := range neighbors {
		sort.SliceStable(beside, func(i, j int) bool { return byOrder(beside[i], beside[j]) })
	}

	batches := []LearningBatch{}
	// together are the pairs a call has shown side by side.
	together := map[string]bool{}
	// take is a call shown members, in the order given: it is asked about the
	// candidates between its own pages.
	take := func(members []string) {
		inside := map[string]bool{}
		shown := make([]*LearningPage, 0, len(members))
		for _, slug := range members {
			inside[slug] = true
			shown = append(shown, teachable[slug])
		}
		batch := LearningBatch{Pages: shown}
		for _, candidate := range held {
			if inside[candidate.A] && inside[candidate.B] {
				batch.Candidates = append(batch.Candidates, candidate)
				together[learningPairKey(candidate.A, candidate.B)] = true
			}
		}
		batches = append(batches, batch)
	}

	// The pages are walked a group at a time — the pages a candidate connects,
	// from the first of them in the material — and a call reads on from the one
	// before.
	grouped := map[string]bool{}
	for _, first := range slugs {
		if len(neighbors[first]) == 0 || grouped[first] {
			continue
		}
		group, queue := []string{}, []string{first}
		grouped[first] = true
		for len(queue) > 0 {
			for _, beside := range neighbors[queue[0]] {
				if !grouped[beside] {
					grouped[beside] = true
					queue = append(queue, beside)
				}
			}
			group = append(group, queue[0])
			queue = queue[1:]
		}
		sort.SliceStable(group, func(i, j int) bool { return byOrder(group[i], group[j]) })
		for start := 0; start < len(group); {
			end := minInt(start+size, len(group))
			take(group[start:end])
			if end == len(group) {
				break
			}
			// The next call reaches back to the earliest page a candidate of
			// this call joins to a page beyond it, so that the two are shown
			// together — unless they stand too far apart for one call to hold,
			// which is shown in a call of its own below.
			next := end
			for _, candidate := range held {
				before, after := at[candidate.A], at[candidate.B]
				if before > after {
					before, after = after, before
				}
				if start <= before && before < end && after >= end && after-before < size {
					next = minInt(next, before)
				}
			}
			start = next
		}
	}

	// What no call could hold so far is shown together, as far as one call
	// holds it. A link may put two pages together that stand far apart in the
	// material — too far for a call to hold them beside the pages between — and
	// a wiki with many such links has thousands of these pairs: a call per pair
	// would be thousands of calls. So a call is made around the page that has
	// the most of them left, with the pages they join it to; while there is
	// room, the page with the most of them left to a page of the call; and,
	// while there is room still, it is grown from the pages any of them is a
	// candidate with, in the material's order.
	// far is every such pair; remaining, the ones no call has held yet.
	far, remaining := map[string]bool{}, map[string]bool{}
	degree := map[string]int{}
	partners := map[string][]string{}
	for _, candidate := range held {
		if pair := learningPairKey(candidate.A, candidate.B); !together[pair] {
			far[pair], remaining[pair] = true, true
			degree[candidate.A]++
			degree[candidate.B]++
			partners[candidate.A] = append(partners[candidate.A], candidate.B)
			partners[candidate.B] = append(partners[candidate.B], candidate.A)
		}
	}
	room := maxInt(size, 2)
	for len(remaining) > 0 {
		// The hub is the page with the most pairs left; of equals, the first in
		// the material.
		hub := ""
		for _, slug := range slugs {
			if degree[slug] > 0 && (hub == "" || degree[slug] > degree[hub]) {
				hub = slug
			}
		}
		grown, queue := map[string]bool{hub: true}, []string{hub}
		admit := func(slug string) {
			grown[slug] = true
			queue = append(queue, slug)
		}
		// The hub's own pairs, the pages with the most pairs of their own first.
		beside := append([]string{}, partners[hub]...)
		sort.SliceStable(beside, func(i, j int) bool {
			if degree[beside[i]] != degree[beside[j]] {
				return degree[beside[i]] > degree[beside[j]]
			}
			return byOrder(beside[i], beside[j])
		})
		for _, page := range beside {
			if len(grown) >= room {
				break
			}
			if remaining[learningPairKey(hub, page)] {
				admit(page)
			}
		}
		// While there is room: the page with the most pairs left to a page of
		// the call, of equals the first in the material.
		for len(grown) < room {
			counts := map[string]int{}
			for _, candidate := range held {
				if !remaining[learningPairKey(candidate.A, candidate.B)] {
					continue
				}
				switch {
				case grown[candidate.A] && !grown[candidate.B]:
					counts[candidate.B]++
				case grown[candidate.B] && !grown[candidate.A]:
					counts[candidate.A]++
				}
			}
			best, bestCount := "", 0
			for _, slug := range slugs {
				if counts[slug] > bestCount {
					best, bestCount = slug, counts[slug]
				}
			}
			if best == "" {
				break
			}
			admit(best)
		}
		// While there is room still, grown from the pages any of them is a
		// candidate with — not with a page that would ask again a pair an
		// earlier call has shown.
		reasking := func(page string) bool {
			for other := range grown {
				if pair := learningPairKey(page, other); far[pair] && !remaining[pair] {
					return true
				}
			}
			return false
		}
		for len(queue) > 0 && len(grown) < room {
			for _, next := range neighbors[queue[0]] {
				if len(grown) >= room {
					break
				}
				if !grown[next] && !reasking(next) {
					grown[next] = true
					queue = append(queue, next)
				}
			}
			queue = queue[1:]
		}
		members := make([]string, 0, len(grown))
		for page := range grown {
			members = append(members, page)
		}
		sort.SliceStable(members, func(i, j int) bool { return byOrder(members[i], members[j]) })
		take(members)
		for _, candidate := range held {
			pair := learningPairKey(candidate.A, candidate.B)
			if remaining[pair] && grown[candidate.A] && grown[candidate.B] {
				delete(remaining, pair)
				degree[candidate.A]--
				degree[candidate.B]--
			}
		}
	}

	// Pages connected to nothing are shown together, last.
	loose := []string{}
	for _, slug := range slugs {
		if len(neighbors[slug]) == 0 {
			loose = append(loose, slug)
		}
	}
	for start := 0; start < len(loose); start += size {
		take(loose[start:minInt(start+size, len(loose))])
	}
	return batches
}

// LearningBatchKey names a relation call by what it is shown: its pages as
// they stand — their versions, and the ideas their annotations teach — and the
// pairs it is asked about. Two calls shown the same are the same call, so a
// call stands for as long as what it was shown has not changed: a page
// rewritten or annotated again, or a pair no longer asked, is another call.
func LearningBatchKey(batch LearningBatch) string {
	pages := make([]string, 0, len(batch.Pages))
	for _, page := range batch.Pages {
		if page == nil {
			continue
		}
		ideas := make([]string, 0, len(page.Ideas))
		for _, idea := range page.Ideas {
			ideas = append(ideas, idea.ID+"\x00"+idea.Name)
		}
		pages = append(pages, page.Slug+"\x00"+strconv.Itoa(page.Version)+"\x00"+strings.Join(ideas, "\x01"))
	}
	pairs := make([]string, 0, len(batch.Candidates))
	for _, candidate := range batch.Candidates {
		pairs = append(pairs, candidate.A+"\x00"+candidate.B+"\x00"+strings.Join(candidate.Hints, "\x01"))
	}
	shown := strings.Join(pages, "\n") + "\n\x00\n" + strings.Join(pairs, "\n")
	sum := sha256.Sum256([]byte(shown))
	return hex.EncodeToString(sum[:])
}
