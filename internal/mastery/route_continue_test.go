package mastery

// A route that goes on from one the learner already has: what the design is
// told of that route, which pages it leaves out, and how asking to go on again
// and again takes the next stretch of the same program — and only on being
// asked.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// routeProgressOf is a route on one module, a page to an objective, on the
// pages the routes before it already covered.
func routeProgressOf(id string, coveredBefore []string, pages ...string) *LearningProgress {
	progress := NewLearningProgress(id, 0)
	progress.CoveredBefore = coveredBefore
	module := NewLearningModule(id+"_m0", "起步", 0)
	for index, slug := range pages {
		module.KnowledgePoints = append(module.KnowledgePoints, &KnowledgePoint{
			ID: fmt.Sprintf("%s_m0_kp%d", id, index), Name: "目标 " + slug, Type: KnowledgeConcept,
			ModuleID: module.ID, PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
			RequiredVisualTasks: []string{}, Page: &PageRef{Slug: slug, Title: "标题 " + slug},
		})
	}
	ReplaceModules(progress, []*LearningModule{module})
	return progress
}

// routePageSlugs is every page a plan puts on a route.
func routePageSlugs(plan *LearningPlan) []string {
	slugs := []string{}
	for _, module := range plan.Modules {
		slugs = append(slugs, module.Pages...)
	}
	return slugs
}

func TestReadSkipCovered(t *testing.T) {
	for reply, want := range map[string]bool{
		`{"targets":["a"],"skip_covered":true}`:           true,
		`{"targets":["a"],"skip_covered":" True "}`:       true,
		`{"targets":["a"],"skip_covered":false}`:          false,
		`{"targets":["a"]}`:                               false,
		`here you go: {"targets":["a"],"skip_covered":1}`: false,
		"no json": false,
	} {
		if got := ReadSkipCovered(reply); got != want {
			t.Errorf("ReadSkipCovered(%q) = %v, want %v", reply, got, want)
		}
	}
}

// needsOf is requires edges, held surely, from a page to each of the pages it
// needs first.
func needsOf(source string, targets ...string) []LearningRelation {
	out := []LearningRelation{}
	for _, target := range targets {
		out = append(out, LearningRelation{Source: source, Target: target, Relation: RelationRequires, Weight: 0.9})
	}
	return out
}

// row is pages by slug — each something to learn, with one idea — in the
// material's order they are given, from order.
func row(order int, slugs ...string) []*LearningPage {
	pages := make([]*LearningPage, 0, len(slugs))
	for index, slug := range slugs {
		pages = append(pages, &LearningPage{Slug: slug, Title: "Page " + slug, Order: order + index, Teachable: true,
			Ideas: []LearningIdea{{ID: "k1", Name: "Idea " + slug, Type: KnowledgeConcept}}})
	}
	return pages
}

// The pages are chosen told of the route the learner already has — in the same
// envelope a revision of a route is shown in — and a first design is told none
// of it. Going on is told apart from a change: it is not the reply's to say,
// and only a route designed again is asked which of what comes next it is for.
func TestTargetsPromptTellsOfTheRouteBefore(t *testing.T) {
	pages, _ := learningFixture()
	first := TargetsPrompt("zh", "学会 RAG", "", pages, nil)
	if strings.Contains(first, "skip_covered") || strings.Contains(first, "<previous_route>") {
		t.Errorf("a first design is told of a route or asked to skip one:\n%s", first)
	}

	progress := routeProgressOf("path-a", nil, "tokens", "vectors")
	before := &RouteBefore{Name: "上一条", Progress: progress, Continue: true, Redesign: true}
	before.Digest = RouteDigest("zh", before.Name, progress, map[string]string{})
	shown := TargetsPrompt("zh", "学会 RAG", "", pages, before)
	if strings.Contains(shown, "skip_covered") {
		t.Errorf("going on is asked of the reply, and it is not the reply's to say:\n%s", shown)
	}
	envelope := strings.Index(shown, "<previous_route>")
	if envelope < 0 || !strings.Contains(shown, "<previous_route>\n学习者已经看过的路线") ||
		strings.Index(shown, "</previous_route>") < envelope ||
		!strings.Contains(shown, "tokens 标题 tokens") {
		t.Errorf("the route before is not shown inside its envelope:\n%s", shown)
	}
	// What comes next is the next stretch of the path, in learning order, and
	// a route holds about sixteen pages; the reply is told so, and is not asked
	// for destinations.
	for _, told := range []string{"那条路线现在要重新设计", "接下来要学的页面", "按学习顺序排好", "这些页面里没有与目标相关的页面时",
		"约 16 页"} {
		if !strings.Contains(shown, told) {
			t.Errorf("going on is not told %q:\n%s", told, shown)
		}
	}
	if strings.Contains(shown, "目的地") || strings.Contains(shown, "material_order") {
		t.Errorf("the reply is asked for destinations:\n%s", shown)
	}
	if !strings.Contains(shown, "<pages>\n{\"goal\":\"学会 RAG\",\"pages\":[") ||
		strings.Contains(shown, "tokens 标题 tokens\n<pages>") {
		t.Errorf("the pages are not shown as data after the route:\n%s", shown)
	}
	english := TargetsPrompt("en", "learn RAG", "skip these", pages, &RouteBefore{Name: "last",
		Progress: routeProgressOf("path-a", nil, lineOf(0, 10)...), Continue: true, Redesign: true})
	for _, told := range []string{"is to be designed again", "come next on the path", "in learning order",
		"about 16 pages", `{"targets":[]}`,
		"The learner asked for this, in their own words: skip these"} {
		if !strings.Contains(english, told) {
			t.Errorf("going on in English is not told %q:\n%s", told, english)
		}
	}
	if strings.Contains(english, "destination") || strings.Contains(english, "material_order") {
		t.Errorf("going on in English asks for destinations:\n%s", english)
	}

	// A change that is not going on: the route is shown, and skipping what it
	// covers is the model's to read of the learner's words.
	before.Continue, before.Redesign = false, false
	changed := TargetsPrompt("en", "learn RAG", "skip these", pages, before)
	if !strings.Contains(changed, `"skip_covered":false`) ||
		!strings.Contains(changed, "When their change is to skip what it covers") ||
		strings.Contains(changed, "is to be designed again") {
		t.Errorf("a change is told the route goes on:\n%s", changed)
	}

	// Nothing to tell of: no block, and the field is still the model's to answer
	// on a change — and on a route that goes on there is nothing to answer.
	bare := TargetsPrompt("en", "learn RAG", "", pages, &RouteBefore{})
	if strings.Contains(bare, "<previous_route>") || !strings.Contains(bare, `"skip_covered":false`) {
		t.Errorf("an unreadable route before still shapes the prompt oddly:\n%s", bare)
	}
	if goingOn := TargetsPrompt("en", "learn RAG", "", pages, &RouteBefore{Continue: true, Redesign: true}); strings.Contains(goingOn,
		"<previous_route>") || strings.Contains(goingOn, "skip_covered") {
		t.Errorf("going on from an unreadable route asks the reply something:\n%s", goingOn)
	}
}

// A route that goes on from the one the learner has is told of it when it is
// named, so that it does not take that route's name for its own.
func TestRouteNamingPromptSaysTheRouteGoesOn(t *testing.T) {
	pages, relations := learningFixture()
	cut, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Graph: &LearningGraph{Pages: pages, Relations: relations}, Candidates: []string{"rag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := RouteNamingPrompt("zh", "learn RAG", cut.Plan, pageIndex(pages), nil)
	if strings.Contains(plain, "接着学习者已有的") {
		t.Errorf("a first route is named as going on from one:\n%s", plain)
	}
	if !strings.Contains(RouteNamingPrompt("zh", "learn RAG", cut.Plan, pageIndex(pages),
		&RouteBefore{Continue: true}), "接着学习者已有的一条路线往后走") {
		t.Errorf("a route that goes on is not told to say so")
	}
	if !strings.Contains(RouteNamingPrompt("en", "learn RAG", cut.Plan, pageIndex(pages),
		&RouteBefore{Continue: true}), "goes on from one the learner already has") {
		t.Errorf("no English continuation naming")
	}
	// A change to the route itself is not a route that goes on.
	if strings.Contains(RouteNamingPrompt("en", "learn RAG", cut.Plan, pageIndex(pages),
		&RouteBefore{Continue: false}), "goes on from one") {
		t.Errorf("a revision is named as going on from a route")
	}
}

// A route that goes on from one the learner already has is not asked which
// pages it is for: it is the next stretch of the program, what every route
// before covered is left out, and one reply names it — told that it goes on.
// A route cut before there were programs has its own pages stand for the pages
// the goal is met by.
func TestPlanGraphRouteGoesOnFromTheRouteBefore(t *testing.T) {
	pages, relations := learningFixture()
	graph := &LearningGraph{Pages: pages, Relations: relations}
	before := &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, "tokens", "vectors", "embeddings"),
		Continue: true}
	before.Covered = RouteCoverage(before.Progress)
	ask := &graphAsk{targets: `{"targets":["rag","retrieval","tokens"]}`,
		naming: `{"name":"检索之后","description":"接着讲"}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Language: "zh", Graph: graph,
		Candidates: []string{"tokens", "rag"}, AskTargets: ask.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}

	// One reply: the naming. Which pages the route is for is not put to the
	// model — what the model would have said of it is not read.
	if len(ask.asked) != 1 || plan.Replies != 1 || !strings.Contains(ask.asked[0], "<route>") {
		t.Fatalf("%d prompts, %d replies:\n%s", len(ask.asked), plan.Replies, strings.Join(ask.asked, "\n"))
	}
	// Every page the goal was met by is had, so the route is for what is left,
	// the most stood on first; the three the most stand on are named.
	if got := strings.Join(plan.Targets, ","); got != "retrieval,rerank,rag" || !plan.SkipCovered {
		t.Errorf("targets %v, going on %v", plan.Targets, plan.SkipCovered)
	}
	onRoute := strings.Join(routePageSlugs(plan.Plan), ",")
	if strings.Contains(onRoute, "tokens") || strings.Contains(onRoute, "vectors") ||
		strings.Contains(onRoute, "embeddings") {
		t.Errorf("a page the routes before covered is on the route again: %s", onRoute)
	}
	if onRoute != "retrieval,rerank,rag,founder" {
		t.Errorf("pages %s", onRoute)
	}
	if omitted := strings.Join(plan.Plan.Omitted, ","); omitted != "" {
		t.Errorf("what the routes before covered is counted as left out for room: %s", omitted)
	}
	for _, module := range plan.Modules {
		for _, knowledge := range module.KnowledgePoints {
			for _, prerequisite := range knowledge.PrerequisiteIDs {
				if !strings.HasPrefix(prerequisite, "path-b_") {
					t.Errorf("an objective is gated on a page the routes before covered: %s", prerequisite)
				}
			}
		}
	}
	if plan.Name != "检索之后" || !strings.Contains(ask.asked[0], "接着学习者已有的一条路线往后走") {
		t.Errorf("the route is not named as going on: %q\n%s", plan.Name, ask.asked[0])
	}
}

// Going on takes the next stretch of the program the route before was cut for,
// and going on again the next, until nothing is left: each route about sixteen
// pages, cut after a stop, none putting a page on a route twice — and the
// model is asked nothing but the naming. Asked once more, there is nothing to
// go on to.
func TestGoingOnTakesTheNextStretchOfTheSameProgram(t *testing.T) {
	pages, relations := chainPages(60)
	graph := &LearningGraph{Pages: pages, Relations: relations}
	ask := &graphAsk{targets: `{"targets":["s60"]}`, naming: `{"name":"接着走"}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "走到第六十站", Graph: graph, Candidates: []string{"s60"}, AskTargets: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	keeps := plan.Route
	all := routePageSlugs(plan.Plan)
	asked := len(ask.asked)
	for number := 2; len(all) < 60; number++ {
		id := fmt.Sprintf("path-%d", number)
		progress := routeProgressOf(id, nil, all...)
		before := &RouteBefore{Name: "上一条", Progress: progress, Continue: true, Plan: keeps}
		before.Covered = RouteCoverage(progress)
		plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
			PathID: id, Goal: "走到第六十站", Graph: graph, AskTargets: ask.ask, Before: before,
		})
		if err != nil {
			t.Fatalf("going on, route %d: %v", number, err)
		}
		// The same program, and one reply: the naming.
		if plan.Route.Goal != "s60" || strings.Join(plan.Route.Targets, ",") != "s60" || plan.Replies != 1 ||
			len(plan.Plan.Omitted) != 0 {
			t.Fatalf("route %d is cut for %+v in %d replies", number, plan.Route, plan.Replies)
		}
		for _, slug := range routePageSlugs(plan.Plan) {
			if containsString(all, slug) {
				t.Fatalf("route %d puts %s on a route again", number, slug)
			}
			all = append(all, slug)
		}
		if len(ask.asked) != asked+number-1 {
			t.Fatalf("route %d: the pages were put to the model", number)
		}
	}
	if got := strings.Join(all, ","); got != strings.Join(chainOf(0, 60), ",") {
		t.Errorf("the routes do not cover the program once, in its order")
	}
	// Five prompts in all: the first route asked which pages the goal is met by
	// and its name; every route that goes on is asked for its name only.
	if len(ask.asked) != 5 {
		t.Errorf("%d prompts for four routes: a route that goes on is asked for its name only", len(ask.asked))
	}

	// With every page on a route, there is nothing to go on to, and the model
	// is not asked.
	progress := routeProgressOf("path-9", nil, all...)
	before := &RouteBefore{Name: "最后一条", Progress: progress, Continue: true, Plan: keeps}
	before.Covered = RouteCoverage(progress)
	if _, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-10", Goal: "走到第六十站", Graph: graph, AskTargets: ask.ask, Before: before,
	}); !errors.Is(err, ErrGraphNoTargets) || len(ask.asked) != 5 {
		t.Errorf("a route with nothing after it: %v, asked %d times in all", err, len(ask.asked))
	}
}

// A model that cannot be asked changes nothing about which pages the route
// takes — where the pages stand is the graph's to say — and names nothing; with
// every page that can be learned already on a route, there is nothing to go on
// to, and the model is not asked.
func TestPlanGraphRouteGoesOnWithoutAnAnswer(t *testing.T) {
	pages, relations := learningFixture()
	graph := &LearningGraph{Pages: pages, Relations: relations}
	before := &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, "tokens", "vectors", "embeddings"),
		Continue: true}
	before.Covered = RouteCoverage(before.Progress)
	ask := &graphAsk{fail: errors.New("the provider is down")}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph,
		Candidates: []string{"tokens", "rag", "retrieval"}, AskTargets: ask.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// What stands on what was covered, the most stood on first; the naming is
	// the one reply.
	if got := strings.Join(plan.Targets, ","); got != "retrieval,rerank,rag" || !plan.SkipCovered {
		t.Errorf("targets %v, going on %v", plan.Targets, plan.SkipCovered)
	}
	if onRoute := strings.Join(routePageSlugs(plan.Plan), ","); onRoute != "retrieval,rerank,rag,founder" {
		t.Errorf("pages %s", onRoute)
	}
	// No page is put to a model that cannot answer — which pages the route is
	// for is not asked at all, and the naming it fails changes nothing.
	for _, prompt := range ask.asked {
		if strings.Contains(prompt, "<pages>") {
			t.Errorf("the pages were put to a model that cannot answer:\n%s", prompt)
		}
	}

	// Not asked at all: the same pages, named after their own.
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute with no model to ask: %v", err)
	}
	if got := strings.Join(plan.Targets, ","); got != "retrieval,rerank,rag" || plan.Replies != 0 {
		t.Errorf("targets %v without a model, in %d replies", plan.Targets, plan.Replies)
	}

	// With every page that can be learned already on a route, there is nothing
	// to go on to, and the model is not asked.
	ask = &graphAsk{targets: `{"targets":["rag"]}`}
	before.Covered = RouteCoverage(routeProgressOf("path-a", nil,
		"tokens", "vectors", "embeddings", "retrieval", "rerank", "rag", "founder"))
	if _, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph,
		Candidates: []string{"rag"}, AskTargets: ask.ask, Before: before,
	}); !errors.Is(err, ErrGraphNoTargets) || len(ask.asked) != 0 {
		t.Errorf("a route with nothing after it: %v, asked %d times", err, len(ask.asked))
	}
}

// lineGraph is a material of pages in a row — nothing needing anything first —
// from the page numbered first, each cut into ideas objectives.
func lineGraph(first, count, ideas int) *LearningGraph {
	pages := make([]*LearningPage, 0, count)
	for index := 0; index < count; index++ {
		slug := fmt.Sprintf("p%03d", first+index)
		page := &LearningPage{Slug: slug, Title: "Page " + slug, Order: first + index, Teachable: true,
			Ideas: []LearningIdea{}}
		for idea := 0; idea < ideas; idea++ {
			page.Ideas = append(page.Ideas, LearningIdea{ID: fmt.Sprintf("k%d", idea+1), Name: fmt.Sprintf("Idea %d", idea+1),
				Type: KnowledgeConcept})
		}
		pages = append(pages, page)
	}
	return &LearningGraph{Pages: pages}
}

// lineOf is the slugs of a run of a line graph, from first, count long.
func lineOf(first, count int) []string {
	slugs := make([]string, 0, count)
	for index := first; index < first+count; index++ {
		slugs = append(slugs, fmt.Sprintf("p%03d", index))
	}
	return slugs
}

// A route holds what a route holds, whatever the route before held: where the
// pages that come next are thick with ideas, fewer of them fill it.
func TestARouteGoingOnHoldsARoutesWorth(t *testing.T) {
	// Thirty pages before, each of one idea; what comes next holds six ideas a
	// page, and sixteen of them fill the room.
	graph := lineGraph(0, 30, 1)
	graph.Pages = append(graph.Pages, lineGraph(30, 60, 6).Pages...)
	before := &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, lineOf(0, 30)...), Continue: true}
	before.Covered = RouteCoverage(before.Progress)
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "g", Graph: graph, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// Nothing stands on anything in a row of loose pages: the route is for the
	// pages that follow in the material's order.
	if got := strings.Join(routePageSlugs(plan.Plan), ","); got != strings.Join(lineOf(30, SegmentIdeaRoom/6), ",") {
		t.Errorf("pages %s, want the first %d pages", got, SegmentIdeaRoom/6)
	}
	if got := strings.Join(plan.Targets, ","); got != strings.Join(lineOf(30, 3), ",") {
		t.Errorf("targets %s", got)
	}
}

// A route designed again is the one route that goes on which is asked which of
// what comes next it is for: the pages are the next stretch of the path, in
// learning order; the model's choice stands, cut down to it and what it still
// needs first.
func TestPlanGraphRouteDesignedAgainChoosesFromWhatComesNext(t *testing.T) {
	pages, relations := learningFixture()
	graph := &LearningGraph{Pages: pages, Relations: relations}
	before := &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, "tokens", "vectors", "embeddings"),
		Continue: true, Redesign: true}
	before.Covered = RouteCoverage(before.Progress)
	ask := &graphAsk{targets: `{"targets":["rag"]}`, naming: `{"name":"又是检索","description":"接着讲"}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Language: "zh", Graph: graph,
		Candidates: []string{"tokens", "rag"}, AskTargets: ask.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// Two replies: which pages, then the naming.
	if plan.Replies != 2 || len(ask.asked) != 2 || !strings.Contains(ask.asked[0], "那条路线现在要重新设计") {
		t.Fatalf("%d replies, asked %d prompts", plan.Replies, len(ask.asked))
	}
	// Shown what comes next, in learning order — and none of the pages covered.
	shown := ask.asked[0]
	if !strings.Contains(shown, "<previous_route>") || !strings.Contains(shown, "上一条路线「上一条」") ||
		!strings.Contains(shown, "约 16 页") {
		t.Errorf("the route before and the length are not told of:\n%s", shown)
	}
	for _, slug := range []string{`"slug":"tokens"`, `"slug":"vectors"`, `"slug":"embeddings"`, `"slug":"acme"`} {
		if strings.Contains(shown, slug) {
			t.Errorf("a page that is not after the routes before is put to the model: %s\n%s", slug, shown)
		}
	}
	last := -1
	for _, slug := range []string{`"slug":"retrieval"`, `"slug":"rerank"`, `"slug":"rag"`, `"slug":"founder"`} {
		at := strings.Index(shown, slug)
		if at < 0 {
			t.Errorf("what comes next is not shown: %s\n%s", slug, shown)
			continue
		}
		if at < last {
			t.Errorf("what comes next is not shown in the order it is learned: %s\n%s", slug, shown)
		}
		last = at
	}
	// RAG is chosen; what it still needs first is the route's too, and too few
	// pages make up the count from what follows.
	if strings.Join(plan.Targets, ",") != "rag" || !plan.SkipCovered {
		t.Errorf("targets %v, going on %v", plan.Targets, plan.SkipCovered)
	}
	if onRoute := strings.Join(routePageSlugs(plan.Plan), ","); onRoute != "retrieval,rerank,rag,founder" {
		t.Errorf("pages %s", onRoute)
	}
	if plan.Name != "又是检索" {
		t.Errorf("the route is named %q", plan.Name)
	}

	// A model that says nothing of what comes next is for the goal is believed:
	// there is nothing to go on to. One that fails leaves the next stretch as
	// it stands.
	before = &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, "tokens"), Continue: true, Redesign: true}
	before.Covered = RouteCoverage(before.Progress)
	nothing := &graphAsk{targets: `{"targets":[]}`}
	if _, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, AskTargets: nothing.ask, Before: before,
	}); !errors.Is(err, ErrGraphNoTargets) {
		t.Errorf("a stretch with nothing for the goal: %v", err)
	}
	down := &graphAsk{fail: errors.New("the provider is down")}
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, AskTargets: down.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute with a model that fails: %v", err)
	}
	// The route before named no page the goal is met by, so what comes next is
	// what is left, the most stood on first.
	if got := strings.Join(routePageSlugs(plan.Plan), ","); got != "vectors,embeddings,retrieval,rerank,rag,founder" {
		t.Errorf("a model that fails: %s", got)
	}
	if got := strings.Join(plan.Targets, ","); got != "vectors,embeddings,retrieval" {
		t.Errorf("targets %s", got)
	}
	// A page the model names that is not among what comes next names nothing.
	afar := &graphAsk{targets: `{"targets":["tokens","nowhere"]}`}
	if plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, AskTargets: afar.ask, Before: before,
	}); err != nil || len(routePageSlugs(plan.Plan)) != 6 {
		t.Errorf("a page outside what comes next changes the route: %v %v", err, routePageSlugs(plan.Plan))
	}
}

// A reply that says no page is for the route is told from one that is no answer
// at all: the first carries an empty list, the second no list.
func TestNamedNoTargets(t *testing.T) {
	for reply, want := range map[string]bool{
		`{"targets":[]}`:                        true,
		`{"targets":[],"material_order":false}`: true,
		`{"targets":["a"]}`:                     false,
		`{"targets":"a"}`:                       false,
		`{"material_order":false}`:              false,
		`no json at all`:                        false,
		``:                                      false,
	} {
		if got := NamedNoTargets(reply); got != want {
			t.Errorf("NamedNoTargets(%q) = %v, want %v", reply, got, want)
		}
	}
}

// The learner's own words may ask to go on without the tutor saying so: what
// the model read of them stands, and otherwise the route before is only shown.
func TestPlanGraphRouteReadsGoingOnFromTheWords(t *testing.T) {
	pages, relations := learningFixture()
	graph := &LearningGraph{Pages: pages, Relations: relations}
	before := &RouteBefore{Name: "上一条", Progress: routeProgressOf("path-a", nil, "tokens"), Continue: false}
	before.Covered = RouteCoverage(before.Progress)

	asked := &graphAsk{targets: `{"targets":["rag"],"skip_covered":true}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, Candidates: []string{"rag"},
		AskTargets: asked.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if !plan.SkipCovered || strings.Contains(strings.Join(routePageSlugs(plan.Plan), ","), "tokens") {
		t.Errorf("the words asked to go on and the route did not: going on %v, pages %v", plan.SkipCovered,
			routePageSlugs(plan.Plan))
	}

	// Any other change: what the route before covers is had all the same, and
	// is not put on the route again — only the flag differs.
	asked = &graphAsk{targets: `{"targets":["rag"],"skip_covered":false}`}
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, Candidates: []string{"rag"},
		AskTargets: asked.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.SkipCovered || strings.Contains(strings.Join(routePageSlugs(plan.Plan), ","), "tokens") {
		t.Errorf("a change was taken as going on: going on %v, pages %v", plan.SkipCovered, routePageSlugs(plan.Plan))
	}
	if !strings.Contains(asked.asked[0], "When their change is to skip what it covers") ||
		!strings.Contains(asked.asked[0], `"slug":"founder"`) {
		// A change is shown every page that is not covered, from the start of
		// the material: it does not go on from anywhere.
		t.Errorf("the route before is not shown as what is being changed:\n%s", asked.asked[0])
	}

	// With no route to go on from, a flag the model invents moves nothing.
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-b", Goal: "learn RAG", Graph: graph, Candidates: []string{"rag"},
		AskTargets: asked.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.SkipCovered {
		t.Errorf("a first design goes on from nothing")
	}
}

// A route changed in place keeps leading where it did: the model is told the
// pages the route is for, and where its answer names the same pages — or names
// none that can be read — they stand, with the order the routes were cut by.
// Another destination is listened to.
func TestARouteChangedInPlaceKeepsItsDestination(t *testing.T) {
	pages, relations := chainPages(60)
	graph := &LearningGraph{Pages: pages, Relations: relations}
	ask := &graphAsk{targets: `{"targets":["s60"],"material_order":true}`, naming: `{"name":"按顺序"}`}
	first, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "按顺序学到第六十站", Language: "zh", Graph: graph, Candidates: []string{"s60"},
		AskTargets: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if !first.Route.MaterialOrder || strings.Join(first.Route.Targets, ",") != "s60" {
		t.Fatalf("the first route is cut for %+v", first.Route)
	}
	firstPages := strings.Join(routePageSlugs(first.Plan), ",")
	shown := &RouteBefore{Name: "按顺序", Progress: routeProgressOf("path-1", nil, routePageSlugs(first.Plan)...),
		Revised: true, Plan: first.Route}
	revise := func(reply string) *GraphPlan {
		ask := &graphAsk{targets: reply, naming: `{"name":"按顺序"}`}
		before := *shown
		plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
			PathID: "path-1", Goal: "按顺序学到第六十站", Language: "zh", Graph: graph, Request: "第五十页不要求",
			AskTargets: ask.ask, Before: &before,
		})
		if err != nil {
			t.Fatalf("PlanGraphRoute changing the route in place with %q: %v", reply, err)
		}
		if !strings.Contains(ask.asked[0], `"current_targets":["s60"]`) ||
			!strings.Contains(ask.asked[0], "原样返回 current_targets") {
			t.Errorf("the model is not told to keep the destination:\n%s", ask.asked[0])
		}
		return plan
	}
	for _, reply := range []string{
		`{"targets":["s60"],"material_order":false}`, // the same pages: the order it was cut by stays
		`{"targets":[]}`,
		"not json",
	} {
		plan := revise(reply)
		if plan.Route.Goal != "s60" || !plan.Route.MaterialOrder || strings.Join(plan.Route.Targets, ",") != "s60" {
			t.Errorf("changed in place with %q, the route is cut for %+v", reply, plan.Route)
		}
		if pages := strings.Join(routePageSlugs(plan.Plan), ","); pages != firstPages {
			t.Errorf("changed in place with %q, the route's pages are %s", reply, pages)
		}
	}
	plan := revise(`{"targets":["s30"],"material_order":false}`)
	if plan.Route.Goal != "s30" || plan.Route.MaterialOrder || strings.Join(plan.Route.Targets, ",") != "s30" {
		t.Errorf("the learner asked for another destination and the route is cut for %+v", plan.Route)
	}
}

// A route changed in place ends where it did: with a page of it said to be not
// needed, the route is that page shorter — it does not grow the page that comes
// next to fill the room — and the page closes it as not required.
func TestARouteChangedInPlaceEndsWhereItDid(t *testing.T) {
	pages, relations := chainPages(60)
	graph := &LearningGraph{Pages: pages, Relations: relations}
	ask := &graphAsk{targets: `{"targets":["s20","s40","s60"]}`, naming: `{"name":"长路"}`}
	first, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "走到第六十站", Language: "zh", Graph: graph, Candidates: []string{"s60"},
		AskTargets: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if got := strings.Join(routePageSlugs(first.Plan), ","); got != strings.Join(chainOf(0, 16), ",") {
		t.Fatalf("the first route is %s", got)
	}
	before := &RouteBefore{Name: "长路", Progress: routeProgressOf("path-1", nil, routePageSlugs(first.Plan)...),
		Revised: true, Plan: first.Route}
	ask = &graphAsk{targets: `{"targets":["s20","s40","s60"]}`, naming: `{"name":"长路"}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "走到第六十站", Language: "zh", Graph: graph, NotRequired: []string{"s05"},
		AskTargets: ask.ask, Before: before,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute changing the route in place: %v", err)
	}
	want := append(append(append([]string{}, chainOf(0, 4)...), chainOf(5, 11)...), "s05")
	if got := strings.Join(routePageSlugs(plan.Plan), ","); got != strings.Join(want, ",") {
		t.Errorf("changed in place the route is %s, want %s", got, strings.Join(want, ","))
	}
	if titled(plan.LeftOut) != "站 5" {
		t.Errorf("the page not needed is left out as %s", titled(plan.LeftOut))
	}
}

// What a route and the routes before it covered is one list, each page once:
// the next route leaves all of it out and keeps the list as its own, so going
// on again and again never comes back.
func TestRouteCoverageAccumulates(t *testing.T) {
	first := routeProgressOf("path-a", nil, "tokens", "vectors", "tokens")
	if got := RouteCoverage(first); strings.Join(got, ",") != "tokens,vectors" {
		t.Errorf("a first route covers %v", got)
	}
	first.CoveredBefore = RouteCoverage(first)
	second := routeProgressOf("path-b", first.CoveredBefore, "embeddings", "vectors")
	if got := RouteCoverage(second); strings.Join(got, ",") != "tokens,vectors,embeddings" {
		t.Errorf("the second route covers %v", got)
	}
	second.CoveredBefore = RouteCoverage(second)
	third := routeProgressOf("path-c", second.CoveredBefore, "retrieval")
	if got := RouteCoverage(third); strings.Join(got, ",") != "tokens,vectors,embeddings,retrieval" {
		t.Errorf("the third route covers %v", got)
	}
	if got := RouteCoverage(nil); got == nil || len(got) != 0 {
		t.Errorf("an unreadable route covers %v", got)
	}
	if got := RouteCoverage(NewLearningProgress("bare", 0)); len(got) != 0 {
		t.Errorf("a route without pages covers %v", got)
	}
}

// The route a design goes on from is compressed the way a summary is: the last
// route by its modules and pages, the routes before it by their pages alone,
// all of it bounded.
func TestRouteDigestKeepsTheLastRouteAndListsTheRest(t *testing.T) {
	progress := routeProgressOf("path-b", []string{"tokens"}, "vectors", "embeddings")
	progress.Modules = append(progress.Modules, progress.Modules[0], progress.Modules[0])
	progress.Modules[1] = NewLearningModule("path-b_m1", "第二站", 1)
	progress.Modules[1].KnowledgePoints = []*KnowledgePoint{{ID: "path-b_m1_kp0", ModuleID: "path-b_m1",
		Page: &PageRef{Slug: "retrieval"}, PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
		RequiredVisualTasks: []string{}}}
	progress.Modules[2] = NewLearningModule("path-b_m2", "无名", 2)
	progress.Modules[2].KnowledgePoints = []*KnowledgePoint{{ID: "path-b_m2_kp0", ModuleID: "path-b_m2",
		Name: "没有页面的目标", PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{}}}

	digest := RouteDigest("zh", "上一条", progress, map[string]string{"tokens": "词元", "retrieval": "向量检索"})
	for _, want := range []string{
		"上一条路线「上一条」：",
		"- 起步: vectors 标题 vectors; embeddings 标题 embeddings",
		"- 第二站: retrieval 向量检索",
		"更早的路线已经覆盖的页面（1 个）：tokens 词元",
	} {
		if !strings.Contains(digest, want) {
			t.Errorf("the digest lacks %q:\n%s", want, digest)
		}
	}
	if strings.Contains(digest, "无名") || strings.Contains(digest, "没有页面的目标") {
		t.Errorf("a module with no page is in the digest:\n%s", digest)
	}
	english := RouteDigest("en", "the last one", progress, nil)
	if !strings.Contains(english, `The last route, "the last one":`) ||
		!strings.Contains(english, "Pages the routes before it already covered (1): tokens") {
		t.Errorf("no English digest:\n%s", english)
	}
	if RouteDigest("zh", "x", nil, nil) != "" {
		t.Errorf("a route that cannot be read still has a digest")
	}
	// A page the last route covers is not listed again among the earlier ones.
	twice := routeProgressOf("path-c", []string{"vectors"}, "vectors")
	if got := RouteDigest("zh", "", twice, nil); strings.Contains(got, "更早的路线") ||
		strings.Contains(got, "「") {
		t.Errorf("a page is told of twice, or an unnamed route is named:\n%s", got)
	}
	many := make([]string, 2000)
	for index := range many {
		many[index] = fmt.Sprintf("page-%d", index)
	}
	long := RouteDigest("zh", "上一条", routeProgressOf("path-long", nil, many...), nil)
	if got := len([]rune(long)); got > outlineRouteRunes || got < outlineRouteRunes-200 {
		t.Errorf("the digest is %d runes", got)
	}
}

// A route designed under the id of the route it goes on from is given the ids
// of the path it is filed at, prerequisites included.
func TestReidentifyModulesPointsAtTheNewIds(t *testing.T) {
	pages, relations := learningFixture()
	cut, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-a", Graph: &LearningGraph{Pages: pages, Relations: relations}, Candidates: []string{"rag"},
	})
	if err != nil {
		t.Fatal(err)
	}
	modules, err := MaterializePlan("path-a", cut.Plan, pageIndex(pages), nil)
	if err != nil {
		t.Fatal(err)
	}
	ReidentifyModules(modules, "path-b")
	fresh, err := MaterializePlan("path-b", cut.Plan, pageIndex(pages), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) != len(fresh) {
		t.Fatalf("%d modules, a fresh route has %d", len(modules), len(fresh))
	}
	linked := 0
	for index, module := range modules {
		if module.ID != fresh[index].ID || !strings.HasPrefix(module.ID, "path-b_m") {
			t.Errorf("module %d is %q, want %q", index, module.ID, fresh[index].ID)
		}
		for at, knowledge := range module.KnowledgePoints {
			if knowledge.ID != fresh[index].KnowledgePoints[at].ID || knowledge.ModuleID != module.ID {
				t.Errorf("objective %d of module %d is %q on %q", at, index, knowledge.ID, knowledge.ModuleID)
			}
			for _, prerequisite := range knowledge.PrerequisiteIDs {
				linked++
				if !strings.HasPrefix(prerequisite, "path-b_") {
					t.Errorf("a prerequisite still names the old route's objective: %q", prerequisite)
				}
			}
		}
	}
	if linked == 0 {
		t.Errorf("nothing was linked, so nothing was re-pointed")
	}
}

// Where a route goes on from travels with its aggregate — and what its routes
// were cut for with it — and neither is in the document of a route that goes on
// from none.
func TestLearningProgressKeepsWhereARouteGoesOnFrom(t *testing.T) {
	progress := routeProgressOf("path-b", []string{"tokens", "vectors"}, "embeddings")
	progress.ContinuedFrom = "path-a"
	progress.RoutePlan = &RoutePlan{Targets: []string{"rag", "retrieval"}, Goal: "rag"}
	stored, err := json.Marshal(progress)
	if err != nil {
		t.Fatal(err)
	}
	var loaded LearningProgress
	if err := json.Unmarshal(stored, &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.ContinuedFrom != "path-a" || strings.Join(loaded.CoveredBefore, ",") != "tokens,vectors" {
		t.Errorf("the standing to the routes before was lost: %q %v", loaded.ContinuedFrom, loaded.CoveredBefore)
	}
	if got := strings.Join(RouteCoverage(&loaded), ","); got != "tokens,vectors,embeddings" {
		t.Errorf("coverage after a round trip: %s", got)
	}
	if loaded.RoutePlan == nil || strings.Join(loaded.RoutePlan.Targets, ",") != "rag,retrieval" || loaded.RoutePlan.Goal != "rag" {
		t.Errorf("what the routes were cut for was lost: %+v", loaded.RoutePlan)
	}
	plain, err := json.Marshal(NewLearningProgress("path-a", 0))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "continued_from") || strings.Contains(string(plain), "covered_before") ||
		strings.Contains(string(plain), "route_plan") {
		t.Errorf("a first route's document speaks of going on:\n%s", plain)
	}
	// A document from before the route knew of going on — or of programs —
	// loads as it did.
	old := strings.Replace(string(stored), `,"continued_from":"path-a"`, "", 1)
	old = strings.Replace(old, `,"route_plan":{"targets":["rag","retrieval"],"goal":"rag"}`, "", 1)
	if old == string(stored) {
		t.Fatalf("the stored document is not as the test reads it:\n%s", stored)
	}
	if err := json.Unmarshal([]byte(old), &loaded); err != nil || loaded.ContinuedFrom != "" || loaded.RoutePlan != nil ||
		strings.Join(loaded.CoveredBefore, ",") != "tokens,vectors" {
		t.Errorf("a document without the fields: %v %+v", err, loaded.RoutePlan)
	}
}
