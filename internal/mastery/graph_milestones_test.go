package mastery

// A route cut from a learning graph is one stretch of a program: everything to
// learn for a goal, the way a project is broken down — a mainline to the page
// the goal is most carried by, what each of its stops still needs first before
// it, then the other pages the goal is met by, then the rest of the wiki. The
// program, its stretches and the milestones of each are read off the graph
// alone; a model is asked no more than which pages the goal is met by and what
// to call the route.

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// bookPages is a material of count pages in its own order, each with two
// ideas.
func bookPages(count int) []*LearningPage {
	pages := make([]*LearningPage, 0, count)
	for index := 0; index < count; index++ {
		pages = append(pages, &LearningPage{
			Slug: fmt.Sprintf("p%02d", index+1), Title: fmt.Sprintf("第 %d 页", index+1), Order: index, Teachable: true,
			Ideas: []LearningIdea{
				{ID: "k1", Name: fmt.Sprintf("要点一·%d", index+1), Type: KnowledgeConcept},
				{ID: "k2", Name: fmt.Sprintf("要点二·%d", index+1), Type: KnowledgeConcept},
			},
		})
	}
	return pages
}

// towerPages is a graph of nineteen pages in four ranks, and the edges between
// them: six that need nothing first, six that need one of those, six that need
// two of those, and the goal, which needs all of the last six. The material
// reads from the pages that need nothing, or — goalFirst — the other way round.
func towerPages(goalFirst bool) ([]*LearningPage, []LearningRelation) {
	names := []string{"base", "mid", "high"}
	pages := make([]*LearningPage, 0, 19)
	relations := []LearningRelation{}
	for rank, name := range names {
		for index := 1; index <= 6; index++ {
			order := rank*6 + index - 1
			if goalFirst {
				order = 18 - order
			}
			pages = append(pages, &LearningPage{
				Slug: fmt.Sprintf("%s%d", name, index), Title: fmt.Sprintf("%s %d", name, index), Order: order, Teachable: true,
				Ideas: []LearningIdea{{ID: "k1", Name: fmt.Sprintf("%s idea %d", name, index), Type: KnowledgeConcept}},
			})
			if rank == 0 {
				continue
			}
			relations = append(relations, LearningRelation{
				Source: fmt.Sprintf("%s%d", name, index), Target: fmt.Sprintf("%s%d", names[rank-1], index), Relation: RelationRequires, Weight: 0.9,
			})
			if rank == 2 {
				relations = append(relations, LearningRelation{
					Source: fmt.Sprintf("high%d", index), Target: fmt.Sprintf("mid%d", index%6+1), Relation: RelationRequires, Weight: 0.8,
				})
			}
		}
	}
	order := 18
	if goalFirst {
		order = 0
	}
	pages = append(pages, &LearningPage{
		Slug: "goal", Title: "the goal", Order: order, Teachable: true,
		Ideas: []LearningIdea{{ID: "k1", Name: "the goal idea", Type: KnowledgeConcept}},
	})
	for index := 1; index <= 6; index++ {
		relations = append(relations, LearningRelation{
			Source: "goal", Target: fmt.Sprintf("high%d", index), Relation: RelationRequires, Weight: 1,
		})
	}
	return pages, relations
}

// chainPages is count pages in a row, each needing the one before it, each with
// one idea and a title of its own.
func chainPages(count int) ([]*LearningPage, []LearningRelation) {
	pages := make([]*LearningPage, 0, count)
	relations := []LearningRelation{}
	for index := 0; index < count; index++ {
		slug := chainSlug(index)
		pages = append(pages, &LearningPage{
			Slug: slug, Title: fmt.Sprintf("站 %d", index+1), Order: index, Teachable: true,
			Ideas: []LearningIdea{{ID: "k1", Name: fmt.Sprintf("要点 %d", index+1), Type: KnowledgeConcept}},
		})
		if index > 0 {
			relations = append(relations, LearningRelation{
				Source: slug, Target: chainSlug(index - 1), Relation: RelationRequires, Weight: 0.9,
			})
		}
	}
	return pages, relations
}

// chainSlug is the slug of the page at index of a chain.
func chainSlug(index int) string {
	return fmt.Sprintf("s%02d", index+1)
}

// chainOf is the slugs of a chain's pages, from first, count long.
func chainOf(first, count int) []string {
	slugs := make([]string, 0, count)
	for index := first; index < first+count; index++ {
		slugs = append(slugs, chainSlug(index))
	}
	return slugs
}

// titled is pages by their titles, joined.
func titled(pages []RoutePage) string {
	titles := make([]string, 0, len(pages))
	for _, page := range pages {
		titles = append(titles, page.Title)
	}
	return strings.Join(titles, ",")
}

// programOf is the planner over a graph.
func programOf(pages []*LearningPage, relations []LearningRelation) *ProgramPlanner {
	return NewProgramPlanner((&LearningGraph{Pages: pages, Relations: relations}).Teachable(), relations)
}

// routesOf is the stretches a program is cut into, nothing covered to begin
// with: each route's pages, in turn, until nothing is left.
func routesOf(planner *ProgramPlanner, plan RoutePlan, pages map[string]*LearningPage) [][]string {
	routes := [][]string{}
	done := map[string]bool{}
	for len(routes) < 500 {
		segment := CutSegment(planner.Program(plan, done, nil), pages)
		if len(segment) == 0 {
			return routes
		}
		routes = append(routes, segment)
		for _, slug := range segment {
			done[slug] = true
		}
	}
	return routes
}

// milestoneAsk is the model a route is planned with: it answers each kind of
// call from what the prompt shows — the pages the goal is put on, and the
// route named as asked — and keeps what it was asked.
type milestoneAsk struct {
	targets, naming string
	asked           []string
}

func (a *milestoneAsk) ask(_ context.Context, prompt string) (string, error) {
	a.asked = append(a.asked, prompt)
	switch {
	case strings.Contains(prompt, "<route>"), strings.Contains(prompt, "<stages>"):
		return a.naming, nil
	}
	return a.targets, nil
}

// The program for a goal leads along the mainline — the longest chain of
// prerequisites into the page the goal is met by — and before every stop comes
// what the stop still lacks, the most stood on first. A route is about sixteen
// pages of it, cut after a stop; the route that goes on from it takes up where
// it ended, and the last ends where the mainline does.
func TestAProgramIsCutIntoRoutesAlongItsMainline(t *testing.T) {
	pages, relations := chainPages(60)
	planner := programOf(pages, relations)
	plan := RoutePlan{Targets: []string{chainSlug(59)}}
	program := planner.Program(plan, nil, nil)
	if got := strings.Join(program.Order, ","); got != strings.Join(chainOf(0, 60), ",") {
		t.Errorf("the program is not the chain, shallowest first: %s…", got[:40])
	}
	if got := strings.Join(program.Stops, ","); got != strings.Join(chainOf(0, 60), ",") || program.Goal != chainSlug(59) {
		t.Errorf("stops %s, leading to %q", got[:40], program.Goal)
	}
	for slug, role := range program.Roles {
		if role != RoleMainline {
			t.Errorf("%s is %s on a mainline-only program", slug, role)
		}
	}
	if program.MaterialOrder || len(program.Targets) != 1 || program.Targets[0] != chainSlug(59) {
		t.Errorf("targets %v", program.Targets)
	}

	routes := routesOf(planner, plan, pageIndex(pages))
	lengths, all := []string{}, []string{}
	for _, route := range routes {
		if len(route) > SegmentMaxPages || route[len(route)-1] != chainSlug(len(all)+len(route)-1) {
			t.Errorf("a route of %d pages that is not the chain's next pages", len(route))
		}
		lengths, all = append(lengths, fmt.Sprint(len(route))), append(all, route...)
	}
	if got, want := strings.Join(lengths, ","), "16,16,16,12"; got != want {
		t.Errorf("routes of %s pages, want %s", got, want)
	}
	if strings.Join(all, ",") != strings.Join(chainOf(0, 60), ",") {
		t.Errorf("the routes do not cover the program once, in its order")
	}
}

// A mainline stop that still lacks a page takes it before it — with whatever
// that page lacks first — and the goal takes all it lacks, the most stood on
// first: pages learned for the sake of a stop are branches, not stops.
func TestAProgramPutsWhatAStopLacksBeforeIt(t *testing.T) {
	pages, relations := towerPages(false)
	planner := programOf(pages, relations)
	program := planner.Program(RoutePlan{Targets: []string{"goal"}}, nil, nil)
	want := "base1,mid1,base2,mid2,high1," +
		"base3,base4,base5,base6,mid3,mid4,mid5,mid6,high2,high3,high4,high5,high6,goal"
	if got := strings.Join(program.Order, ","); got != want {
		t.Errorf("program %s,\n     want %s", got, want)
	}
	// Of equals the chain reading first is taken: base 1, mid 1, high 1.
	if got := strings.Join(program.Stops, ","); got != "base1,mid1,high1,goal" {
		t.Errorf("stops %s", got)
	}
	for _, slug := range []string{"base2", "mid2", "base3", "mid6", "high6"} {
		if program.Roles[slug] != RoleBranch {
			t.Errorf("%s is %s, want a branch", slug, program.Roles[slug])
		}
	}
	for _, slug := range []string{"base1", "mid1", "high1", "goal"} {
		if program.Roles[slug] != RoleMainline {
			t.Errorf("%s is %s, want a stop", slug, program.Roles[slug])
		}
	}
	// The whole tower is one route: nineteen pages hold in one, and the goal
	// ends it.
	if got := CutSegment(program, pageIndex(pages)); len(got) != 19 {
		t.Errorf("a route of %d pages", len(got))
	}
	// The material's order settles equals and nothing more: stored from the
	// goal backwards, the pages that need nothing still come first, and only
	// pages that stand alike change places.
	backPages, backRelations := towerPages(true)
	backwards := programOf(backPages, backRelations).Program(RoutePlan{Targets: []string{"goal"}}, nil, nil)
	if got, want := strings.Join(backwards.Order, ","), "base1,mid1,base2,mid2,high1,"+
		"base6,base5,base4,base3,mid6,mid5,mid4,mid3,high6,high5,high4,high3,high2,goal"; got != want {
		t.Errorf("a material stored backwards:\n     got  %s\n     want %s", got, want)
	}
	if got := strings.Join(backwards.Stops, ","); got != "base1,mid1,high1,goal" {
		t.Errorf("stops %s", got)
	}
}

// A goal reached in the first pages of a route does not end it — a route of a
// page or two is no route to learn from — and the route goes on into what is
// left, the most stood on first.
func TestARouteGoesPastAGoalReachedInItsFirstPages(t *testing.T) {
	pages, relations := chainPages(4)
	pages = append(pages, row(4, "r01", "r02", "r03", "r04", "r05", "r06", "r07", "r08", "r09", "r10",
		"r11", "r12", "r13", "r14", "r15", "r16", "r17", "r18", "r19", "r20", "r21", "r22", "r23", "r24",
		"r25", "r26")...)
	planner := programOf(pages, relations)
	plan := RoutePlan{Targets: []string{chainSlug(3)}}
	program := planner.Program(plan, nil, nil)
	if got := strings.Join(program.Order, ","); got != "s01,s02,s03,s04,r01,r02,r03,r04,r05,r06,r07,r08,r09,r10,r11,r12,r13,r14,r15,r16,r17,r18,r19,r20,r21,r22,r23,r24,r25,r26" {
		t.Errorf("program %s", got)
	}
	if got := CutSegment(program, pageIndex(pages)); len(got) != SegmentMaxPages || got[3] != chainSlug(3) {
		t.Errorf("a route of %d pages, its fourth page %s", len(got), got[3])
	}
	// What each page is stays what it is: the stops ask for mastery, the rest
	// only to be heard of.
	if planner.Program(plan, nil, nil).Roles["r01"] != RoleRest {
		t.Errorf("a loose page is not the rest of the wiki")
	}
	// The milestones are named after the stops up to the goal, and after what
	// follows it as its pages come.
	milestones := planner.Milestones(program, CutSegment(program, pageIndex(pages)))
	all := []string{}
	for _, milestone := range milestones {
		all = append(all, milestone.Pages...)
	}
	if len(milestones) != 3 || milestones[0].Name != "站 4" || strings.Join(all, ",") != strings.Join(CutSegment(program, pageIndex(pages)), ",") {
		t.Errorf("milestones %+v", milestones)
	}
	for _, milestone := range milestones[1:] {
		if !strings.HasPrefix(milestone.Name, "Page r") {
			t.Errorf("what follows the goal is named %q", milestone.Name)
		}
	}
}

// Where a syllabus weighs the pages, the way into the goal through a page at
// the core of it is the mainline over a longer one without one; of ways with
// as many, the one whose pages weigh the most; and what is left comes the most
// weighed first.
func TestASyllabusTurnsTheMainlineAndTheOrder(t *testing.T) {
	// Two ways of a stop each into the goal.
	pages := row(0, "a1", "b1", "goal", "x", "y")
	relations := append(append(needsOf("goal", "a1", "b1"), needsOf("x", "goal", "a1")...), needsOf("y", "goal", "b1")...)
	planner := programOf(pages, relations)
	plan := RoutePlan{Targets: []string{"goal"}}
	// Of equals the chain reading first is taken; the other way is learned for
	// the goal's sake, before it.
	if got := strings.Join(planner.Program(plan, nil, nil).Order, ","); got != "a1,b1,goal,x,y" {
		t.Errorf("without a syllabus: %s", got)
	}
	weighed := planner.Program(plan, nil, map[string]float64{"b1": 0.9, "y": 0.5})
	if got, want := strings.Join(weighed.Order, ","), "b1,a1,goal,y,x"; got != want {
		t.Errorf("with a syllabus: %s, want %s", got, want)
	}
	if got, want := strings.Join(weighed.Stops, ","), "b1,goal"; got != want {
		t.Errorf("stops %s, want %s", got, want)
	}
	// A page at the core of the goal outranks a stop more; with one on either
	// way, the longer chain is the mainline.
	steps := row(0, "a0", "a1", "b1", "goal")
	steps[0].Title, steps[1].Title, steps[2].Title, steps[3].Title = "起步", "进阶", "另路", "终点"
	longer := programOf(steps, append(needsOf("a1", "a0"), needsOf("goal", "a1", "b1")...))
	if got := strings.Join(longer.Program(RoutePlan{Targets: []string{"goal"}}, nil, map[string]float64{"b1": 1}).Stops, ","); got != "b1,goal" {
		t.Errorf("a page at the core does not draw the mainline: %s", got)
	}
	if got := strings.Join(longer.Program(RoutePlan{Targets: []string{"goal"}}, nil,
		map[string]float64{"b1": 1, "a1": 1}).Stops, ","); got != "a0,a1,goal" {
		t.Errorf("with a page at the core on either way, the longer is not the mainline: %s", got)
	}
}

// Pages whose titles read as one topic are one stop on a mainline: a page on a
// topic and one on a corner of it are learned together.
func TestAMainlineKeepsOneStopATopic(t *testing.T) {
	pages := []*LearningPage{
		{Slug: "start", Title: "起步", Order: 0, Teachable: true, Ideas: []LearningIdea{{ID: "k1", Name: "起步的要点"}}},
		{Slug: "cache", Title: "高速缓存", Order: 1, Teachable: true, Ideas: []LearningIdea{{ID: "k1", Name: "缓存的要点"}}},
		{Slug: "cache-map", Title: "高速缓存的地址映射", Order: 2, Teachable: true, Ideas: []LearningIdea{{ID: "k1", Name: "映射的要点"}}},
		{Slug: "cache-write", Title: "高速缓存的写策略", Order: 3, Teachable: true, Ideas: []LearningIdea{{ID: "k1", Name: "写策略的要点"}}},
	}
	relations := append(append(needsOf("cache", "start"), needsOf("cache-map", "cache")...), needsOf("cache-write", "cache-map")...)
	program := programOf(pages, relations).Program(RoutePlan{Targets: []string{"cache-write"}}, nil, nil)
	// The first of the topic is its stop, and the goal is one whatever its title.
	if got, want := strings.Join(program.Stops, ","), "start,cache,cache-write"; got != want {
		t.Errorf("stops %s, want %s", got, want)
	}
	if got := strings.Join(program.Order, ","); got != "start,cache,cache-map,cache-write" {
		t.Errorf("the pages of the topic are not all learned, before their stop: %s", got)
	}
	// It stands two pages away from its start, not one.
	if !programOf(pages, relations).standsOn("cache-write", "start") || programOf(pages, relations).standsOn("start", "cache-write") {
		t.Errorf("a page does not stand on what it needs first, sooner or later")
	}
	// Titles that merely begin alike are not one topic.
	if sameFamily("Chapter 1: Introduction", "Chapter 2: Data representation") || sameFamily("Bit", "Bits") ||
		!sameFamily("Machine word length", "Machine word length in bytes") {
		t.Errorf("titles are read as one topic where they are not, or the other way round")
	}
}

// A learner who asked for the material's own order gets the pages the goal is
// met by in it, then the material from the page after the last of them, round
// to its beginning; and a route ends with the last of them where it holds a
// route's worth, else goes on as the material runs.
func TestTheMaterialsOwnOrderRunsTheProgramAsTheMaterialDoes(t *testing.T) {
	pages := bookPages(50)
	planner := programOf(pages, nil)
	plan := RoutePlan{Targets: []string{"p34", "p30", "p32"}, MaterialOrder: true}
	program := planner.Program(plan, nil, nil)
	want := []string{"p30", "p32", "p34"}
	for index := 35; index <= 50; index++ {
		want = append(want, fmt.Sprintf("p%02d", index))
	}
	for index := 1; index <= 34; index++ {
		if index != 30 && index != 32 && index != 34 {
			want = append(want, fmt.Sprintf("p%02d", index))
		}
	}
	if got := strings.Join(program.Order, ","); got != strings.Join(want, ",") {
		t.Errorf("program %s,\n     want %s", got, strings.Join(want, ","))
	}
	if got := strings.Join(program.Stops, ","); got != "p30,p32,p34" || program.Goal != "p34" || !program.MaterialOrder {
		t.Errorf("stops %s, leading to %s", got, program.Goal)
	}
	for _, slug := range []string{"p30", "p32", "p34"} {
		if program.Roles[slug] != RoleMainline {
			t.Errorf("%s is %s, want a stop", slug, program.Roles[slug])
		}
	}
	if program.Roles["p35"] != RoleRest {
		t.Errorf("a page after the goal is %s", program.Roles["p35"])
	}
	// The goal is three pages in: the route goes on as the material runs, to
	// its end and round to its beginning.
	if got := CutSegment(program, pageIndex(pages)); len(got) != SegmentMaxPages || got[18] != "p50" || got[19] != "p01" {
		t.Errorf("a route of %d pages: %v", len(got), got)
	}
	// The whole material asked for is taken in its own order, and nothing is
	// left after it.
	every := planner.Program(RoutePlan{Targets: slugsOfPages(pages), MaterialOrder: true}, nil, nil)
	if strings.Join(every.Order, ",") != strings.Join(slugsOfPages(pages), ",") || len(every.Stops) != 50 {
		t.Errorf("the whole material is not its own order")
	}
}

// Milestones are the graph's to cut — each ends with a stop of the mainline and
// is named after it — and the model's to say what each is done by, with the
// route; the modules inside are the stop's pages in the order the program takes
// them.
func TestMilestonesEndWithAStopAndAreNamedAfterIt(t *testing.T) {
	pages := stationPages()
	planner := programOf(pages, stationRelations())
	program := planner.Program(RoutePlan{Targets: []string{"s6"}}, nil, nil)
	if got := strings.Join(program.Order, ","); got != "s1,b2a,b2b,s2,b3a,b3b,s3,b4a,b4b,s4,b5a,b5b,s5,b6a,b6b,s6" {
		t.Errorf("program %s", got)
	}
	milestones := planner.Milestones(program, program.Order)
	if len(milestones) != 3 {
		t.Fatalf("%d milestones: %+v", len(milestones), milestones)
	}
	all := []string{}
	for index, milestone := range milestones {
		all = append(all, milestone.Pages...)
		last := milestone.Pages[len(milestone.Pages)-1]
		if milestone.Name != planner.Page(last).Title || !program.IsStop(last) {
			t.Errorf("milestone %d is %q, ending with %s", index, milestone.Name, last)
		}
		if len(milestone.Pages) < 5 || len(milestone.Pages) > 6 {
			t.Errorf("milestone %d holds %d pages", index, len(milestone.Pages))
		}
	}
	if strings.Join(all, ",") != strings.Join(program.Order, ",") {
		t.Errorf("the milestones do not tile the route in its order")
	}
	// A route that holds no stop — the rest of the wiki once the goal is met —
	// is split as its pages come and named after the page in each that the most
	// stand on.
	rest := planner.Program(RoutePlan{}, map[string]bool{"s1": true, "b2a": true}, nil)
	if len(rest.Order) != 14 || len(rest.Stops) != 0 {
		t.Fatalf("the rest: %v", rest.Order)
	}
	split := planner.Milestones(rest, rest.Order)
	if len(split) != 2 || split[0].Name != "B2b" || split[1].Name != "S4" ||
		len(split[0].Pages) != 7 || len(split[1].Pages) != 7 {
		t.Errorf("the rest is split %+v", split)
	}
	if got := planner.Milestones(rest, rest.Order[:5]); got != nil {
		t.Errorf("five pages make a milestone each: %+v", got)
	}
}

// stationPages is a mainline of six stops, each after the first needing two
// pages of its own first, which need the stop before.
func stationPages() []*LearningPage {
	pages := []*LearningPage{}
	add := func(slug string, order int) {
		pages = append(pages, &LearningPage{Slug: slug, Title: strings.ToUpper(slug[:1]) + slug[1:], Order: order,
			Teachable: true, Ideas: []LearningIdea{{ID: "k1", Name: slug + " idea", Type: KnowledgeConcept}}})
	}
	add("s1", 0)
	for index := 2; index <= 6; index++ {
		add(fmt.Sprintf("b%da", index), (index-1)*3-2)
		add(fmt.Sprintf("b%db", index), (index-1)*3-1)
		add(fmt.Sprintf("s%d", index), (index-1)*3)
	}
	return pages
}

// stationRelations is what the pages of stationPages need first.
func stationRelations() []LearningRelation {
	relations := []LearningRelation{}
	for index := 2; index <= 6; index++ {
		relations = append(relations, needsOf(fmt.Sprintf("b%da", index), fmt.Sprintf("s%d", index-1))...)
		relations = append(relations, needsOf(fmt.Sprintf("b%db", index), fmt.Sprintf("s%d", index-1))...)
		relations = append(relations, needsOf(fmt.Sprintf("s%d", index),
			fmt.Sprintf("b%da", index), fmt.Sprintf("b%db", index))...)
	}
	return relations
}

// A route of a program is planned whole without a model but for one reply that
// names it and says what each milestone is done by: the milestones are already
// named, their goals are the model's, and the modules are named after their
// pages and carry their milestone.
func TestPlanGraphRouteNamesARouteAndItsMilestones(t *testing.T) {
	pages, relations := chainPages(60)
	ask := &milestoneAsk{targets: `{"targets":["s60"]}`, naming: `{"name":"通到第六十站","description":"一站一站往上走","milestones":[
		{"goal":"能说明第一段"},{"goal":"能说明第二段"},{"goal":"能说明第三段"}]}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "走到第六十站", Language: "zh", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"s60"}, AskTargets: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// The pages, and the naming: no more.
	if plan.Replies != 2 || len(ask.asked) != 2 {
		t.Fatalf("plan took %d replies, asked %d prompts", plan.Replies, len(ask.asked))
	}
	if plan.Name != "通到第六十站" || plan.Description != "一站一站往上走" || plan.Milestones != 3 {
		t.Errorf("the naming did not name the route: %q %q in %d milestones", plan.Name, plan.Description, plan.Milestones)
	}
	if got := titled(plan.Reaches); got != strings.Join([]string{"站 1", "站 2", "站 3", "站 4", "站 5", "站 6", "站 7",
		"站 8", "站 9", "站 10", "站 11", "站 12", "站 13", "站 14", "站 15", "站 16"}, ",") || plan.LeadsTo != "站 60" {
		t.Errorf("the route reaches %v, leading to %q", plan.Reaches, plan.LeadsTo)
	}
	if len(plan.Modules) != 16 || len(routePageSlugs(plan.Plan)) != 16 {
		t.Fatalf("%d modules over %d pages", len(plan.Modules), len(routePageSlugs(plan.Plan)))
	}
	stages, goals := []string{}, []string{}
	for _, module := range plan.Modules {
		stages, goals = append(stages, module.Stage), append(goals, module.StageGoal)
	}
	// Each module is one stop's, named after its page; the milestones are named
	// after the stops they end with.
	if got := strings.Join(stages, ","); got != strings.TrimSuffix(strings.Repeat("站 5,", 5)+strings.Repeat("站 10,", 5)+
		strings.Repeat("站 16,", 6), ",") {
		t.Errorf("stages %s", got)
	}
	if got := strings.Join(goals, ","); got != strings.TrimSuffix(strings.Repeat("能说明第一段,", 5)+
		strings.Repeat("能说明第二段,", 5)+strings.Repeat("能说明第三段,", 6), ",") {
		t.Errorf("goals %s", got)
	}
	if plan.Modules[0].Name != "站 1" {
		t.Errorf("a module is not named after its page: %q", plan.Modules[0].Name)
	}
	// The route keeps what its routes were cut for, so that the next is cut
	// from the same program.
	if got := strings.Join(plan.Route.Targets, ","); got != "s60" || plan.Route.Goal != "s60" || plan.SkipCovered {
		t.Errorf("what the route is cut for: %+v", plan.Route)
	}
	// The naming saw every milestone by the stop it is named after and its
	// pages' titles, where the path leads, and no idea.
	shown := ask.asked[1]
	for _, told := range []string{`"name":"站 5"`, `"name":"站 10"`, `"name":"站 16"`, `"leads_to":"站 60"`, `"titles":["站 1"`,
		"不要改"} {
		if !strings.Contains(shown, told) {
			t.Errorf("the naming is not told %q:\n%s", told, shown)
		}
	}
	if strings.Contains(shown, `"slug"`) || strings.Contains(shown, "要点") {
		t.Errorf("the naming is shown slugs or what a page teaches:\n%s", shown)
	}
}

// A route that holds too little for milestones is named with its modules, as
// before, and is not asked for milestones.
func TestASmallRouteIsNamedWithItsModules(t *testing.T) {
	pages, relations := learningFixture()
	ask := &milestoneAsk{targets: `{"targets":["rag"]}`, naming: `{"name":"检索增强生成","description":"把检索接进生成",
		"modules":[{"name":"起步","objective":"能切分词元"}]}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "learn RAG", Language: "zh", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"rag"}, AskTargets: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Name != "检索增强生成" || plan.Milestones != 0 || plan.Replies != 2 {
		t.Errorf("%q in %d milestones, %d replies", plan.Name, plan.Milestones, plan.Replies)
	}
	for _, prompt := range ask.asked {
		if strings.Contains(prompt, "<stages>") {
			t.Errorf("a small route is asked to name milestones")
		}
	}
	for _, module := range plan.Modules {
		if module.Stage != "" || module.StageGoal != "" {
			t.Errorf("a route without milestones has a stage %q", module.Stage)
		}
	}
	if plan.Modules[0].Name != "起步" {
		t.Errorf("the model's module name is not kept: %q", plan.Modules[0].Name)
	}
}

// A page the learner said they do not need — by slug or by title — is left out
// of the program: no page is scheduled for its sake, it is no stop, and no
// route that goes on comes back to it. The route designed shows it at its end,
// its objective asking nothing, as the existing "not required" does.
func TestAPageTheLearnerDoesNotNeedIsLeftOutAndShown(t *testing.T) {
	pages, relations := learningFixture()
	silent := &graphAsk{targets: `{"targets":["rag"]}`}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "learn RAG", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"rag"}, NotRequired: []string{"重排序", "nowhere"}, AskTargets: silent.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// Reranking needs nothing the goal does not, and is left out: RAG stands on
	// retrieval alone. The page after the goal is the rest of the wiki; the page
	// left out closes the route.
	if got, want := strings.Join(modulePages(plan.Plan), " | "), "tokens | vectors | embeddings | retrieval | rag | founder | rerank"; got != want {
		t.Errorf("modules %s, want %s", got, want)
	}
	if got := strings.Join(plan.Targets, ","); got != "tokens,vectors,embeddings,retrieval,rag" {
		t.Errorf("targets %s", got)
	}
	if got := titled(plan.LeftOut); got != "重排序" {
		t.Errorf("left out %v", plan.LeftOut)
	}
	if plan.Plan.Roles["rerank"] != RoleNone || len(plan.Plan.Relations) != 5 {
		t.Errorf("rerank is %s among %d relations", plan.Plan.Roles["rerank"], len(plan.Plan.Relations))
	}
	last := plan.Modules[len(plan.Modules)-1]
	if len(last.KnowledgePoints) != 1 || last.KnowledgePoints[0].Page.Slug != "rerank" ||
		last.KnowledgePoints[0].Requirement() != RequirementNone {
		t.Errorf("the page left out is not on the route as not required: %+v", last.KnowledgePoints)
	}
	for _, module := range plan.Modules[:5] {
		for _, kp := range module.KnowledgePoints {
			for _, prerequisite := range kp.PrerequisiteIDs {
				if found, _, _ := FindKnowledgePoint(&LearningProgress{Modules: plan.Modules}, prerequisite); found != nil &&
					found.Page.Slug == "rerank" {
					t.Errorf("%s is still gated on the page left out", kp.ID)
				}
			}
		}
	}

	// By slug, and a page that is needed: the chain into the goal runs through
	// it all the same, but it is no stop, and what needs it is not held back.
	bySlug, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "learn RAG", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"rag"}, NotRequired: []string{"词向量"}, AskTargets: silent.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if got := titled(bySlug.Reaches); got != "词元,嵌入模型,向量检索,重排序,RAG" {
		t.Errorf("stops %s", got)
	}
	if got := titled(bySlug.LeftOut); got != "词向量" || bySlug.Plan.Roles["vectors"] != RoleNone {
		t.Errorf("left out %v, vectors %s", bySlug.LeftOut, bySlug.Plan.Roles["vectors"])
	}
	// With the chain into the goal broken at vectors, the longer way is through
	// reranking, which is a stop of its own.
	if got, want := strings.Join(modulePages(bySlug.Plan), " | "),
		"tokens | embeddings | retrieval | rerank | rag | founder | vectors"; got != want {
		t.Errorf("modules %s, want %s", got, want)
	}

	// A page the learner said they do not need is not put to the model as one
	// the goal may be met by.
	asked := len(silent.asked)
	chosen, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "learn RAG", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"rag"}, NotRequired: []string{"founder"}, AskTargets: silent.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if got := titled(chosen.LeftOut); got != "创始人访谈" || strings.Contains(strings.Join(chosen.Targets, ","), "founder") {
		t.Errorf("left out %v, targets %v", chosen.LeftOut, chosen.Targets)
	}
	for _, prompt := range silent.asked[asked:] {
		if strings.Contains(prompt, `"slug":"founder"`) {
			t.Errorf("a page the learner does not need is put to the model:\n%s", prompt)
		}
	}
}

// What each page is in a program is what its objectives ask of the learner: a
// stop of the mainline asks for mastery, a page learned for its sake to be made
// sense of, the rest of the wiki only to be heard of.
func TestWhatAPageIsIsWhatItsObjectivesAsk(t *testing.T) {
	pages, relations := towerPages(false)
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "g", Graph: &LearningGraph{Pages: pages, Relations: relations}, Candidates: []string{"goal"},
		NotRequired: []string{"high3"},
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	asked := map[string]Requirement{}
	for _, module := range plan.Modules {
		for _, kp := range module.KnowledgePoints {
			asked[kp.Page.Slug] = kp.Requirement()
		}
	}
	for slug, want := range map[string]Requirement{
		"base1": RequirementMaster, "mid1": RequirementMaster, "high1": RequirementMaster, "goal": RequirementMaster,
		"base2": RequirementUnderstand, "mid6": RequirementUnderstand, "high2": RequirementUnderstand, "base4": RequirementUnderstand,
		"high3": RequirementNone,
	} {
		if asked[slug] != want {
			t.Errorf("%s asks %q, want %q", slug, asked[slug], want)
		}
	}
}

// However a graph stands, a program orders every page once, nothing before what
// it needs first, the mainline a chain into the goal, and its routes cover it
// once in stretches a route holds.
func TestAProgramOrdersEveryPageAfterWhatItNeeds(t *testing.T) {
	random := rand.New(rand.NewSource(20261219))
	for round := 0; round < 80; round++ {
		count := 8 + random.Intn(60)
		pages := make([]*LearningPage, 0, count)
		relations := []LearningRelation{}
		for index := 0; index < count; index++ {
			ideas := make([]LearningIdea, 0, 1+random.Intn(5))
			for idea := range ideas {
				ideas[idea] = LearningIdea{ID: fmt.Sprintf("k%d", idea), Name: fmt.Sprintf("idea %d of %d", idea, index), Type: KnowledgeConcept}
			}
			pages = append(pages, &LearningPage{
				Slug: fmt.Sprintf("n%03d", index), Title: fmt.Sprintf("%c%d", 'A'+rune(index%26), index),
				Order: random.Intn(100), Teachable: true, Ideas: ideas,
			})
			// What it needs first: pages before it, and — one time in ten — one
			// after it, which makes a cycle for the breaking of cycles.
			for before := 0; before < index; before++ {
				if random.Intn(100) < 12 {
					relations = append(relations, LearningRelation{
						Source: fmt.Sprintf("n%03d", index), Target: fmt.Sprintf("n%03d", before), Relation: RelationRequires,
						Weight: MinRequiresWeight + random.Float64()*(1-MinRequiresWeight),
					})
				}
			}
			if index+1 < count && random.Intn(10) == 0 {
				relations = append(relations, LearningRelation{
					Source: fmt.Sprintf("n%03d", index), Target: fmt.Sprintf("n%03d", index+1+random.Intn(count-index-1)),
					Relation: RelationRequires, Weight: 0.6,
				})
			}
		}
		target := fmt.Sprintf("n%03d", random.Intn(count))
		planner := programOf(pages, relations)
		program := planner.Program(RoutePlan{Targets: []string{target}}, nil, nil)
		where := map[string]int{}
		for at, slug := range program.Order {
			if _, twice := where[slug]; twice {
				t.Fatalf("round %d: %s is twice in the program", round, slug)
			}
			where[slug] = at
		}
		if len(where) != count {
			t.Fatalf("round %d: %d of %d pages are in the program", round, len(where), count)
		}
		for _, slug := range program.Order {
			for _, edge := range planner.needs[slug] {
				if where[edge.Target] > where[slug] {
					t.Fatalf("round %d: %s comes before %s, which it needs first", round, slug, edge.Target)
				}
			}
			if role := program.Roles[slug]; role != RoleMainline && role != RoleBranch && role != RoleRest {
				t.Fatalf("round %d: %s is %q", round, slug, role)
			}
		}
		if program.Goal != target || program.Stops[len(program.Stops)-1] != target {
			t.Fatalf("round %d: the mainline leads to %q over %v, want %s", round, program.Goal, program.Stops, target)
		}
		for index, stop := range program.Stops {
			if program.Roles[stop] != RoleMainline {
				t.Fatalf("round %d: stop %s is %s", round, stop, program.Roles[stop])
			}
			if index > 0 && !planner.standsOn(stop, program.Stops[index-1]) {
				t.Fatalf("round %d: %s does not stand on the stop before it, %s", round, stop, program.Stops[index-1])
			}
		}

		seen := map[string]bool{}
		for number, route := range routesOf(planner, RoutePlan{Targets: []string{target}}, pageIndex(pages)) {
			ideas := 0
			for at, slug := range route {
				if seen[slug] {
					t.Fatalf("round %d: route %d puts %s on a route again", round, number, slug)
				}
				seen[slug] = true
				ideas += len(pageIdeas(pageIndex(pages)[slug]))
				if program.Goal == slug && at < len(route)-1 && at+1 >= SegmentMinPages {
					t.Fatalf("round %d: route %d runs %d pages past the goal", round, number, len(route)-at-1)
				}
			}
			if len(route) > SegmentMaxPages || ideas > SegmentIdeaRoom {
				t.Fatalf("round %d: route %d holds %d pages and %d ideas", round, number, len(route), ideas)
			}
		}
		if len(seen) != count {
			t.Fatalf("round %d: the routes cover %d of %d pages", round, len(seen), count)
		}
	}
}
