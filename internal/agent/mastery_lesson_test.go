package agent

// How a turn on an objective only to be taught reports its lesson: the engine
// asks whether the reply taught once the tutor is done, before the route's
// status is read as the turn leaves it.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// lessonEngine is a turn that opened on an objective to teach and nothing
// else, with the turn's lesson recorded as it is reported.
func lessonEngine(t *testing.T, reply string) (*AgentEngine, *[]bool) {
	t.Helper()
	model := &mockChat{responses: []mockResponse{modelRound(reply)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:  "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		TeachOnly: "kp-overview",
	})
	reports := &[]bool{}
	engine.SetMasteryLesson(func(_ context.Context, taught bool) error {
		*reports = append(*reports, taught)
		return nil
	})
	return engine, reports
}

// A reply that explains stands as the lesson; one that answers something else
// in a line does not — a turn that opened on "今天先学什么？" and asked the
// learner where to begin taught nothing.
func TestATurnOnAnObjectiveToTeachReportsItsLesson(t *testing.T) {
	lesson := "这一项只需了解。Structure 一节把这本书分成五个部分：Part I 是安装须知和本书自己的说明，" +
		"第 1 章就在这里；Part II 做准备，分区、下载软件包；Part III 造工具；Part IV 造系统；Part V 是附录。"
	engine, reports := lessonEngine(t, lesson)
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, []bool{true}, *reports)

	engine, reports = lessonEngine(t, "你想先从哪一部分开始？")
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "今天先学什么？", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{false}, *reports, "a question back is not a lesson")
}

// The lesson is reported before the status the turn closes with, so the
// status reads the objective as taught; a turn with no objective to teach is
// asked nothing, and a failing report never sinks the turn.
func TestTheLessonIsReportedBeforeTheClosingStatus(t *testing.T) {
	// A turn that touched the route — as one that assessed an explanation
	// did — is the one the closing status is asked of.
	model := tutorCalling("mastery_assess", "讲完了。")
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_assess")
	lesson := "这一项只需了解：Structure 一节把本书分成五个部分，第 1 章属于 Part I，讲的是安装须知。"
	model.responses[1] = modelRound(lesson)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:  "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		TeachOnly: "kp-overview",
	})
	var order []string
	engine.SetMasteryLesson(func(_ context.Context, taught bool) error {
		order = append(order, "lesson")
		return context.DeadlineExceeded
	})
	engine.SetMasteryClosing(func(_ context.Context, openedWhole bool) (*types.AgentStep, error) {
		order = append(order, "status")
		return nil, context.DeadlineExceeded
	})

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Equal(t, lesson, state.FinalAnswer, "a failing report leaves the tutor's answer standing")
	require.Equal(t, []string{"lesson", "status"}, order)

	order, model = nil, tutorCalling("mastery_assess", "讲完了。")
	engine = newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_assess")
	model.responses[1] = modelRound(lesson)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
	})
	engine.SetMasteryLesson(func(_ context.Context, taught bool) error {
		order = append(order, "lesson")
		return nil
	})
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "继续", nil, nil)
	require.NoError(t, err)
	require.Empty(t, order, "a turn that opened on nothing to teach reports no lesson")
}

// What was reported: a turn opened on an objective to teach was asked how the
// route stood, and the table of statuses that answered it — as long as any
// lesson — left the objective recorded as taught. A long reply is a lesson
// only when the learner asked for the lesson.
func TestALessonIsWhatATurnAskedForTaught(t *testing.T) {
	report := "## 当前进度\n\n**路线**：带我逐段学 LFS 第 1 章 · 共 8 个模块、31 个知识点 · **已完成 1 项**\n\n" +
		"### 模块 0「第 1 章导览与 LFS 构建方法」（4 项，已完成 1 项）\n\n| 知识点 | 状态 |\n|---|---|\n" +
		"| LFS 项目的目标与核心理念 | 已讲过；你跳过了检查题，暂放一边 |\n| 全书结构 | 下一项 |\n\n" +
		"接下来你可以选：继续讲下一项，或者回头把前两项补上。"
	engine, reports := lessonEngine(t, report)
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "看一下学习进度", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{false}, *reports, "a progress report teaches nothing, whatever its length")

	// The same reply to a learner who asked to go on is the lesson.
	engine, reports = lessonEngine(t, report)
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "好，继续。", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{true}, *reports)
}

// A turn that moved the route on from the objective it opened on — the tutor
// deferred it at the learner's word — taught what came after, whatever it
// said. The turn the route's card starts asks for the lesson in the card's
// own words, which are read as the learner's.
func TestWhatFollowedSettingTheObjectiveAsideIsNoLesson(t *testing.T) {
	const lesson = "这一项只需了解。Structure 一节把这本书分成五个部分：Part I 是安装须知和本书自己的说明，" +
		"第 1 章就在这里；Part II 做准备，分区、下载软件包；Part III 造工具；Part IV 造系统；Part V 是附录。"
	const snapshot = "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`
	engine := newTestEngine(t, tutorCalling("mastery_defer_objective", lesson))
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_defer_objective")
	engine.SetMasteryTurn(&types.MasteryTurnOpening{Snapshot: snapshot, TeachOnly: "kp-overview"})
	reports := &[]bool{}
	engine.SetMasteryLesson(func(_ context.Context, taught bool) error {
		*reports = append(*reports, taught)
		return nil
	})
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{false}, *reports, "the objective was set aside before the tutor taught")

	started, startedReports := lessonEngine(t, lesson)
	// The engine's own record of the route being started travels with the
	// turn: it is no setting aside.
	started.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: snapshot, Seed: mastery.ConfirmSeed, TeachOnly: "kp-overview",
		Steps: types.AgentSteps{{
			Iteration: 0,
			ToolCalls: []types.ToolCall{{
				ID: types.MasteryToolCallIDPrefix + "route-msg-2", Name: agenttools.ToolMasteryConfirmPath,
				Args: map[string]any{"action": "start"},
				Result: &types.ToolResult{
					Success: true, Output: `{"path_id":"path-1","status":"active"}`,
					Data: map[string]any{"mastery_confirm_path": map[string]any{"path_id": "path-1"}},
				},
			}},
		}},
	})
	_, err = started.Execute(context.Background(), "sess-1", "msg-2", "开始学习这条路线", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{true}, *startedReports, "the card's own words are the learner's go-on")
}
