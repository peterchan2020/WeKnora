package mastery

import (
	"strconv"
	"strings"
	"testing"
)

// A goal's syllabus is looked up by searches in the learner's language and in
// the other one; a goal that says nothing is looked up nowhere.
func TestSyllabusQueries(t *testing.T) {
	zh := SyllabusQueries("zh-CN", "学会 cache：映射方式、替换策略和写策略")
	if len(zh) != 3 || !strings.HasPrefix(zh[0], "学会 cache：映射方式、替换策略和写策略 学习路线 重点") ||
		!strings.Contains(zh[2], "syllabus") {
		t.Errorf("Chinese: %q", zh)
	}
	en := SyllabusQueries("en", "Cache mapping and replacement")
	if len(en) != 3 || !strings.HasPrefix(en[0], "Cache mapping and replacement study roadmap") ||
		!strings.Contains(en[2], "学习路线") {
		t.Errorf("English: %q", en)
	}
	for _, empty := range []string{"", "   "} {
		if got := SyllabusQueries("zh-CN", empty); len(got) != 0 {
			t.Errorf("a goal of %q is looked up by %q", empty, got)
		}
	}
	if long := SyllabusQueries("en", strings.Repeat("x", 200)); len(long[0]) > SyllabusGoalRunes+len(" study roadmap key topics") {
		t.Errorf("a long goal is searched for whole: %d runes", len([]rune(long[0])))
	}
}

// What a search says is shown by its title and a bounded snippet, and a result
// without a title is not shown; what the model distils is kept by parts, each
// bounded, blank topics dropped and repeats left out.
func TestReadSyllabus(t *testing.T) {
	findings := SyllabusFindings([]SyllabusResult{
		{Title: "  Cache 学习路线 ", Snippet: strings.Repeat("考", SyllabusFindingRunes+20)},
		{Title: "", Snippet: "no title"},
	})
	if len(findings) != 1 || findings[0].Title != "Cache 学习路线" ||
		len([]rune(findings[0].Snippet)) != SyllabusFindingRunes {
		t.Errorf("findings: %+v", findings)
	}
	many := []string{}
	for index := 0; index < SyllabusCoreTopics+5; index++ {
		many = append(many, "考点 "+strconv.Itoa(index))
	}
	syllabus := ReadSyllabus(`{"core":[` + quoted(many) + `," ","直接映射","直接映射"],"general":"not a list",
		"edge":["写回"],"extra":1}`)
	if len(syllabus.Core) != SyllabusCoreTopics || len(syllabus.General) != 0 || len(syllabus.Edge) != 1 ||
		syllabus.Topics() != SyllabusCoreTopics+1 {
		t.Errorf("syllabus: core %d, general %d, edge %d", len(syllabus.Core), len(syllabus.General), len(syllabus.Edge))
	}
	if empty := ReadSyllabus("no json here"); empty.Topics() != 0 {
		t.Errorf("a reply with no JSON gives a syllabus: %+v", empty)
	}
}

// quoted is topics as a JSON list of strings.
func quoted(topics []string) string {
	parts := make([]string, 0, len(topics))
	for _, topic := range topics {
		parts = append(parts, `"`+topic+`"`)
	}
	return strings.Join(parts, ",")
}

// Weights are read by slug, of the pages shown only, written as numbers or as
// text, and kept to 0 to 1.
func TestReadWeights(t *testing.T) {
	known := map[string]bool{"a": true, "b": true, "c": true, "d": true}
	weights := ReadWeights(`{"weights":{"a":0.9," b ":"0.45","c":1.7,"d":-1,"e":1,"f":"half"},"note":"x"}`, known)
	for slug, want := range map[string]float64{"a": 0.9, "b": 0.45, "c": 1, "d": 0} {
		if weights[slug] != want {
			t.Errorf("%s weighs %v, want %v", slug, weights[slug], want)
		}
	}
	if len(weights) != 4 {
		t.Errorf("pages not shown, or without a number, are weighed: %v", weights)
	}
	if ReadWeights(`{"weights":{}}`, known) != nil || ReadWeights("not json", known) != nil ||
		ReadWeights(`{"core":[]}`, known) != nil {
		t.Errorf("a reply weighing nothing is read as weighing something")
	}
}

// The weighing is shown the syllabus, the pages by slug, title and the start of
// their summary, and told what a weight is to say — in the learner's language.
func TestWeighPrompt(t *testing.T) {
	syllabus := Syllabus{Core: []string{"直接映射"}, General: []string{"写策略"}, Edge: []string{"-cache-"}}
	prompt := WeighPrompt("zh-CN", "学会 cache", syllabus, []TriagePage{
		{Slug: "cache-map", Title: "地址映射", Summary: strings.Repeat("映", 200)},
	})
	for _, shown := range []string{"学习者想学的是", `<goal>学会 cache</goal>`, `"core":["直接映射"]`, "-cache-",
		`"slug":"cache-map"`, `"title":"地址映射"`} {
		if !strings.Contains(prompt, shown) {
			t.Errorf("the weighing is not shown %q:\n%s", shown, prompt)
		}
	}
	if strings.Contains(prompt, strings.Repeat("映", 121)) {
		t.Errorf("a page's summary is shown whole")
	}
	if prompt := WeighPrompt("en", "Learn caches", syllabus, []TriagePage{{Slug: "a", Title: "A"}}); !strings.Contains(prompt,
		"What the learner wants to learn is") {
		t.Errorf("the weighing is not asked in English:\n%s", prompt)
	}
}

// The syllabus is distilled off what the searches found, told of the goal.
func TestSyllabusPrompt(t *testing.T) {
	findings := SyllabusFindings([]SyllabusResult{{Title: "Cache 学习路线", Snippet: "考纲：映射方式"}})
	for language, shown := range map[string]string{"zh-CN": "请归纳出这个学习目标的标准考纲", "en": "Distil the standard syllabus"} {
		prompt := SyllabusPrompt(language, "学会 cache", findings)
		if !strings.Contains(prompt, shown) || !strings.Contains(prompt, "<findings>") ||
			!strings.Contains(prompt, "Cache 学习路线") || !strings.Contains(prompt, "<goal>") {
			t.Errorf("the syllabus of %s is not asked off the findings:\n%s", language, prompt)
		}
	}
}

// The pages a syllabus weighs for a plan are the pages the goal is met by, then
// what they need first — the most stood on first — then the pages of the wiki
// the most stand on, to the limit; what no route is for is not weighed.
func TestScope(t *testing.T) {
	pages := row(0, "root", "a1", "b1", "goal", "x", "y", "far")
	relations := append(append(needsOf("goal", "a1", "b1"), needsOf("a1", "root")...), needsOf("b1", "root")...)
	relations = append(relations, needsOf("x", "goal")...)
	planner := programOf(pages, relations)
	// root carries a1, b1, goal and x: it is the most stood on of what the goal
	// needs; x and y are not needed by the goal — x stands on more than y — and
	// far on nothing.
	scope := planner.Scope([]string{"goal", "x"}, nil, 10)
	if got, want := strings.Join(scope, ","), "goal,x,root,a1,b1,y,far"; got != want {
		t.Errorf("scope is %s, want %s", got, want)
	}
	if got := strings.Join(planner.Scope([]string{"goal"}, map[string]bool{"root": true}, 3), ","); got != "goal,a1,b1" {
		t.Errorf("a page no route is for is weighed, or the limit is not kept: %s", got)
	}
	if got := planner.Scope([]string{"goal", "nowhere", "goal"}, nil, 100); strings.Join(got, ",") != "goal,root,a1,b1,x,y,far" {
		t.Errorf("a page the graph does not hold is weighed, or one twice: %s", strings.Join(got, ","))
	}
}

// A route is weighed against a syllabus once the pages the goal is met by are
// chosen — asked with those pages and what they need first — and the program
// is cut by the weights; where weights are had already, nothing is asked.
func TestPlanGraphRouteWeighsThePagesItIsFor(t *testing.T) {
	pages := row(0, "a1", "b1", "goal", "x", "y")
	relations := append(append(needsOf("goal", "a1", "b1"), needsOf("x", "goal", "a1")...), needsOf("y", "goal", "b1")...)
	graph := &LearningGraph{Pages: pages, Relations: relations}
	ask := &graphAsk{targets: `{"targets":["goal"]}`, naming: `{"name":"Weighed"}`}
	asked := [][2]string{}
	plan, err := PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "get there", Language: "en", Graph: graph, AskTargets: ask.ask,
		Weigh: func(targets, scope []string) map[string]float64 {
			asked = append(asked, [2]string{strings.Join(targets, ","), strings.Join(scope, ",")})
			return map[string]float64{"b1": 1, "y": 0.5}
		},
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	// The pages were put to the weighing after the targets were chosen: told
	// which they are, and all of what the goal turns on is put — itself, its two
	// ways in, and what they stand on.
	if len(asked) != 1 || asked[0] != [2]string{"goal", "goal,a1,b1,x,y"} {
		t.Errorf("the weighing was asked for %v", asked)
	}
	if plan.Weighed != 2 || plan.Route.Goal != "goal" {
		t.Errorf("%d pages weighed, for %+v", plan.Weighed, plan.Route)
	}
	if got, want := titled(plan.Reaches), "Page b1,Page goal"; got != want {
		t.Errorf("the mainline reaches %s, want %s", got, want)
	}
	if got := strings.Join(routePageSlugs(plan.Plan), ","); !strings.HasPrefix(got, "b1,a1,goal") {
		t.Errorf("the route is %s: not cut by the weights", got)
	}

	// With weights had already, the weighing is not asked.
	plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "get there", Language: "en", Graph: graph, AskTargets: ask.ask,
		Syllabus: map[string]float64{"a1": 1},
		Weigh: func(_, _ []string) map[string]float64 {
			t.Errorf("weighed again though weights are had")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PlanGraphRoute: %v", err)
	}
	if plan.Weighed != 1 || titled(plan.Reaches) != "Page a1,Page goal" {
		t.Errorf("%d pages weighed, the mainline reaches %s", plan.Weighed, titled(plan.Reaches))
	}

	// Nowhere to ask: the route is cut by the graph alone.
	if plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "get there", Language: "en", Graph: graph, AskTargets: ask.ask,
		Weigh: func(_, _ []string) map[string]float64 { return nil },
	}); err != nil || plan.Weighed != 0 || titled(plan.Reaches) != "Page a1,Page goal" {
		t.Errorf("without weights: %v, %d weighed, reaches %s", err, plan.Weighed, titled(plan.Reaches))
	}

	// The material's own order is the learner's: nothing is weighed for it.
	ordered := &graphAsk{targets: `{"targets":["goal"],"material_order":true}`, naming: `{"name":"In order"}`}
	if plan, err = PlanGraphRoute(t.Context(), GraphPlanRequest{
		PathID: "path-1", Goal: "in the order of the book", Language: "en", Graph: graph, AskTargets: ordered.ask,
		Weigh: func(_, _ []string) map[string]float64 {
			t.Errorf("weighed for a route in the material's own order")
			return nil
		},
	}); err != nil || plan.Weighed != 0 || !plan.Route.MaterialOrder {
		t.Errorf("in the material's own order: %v, %d weighed, %+v", err, plan.Weighed, plan.Route)
	}
}
