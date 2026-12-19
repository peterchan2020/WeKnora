package mastery

import (
	"sort"
	"strings"
	"unicode"
)

// A program is everything a learner will learn in one knowledge base for one
// goal, in the order it is learned — the way a project is broken down. A
// mainline leads to the goal: before each stop of it comes what the stop still
// needs first, the most stood on first; after the goal come the other pages the
// goal is met by, then the rest of the wiki. Each route is one stretch of the
// program (see CutSegment), and the route that goes on from another takes up
// where that one ended. All of it is read off the graph alone: nothing here
// asks a model.

// What a page is in a program — and so what its objectives ask of the learner
// (see roleRequirement).
const (
	// RoleMainline is a stop of the mainline.
	RoleMainline = "mainline"
	// RoleBranch is a page learned for the sake of one the goal is met by.
	RoleBranch = "branch"
	// RoleRest is every other page the wiki can teach.
	RoleRest = "rest"
	// RoleNone is a page the learner said they do not need: on the route so
	// they see it was left out on purpose, and on no route that goes on from it.
	RoleNone = "none"
)

// How much of a program one route holds.
const (
	// SegmentAboutPages is about how many pages a route of a program holds.
	SegmentAboutPages = 16
	// SegmentMinPages is the fewest a route is cut at, where that many pages
	// are left after it: a route of a page or two is no route to learn from.
	SegmentMinPages = 8
	// SegmentMaxPages is the most: a module for every page, for a page is never
	// split and one with half a module's room of ideas has a module to itself.
	SegmentMaxPages = MaxModuleLimit
	// SegmentIdeaRoom is the ideas the pages of a route may hold in all.
	SegmentIdeaRoom = 100
	// MilestoneAboutPages is about how many pages a milestone holds.
	MilestoneAboutPages = 7
	// RedesignWindow is how many pages of what comes next a route designed
	// again is shown, to choose the pages it is for from them.
	RedesignWindow = 30
	// syllabusCore is the weight from which a page is at the core of the goal,
	// as a syllabus weighs it (see syllabus.go): the mainline is the way into
	// the goal through the most of them.
	syllabusCore = 0.75
	// familyRunes and familyShare say when two titles read as one topic (see
	// sameFamily): a beginning they share of so many characters, covering so
	// much of the shorter title.
	familyRunes = 4
	familyShare = 0.6
)

// RoutePlan is what the routes of a program were cut for, as each of them keeps
// it so that the next is cut from the same: the pages the goal is met by, the
// one of them the mainline leads to, and whether the learner asked for the
// material's own order.
type RoutePlan struct {
	Targets []string `json:"targets"`
	// Goal is the page the mainline leads to: one of Targets. Empty where the
	// goal is met by no page — a route designed before programs, gone on from.
	Goal string `json:"goal,omitempty"`
	// MaterialOrder says the learner asked to follow the material's own order,
	// and the program then runs in it.
	MaterialOrder bool `json:"material_order,omitempty"`
}

// Program is a whole program as it stands for one design: every page left to
// learn, in the order it is learned.
type Program struct {
	// Order is every page left to learn, in learning order.
	Order []string
	// Roles says of each page of Order what it is in the program.
	Roles map[string]string
	// Stops are the pages of Order that are stops of the mainline, in their
	// order: a route is cut after one where it can, and a milestone is named
	// after the one it ends with.
	Stops []string
	// Goal is the last stop: the page the program leads to, which ends the
	// route it is reached on. Empty where the program leads to none.
	Goal string
	// Targets are the pages the goal is met by that are left to learn.
	Targets []string
	// MaterialOrder says the program runs in the material's own order.
	MaterialOrder bool
}

// ProgramPlanner reads programs off one learning graph: the graph as it stands,
// with what each page needs first, how many later pages stand on each, and the
// pages in the order that puts what is needed first first.
type ProgramPlanner struct {
	pages map[string]*LearningPage
	// needs is what each page needs first, the cycles broken.
	needs map[string][]LearningRelation
	// holds is, for a page, the pages that need it first.
	holds map[string][]string
	// stood is, for a page, how many pages of the graph stand on it — need it
	// first, or need one that does: how much of what comes later it carries.
	stood map[string]int
	// order is every page, what is needed first coming first.
	order []string
	// near is, for a page with a way to the goal, how many pages that way
	// holds; set for one program at a time (see Program).
	near map[string]int
}

// NewProgramPlanner reads a learning graph as programs are cut from it.
// learnable is every page that can be learned, each once.
func NewProgramPlanner(learnable []*LearningPage, relations []LearningRelation) *ProgramPlanner {
	planner := &ProgramPlanner{
		pages: map[string]*LearningPage{}, holds: map[string][]string{}, stood: map[string]int{},
	}
	slugs := []string{}
	for _, page := range learnable {
		if page == nil || !page.Teachable || page.Slug == "" || planner.pages[page.Slug] != nil {
			continue
		}
		planner.pages[page.Slug] = page
		slugs = append(slugs, page.Slug)
	}
	sort.Strings(slugs)
	planner.needs, _ = RemoveRequiresCycles(slugs, RequiresEdges(planner.pages, relations))
	for _, slug := range slugs {
		for _, edge := range planner.needs[slug] {
			planner.holds[edge.Target] = append(planner.holds[edge.Target], slug)
		}
	}
	planner.order = planner.topological()
	for _, slug := range planner.order {
		seen := map[string]bool{slug: true}
		queue := []string{slug}
		for index := 0; index < len(queue); index++ {
			for _, waiter := range planner.holds[queue[index]] {
				if !seen[waiter] {
					seen[waiter] = true
					queue = append(queue, waiter)
				}
			}
		}
		planner.stood[slug] = len(queue) - 1
	}
	return planner
}

// Has says whether the graph holds a page.
func (p *ProgramPlanner) Has(slug string) bool {
	return p.pages[slug] != nil
}

// Page is a page of the graph by its slug, nil where the graph holds none.
func (p *ProgramPlanner) Page(slug string) *LearningPage {
	return p.pages[slug]
}

// Pages are the pages of the graph by slug.
func (p *ProgramPlanner) Pages() map[string]*LearningPage {
	return p.pages
}

// Needs is what a page needs first, the cycles broken.
func (p *ProgramPlanner) Needs(slug string) []LearningRelation {
	return p.needs[slug]
}

// topological is every page of the graph, what is needed first coming first.
func (p *ProgramPlanner) topological() []string {
	waiting := map[string]int{}
	ready := []string{}
	for slug := range p.pages {
		waiting[slug] = len(p.needs[slug])
		if waiting[slug] == 0 {
			ready = append(ready, slug)
		}
	}
	sort.Strings(ready)
	order := make([]string, 0, len(p.pages))
	for index := 0; index < len(ready); index++ {
		slug := ready[index]
		order = append(order, slug)
		for _, waiter := range p.holds[slug] {
			if waiting[waiter]--; waiting[waiter] == 0 {
				ready = append(ready, waiter)
			}
		}
	}
	if len(order) < len(p.pages) {
		// The cycles are broken, so nothing is left to wait; should anything
		// all the same, it keeps a place rather than the planner running on.
		rest := []string{}
		for slug, left := range waiting {
			if left > 0 {
				rest = append(rest, slug)
			}
		}
		sort.Strings(rest)
		order = append(order, rest...)
	}
	return order
}

// Program is the program for a plan: every page not in done, in learning order.
// done are the pages the routes before covered, and those the learner said they
// do not need: they are held as learned, so nothing is scheduled for their sake
// and no page is held back by them. syllabus weighs pages against the standard
// syllabus of the goal where one was found, nil without: it draws the mainline
// and the order toward the pages at its heart.
//
// The mainline is the chain of prerequisites into the goal that is most worth
// following — the longest, or where a syllabus weighs the pages the way through
// the most of them at the core of the goal (see mainline) — a page of each
// family of near-alike titles kept once; before each stop comes what the stop
// still lacks. Where the learner asked for the material's own order, the
// program is the pages the goal is met by in that order, then the rest of the
// material from the page after the last of them, round to its beginning.
func (p *ProgramPlanner) Program(plan RoutePlan, done map[string]bool, syllabus map[string]float64) *Program {
	program := &Program{
		Order: []string{}, Roles: map[string]string{}, Stops: []string{}, Targets: []string{},
		MaterialOrder: plan.MaterialOrder,
	}
	p.near = nil
	left := map[string]bool{}
	for _, slug := range p.order {
		left[slug] = !done[slug]
	}
	for _, slug := range plan.Targets {
		if left[slug] && !containsString(program.Targets, slug) {
			program.Targets = append(program.Targets, slug)
		}
	}
	scheduled := map[string]bool{}
	emit := func(slug, role string) bool {
		if !left[slug] || scheduled[slug] {
			return false
		}
		scheduled[slug] = true
		program.Order = append(program.Order, slug)
		program.Roles[slug] = role
		return true
	}
	if plan.MaterialOrder {
		for _, slug := range p.byMaterial(program.Targets) {
			if emit(slug, RoleMainline) {
				program.Stops = append(program.Stops, slug)
			}
		}
		material := p.byMaterial(p.order)
		if len(program.Stops) > 0 {
			// The rest of the material follows the last page the goal is met
			// by, and only then comes round to its beginning.
			after := containsStringAt(program.Stops[len(program.Stops)-1], material)
			material = append(append([]string{}, material[after+1:]...), material[:after+1]...)
			program.Goal = program.Stops[len(program.Stops)-1]
		}
		for _, slug := range material {
			emit(slug, RoleRest)
		}
		return program
	}
	goal := plan.Goal
	if !containsString(program.Targets, goal) {
		goal = p.goalOf(program.Targets)
	}
	branch := func(slug string) { emit(slug, RoleBranch) }
	if goal != "" {
		p.near = p.nearness(goal)
		for _, stop := range p.mainline(goal, syllabus) {
			p.schedule(p.lacking(stop, left, scheduled), left, scheduled, syllabus, branch)
			if emit(stop, RoleMainline) {
				program.Stops = append(program.Stops, stop)
			}
		}
		program.Goal = goal
	}
	others := []string{}
	for _, slug := range program.Targets {
		if slug != goal && !scheduled[slug] {
			others = append(others, slug)
		}
	}
	p.weigh(others, syllabus)
	for _, target := range others {
		p.schedule(p.lacking(target, left, scheduled), left, scheduled, syllabus, branch)
		emit(target, RoleBranch)
	}
	rest := []string{}
	for _, slug := range p.order {
		if left[slug] && !scheduled[slug] {
			rest = append(rest, slug)
		}
	}
	p.schedule(rest, left, scheduled, syllabus, func(slug string) { emit(slug, RoleRest) })
	return program
}

// Restrict is a program cut down to the pages named — pages of its Order — and
// what those still need first, ending with the last of them; where that comes
// to fewer than atLeast pages, the pages of the program that follow the last of
// them are taken after it, for a route of a page or two is no route to learn
// from. A route designed again is asked which of what comes next it is for;
// this is what it chose. The program itself where it names none of the pages.
func (p *ProgramPlanner) Restrict(program *Program, named []string, atLeast int) *Program {
	last := -1
	kept := map[string]bool{}
	for index, slug := range program.Order {
		if containsString(named, slug) {
			kept[slug] = true
			last = index
		}
	}
	if last < 0 {
		return program
	}
	before := map[string]bool{}
	for _, slug := range program.Order[:last+1] {
		before[slug] = true
	}
	needed := map[string]bool{}
	var walk func(string)
	walk = func(slug string) {
		for _, edge := range p.needs[slug] {
			if target := edge.Target; before[target] && !needed[target] && !kept[target] {
				needed[target] = true
				walk(target)
			}
		}
	}
	for slug := range kept {
		walk(slug)
	}
	cut := &Program{
		Order: []string{}, Roles: program.Roles, Stops: []string{}, Targets: program.Targets,
		MaterialOrder: program.MaterialOrder,
	}
	for _, slug := range program.Order[:last+1] {
		if kept[slug] || needed[slug] {
			cut.Order = append(cut.Order, slug)
		}
	}
	for _, slug := range program.Order[last+1:] {
		if len(cut.Order) >= atLeast {
			break
		}
		cut.Order = append(cut.Order, slug)
	}
	for _, slug := range cut.Order {
		if containsString(program.Stops, slug) {
			cut.Stops = append(cut.Stops, slug)
		}
	}
	if containsString(cut.Order, program.Goal) {
		cut.Goal = program.Goal
	}
	return cut
}

// goalOf is the page a program leads to: of the pages the goal is met by, the
// one that stands on the most of the others — they are the way to it, so the
// mainline runs through them to it — then the one with the longest chain of
// prerequisites into it, then the most stood on, then the material's order.
// Empty where no page is named.
func (p *ProgramPlanner) goalOf(targets []string) string {
	layers := LearningLayers(p.order, p.needs)
	best, bestKey := "", [4]int{}
	for index, one := range targets {
		over := 0
		for _, other := range targets {
			if other != one && p.standsOn(one, other) {
				over++
			}
		}
		key := [4]int{-over, -layers[one], -p.stood[one], p.pages[one].Order}
		if index == 0 || lessKey(key, bestKey) {
			best, bestKey = one, key
		}
	}
	return best
}

// lessKey says whether the first of two keys of four comes first, from the
// first number on.
func lessKey(a, b [4]int) bool {
	for index := range a {
		if a[index] != b[index] {
			return a[index] < b[index]
		}
	}
	return false
}

// standsOn says whether page needs, sooner or later, what it is asked of.
func (p *ProgramPlanner) standsOn(page, of string) bool {
	seen := map[string]bool{}
	stack := []string{page}
	for len(stack) > 0 {
		slug := stack[len(stack)-1]
		stack, seen[slug] = stack[:len(stack)-1], true
		for _, edge := range p.needs[slug] {
			if edge.Target == of {
				return true
			}
			if !seen[edge.Target] {
				stack = append(stack, edge.Target)
			}
		}
	}
	return false
}

// nearness is, for every page with a way to the goal, how many pages the
// longest way there holds: 0 for the goal, and a page is nearer the goal than
// one it needs first.
func (p *ProgramPlanner) nearness(goal string) map[string]int {
	near := map[string]int{goal: 0}
	for index := len(p.order) - 1; index >= 0; index-- {
		slug := p.order[index]
		if slug == goal {
			continue
		}
		furthest := -1
		for _, edge := range p.needs[slug] {
			if way, reaches := near[edge.Target]; reaches && way+1 > furthest {
				furthest = way + 1
			}
		}
		if furthest >= 0 {
			near[slug] = furthest
		}
	}
	return near
}

// mainline is the chain of prerequisites into the goal that is most worth
// following, shallowest first: where a syllabus weighs the pages, the way
// through the most of them at the core of the goal — then the one whose pages
// weigh the most — and otherwise the longest; of equals, the one reading first.
// Of pages whose titles read as one topic only the first is a stop — the
// others are learned for its sake — save the goal, which always is one.
func (p *ProgramPlanner) mainline(goal string, syllabus map[string]float64) []string {
	type chain struct {
		core   int
		weight float64
		length int
		before string
	}
	better := func(a, b chain) bool {
		switch {
		case a.core != b.core:
			return a.core > b.core
		case a.weight > b.weight+1e-9:
			return true
		case a.weight < b.weight-1e-9:
			return false
		case a.length != b.length:
			return a.length > b.length
		case a.before != b.before:
			return a.before < b.before
		}
		return false
	}
	chains := make(map[string]chain, len(p.order))
	for _, slug := range p.order {
		weight := syllabus[slug]
		worth := chain{weight: weight, length: 1}
		if weight >= syllabusCore {
			worth.core = 1
		}
		best := worth
		for _, edge := range p.needs[slug] {
			prior := chains[edge.Target]
			candidate := chain{core: prior.core + worth.core, weight: prior.weight + worth.weight,
				length: prior.length + 1, before: edge.Target}
			if better(candidate, best) {
				best = candidate
			}
		}
		chains[slug] = best
	}
	stops := []string{}
	for slug := goal; slug != ""; slug = chains[slug].before {
		stops = append(stops, slug)
	}
	kept := []string{}
	for index := len(stops) - 1; index >= 0; index-- {
		stop := stops[index]
		alike := false
		for _, earlier := range kept {
			if sameFamily(p.pages[stop].Title, p.pages[earlier].Title) {
				alike = true
				break
			}
		}
		if !alike || index == 0 {
			kept = append(kept, stop)
		}
	}
	return kept
}

// lacking is what a page still needs first, sooner or later, that is left to
// learn and not taken yet: what is needed first of them coming first.
func (p *ProgramPlanner) lacking(page string, left, scheduled map[string]bool) []string {
	lacking := []string{}
	seen := map[string]bool{}
	var walk func(string)
	walk = func(slug string) {
		for _, edge := range p.needs[slug] {
			target := edge.Target
			if seen[target] || !left[target] || scheduled[target] {
				continue
			}
			seen[target] = true
			walk(target)
			lacking = append(lacking, target)
		}
	}
	walk(page)
	return lacking
}

// schedule takes pages in the order they are learned: nothing before what it
// needs first, and among the pages that lack nothing the one most worth
// learning first — weighed against the syllabus where there is one, then the
// most stood on, then the furthest back from the goal, then the material's
// order. Where nothing lacks nothing, the one that lacks the least.
func (p *ProgramPlanner) schedule(pages []string, left, scheduled map[string]bool, syllabus map[string]float64,
	emit func(string),
) {
	pending := map[string]bool{}
	lacking := map[string]int{}
	for _, slug := range pages {
		if !pending[slug] {
			pending[slug] = true
			for _, edge := range p.needs[slug] {
				if target := edge.Target; left[target] && !scheduled[target] {
					lacking[slug]++
				}
			}
		}
	}
	ready := []string{}
	for slug := range pending {
		if lacking[slug] == 0 {
			ready = append(ready, slug)
		}
	}
	for len(pending) > 0 {
		best := ""
		if len(ready) > 0 {
			for _, slug := range ready {
				if best == "" || p.first(slug, best, syllabus) {
					best = slug
				}
			}
			for index, slug := range ready {
				if slug == best {
					ready = append(ready[:index], ready[index+1:]...)
					break
				}
			}
		} else {
			for slug := range pending {
				if best == "" || lacking[slug] < lacking[best] ||
					(lacking[slug] == lacking[best] && p.first(slug, best, syllabus)) {
					best = slug
				}
			}
		}
		delete(pending, best)
		// The page is taken by what takes it, which says so itself; a page that
		// was taken already — or is not the program's — is still had here.
		emit(best)
		scheduled[best] = true
		for _, waiter := range p.holds[best] {
			if pending[waiter] {
				if lacking[waiter]--; lacking[waiter] == 0 {
					ready = append(ready, waiter)
				}
			}
		}
	}
}

// Scope is the pages a syllabus is to weigh for one plan (see syllabus.go): the
// pages the goal is met by, then whatever they need first, sooner or later —
// the most stood on first — then, to limit pages in all, the pages of the wiki
// the most stand on. done are the pages no route is for, which are not weighed.
func (p *ProgramPlanner) Scope(targets []string, done map[string]bool, limit int) []string {
	needed := map[string]bool{}
	var walk func(string)
	walk = func(slug string) {
		if needed[slug] || done[slug] || p.pages[slug] == nil {
			return
		}
		needed[slug] = true
		for _, edge := range p.needs[slug] {
			walk(edge.Target)
		}
	}
	for _, target := range targets {
		walk(target)
	}
	byStood := func(slugs []string) {
		sort.SliceStable(slugs, func(i, j int) bool {
			if p.stood[slugs[i]] != p.stood[slugs[j]] {
				return p.stood[slugs[i]] > p.stood[slugs[j]]
			}
			return p.pages[slugs[i]].Order < p.pages[slugs[j]].Order
		})
	}
	scope := []string{}
	for _, target := range targets {
		if p.pages[target] != nil && !done[target] && !containsString(scope, target) {
			scope = append(scope, target)
		}
	}
	rest := []string{}
	for slug := range needed {
		if !containsString(scope, slug) {
			rest = append(rest, slug)
		}
	}
	byStood(rest)
	scope = append(scope, rest...)
	rest = rest[:0]
	for _, slug := range p.order {
		if !needed[slug] && !done[slug] {
			rest = append(rest, slug)
		}
	}
	byStood(rest)
	scope = append(scope, rest...)
	if len(scope) > limit {
		scope = scope[:limit]
	}
	return scope
}

// weigh puts pages in the order they are most worth learning first, and is
// those pages.
func (p *ProgramPlanner) weigh(pages []string, syllabus map[string]float64) []string {
	sort.SliceStable(pages, func(i, j int) bool { return p.first(pages[i], pages[j], syllabus) })
	return pages
}

// first says whether a page comes before another in the order a program takes
// them: by the syllabus where one weighs them, then by how many pages stand on
// them, then by how far back from the goal they stand, then by the material's
// order.
func (p *ProgramPlanner) first(a, b string, syllabus map[string]float64) bool {
	if len(syllabus) > 0 && syllabus[a] != syllabus[b] {
		return syllabus[a] > syllabus[b]
	}
	if p.stood[a] != p.stood[b] {
		return p.stood[a] > p.stood[b]
	}
	if p.near != nil && p.near[a] != p.near[b] {
		return p.near[a] > p.near[b]
	}
	if p.pages[a].Order != p.pages[b].Order {
		return p.pages[a].Order < p.pages[b].Order
	}
	return a < b
}

// byMaterial is pages as the material takes them: by where their earliest
// source appears, then by slug.
func (p *ProgramPlanner) byMaterial(slugs []string) []string {
	ordered := append([]string{}, slugs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if p.pages[ordered[i]].Order != p.pages[ordered[j]].Order {
			return p.pages[ordered[i]].Order < p.pages[ordered[j]].Order
		}
		return ordered[i] < ordered[j]
	})
	return ordered
}

// sameFamily says whether two titles read as one topic: they begin alike over
// familyRunes characters, covering familyShare of the shorter one, and what
// sets them apart is not a number alone — "RAID 0" and "RAID 5", "Chapter 1"
// and "Chapter 2" are each a topic of their own. So a page on a topic and one
// on a corner of it are learned together, and a mainline stops at one of them.
func sameFamily(a, b string) bool {
	one, two := []rune(titleText(a)), []rune(titleText(b))
	shared := 0
	for shared < len(one) && shared < len(two) && one[shared] == two[shared] {
		shared++
	}
	if shared < familyRunes || float64(shared) < familyShare*float64(minInt(len(one), len(two))) {
		return false
	}
	return !(numberOrNothing(one[shared:]) && numberOrNothing(two[shared:]))
}

// numberOrNothing says whether a stretch of a title is digits alone.
func numberOrNothing(text []rune) bool {
	for _, r := range text {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// titleText is a title as titles are compared: its letters and digits, lowercase.
func titleText(title string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, title))
}

// IsStop says whether a page is a stop of a program's mainline.
func (program *Program) IsStop(slug string) bool {
	return containsString(program.Stops, slug)
}

// CutSegment is the first route of a program: its pages from the first, cut
// where a route holds them well — after a stop of the mainline where it can,
// about SegmentAboutPages pages in, at least SegmentMinPages while so many are
// left after it, at most SegmentMaxPages, holding no more than SegmentIdeaRoom
// ideas. The goal ends the route it is reached on: what comes after it is
// another route. Nil where nothing is left to learn.
func CutSegment(program *Program, pages map[string]*LearningPage) []string {
	return CutSegmentEnding(program, pages, "")
}

// CutSegmentEnding is CutSegment on a route changed in place, which ends with
// ending — the page the route ended with before, where that is a stop of the
// mainline the route may still end with, as a route is cut after a stop. The
// learner asked for a change to the route, not for another stretch: with a page
// of it gone, the route does not grow a page it never had. The goal still ends
// the route it is reached on, and where ending cannot be kept the route is cut
// as CutSegment cuts it.
func CutSegmentEnding(program *Program, pages map[string]*LearningPage, ending string) []string {
	order := program.Order
	if len(order) == 0 {
		return nil
	}
	room := 0
	for ideas := 0; room < len(order) && room < SegmentMaxPages; room++ {
		if ideas += len(pageIdeas(pages[order[room]])); ideas > SegmentIdeaRoom {
			break
		}
	}
	take := maxInt(room, 1)
	if goal := containsStringAt(program.Goal, order); goal >= 0 && goal < room && goal+1 >= SegmentMinPages {
		take = goal + 1
	} else if kept := containsStringAt(ending, order); kept >= 0 && kept < room && program.IsStop(ending) &&
		kept+1 >= SegmentMinPages && len(order)-kept >= SegmentMinPages {
		take = kept + 1
	} else {
		best, distance := -1, 0
		for index := range order[:take] {
			held := index + 1
			if !program.IsStop(order[index]) || held < SegmentMinPages || len(order)-held < SegmentMinPages {
				continue
			}
			if space := abs(held - SegmentAboutPages); best < 0 || space <= distance {
				best, distance = index, space
			}
		}
		if best >= 0 {
			take = best + 1
		}
	}
	return order[:take]
}

// Milestones is a route of a program split into milestones, about
// MilestoneAboutPages pages each and never more than MaxMilestones, the widest
// as small as the pages allow. A milestone that holds a stop of the mainline is
// named after the last of them; what follows the last stop of the route — the
// rest of the wiki once the goal is met — is split as its pages come, each
// milestone named after the page in it that the most stand on. Nil where the
// route is one milestone.
func (p *ProgramPlanner) Milestones(program *Program, segment []string) []Milestone {
	if len(segment) == 0 {
		return nil
	}
	// Units are what a milestone is cut of: a stretch ending with a stop of the
	// mainline, and — after the last of them — single pages.
	units := [][2]int{}
	start := 0
	for index, slug := range segment {
		if program.IsStop(slug) {
			units = append(units, [2]int{start, index + 1})
			start = index + 1
		}
	}
	for index := start; index < len(segment); index++ {
		units = append(units, [2]int{index, index + 1})
	}
	count := minInt(maxInt(1, (len(segment)+MilestoneAboutPages-1)/MilestoneAboutPages), MaxMilestones)
	count = minInt(count, len(units))
	if count < 2 {
		return nil
	}
	groups, _ := groupUnits(units, count)
	milestones := make([]Milestone, 0, len(groups))
	for _, group := range groups {
		named := -1
		for index := group[1] - 1; index >= group[0]; index-- {
			if program.IsStop(segment[index]) {
				named = index
				break
			}
		}
		if named < 0 {
			named = group[0]
			for index := group[0] + 1; index < group[1]; index++ {
				if p.stood[segment[index]] > p.stood[segment[named]] {
					named = index
				}
			}
		}
		milestones = append(milestones, Milestone{Pages: append([]string{}, segment[group[0]:group[1]]...), Name: p.pages[segment[named]].Title})
	}
	return milestones
}

// programModules cuts a route's pages, in the order the program takes them,
// into modules: one closes before it would hold more than MaxObjectivesPerModule
// ideas, and after a stop of the mainline. pages maps a slug to its page.
func programModules(segment []string, program *Program, pages map[string]*LearningPage) []PlannedModule {
	modules := []PlannedModule{}
	module := PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
	for _, slug := range segment {
		ideas := pageIdeas(pages[slug])
		if len(ideas) > MaxObjectivesPerModule {
			ideas = ideas[:MaxObjectivesPerModule]
		}
		if len(module.Ideas) > 0 && (len(module.Ideas)+len(ideas) > MaxObjectivesPerModule || program.IsStop(module.Pages[len(module.Pages)-1])) {
			modules = append(modules, module)
			module = PlannedModule{Pages: []string{}, Ideas: []PlannedIdea{}}
		}
		module.Pages = append(module.Pages, slug)
		for _, idea := range ideas {
			module.Ideas = append(module.Ideas, PlannedIdea{Page: slug, Idea: idea})
		}
	}
	if len(module.Ideas) > 0 {
		modules = append(modules, module)
	}
	return modules
}

// containsStringAt is where slugs holds a value, -1 where it does not.
func containsStringAt(value string, slugs []string) int {
	for index, slug := range slugs {
		if slug == value {
			return index
		}
	}
	return -1
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
