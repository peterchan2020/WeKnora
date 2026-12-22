package agent

// How a turn reports the lesson its reply gave: the engine hands the reply to
// the path once the tutor is done, before the route's status is read as the
// turn leaves it.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// lessonReport is one report a turn made of its lesson.
type lessonReport struct{ reply, asked, learner string }

// lessonEngine is a turn that opened on an objective to teach and nothing
// else, with the turn's lesson recorded as it is reported.
func lessonEngine(t *testing.T, reply string) (*AgentEngine, *[]lessonReport) {
	t.Helper()
	model := &mockChat{responses: []mockResponse{modelRound(reply)}}
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:  "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		TeachOnly: "kp-overview",
	})
	reports := &[]lessonReport{}
	engine.SetMasteryLesson(func(_ context.Context, reply, asked, learner string) error {
		*reports = append(*reports, lessonReport{reply: reply, asked: asked, learner: learner})
		return nil
	})
	return engine, reports
}

const overviewLesson = "这一项只需了解。Structure 一节把这本书分成五个部分：Part I 是安装须知和本书自己的说明，" +
	"第 1 章就在这里；Part II 做准备，分区、下载软件包；Part III 造工具；Part IV 造系统；Part V 是附录。"

// A reply that explains stands as the lesson of the objective the turn opened
// on; one that answers something else in a line is reported as no lesson at
// all — a turn that opened on "今天先学什么？" and asked the learner where to
// begin taught nothing.
func TestATurnOnAnObjectiveToTeachReportsItsLesson(t *testing.T) {
	engine, reports := lessonEngine(t, overviewLesson)
	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, []lessonReport{{reply: overviewLesson, asked: "kp-overview", learner: "继续"}}, *reports)

	engine, reports = lessonEngine(t, "你想先从哪一部分开始？")
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "今天先学什么？", nil, nil)
	require.NoError(t, err)
	require.Empty(t, *reports, "a question back is not a lesson")
}

// A turn the learner opened by saying what they know is reported with that
// message, however short the tutor's answer: the learner's own words are
// what the path reads for what was shown.
func TestTheLearnersOwnWordsAreReportedWithTheTurn(t *testing.T) {
	engine, reports := lessonEngine(t, "完全正确。")
	const own = "武断发问把猜测说成事实，逼人自证，容易让对方防卫。完整的知觉检核先描述行为，" +
		"再给至少两种可能解释，最后请对方澄清。"
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", own, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []lessonReport{{reply: "完全正确。", asked: "", learner: own}}, *reports)
}

// A turn that opened on something else — here, on an answer the engine ruled
// on — is told to go on to the next objective in the same reply, and its
// reply is reported for what it went on to teach. No objective is named as
// asked for: the reply is the path's to read.
func TestATurnThatOpenedOnSomethingElseReportsWhatItsReplyTaught(t *testing.T) {
	engine, reports := lessonEngine(t, overviewLesson)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot: "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		Seed:     "The engine already graded this reply; do not call mastery_grade.",
	})
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "D. A 的扣款已写入", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []lessonReport{{reply: overviewLesson, asked: "", learner: "D. A 的扣款已写入"}}, *reports)
}

// The lesson is reported before the status the turn closes with, so the
// status reads the objective as taught; a failing report never sinks the turn.
func TestTheLessonIsReportedBeforeTheClosingStatus(t *testing.T) {
	// A turn that touched the route — as one that assessed an explanation
	// did — is the one the closing status is asked of.
	model := tutorCalling("mastery_assess", "讲完了。")
	engine := newTestEngine(t, model)
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_assess")
	lesson := overviewLesson
	model.responses[1] = modelRound(lesson)
	engine.SetMasteryTurn(&types.MasteryTurnOpening{
		Snapshot:  "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`,
		TeachOnly: "kp-overview",
	})
	var order []string
	engine.SetMasteryLesson(func(_ context.Context, _, _, _ string) error {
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
}

// What was reported: the reply, and the objective the learner asked to be
// taught. A turn opened on an objective to teach and asked how the route
// stood is reported all the same — what a reply to "看一下学习进度" explains
// is taught, and the path reads the reply for it — but names nothing as
// asked for: a table of statuses is no lesson by its length.
func TestALessonIsWhatATurnAskedForTaught(t *testing.T) {
	report := "## 当前进度\n\n**路线**：带我逐段学 LFS 第 1 章 · 共 8 个模块、31 个知识点 · **已完成 1 项**\n\n" +
		"### 模块 0「第 1 章导览与 LFS 构建方法」（4 项，已完成 1 项）\n\n| 知识点 | 状态 |\n|---|---|\n" +
		"| LFS 项目的目标与核心理念 | 已讲过；你跳过了检查题，暂放一边 |\n| 全书结构 | 下一项 |\n\n" +
		"接下来你可以选：继续讲下一项，或者回头把前两项补上。"
	engine, reports := lessonEngine(t, report)
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "看一下学习进度", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []lessonReport{{reply: report, asked: "", learner: "看一下学习进度"}}, *reports,
		"what the reply taught is the path's to read, and nothing is taken on trust")

	// The same reply to a learner who asked to go on is the lesson.
	engine, reports = lessonEngine(t, report)
	_, err = engine.Execute(context.Background(), "sess-1", "msg-2", "好，继续。", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []lessonReport{{reply: report, asked: "kp-overview", learner: "好，继续。"}}, *reports)
}

// A turn that moved the route on from the objective it opened on — the tutor
// deferred it at the learner's word — taught what came after, whatever it
// said: it is not the lesson this turn opened for, and its reply is read for
// what it explains. The turn the route's card starts asks for the lesson in
// the card's own words, which are read as the learner's.
func TestWhatFollowedSettingTheObjectiveAsideIsNoLesson(t *testing.T) {
	const snapshot = "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`
	engine := newTestEngine(t, tutorCalling("mastery_defer_objective", overviewLesson))
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_defer_objective")
	engine.SetMasteryTurn(&types.MasteryTurnOpening{Snapshot: snapshot, TeachOnly: "kp-overview"})
	reports := &[]lessonReport{}
	engine.SetMasteryLesson(func(_ context.Context, reply, asked, learner string) error {
		*reports = append(*reports, lessonReport{reply: reply, asked: asked, learner: learner})
		return nil
	})
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Equal(t, []lessonReport{{reply: overviewLesson, asked: "", learner: "继续"}}, *reports,
		"the objective was set aside before the tutor taught")

	started, startedReports := lessonEngine(t, overviewLesson)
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
	require.Equal(t, []lessonReport{{reply: overviewLesson, asked: "kp-overview", learner: "开始学习这条路线"}}, *startedReports,
		"the card's own words are the learner's go-on")
}

// A turn that laid the route out again is no lesson: its reply is the route's
// outline, which names every objective on it and explains none.
func TestARouteLaidOutAgainIsNoLesson(t *testing.T) {
	const snapshot = "[Current-turn mastery_status snapshot]\n" + `{"path_id":"path-1"}`
	engine := newTestEngine(t, tutorCalling("mastery_design_path", overviewLesson))
	engine.toolRegistry = agenttools.NewToolRegistry()
	registerMasteryTestTool(t, engine, "mastery_design_path")
	engine.SetMasteryTurn(&types.MasteryTurnOpening{Snapshot: snapshot, TeachOnly: "kp-overview"})
	reports := &[]lessonReport{}
	engine.SetMasteryLesson(func(_ context.Context, reply, asked, learner string) error {
		*reports = append(*reports, lessonReport{reply: reply, asked: asked, learner: learner})
		return nil
	})
	_, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续", nil, nil)
	require.NoError(t, err)
	require.Empty(t, *reports)
}

// A turn that taught is asked for the status it leaves the route on, though
// it ran no tool on the route: the lesson is recorded by the turn itself, and
// the turn that teaches a route's last objective is the one that finishes it.
// A turn that taught nothing is not asked.
func TestALessonIsAChangeToTheRoute(t *testing.T) {
	for _, tc := range []struct {
		name, reply, query string
		asked              bool
	}{
		{name: "a lesson", reply: overviewLesson, query: "继续", asked: true},
		{name: "a line back", reply: "好的。", query: "继续"},
		{name: "an answer to something else", reply: overviewLesson, query: "看一下学习进度", asked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine, _ := lessonEngine(t, tc.reply)
			var asked []bool
			engine.SetMasteryClosing(func(_ context.Context, openedWhole bool) (*types.AgentStep, error) {
				asked = append(asked, openedWhole)
				return nil, nil
			})
			_, err := engine.Execute(context.Background(), "sess-1", "msg-1", tc.query, nil, nil)
			require.NoError(t, err)
			if !tc.asked {
				require.Empty(t, asked, "a turn that taught nothing is not asked")
				return
			}
			require.Equal(t, []bool{false}, asked, "asked once, after the lesson was reported")
		})
	}
}
