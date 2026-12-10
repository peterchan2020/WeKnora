package mastery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// What a learner wrote is read for how they want to be taught: nobody is
// asked, and the diagnostic default opened every route on a question.
func TestStrategyForGoal(t *testing.T) {
	cases := []struct{ goal, strategy string }{
		{"帮我翻译并带我逐段学习 LFS 这本书的内容", StrategyTeachFirst},
		{"我想学会光合作用", StrategyTeachFirst},
		{"Teach me how a TCP handshake works", StrategyTeachFirst},
		{"考考我光合作用", StrategyProbeFirst},
		{"帮我复习一下线性代数", StrategyProbeFirst},
		{"Quiz me on French verbs", StrategyProbeFirst},
		// Both, and the teaching wins: they said not to quiz them.
		{"别考我，先给我讲讲量子力学", StrategyTeachFirst},
		// A subject with "test" in its name is not a request to be tested.
		{"我想学会单元测试怎么写", StrategyTeachFirst},
		{"Learn how to write unit tests", StrategyTeachFirst},
	}
	for _, c := range cases {
		require.Equal(t, c.strategy, StrategyForGoal(c.goal), c.goal)
	}
	require.Equal(t, StrategyTeachFirst, StrategyForGoal("  "), "nothing said teaches first")
}

func TestSetTeachingStrategyFrom(t *testing.T) {
	progress := NewLearningProgress("b1", 0)
	progress.SetTeachingStrategyFrom("带我逐章读这本书")
	require.True(t, TeachesFirst(progress))
	progress.SetTeachingStrategyFrom("考考我")
	require.False(t, TeachesFirst(progress))

	// Untouched objectives are taught first where the strategy says so, and
	// only there.
	kp := testKp("kp1", KnowledgeMemory)
	progress = policyProgress(kp)
	progress.SetTeachingStrategyFrom("教我线性代数")
	require.Equal(t, "teach", NextObjective(progress, 0, "").Action)
	progress.SetTeachingStrategyFrom("考考我")
	require.Equal(t, "probe", NextObjective(progress, 0, "").Action)
}

// A question waits for the tutor to teach an objective the learner has not
// been taught on a teach-first route, and one they have just missed on any
// route. The reported turn was the second kind: a route that probed first, an
// objective missed twice, and a third question over nothing anyone explained.
func TestTeachBeforeQuestion(t *testing.T) {
	mem, idea := testKp("kp-mem", KnowledgeMemory), testKp("kp-con", KnowledgeConcept)

	probing := policyProgress(mem, idea)
	require.Empty(t, TeachBeforeQuestion(probing), "a probing route poses on an untouched objective")

	taught := policyProgress(mem, idea)
	taught.SetTeachingStrategyFrom("带我学线性代数")
	require.Equal(t, map[string]string{"kp-mem": TeachUntouched, "kp-con": TeachUntouched},
		TeachBeforeQuestion(taught))

	missed := policyProgress(mem, idea)
	missed.QuizAttempts = []*QuizAttempt{
		NewQuizAttempt("q1", "kp-mem", "m1", false, 1),
		NewQuizAttempt("q2", "kp-mem", "m1", false, 2),
	}
	require.Equal(t, map[string]string{"kp-mem": TeachMissed}, TeachBeforeQuestion(missed))

	// Answered right since: the next question needs no teaching in front of it.
	right := policyProgress(mem, idea)
	right.QuizAttempts = []*QuizAttempt{
		NewQuizAttempt("q1", "kp-mem", "m1", false, 1),
		NewQuizAttempt("q2", "kp-mem", "m1", true, 2),
	}
	require.Empty(t, TeachBeforeQuestion(right))

	// A voided attempt is no attempt: the question that was not the learner's
	// fault does not count against them.
	voided := policyProgress(mem, idea)
	voided.QuizAttempts = []*QuizAttempt{
		NewQuizAttempt("q1", "kp-mem", "m1", true, 1),
		NewQuizAttempt("q2", "kp-mem", "m1", false, 2),
	}
	voided.QuizAttempts[1].Voided = true
	require.Empty(t, TeachBeforeQuestion(voided))

	// A card answered right opens nothing on a concept: its explanation did
	// not pass, and that is the gap to teach.
	unexplained := policyProgress(mem, idea)
	unexplained.QualitativeMastery["kp-con"] = false
	unexplained.QuizAttempts = []*QuizAttempt{NewQuizAttempt("q1", "kp-con", "m1", true, 1)}
	require.Equal(t, map[string]string{"kp-con": TeachUnexplained}, TeachBeforeQuestion(unexplained))

	// A mastered objective is reviewed as it is.
	probing.MasteryLevels["kp-mem"] = 0.95
	probing.QuizAttempts = []*QuizAttempt{NewQuizAttempt("q1", "kp-mem", "m1", false, 1)}
	require.Empty(t, TeachBeforeQuestion(probing))
}

// What counts as teaching: enough to explain something, in any script.
func TestTeaches(t *testing.T) {
	require.False(t, Teaches(""))
	require.False(t, Teaches("好，来看下一题："))
	require.False(t, Teaches("That's not quite right. Let's try another one:"))
	require.True(t, Teaches(strings.Repeat("源码包", 20)))
	require.True(t, Teaches("The chroot command runs a shell whose root directory is set to the "+
		"$LFS partition, so every path inside it is read relative to that tree rather than to the "+
		"host. That is why the book enters it before building anything: the tools you build must "+
		"look at the new system and nowhere else."))
	require.InDelta(t, 1, TeachingUnits("源"), 0, "an ideograph is a unit")
	require.InDelta(t, 0.25, TeachingUnits("a"), 0, "a letter is a quarter of one")
	require.Zero(t, TeachingUnits(" \n\t，。**```\\"), "marks count for nothing")
}
