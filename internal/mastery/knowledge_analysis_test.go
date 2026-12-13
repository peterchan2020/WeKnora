package mastery

// A route cut from a problem the learner tried: the model solves the problem
// and reads the attempt, and the engine decides what each objective asks and
// which comes first.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// analysedRequest is a design of a problem with its solution, as the dialogues
// bound one: a single document, no concept skeleton.
func analysedRequest(script *outlineScript) OutlineRequest {
	request := outlineRequest(script)
	request.Name, request.Goal = "Word problems", "I got 14 hours but the answer is different. Here is my work: 14 × 45."
	request.Materials.Themes = nil
	request.Materials.Documents = []string{"watching-problem.md"}
	request.Materials.Sources = []OutlineSource{{Label: "watching-problem.md", Documents: []string{"watching-problem.md"}}}
	return request
}

// analysis is a reply to the analysis design.
func analysis(worked, attempt, misconception string, modules ...map[string]any) string {
	data := map[string]any{"modules": modules}
	if worked != "" {
		data["worked_answer"] = worked
	}
	if attempt != "" {
		data["learner_attempt"] = attempt
	}
	if misconception != "" {
		data["misconception"] = misconception
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// seen is an objective as the analysis design carries it.
func seen(name, kind, evidence, mistake string) map[string]any {
	point := map[string]any{"name": name, "type": kind}
	if evidence != "" {
		point["evidence"] = evidence
	}
	if mistake != "" {
		point["error"] = mistake
	}
	return point
}

// region is a module of seen objectives.
func region(name string, points ...map[string]any) map[string]any {
	list := make([]any, 0, len(points))
	for _, point := range points {
		list = append(list, point)
	}
	return map[string]any{
		"name": name, "objective": "Do " + name, "materials": []string{"watching-problem.md"},
		"knowledge_points": list,
	}
}

func names(design *DesignedOutline) []string {
	out := []string{}
	for _, module := range design.Modules {
		for _, kp := range module.KnowledgePoints {
			out = append(out, kp.Name)
		}
	}
	return out
}

func requirements(design *DesignedOutline) []Requirement {
	out := []Requirement{}
	for _, module := range design.Modules {
		for _, kp := range module.KnowledgePoints {
			out = append(out, kp.Requirement())
		}
	}
	return out
}

// The model is asked to solve the problem and read the attempt before it lays
// out the route, in the learner's language, with the material and the
// learner's words.
func TestAProblemIsAnalysedBeforeItsRouteIsLaidOut(t *testing.T) {
	script := &outlineScript{replies: []string{analysis("6 hours", "wrong",
		"Counted every day of the two weeks as a viewing day.",
		region("Count only the viewing days",
			seen("Count the viewing days in a week from the schedule", "procedure", "flawed", "counted 7 days"),
			seen("Multiply viewing days by minutes per day", "procedure", "correct", "")),
		region("Finish the conversion",
			seen("Convert minutes to hours by dividing by 60", "procedure", "unshown", "")),
	)}}
	design, err := DesignOutline(t.Context(), "path-1", analysedRequest(script))
	require.NoError(t, err)
	require.Len(t, script.exchanges, 1)
	require.Equal(t, 1, design.Replies)

	asked := script.exchanges[0]
	require.Contains(t, asked.System, "solve the problem yourself, read the learner's attempt")
	require.Contains(t, asked.System, "Never write the problem's final answer")
	require.Contains(t, asked.System, "Give every module a \"materials\" list")
	require.NotContains(t, asked.System, "3-8 modules")
	require.Contains(t, asked.User, "I got 14 hours but the answer is different")
	require.Contains(t, asked.User, "watching-problem.md")
	require.Contains(t, asked.User, `<learning_materials>`)

	require.NotNil(t, design.Analysis)
	require.Equal(t, "6 hours", design.Analysis.WorkedAnswer)
	require.Equal(t, AttemptWrong, design.Analysis.LearnerAttempt)
	require.Equal(t, "Counted every day of the two weeks as a viewing day.", design.Analysis.Misconception)

	// The engine decides what each objective asks, and which comes first.
	require.Equal(t, []string{
		"Count the viewing days in a week from the schedule",
		"Multiply viewing days by minutes per day",
		"Convert minutes to hours by dividing by 60",
	}, names(design))
	require.Equal(t, []Requirement{RequirementMaster, RequirementNone, RequirementUnderstand},
		requirements(design))
	// The route accounted for the document it was built from.
	require.NotNil(t, design.Coverage)
	require.Equal(t, 1, design.Coverage.Covered)
	require.Empty(t, design.Coverage.Missing)

	flawed := design.Modules[0].KnowledgePoints[0]
	require.Equal(t, EvidenceFlawed, flawed.Evidence)
	require.Equal(t, "counted 7 days", flawed.LearnerError)
	done := design.Modules[0].KnowledgePoints[1]
	require.Equal(t, EvidenceCorrect, done.Evidence)
	require.Empty(t, done.LearnerError, "nothing was wrong with a step done right")
	require.Equal(t, EvidenceUnshown, design.Modules[1].KnowledgePoints[0].Evidence)

	// The next thing to work on is the step that went wrong.
	next := NextObjective(progressOf(design), 0, "")
	require.Equal(t, flawed.ID, next.KnowledgePointID)
	require.Equal(t, EvidenceFlawed, next.Evidence)
	require.Equal(t, "counted 7 days", next.LearnerError)
	shown := next.ToDict()
	require.Equal(t, EvidenceFlawed, shown["evidence"])
	require.Equal(t, "counted 7 days", shown["learner_error"])
	require.NotContains(t, shown, "requirement", "mastery is what an objective asks unless said otherwise")
}

// progressOf is a path that carries a design's route.
func progressOf(design *DesignedOutline) *LearningProgress {
	progress := NewLearningProgress("path-1", 0)
	ReplaceModules(progress, design.Modules)
	progress.CurrentModuleID = design.Modules[0].ID
	return progress
}

// The route is ordered from what went wrong wherever the model put it: a
// region stands where its hardest-won objective does.
func TestTheRouteIsOrderedFromWhatWentWrong(t *testing.T) {
	modules := []*LearningModule{
		NewLearningModule("p_m0", "Done right", 0),
		NewLearningModule("p_m1", "Mixed", 1),
		NewLearningModule("p_m2", "Flawed", 2),
	}
	point := func(id, name string) *KnowledgePoint {
		return &KnowledgePoint{ID: id, Name: name, Type: KnowledgeProcedure, ModuleID: "p_m1"}
	}
	modules[0].KnowledgePoints = []*KnowledgePoint{point("p_m0_kp0", "Read the schedule")}
	modules[1].KnowledgePoints = []*KnowledgePoint{point("p_m1_kp0", "Convert to hours"), point("p_m1_kp1", "Count the days")}
	modules[2].KnowledgePoints = []*KnowledgePoint{point("p_m2_kp0", "Multiply by the minutes")}
	read := map[string]readObjective{
		"read the schedule":       {evidence: EvidenceCorrect},
		"convert to hours":        {evidence: EvidenceUnshown},
		"count the days":          {evidence: EvidenceFlawed, mistake: "counted all 14 days"},
		"multiply by the minutes": {evidence: EvidenceFlawed},
	}

	orderByEvidence(modules, read)

	// The region done right goes last; among the rest the design's order
	// stands, and inside a region the flawed step comes first.
	require.Equal(t, []string{"Mixed", "Flawed", "Done right"},
		[]string{modules[0].Name, modules[1].Name, modules[2].Name})
	require.Equal(t, []int{0, 1, 2}, []int{modules[0].Order, modules[1].Order, modules[2].Order})
	require.Equal(t, []string{"Count the days", "Convert to hours"},
		[]string{modules[0].KnowledgePoints[0].Name, modules[0].KnowledgePoints[1].Name})
	counted := modules[0].KnowledgePoints[0]
	require.Equal(t, RequirementMaster, counted.MasteryRequirement)
	require.Equal(t, "counted all 14 days", counted.LearnerError)
	require.Equal(t, RequirementUnderstand, modules[0].KnowledgePoints[1].MasteryRequirement)
	require.Equal(t, RequirementMaster, modules[1].KnowledgePoints[0].MasteryRequirement)
	require.Equal(t, RequirementNone, modules[2].KnowledgePoints[0].MasteryRequirement)

	// An objective the attempt says nothing of keeps what the design asked of it.
	plain := []*LearningModule{NewLearningModule("p_m0", "A region", 0)}
	plain[0].KnowledgePoints = []*KnowledgePoint{point("p_m0_kp0", "A step")}
	plain[0].KnowledgePoints[0].MasteryRequirement = RequirementMaster
	orderByEvidence(plain, map[string]readObjective{})
	require.Equal(t, RequirementMaster, plain[0].KnowledgePoints[0].MasteryRequirement)
	require.Empty(t, plain[0].KnowledgePoints[0].Evidence)
}

// A step the learner did wrong is asked for, whatever the design called it.
// Read as a concept it would be cleared by one explanation — on a real problem
// a route was done in three turns with no question at all — while the design
// is told a flawed step is asked until several answers in a row are right. What
// is not flawed keeps the type the design gave it.
func TestAFlawedStepIsAskedForWhateverTheDesignCalledIt(t *testing.T) {
	script := &outlineScript{replies: []string{analysis("30 percent", "wrong", "Divided by 2 a second time.",
		region("Take one whole group",
			seen("Divide the remaining percentage into two equal groups", "concept", "flawed", "halved the group again"),
			seen("Draw the day's schedule as a table", "design", "flawed", "left a day out"),
			seen("Tell a whole group from half of one", "concept", "unshown", ""),
			seen("Find the percentage not learning from home", "concept", "correct", "")),
	)}}
	design, err := DesignOutline(t.Context(), "path-1", analysedRequest(script))
	require.NoError(t, err)
	require.Contains(t, script.exchanges[0].System,
		"A step of the solution stays a \"procedure\" even when the mistake behind it is an idea.")

	type kept struct {
		name string
		kind KnowledgeType
		asks Requirement
	}
	var landed []kept
	for _, module := range design.Modules {
		for _, kp := range module.KnowledgePoints {
			landed = append(landed, kept{kp.Name, kp.Type, kp.Requirement()})
		}
	}
	require.Equal(t, []kept{
		{"Divide the remaining percentage into two equal groups", KnowledgeProcedure, RequirementMaster},
		{"Draw the day's schedule as a table", KnowledgeDesign, RequirementMaster},
		{"Tell a whole group from half of one", KnowledgeConcept, RequirementUnderstand},
		{"Find the percentage not learning from home", KnowledgeConcept, RequirementNone},
	}, landed)
	require.Equal(t, EvidenceFlawed, design.Modules[0].KnowledgePoints[0].Evidence, "what the attempt showed is kept")
}

// An attempt read as wrong has to have the step that went wrong; a route that
// names the answer hands the learner the answer on its card. Each is handed
// back once, with what was wrong said.
func TestAnAnalysisIsHandedBackForWhatItLeavesOut(t *testing.T) {
	withoutFlawed := analysis("6 hours", "wrong", "Counted every day.",
		region("One region", seen("Count the viewing days", "procedure", "unshown", "")))
	script := &outlineScript{replies: []string{withoutFlawed,
		analysis("6 hours", "wrong", "Counted every day.",
			region("One region", seen("Count the viewing days", "procedure", "flawed", "counted 7 days")))}}
	design, err := DesignOutline(t.Context(), "path-1", analysedRequest(script))
	require.NoError(t, err)
	require.Equal(t, 2, design.Replies)
	require.Len(t, script.exchanges, 2)
	require.Equal(t, withoutFlawed, script.exchanges[1].Reply)
	require.Contains(t, script.exchanges[1].Retry, "no objective says which step they got wrong")
	require.Equal(t, RequirementMaster, design.Modules[0].KnowledgePoints[0].MasteryRequirement)

	named := analysis("6 hours", "wrong", "Counted every day.",
		region("One region", seen("Count the viewing days", "procedure", "flawed", "counted 7 days")))
	named = strings.Replace(named, `"objective":"Do One region"`, `"objective":"Get 6 hours in the end"`, 1)
	script = &outlineScript{replies: []string{named, named,
		route("A route.", module("Counting the days", "", "Count the viewing days"))}}
	design, err = DesignOutline(t.Context(), "path-1", analysedRequest(script))
	// Twice wrong: the route is laid out from the material as any other is,
	// and says it was.
	require.NoError(t, err)
	require.Len(t, script.exchanges, 3)
	require.Contains(t, script.exchanges[1].Retry, "states the problem's final answer")
	require.Contains(t, script.exchanges[2].System, "3-8 modules", "the material designs the route now")
	require.Nil(t, design.Analysis)
	require.Len(t, design.Modules, 1)
}

// A material that is not a problem is designed as it was: no analysis, and a
// route with nothing read off an attempt keeps the design's own requirements.
func TestAMaterialThatIsNotAProblemIsDesignedAsItWas(t *testing.T) {
	script := &outlineScript{replies: []string{analysis("", "", "",
		region("One region", seen("Count the viewing days", "procedure", "", "")))}}
	request := analysedRequest(script)
	design, err := DesignOutline(t.Context(), "path-1", request)
	require.NoError(t, err)
	require.Empty(t, design.Analysis.WorkedAnswer)
	require.Empty(t, design.Analysis.LearnerAttempt)
	require.Equal(t, DefaultRequirement, design.Modules[0].KnowledgePoints[0].MasteryRequirement)
	require.Empty(t, design.Modules[0].KnowledgePoints[0].Evidence)

	// A library, a concept skeleton and a revision are not analysed.
	request = outlineRequest(script)
	require.False(t, analysisApplies(request), "a concept skeleton is laid out")
	request.Materials.Themes = nil
	request.Materials.Documents = []string{"a.pdf", "b.pdf", "c.pdf"}
	require.False(t, analysisApplies(request), "three documents")
	request.Materials.Documents = []string{"a.pdf"}
	request.Materials.Excerpts = []OutlineExcerpt{{Title: "chapter", Text: strings.Repeat("x", 8001)}}
	require.False(t, analysisApplies(request), "a chapter of excerpts")
	request.Materials.Excerpts = nil
	request.Revision = &OutlineRevision{Request: "shorter"}
	require.False(t, analysisApplies(request), "a revision of a route the learner saw")
	request.Revision = nil
	require.False(t, analysisApplies(request), "a subject to master has no attempt to read")
	request.Goal = "I got 14 hours but the answer is different. Here is my work: 14 × 45."
	require.True(t, analysisApplies(request))

	// The learner's solution travels whole: a goal is bounded where an attempt
	// still fits.
	script = &outlineScript{replies: []string{analysis("", "", "",
		region("One region", seen("Count the viewing days", "procedure", "", "")))}}
	request = analysedRequest(script)
	request.Goal = strings.Repeat("题意与我的解法。", 500)
	_, err = DesignOutline(t.Context(), "path-1", request)
	require.NoError(t, err)
	require.Len(t, script.exchanges, 1)
	require.Contains(t, script.exchanges[0].User, "题意与我的解法。题意与我的解法。题意与我的解法。题意与我的解法。",
		"a goal of 4,000 runes is read in full")
}

// The analysis is asked for in the learner's language.
func TestTheAnalysisIsAskedForInTheLearnersLanguage(t *testing.T) {
	script := &outlineScript{replies: []string{analysis("", "", "", region("一", seen("数出每周能看的几天", "procedure", "", "")))}}
	request := analysedRequest(script)
	request.Language = "zh-CN"
	_, err := DesignOutline(t.Context(), "path-1", request)
	require.NoError(t, err)
	require.Contains(t, script.exchanges[0].System, "先自己把题解出来")
	require.Contains(t, script.exchanges[0].System, "绝不要把这道题的最终答案写进")
	require.Contains(t, script.exchanges[0].User, "学习者写下的话")
	require.Contains(t, script.exchanges[0].System, "[语言要求 / Language]")
}

// Whether a text states an answer. With its unit an answer is stated wherever
// it is written in full; a number alone only where a result is stated, and a
// single digit never — it is on every page as something else.
func TestAnswerStated(t *testing.T) {
	// The first reply of a dialogue, before anything was taught.
	first := "每天看 45 分钟，一周 4 天，两周 8 天，共 360 分钟，360 ÷ 60 = **6 小时**。"
	require.True(t, AnswerStated(first, "6 小时"))
	require.True(t, AnswerStated("So the answer is 6 hours in total.", "6 hours"))
	require.True(t, AnswerStated("That gives 36 eggs in all.", "36 eggs"))
	require.True(t, AnswerStated("She needs $12 more to qualify for free shipping.", "$ 12"))
	require.False(t, AnswerStated("Two weeks have 4 × 2 = 8 viewing days, at 45 minutes each.", "6 hours"))
	require.False(t, AnswerStated("You multiplied 16 by 45, and divided by 60 too early.", "36 eggs"))
	require.False(t, AnswerStated("", "36 eggs"))
	require.False(t, AnswerStated("The answer is 6 hours.", ""), "no answer to look for")

	// A number alone: where a result is stated, and as a whole number.
	require.True(t, AnswerStated("360 ÷ 60 = 6.", "36") == false, "another number is not the answer")
	require.True(t, AnswerStated("The answer is 36.", "36"))
	require.True(t, AnswerStated("正确答案是 36。", "36"))
	require.True(t, AnswerStated("The total is $1,200.", "1200"))
	require.True(t, AnswerStated("还剩下 $1,200。", "$ 1,200"))
	require.False(t, AnswerStated("Twelve dozen would be 144.", "36"))
	require.False(t, AnswerStated("You multiplied 360 by 60 too early.", "36"),
		"a digit of another number is not the answer")
	require.False(t, AnswerStated("There are 3 steps to it, and the answer is 3.", "3"),
		"a single digit is too common to be read as the answer")
}
