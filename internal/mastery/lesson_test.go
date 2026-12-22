package mastery

// The lessons a turn's reply gave: the objectives a reply may teach together,
// what the route says of them, and how a reply is read for what it taught.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// namedKp is an objective with a name of its own and a requirement.
func namedKp(id, name string, kt KnowledgeType, requirement Requirement) *KnowledgePoint {
	kp := requireKp(id, kt, requirement)
	kp.Name = name
	return kp
}

// A run is the objectives that ask for nothing but teaching from the one the
// route names next: it stops at the first thing that is examined, passes over
// what is already taught or not required, leaves out what the learner set
// aside, and is no longer than a reply can carry.
func TestFamiliarRunStopsAtWhatIsExamined(t *testing.T) {
	atomicity := namedKp("kp-atomicity", "事务的原子性含义", KnowledgeConcept, RequirementFamiliar)
	engine := namedKp("kp-engine", "引擎对事务的支持", KnowledgeConcept, RequirementFamiliar)
	core := testKp("kp-core", KnowledgeProcedure)
	savepoint := namedKp("kp-savepoint", "保留点的用法", KnowledgeConcept, RequirementFamiliar)
	skipped := namedKp("kp-myisam", "MyISAM 与 InnoDB 的差异", KnowledgeConcept, RequirementNone)
	release := namedKp("kp-release", "保留点的释放时机", KnowledgeConcept, RequirementFamiliar)
	progress := policyProgress(atomicity, engine, core, savepoint, skipped, release)

	require.Equal(t, []FamiliarObjective{
		{ID: "kp-atomicity", Name: "事务的原子性含义"},
		{ID: "kp-engine", Name: "引擎对事务的支持"},
	}, FamiliarRun(progress, "kp-atomicity"), "the procedure stands between them")
	require.Equal(t, []FamiliarObjective{
		{ID: "kp-savepoint", Name: "保留点的用法"},
		{ID: "kp-release", Name: "保留点的释放时机"},
	}, FamiliarRun(progress, "kp-savepoint"), "an objective the route does not require is not in the way")
	require.Nil(t, FamiliarRun(progress, "kp-core"), "an examined objective starts no run")
	require.Nil(t, FamiliarRun(progress, "kp-missing"))

	// What is taught, or set aside for later, is not taught again.
	RecordTaught(progress, "kp-engine", "s", "t", 1)
	require.Equal(t, []FamiliarObjective{{ID: "kp-atomicity", Name: "事务的原子性含义"}},
		FamiliarRun(progress, "kp-atomicity"))
	require.Nil(t, FamiliarRun(progress, "kp-engine"), "a taught objective starts no run")
	progress.DeferredObjectives["kp-release"] = &DeferredObjective{KnowledgePointID: "kp-release", Note: "later"}
	require.Equal(t, []FamiliarObjective{{ID: "kp-savepoint", Name: "保留点的用法"}},
		FamiliarRun(progress, "kp-savepoint"))

	// A run is as long as a reply can carry.
	long := policyProgress(
		namedKp("kp-1", "一", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-2", "二", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-3", "三", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-4", "四", KnowledgeConcept, RequirementFamiliar),
	)
	require.Len(t, FamiliarRun(long, "kp-1"), FamiliarRunLimit)
}

// What a reply may teach is all that is left to teach, wherever it stands:
// an objective behind one that is examined is taught as soon as a reply
// explains it, and one the learner set aside for later is still taught when
// a reply explains it.
func TestWhatIsLeftToTeachIsNotOnlyTheRunTheNextStepNames(t *testing.T) {
	atomicity := namedKp("kp-atomicity", "事务的原子性含义", KnowledgeConcept, RequirementFamiliar)
	engine := namedKp("kp-engine", "引擎对事务的支持", KnowledgeConcept, RequirementFamiliar)
	core := testKp("kp-core", KnowledgeProcedure)
	savepoint := namedKp("kp-savepoint", "保留点的用法", KnowledgeConcept, RequirementFamiliar)
	skipped := namedKp("kp-myisam", "MyISAM 与 InnoDB 的差异", KnowledgeConcept, RequirementNone)
	progress := policyProgress(atomicity, engine, core, savepoint, skipped)

	require.Equal(t, []FamiliarObjective{
		{ID: "kp-atomicity", Name: "事务的原子性含义"},
		{ID: "kp-engine", Name: "引擎对事务的支持"},
		{ID: "kp-savepoint", Name: "保留点的用法"},
	}, UntaughtFamiliar(progress), "an examined objective is not in the way of what may be taught")
	require.Len(t, FamiliarRun(progress, "kp-atomicity"), 2, "the run the next step names stops at it")

	RecordTaught(progress, "kp-engine", "s", "t", 1)
	progress.DeferredObjectives["kp-savepoint"] = &DeferredObjective{KnowledgePointID: "kp-savepoint", Note: "later"}
	require.Equal(t, []FamiliarObjective{
		{ID: "kp-atomicity", Name: "事务的原子性含义"},
		{ID: "kp-savepoint", Name: "保留点的用法"},
	}, UntaughtFamiliar(progress), "what is taught, and what the route does not require, is not left to teach")

	require.Nil(t, UntaughtFamiliar(nil))
}

// A reply speaks of an objective when it uses the name's own words; one about
// other things does not. A name too short to tell objectives apart by is
// spoken of by anything.
func TestSpeaksOfIsNoRulingOnTeaching(t *testing.T) {
	const name = "了解事务的原子性含义与引擎支持前提"
	require.True(t, SpeaksOf("两半判据都齐了。事务的原子性靠显式 ROLLBACK 保证，引擎不支持事务就没有这一层。", name))
	require.False(t, SpeaksOf("事务块内提交不会隐含进行，失败语句只撤销自身，事务只在 COMMIT 或 ROLLBACK 后关闭。", name))
	require.False(t, SpeaksOf("## 当前进度\n\n| 知识点 | 状态 |\n|---|---|\n| 原子性 | 下一项 |", name),
		"a table that lists the objective is not about it")
	require.True(t, SpeaksOf("anything at all", "事务"), "a name of two characters says nothing of which objective")
}

// The lesson judge is asked once, with the learner's message, the reply and
// the objectives; its reply is read as the ids the turn settled, and nothing
// else.
func TestTheLessonJudgeIsAskedWhatItNeedsAndReadStrictly(t *testing.T) {
	objectives := []LessonObjective{
		{ID: "kp-atomicity", Name: "事务的原子性含义", Key: "成批操作同生共死", Basis: "说出要么全做要么全不做即算对"},
		{ID: "kp-engine", Name: "引擎对事务的支持"},
	}
	var instruction string
	var payload any
	taught, err := JudgeLesson(context.Background(),
		func(_ context.Context, got string, shown any) (any, error) {
			instruction, payload = got, shown
			return DecodeJSONOrdered(`{"taught":["kp-engine","kp-core","kp-engine"]}`)
		}, "事务的原子性……引擎对事务的支持……", "我用自己的话说：原子性就是同生共死。", objectives)
	require.NoError(t, err)
	require.Equal(t, []string{"kp-engine"}, taught, "only an id it was asked about, and once")
	require.Equal(t, LessonInstruction(), instruction)
	require.Equal(t, map[string]any{
		"learner": "我用自己的话说：原子性就是同生共死。",
		"reply":   "事务的原子性……引擎对事务的支持……",
		"objectives": []map[string]any{
			{
				"id": "kp-atomicity", "name": "事务的原子性含义",
				"key_answer": "成批操作同生共死", "grading_basis": "说出要么全做要么全不做即算对",
			},
			{"id": "kp-engine", "name": "引擎对事务的支持", "key_answer": "", "grading_basis": ""},
		},
	}, payload)

	// A reply that is no object at all rules nothing.
	_, err = JudgeLesson(context.Background(), func(context.Context, string, any) (any, error) {
		return "nothing of the kind", nil
	}, "回复", "学习者的话", objectives)
	require.Error(t, err)

	// And nothing is asked where there is nothing to ask about.
	_, err = JudgeLesson(context.Background(), func(context.Context, string, any) (any, error) {
		t.Fatal("the judge was asked about nothing")
		return nil, nil
	}, "回复", "学习者的话", nil)
	require.NoError(t, err)
}

// The step that asks for nothing but teaching names the objectives a reply
// may teach with it, and what the reply goes on to after them. A step that
// asks for more, or one with nothing to teach beside it, says nothing of
// either.
func TestTheNextStepNamesTheRunAReplayMayTeach(t *testing.T) {
	atomicity := namedKp("kp-atomicity", "事务的原子性含义", KnowledgeConcept, RequirementFamiliar)
	engine := namedKp("kp-engine", "引擎对事务的支持", KnowledgeConcept, RequirementFamiliar)
	core := testKp("kp-core", KnowledgeProcedure)
	progress := policyProgress(atomicity, engine, core)

	step := NextObjective(progress, 0, "").ToDict()
	require.Equal(t, "teach", step["action"])
	require.Equal(t, []map[string]any{
		{"knowledge_point_id": "kp-atomicity", "knowledge_point_name": "事务的原子性含义"},
		{"knowledge_point_id": "kp-engine", "knowledge_point_name": "引擎对事务的支持"},
	}, step["familiar_run"])
	require.Contains(t, step["reason"], "teach them in this same reply")
	require.Contains(t, step["reason"], "what `after_run` names")
	after, ok := step["after_run"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "kp-core", after["knowledge_point_id"])
	require.NotContains(t, after, "familiar_run", "what follows the run is said once")

	// The working brief a turn opens on expands the whole run, and what
	// follows it.
	payload := StatusPayload(progress, StatusIdentity{PathID: "p", PathName: "P", Goal: "g"}, nil,
		StatusOptions{WorkingBrief: true})
	expanded := []string{}
	for _, module := range payload["map"].(map[string]any)["modules"].([]any) {
		for _, item := range module.(map[string]any)["knowledge_points"].([]any) {
			expanded = append(expanded, item.(map[string]any)["id"].(string))
		}
	}
	require.Equal(t, []string{"kp-atomicity", "kp-engine", "kp-core"}, expanded)

	// One objective to teach is named by `next` alone.
	alone := policyProgress(atomicity, core)
	step = NextObjective(alone, 0, "").ToDict()
	require.NotContains(t, step, "familiar_run")
	require.NotContains(t, step, "after_run")
	require.NotContains(t, step["reason"], "familiar_run")

	// A run that ends the route has nothing to go on to.
	last := policyProgress(atomicity, engine)
	step = NextObjective(last, 0, "").ToDict()
	require.Contains(t, step, "familiar_run")
	require.NotContains(t, step, "after_run")
	require.Contains(t, step["reason"], "That leaves nothing else on the route.")

	// A run cut short by its limit says nothing of what follows it: the rest
	// of it is taught next turn.
	cut := policyProgress(
		namedKp("kp-1", "一", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-2", "二", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-3", "三", KnowledgeConcept, RequirementFamiliar),
		namedKp("kp-4", "四", KnowledgeConcept, RequirementFamiliar),
	)
	step = NextObjective(cut, 0, "").ToDict()
	require.Len(t, step["familiar_run"], FamiliarRunLimit)
	require.NotContains(t, step, "after_run")
	require.NotContains(t, step["reason"], "nothing else on the route")

	// A step that asks for more than teaching says nothing of a run.
	step = NextObjective(policyProgress(core), 0, "").ToDict()
	require.NotContains(t, step, "familiar_run")
	require.NotContains(t, step, "after_run")
}
