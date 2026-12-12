package mastery

// A route that covers a great deal is planned the way a project is broken
// down: the whole scope is split into milestones first, then the series
// inside each milestone are planned from that milestone's pages alone.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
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

// milestoneAsk is the model a large route is planned with: it answers each
// kind of call from what the prompt shows — the whole material split as
// asked, and the series of a milestone cut in two over that milestone's
// pages — and keeps what it was asked. The series of several milestones are
// asked of it at once.
type milestoneAsk struct {
	targets, milestones string
	seriesFails         error
	held                sync.Mutex
	asked               []string
}

func (a *milestoneAsk) ask(_ context.Context, prompt string) (string, error) {
	a.held.Lock()
	a.asked = append(a.asked, prompt)
	a.held.Unlock()
	switch {
	case strings.Contains(prompt, "<route>"):
		return `{"name":"不该问到","modules":[]}`, nil
	case strings.Contains(prompt, `"milestones"`):
		return a.milestones, nil
	case strings.Contains(prompt, "<material>"):
		if a.seriesFails != nil {
			return "", a.seriesFails
		}
		return seriesOverShown(prompt), nil
	}
	return a.targets, nil
}

// seriesOverShown is a reply that cuts the pages of the milestone a series
// prompt shows in two series, each page by its first idea.
func seriesOverShown(prompt string) string {
	_, payload, _ := strings.Cut(prompt, "<material>\n")
	payload, _, _ = strings.Cut(payload, "\n</material>")
	var shown struct {
		Milestone struct {
			Name string `json:"name"`
		} `json:"milestone"`
		Pages []struct {
			Slug string `json:"slug"`
		} `json:"pages"`
	}
	if json.Unmarshal([]byte(payload), &shown) != nil {
		return `{"series":[]}`
	}
	series := func(pages []string) map[string]any {
		points := []map[string]string{}
		for _, slug := range pages {
			points = append(points, map[string]string{"page": slug, "idea": "k1"})
		}
		return map[string]any{"name": shown.Milestone.Name + "·" + pages[0], "objective": "能讲清 " + pages[0], "points": points}
	}
	var pages []string
	for _, page := range shown.Pages {
		pages = append(pages, page.Slug)
	}
	if len(pages) == 0 {
		return `{"series":[]}`
	}
	half := (len(pages) + 1) / 2
	reply, _ := json.Marshal(map[string]any{"series": []map[string]any{series(pages[:half]), series(pages[half:])}})
	return string(reply)
}

// stages is the stage and the layer of each module, and the pages it holds.
func stages(modules []*LearningModule) []string {
	out := []string{}
	for _, module := range modules {
		pages := []string{}
		for _, point := range module.KnowledgePoints {
			pages = append(pages, point.Page.Slug)
		}
		out = append(out, fmt.Sprintf("%s|%d|%s", module.Stage, module.Layer, strings.Join(pages, ",")))
	}
	return out
}

const bookSplit = `{"name":"整本书","description":"从第一页读到最后一页","milestones":[
	{"name":"起步","goal":"能说明这本书在做什么","pages":["p01","p02","p03","p04","p05"]},
	{"name":"工具链","goal":"能编出临时工具","pages":["p06","p07","p08","p09","p10"]},
	{"name":"系统成形","goal":"能启动自己编的系统","pages":["p11","p12","p13","p14"]}]}`

// The whole scope is split into milestones from every page at a coarse grain,
// and each milestone's series are planned from that milestone's pages alone:
// the stages follow the split, a module is a series of its stage, and the
// series and the split name them.
func TestPlanGraphRoutePlansALargeRouteByMilestones(t *testing.T) {
	ask := &milestoneAsk{targets: `{"targets":["p01","p02","p03","p04","p05","p06","p07","p08","p09","p10","p11","p12","p13","p14"]}`,
		milestones: bookSplit}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "把整本书学完", Language: "zh", Graph: &LearningGraph{Pages: bookPages(14)},
		AskTargets: ask.ask, AskNaming: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Name != "整本书" || plan.Description != "从第一页读到最后一页" {
		t.Errorf("the split did not name the route: %q %q", plan.Name, plan.Description)
	}
	// The pages, the split, and a series for each of three milestones.
	if plan.Replies != 5 {
		t.Errorf("plan took %d replies", plan.Replies)
	}
	want := []string{
		"起步|0|p01,p02,p03", "起步|0|p04,p05",
		"工具链|1|p06,p07,p08", "工具链|1|p09,p10",
		"系统成形|2|p11,p12", "系统成形|2|p13,p14",
	}
	if got := stages(plan.Modules); strings.Join(got, ";") != strings.Join(want, ";") {
		t.Errorf("modules %v, want %v", got, want)
	}
	// Every series of a milestone carries what the milestone is done by.
	goals := []string{}
	for _, module := range plan.Modules {
		goals = append(goals, module.StageGoal)
	}
	if want := "能说明这本书在做什么;能说明这本书在做什么;能编出临时工具;能编出临时工具;能启动自己编的系统;能启动自己编的系统"; strings.Join(goals, ";") != want {
		t.Errorf("stage goals %v", goals)
	}
	if plan.Modules[0].Name != "起步·p01" || plan.Modules[0].Objective != "能讲清 p01" {
		t.Errorf("a series does not name its module: %q %q", plan.Modules[0].Name, plan.Modules[0].Objective)
	}
	if len(plan.Plan.Layers) != 14 || plan.Plan.Layers["p14"] != 2 || len(plan.Plan.Omitted) != 0 {
		t.Errorf("layers %v, omitted %v", plan.Plan.Layers, plan.Plan.Omitted)
	}

	// The split saw every page; a series saw its milestone's pages and no other.
	var split, chain string
	for _, prompt := range ask.asked {
		switch {
		case strings.Contains(prompt, `"milestones"`):
			split = prompt
		case strings.Contains(prompt, `<material>`) && strings.Contains(prompt, `"name":"工具链"`):
			chain = prompt
		}
	}
	if split == "" || !strings.Contains(split, `"slug":"p01"`) || !strings.Contains(split, `"slug":"p14"`) ||
		strings.Contains(split, `"ideas"`) {
		t.Errorf("the split is not shown the whole scope, coarse:\n%s", split)
	}
	if chain == "" || !strings.Contains(chain, `"slug":"p06"`) || strings.Contains(chain, `"slug":"p01"`) ||
		strings.Contains(chain, `"slug":"p11"`) {
		t.Errorf("a series is shown pages outside its milestone:\n%s", chain)
	}
	for _, prompt := range ask.asked {
		if strings.Contains(prompt, "<route>") {
			t.Errorf("a route planned by milestones is asked to name its modules again")
		}
	}
}

// A route that covers little is cut in one go, and the model is not asked to
// split it.
func TestPlanGraphRouteCutsASmallRouteInOnePass(t *testing.T) {
	pages, relations := learningFixture()
	ask := &milestoneAsk{targets: `{"targets":["rag"]}`, milestones: bookSplit}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "learn RAG", Language: "en", Graph: &LearningGraph{Pages: pages, Relations: relations},
		Candidates: []string{"rag"}, AskTargets: ask.ask, AskNaming: ask.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Name != "不该问到" || plan.Replies != 2 {
		t.Errorf("a small route: %q in %d replies", plan.Name, plan.Replies)
	}
	for _, module := range plan.Modules {
		if module.Stage != "" || module.StageGoal != "" {
			t.Errorf("a route cut in one pass has a stage %q", module.Stage)
		}
	}
}

// A module carries its milestone as it is stored, and only when it has one: a
// route written before milestones read as it always did.
func TestModuleCarriesItsMilestoneOnlyWhenItHasOne(t *testing.T) {
	plain, err := json.Marshal(NewLearningModule("path-1_m0", "Basis", 0))
	if err != nil {
		t.Fatalf("a module without a milestone: %v", err)
	}
	if strings.Contains(string(plain), "stage") {
		t.Errorf("a module of no milestone says a stage: %s", plain)
	}
	named, err := json.Marshal(&LearningModule{Stage: "起步", StageGoal: "能说明这本书在做什么"})
	if err != nil {
		t.Fatalf("a module of a milestone: %v", err)
	}
	var read LearningModule
	if err := json.Unmarshal(named, &read); err != nil || read.Stage != "起步" || read.StageGoal != "能说明这本书在做什么" {
		t.Errorf("a milestone does not survive storing: %s → %+v, %v", named, read, err)
	}
}

// When the split comes to nothing the route is cut in one pass and named as
// one; when a milestone's series come to nothing that milestone's pages are
// cut as a route is, and the split stands.
func TestPlanGraphRouteFallsBackFromMilestones(t *testing.T) {
	pages := bookPages(14)
	all := `{"targets":["p01","p02","p03","p04","p05","p06","p07","p08","p09","p10","p11","p12","p13","p14"]}`
	nothing := &milestoneAsk{targets: all, milestones: "here is no split"}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "把整本书学完", Language: "zh", Graph: &LearningGraph{Pages: pages},
		AskTargets: nothing.ask, AskNaming: nothing.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Name != "不该问到" || plan.Replies != 3 {
		t.Errorf("no split: %q in %d replies", plan.Name, plan.Replies)
	}
	if len(plan.Modules) == 0 || plan.Modules[0].Stage != "" {
		t.Errorf("a route no split was made of carries a stage: %+v", plan.Modules[0])
	}

	silent := &milestoneAsk{targets: all, milestones: bookSplit, seriesFails: errors.New("the provider is down")}
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "把整本书学完", Language: "zh", Graph: &LearningGraph{Pages: pages},
		AskTargets: silent.ask,
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Replies != 5 || plan.Name != "整本书" {
		t.Errorf("series unanswered: %q in %d replies", plan.Name, plan.Replies)
	}
	seen := map[string]bool{}
	for _, module := range plan.Modules {
		seen[module.Stage] = true
		if len(module.KnowledgePoints) > MaxObjectivesPerModule {
			t.Errorf("a module holds %d objectives", len(module.KnowledgePoints))
		}
	}
	if len(seen) != 3 || len(plan.Modules) > MaxModuleLimit {
		t.Errorf("stages %v over %d modules", seen, len(plan.Modules))
	}
}

// Every page of the route is in exactly one milestone, in the material's
// order inside it; a slug naming no page is left out, a page named twice
// stays where it was first put, and a page named by no milestone goes with
// the one that holds its neighbour.
func TestReadMilestonesPlacesEveryPageOnce(t *testing.T) {
	route := bookPages(12)
	naming, milestones := ReadMilestones(`{"name":"书","description":"一句", "milestones":[
		{"name":"后","goal":"能收尾","pages":["p12","p09","invented","p10"]},
		{"name":"","goal":"","pages":["nowhere-again"]},
		{"name":"前","goal":"能起步","pages":["p02","p01","p03","p12","p11"]}]}`, route, 8)
	if naming.Name != "书" || naming.Description != "一句" {
		t.Errorf("naming %+v", naming)
	}
	want := []string{"p09,p10,p12", "p01,p02,p03,p04,p05,p06,p07,p08,p11"}
	if len(milestones) != 2 {
		t.Fatalf("%d milestones: %+v", len(milestones), milestones)
	}
	for index, milestone := range milestones {
		if got := strings.Join(milestone.Pages, ","); got != want[index] {
			t.Errorf("milestone %d holds %s, want %s", index, got, want[index])
		}
	}
	// p04..p08, named by no milestone, go with the one before them.
	if milestones[1].Name != "前" || milestones[0].Name != "后" || milestones[0].Goal != "能收尾" {
		t.Errorf("milestones %+v", milestones)
	}
	for index := 3; index < 8; index++ {
		if !containsString(milestones[1].Pages, fmt.Sprintf("p%02d", index+1)) {
			t.Errorf("p%02d is in no milestone", index+1)
		}
	}

	// Stages past the room there is for them fold into the last that fits.
	_, folded := ReadMilestones(`{"milestones":[{"pages":["p01"]},{"pages":["p02"]},{"pages":["p03"]},{"pages":["p04","p05"]}]}`,
		route, 3)
	if len(folded) != 3 || strings.Join(folded[2].Pages, ",") != "p03,p04,p05,p06,p07,p08,p09,p10,p11,p12" {
		t.Errorf("folded %+v", folded)
	}
	// One stage, or none, is no split.
	for _, reply := range []string{`{"milestones":[{"pages":["p01","p02","p03"]}]}`, `{"milestones":[]}`, "nothing here"} {
		if naming, milestones := ReadMilestones(reply, route, 8); naming.Name != "" || milestones != nil {
			t.Errorf("%q was read as a split: %+v %+v", reply, naming, milestones)
		}
	}
}

// A series is kept to the pages of its milestone and to the ideas they hold;
// a page stands in the first series that names it, an idea is an objective
// once, and a page no series took gets a series of its own.
func TestReadSeriesKeepsToTheMilestoneAndItsIdeas(t *testing.T) {
	pages := pageIndex(bookPages(6))
	milestone := Milestone{Name: "起步", Pages: []string{"p01", "p02", "p03", "p04", "p05"}}
	modules, naming := ReadSeries(`{"series":[
		{"name":"第一","objective":"能讲清开头","points":[
			{"page":"p01","idea":"k2"},{"page":"p02","idea":"k1"},{"page":"p02","idea":"k1"},
			{"page":"p06","idea":"k1"},{"page":"p02","idea":"invented"},{"page":"p03"}]},
		{"name":"第二","objective":"能接着讲","points":[{"page":"p02","idea":"k2"},{"page":"invented","idea":"k1"},{"page":"p04","idea":"k2"}]}]}`,
		milestone, pages, 4)
	if len(modules) != 3 || len(naming) != 3 {
		t.Fatalf("%d series, %d names", len(modules), len(naming))
	}
	if got := strings.Join(modulePages(&LearningPlan{Modules: modules}), " | "); got != "p01+p02+p03 | p04 | p05" {
		t.Errorf("series hold %s", got)
	}
	// p01 by its second idea only, p02 by its first (made an objective once),
	// p03 — named by nothing — by its first…
	if first := modules[0].Ideas; len(first) != 3 || first[0].Idea.ID != "k2" || first[1].Idea.ID != "k1" ||
		first[2].Page != "p03" || first[2].Idea.ID != "k1" {
		t.Errorf("the first series holds %+v", first)
	}
	// …and p02, taken by the first series, is not made an objective of the second.
	if second := modules[1].Ideas; len(second) != 1 || second[0].Page != "p04" || second[0].Idea.ID != "k2" {
		t.Errorf("the second series holds %+v", second)
	}
	if naming[0].Name != "第一" || naming[0].Objective != "能讲清开头" || naming[2].Name != "" {
		t.Errorf("naming %+v", naming)
	}

	// A ceiling of objectives to a series, and of series to a milestone; the
	// pages left over are still given a series of their own.
	many := Milestone{Name: "多", Pages: []string{"p01", "p02", "p03", "p04", "p05", "p06"}}
	points := []map[string]string{}
	for _, slug := range many.Pages {
		points = append(points, map[string]string{"page": slug, "idea": "k1"}, map[string]string{"page": slug, "idea": "k2"})
	}
	one, _ := json.Marshal(map[string]any{"name": "一", "points": points})
	two, _ := json.Marshal(map[string]any{"name": "二", "points": points})
	capped, naming := ReadSeries(`{"series":[`+string(one)+`,`+string(two)+`]}`, many, pages, 1)
	if len(capped) != 2 || len(naming) != 2 || len(capped[0].Ideas) != MaxObjectivesPerModule ||
		naming[0].Name != "一" || naming[1].Name != "" {
		t.Fatalf("%d series, the first with %d objectives, named %+v", len(capped), len(capped[0].Ideas), naming)
	}
	if got := strings.Join(modulePages(&LearningPlan{Modules: capped}), " | "); got != "p01+p02+p03+p04 | p05+p06" {
		t.Errorf("series hold %s", got)
	}
	for _, reply := range []string{`{"series":[]}`, `{"series":[{"name":"空","points":[{"page":"p07","idea":"k1"}]}]}`, "no json"} {
		if modules, _ := ReadSeries(reply, milestone, pages, 4); modules != nil {
			t.Errorf("%q was read as series: %+v", reply, modules)
		}
	}
}

// A learner who asked for the material's own order gets it: the route runs as
// the material does, and what a page needs first is not moved before it.
func TestMaterialOrderRunsTheRouteAsTheMaterialDoes(t *testing.T) {
	pages, relations := learningFixture()
	// The material here takes RAG first and the tokens it stands on last.
	pages[5].Order, pages[0].Order = 0, 5
	pages[4].Order, pages[3].Order, pages[2].Order, pages[1].Order = 1, 2, 3, 4
	material := "rag,rerank,retrieval,embeddings,vectors,tokens"
	// Read off the graph alone, the route climbs from what RAG needs first.
	if plan, err := PlanLearningRoute(pages, relations, PlanOptions{Targets: []string{"rag", "tokens"}}); err != nil ||
		strings.Join(modulePages(plan), ",") == material {
		t.Errorf("unasked, the route follows the material: %v %v", err, modulePages(plan))
	}
	plan, err := PlanLearningRoute(pages, relations, PlanOptions{Targets: []string{"rag", "tokens"}, MaterialOrder: true})
	if err != nil {
		t.Fatalf("PlanLearningRoute: %v", err)
	}
	var order []string
	for _, module := range plan.Modules {
		if module.Stage != "" || plan.Layers[module.Pages[0]] != 0 {
			t.Errorf("a module of the material's order stands on a stage: %+v", module)
		}
		order = append(order, module.Pages...)
	}
	if got := strings.Join(order, ","); got != material {
		t.Errorf("the route runs %s", got)
	}
	for _, flag := range []string{`{"material_order":true}`, `{"material_order":"true"}`, `{"material_order":"TRUE"}`} {
		if !ReadMaterialOrder(flag) {
			t.Errorf("%s is not read as the material's order", flag)
		}
	}
	for _, flag := range []string{`{"material_order":false}`, `{"targets":[]}`, "nothing"} {
		if ReadMaterialOrder(flag) {
			t.Errorf("%s is read as the material's order", flag)
		}
	}
}
