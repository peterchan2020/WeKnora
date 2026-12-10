package mastery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A choice question asked in prose is read by how one is worded. The reply
// that was not: a model that designed a question in its reasoning, wrote the
// line that introduces it, and stopped — the learner read "pick the group in
// which all three match" over nothing.
func TestPosesQuestionInProse(t *testing.T) {
	asked := []string{
		"跳过没关系，那道题不要了。同一节换一个角度来确认。\n\n题干里的三个需求都要用到 Structure 一节的划分，请选一个三项都对应正确的一组。",
		"下面来检查一下：下列哪一项对某一部分职责的描述与书中一致？",
		"Part II 负责什么？A. 分区 B. 编译 C. 内核 D. 附录",
		"请选出正确的一项。",
		"Which of the following describes Part IV?",
		"Which statement about the toolchain is correct?",
		"Choose the right option to continue.",
		"Part III 提供什么？\n\nA. 交叉工具链\nB. 启动脚本\nC. 内核\nD. 附录",
		"Which is right?\n\n- A. One\n- B. Two\n- C. Three",
	}
	for _, reply := range asked {
		require.True(t, PosesQuestionInProse(reply), reply)
	}

	// A lesson, a request for the learner's own explanation, and a question
	// asked in conversation are not choice questions: the first is an answer,
	// the second is assessed through mastery_assess, the third is theirs.
	notAsked := []string{
		"",
		"Part I 讲的是安装须知和本书的元信息，第 1 章就属于这一部分。",
		"现在请你用自己的话讲一遍：作者是怎么从一个普通发行版用户走到创立 LFS 的？他在这段经历里反复强调的那个理念，具体指什么？",
		"这一节讲完了。接下来你想继续读 1.1 节，还是先回头看看序言？",
		"你想先讲哪一部分？请选一个：1.1、1.2 或者 1.4。",
		"Structure 一节说本书分五个部分。其中 Part II 负责准备工作，对应的是分区和下载软件包。",
		"LFS is divided into five parts. Part IV is the build itself: packages, boot scripts, the kernel.",
		"In your own words, why does the author insist you remain in control?",
		"A. 第一段 B. 第二段",
		"选项 A 对应的是 Part IV，而不是 Part III，所以它不对。",
	}
	for _, reply := range notAsked {
		require.False(t, PosesQuestionInProse(reply), reply)
	}
}

// A reasoning block the model left in its body is not a question, wherever
// the detector is handed the text unstripped by a caller.
func TestPosesQuestionInProseReadsLongReplies(t *testing.T) {
	lesson := strings.Repeat("这一段讲的是作者为什么要从源码构建自己的系统。", 40)
	require.False(t, PosesQuestionInProse(lesson))
	require.True(t, PosesQuestionInProse(lesson+"\n\n下列哪一项正确？"))
}
