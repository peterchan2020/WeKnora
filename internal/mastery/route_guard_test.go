package mastery

// What a route may not say where the learner reads it (see route_guard.go).

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A design whose objective is named by what a question on it comes to, with
// the key kept beside it as the design is asked to.
const leakyRoute = `{"description":"一起把转账弄明白","modules":[{"name":"转账","objective":"能判断一笔转账中途失败时该怎么处理",` +
	`"knowledge_points":[{"name":"一条更新失败时整笔转账回退，余额恢复为 A=500、B=300","type":"concept","requirement":"master",` +
	`"key_answer":"整笔转账回退，余额恢复为 A=500、B=300","grading_basis":"中途失败时回退整笔事务，两账户回到初始余额"}]}]}`

// A design that says what the learner has to be able to do, and keeps what a
// question comes to to itself.
const ableRoute = `{"description":"一起把转账弄明白","modules":[{"name":"转账","objective":"能判断一笔转账中途失败时该怎么处理",` +
	`"knowledge_points":[{"name":"能判断转账中途失败时该怎么处理，并解释两个账户的余额如何变化","type":"concept","requirement":"master",` +
	`"key_answer":"整笔转账回退，余额恢复为 A=500、B=300","grading_basis":"中途失败时回退整笔事务，两账户回到初始余额"}]}]}`

// A route that states the key where the learner reads it is handed back, and
// the route that says nothing of it is returned with those sentences gone:
// the key stays on the objective, the name is one that states no answer.
func TestARouteThatStatesTheKeyIsHandedBackWithoutIt(t *testing.T) {
	design, err := readOutline("path-1", nil, OutlineMaterials{}, leakyRoute, "zh")
	var outline *OutlineError
	require.ErrorAs(t, err, &outline, "the design is told what the learner read that states the key")
	require.NotNil(t, design, "what says nothing of the key stands if no retry arrives")

	kp := design.Modules[0].KnowledgePoints[0]
	require.Equal(t, "整笔转账回退，余额恢复为 A=500、B=300", kp.KeyAnswer)
	require.Equal(t, "中途失败时回退整笔事务，两账户回到初始余额", kp.GradingBasis)
	require.Equal(t, "本目标", kp.Name, "a name that was nothing but the key is named for what it is")
	require.Equal(t, "转账", design.Modules[0].Name)
	require.Equal(t, "能判断一笔转账中途失败时该怎么处理", design.Modules[0].Objective)

	// The same route, written as the learner has to be able to do it, is kept
	// as it is.
	design, err = readOutline("path-1", nil, OutlineMaterials{}, ableRoute, "zh")
	require.NoError(t, err)
	require.Equal(t, "能判断转账中途失败时该怎么处理，并解释两个账户的余额如何变化",
		design.Modules[0].KnowledgePoints[0].Name)
}

// A key is stated by its words, by every number it names stated as a result,
// or said again in other words around those numbers. The numbers a question
// starts from are not the key, and a unit word is not most of a short key.
func TestAKeyIsStatedByItsWordsOrItsNumbers(t *testing.T) {
	const key = "整笔转账回退，余额恢复为 A=500、B=300"
	require.True(t, keyStated("一条更新失败时整笔转账回退，余额恢复为 A=500、B=300", key))
	require.True(t, keyStated("最后余额恢复为 A=500、B=300。", key), "the numbers stated as results are the key")
	require.False(t, keyStated("能判断转账中途失败时该怎么处理，并解释两个账户的余额如何变化", key))
	require.False(t, keyStated("A 初始有 500 元，B 初始有 300 元", key), "what a question starts from is not its key")

	require.True(t, keyStated("That comes to 630 minutes in all", "630 minutes"))
	require.False(t, keyStated("Divide the minutes by the count, not multiply", "630 minutes"),
		"the unit word is most of the key and says nothing of it")

	// A short generic key guards nothing: it is on every page as something else.
	point := &KnowledgePoint{KeyAnswer: "回滚", GradingBasis: "事务"}
	require.Empty(t, ObjectiveKeys(point))
}

// What a stored route says is read for the keys it keeps: a text that states
// one is shown without the sentences that say it, and a name that was nothing
// but the key is named for what it is. A route that keeps no keys is read for
// nothing and shown as it was stored.
func TestAStoredTextThatStatesAKeyIsShownWithoutIt(t *testing.T) {
	progress := NewLearningProgress("path-1", 1)
	point := &KnowledgePoint{
		ID: "kp-1", Name: "整笔转账回退，余额恢复为 A=500、B=300", Type: KnowledgeConcept, ModuleID: "m-1",
		KeyAnswer: "整笔转账回退，余额恢复为 A=500、B=300",
	}
	module := NewLearningModule("m-1", "转账", 0)
	module.KnowledgePoints = []*KnowledgePoint{point}
	ReplaceModules(progress, []*LearningModule{module})
	progress.LearnerLanguage = "zh"

	require.Equal(t, "本目标", progress.SafeName(point.Name, progress.ObjectiveFallback()))
	require.Equal(t, "转账", progress.SafeName(module.Name, progress.ModuleFallback()))
	require.Equal(t, "能判断转账中途失败时该怎么处理", progress.SafeText("能判断转账中途失败时该怎么处理"))
	route := RouteModules(progress)
	require.Equal(t, "本目标", route[0]["knowledge_points"].([]map[string]any)[0]["name"])
	require.Equal(t, "本目标", MapSummary(progress, 1)["modules"].([]any)[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)["name"])

	bare := NewLearningProgress("path-2", 1)
	require.Equal(t, "整笔转账回退，余额恢复为 A=500、B=300",
		bare.SafeText("整笔转账回退，余额恢复为 A=500、B=300"))
}

// A question whose key the route the learner read already states is practice
// with the answer in view: it is registered as never independent, so that
// answering it right clears nothing. One whose key the route does not state
// is registered as any other.
func TestAQuestionWhoseKeyTheRouteStatesIsNeverIndependent(t *testing.T) {
	pose := func(name string) *PendingQuestion {
		store := noticeStore()
		store.store.progress.Modules[0].KnowledgePoints[0].Name = name
		question := transferChoice()
		require.NoError(t, store.Mutate(func(tx InteractionTx) error {
			_, _, err := RegisterQuestion(tx, question, RegisterParams{
				PendingAction: PendingRetain, SessionID: "s-1", TurnID: "t-1",
			})
			return err
		}))
		return question
	}

	seen := pose("Roll back the whole transaction when one step fails")
	require.True(t, seen.KeySeen)
	require.True(t, seen.AssistanceUsed)
	require.False(t, QuestionIndependent(seen))

	own := pose("Judge how a transfer that fails halfway is handled")
	require.False(t, own.KeySeen)
	require.True(t, QuestionIndependent(own))
}
