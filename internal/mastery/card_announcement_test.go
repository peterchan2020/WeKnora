package mastery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The endings a tutor left its learners with in 40 dialogues on real math
// problems: the question was announced and no card followed. They are read
// by how strongly they stand on the card — saying it is there, or only
// offering a question — in both languages the tutor replied in.
func TestAnnouncesQuestionCardReadsTheAnnouncements(t *testing.T) {
	promised := []string{
		// English
		"Sorry about that — the card didn't come through on your end. Here it is:",
		"You're right, and that's on me — I said a fresh scenario was coming but the card never actually went out. " +
			"Sorry about that. Here it is now, same idea put to work in a new setting:",
		"Here's the next one:",
		"One reinforcement before the next check: the same pattern applies when the story asks you to combine " +
			"several lines into a *total*. Here's the next one:",
		"Sorry — the card got cut off again on my end. Sending it for real this time:",
		"Apologies for the repeated hiccup — let me make sure this one lands. Here is the question:",
		"Understood — let me put the question up right now.",
		"You're right, and I'm sorry — I did it again: I ended with the promise and never actually sent the card. " +
			"That's on me. Let me actually send it this time. (Your chain understanding is exactly right, by the " +
			"way: 10 → 40 → 70.)\n\nHere's the check problem for you:",
		"This time I'm sending the card for real. It should appear right below.",
		"Correct — $1.25 ÷ 250 = **$0.005**. Two in a row, and this time the card will actually follow. " +
			"One more to clear this objective:",
		"Sorry — that card slipped again on my end; it's the same glitch as before. Here's the actual question:",
		"No problem — the card didn't make it through last time. Here it is again:",
		"Sorry about that — let me send the card properly this time. The question is below.",
		"Sending the question card now.",
		"I'm sorry for the repeated misses — the card is sent by the system as a special answer card (that's what " +
			"lets it check your answer), and it should appear right below.",
		"Here is the question card:",
		"I hear you — let me resend it properly this time. The card should appear right below with the prices and choices on it.",
		"I wrote the lead-in but the question card didn't go out. Here it is now, for real this time:",
		"Let me put the card up now so we can check the \"fewer than\" direction:",
		"My apologies again — the card didn't go out on my end; the message ended before the question was posed. " +
			"You're right to flag it. Here's the practice round:",
		"You're right, and I apologize — the question still didn't get posed. That's on me; let me actually send it " +
			"now. Here is the hiker problem, on its own:",
		"Sorry about that — the question card didn't go through, so let me send it now. Same skill, fresh numbers:",
		"Sorry for the repeated hiccup — let me send the question card right now, and this time it should actually " +
			"land on your screen.",
		"My apologies for the trouble — sending the card now, for real this time.",
		"Sorry for the repeated misses — here is the question card, sent now.",
		"You're right — my apologies, the last message ended with the promise but the question card didn't go out. " +
			"Here it is now.",
		"Sorry about that — the card didn't attach to my last message. The question itself lives on the answer " +
			"card, so here it is now; it should appear right below this:",
		// 中文
		"这次我确认卡片会随这条回复一起发到你的作答卡片上。",
		"抱歉，上一轮卡片没送到——是我这边的问题。题目在这里，你直接答就行：",
		"抱歉，这次是我没把题目真正发出去——光写了引导语，卡片没跟上。现在补上，卡片应该和这条消息一起到：",
		"这次我确保把卡片发出去：它应该会以一张独立的答题卡片出现在我这条消息之后。",
		"这次我保证把卡片真正调出来，它应该会以答题卡片的形式出现在我这条消息后面。",
		"不过这一关的门槛需要你在答题卡上正式作答一次才能记录通过，我把题目补发给你：",
		"这次我把题目和选项直接放进答题卡，你马上就能看到并作答：",
		"题目来了，直接在卡片上作答：",
		"题目卡片这就发给你，请在卡上作答：",
		"这次我不再解释了——直接发卡片，我的回复到此为止，题目就在卡片上，请作答。",
		"卡片来了——这道题就在你屏幕上，直接作答即可：",
		"题目如下，请作答：",
		"这次一定发出去，题卡马上就到——",
		"题卡来了，就这一张：",
		"这次我把题卡直接发出来，不再只是预告：",
		"这次我把题卡直接发出来，不再只是预告。",
		"这次真的发出去了——请看卡片：",
		"题目卡片就在下面，请作答：",
		"题卡现在就到：",
		"卡片这次真的发给你了：",
		"卡片这就发：",
		"这一课上一轮已经讲过，现在直接进入检查——答题卡片这就发给你：",
		"没问题，不猜题是对的——这次的卡片我会发出去，你看到后直接在卡片上作答就行。",
		"新题来了——注意这次的措辞比 Kevin 题绕一点，特别是「总量」和「时间」的先后顺序被打乱了：",
		"好，这次题目真的来了（就在卡片上）：",
		"来，用这道三个人的题验证一下（卡片在下面，直接作答即可）：",
		"现在这张卡片真的来了，它会在我的回复之后作为一张可作答的卡片弹出来。",
		"现在请留意这张答题卡片：如果它这次到了，直接选一个选项提交；如果它还是没出现，就按你说的，" +
			"我们先把这一课放一放，往下一课走。",
	}
	for _, reply := range promised {
		require.Equal(t, CardPromised, AnnouncesQuestionCard(reply), reply)
	}
}

// The endings that offer a question: where the card is is not said, or it is
// said only by the sentence before.
func TestAnnouncesQuestionCardReadsTheOffers(t *testing.T) {
	offered := []string{
		"One more round to clear this goal — same structure, fresh numbers:",
		"The trap is stopping at \"a bicycle\" and never counting the people. Let's check that extraction skill:",
		"Exactly right — each line is its own little multiplication (unit price × that line's count), and you keep " +
			"the lines separate. You've got the procedure down; let's check it with a quick problem.",
		"If the problem had asked about a fourth month, you'd do exactly the same thing: 70 + 30 = 100.\n\n" +
			"Let's check it with a fresh problem:",
		"One more correct answer clears it. This time let's check the **other** direction — \"fewer than\", " +
			"which should flip the operation to subtraction:",
		"Let's combine both directions in one problem to make sure they don't blur together:",
		"One more scenario to seal it in.",
		"One more instance of the same skill:",
		"A check on this skill:",
		"One more to make sure the step sticks on a fresh set of numbers:",
		"- **D.** $16 — two of every named item. You can answer on the card (if it shows up) or just type the letter here.",
		"再来一题，这次题目换个说法，看看你能不能照样认出「每周到底允许几天」：",
		"来，实际算一次：",
		"所以再来一道巩固：",
		"抱歉——上一轮我光说了话，题卡没有发出去，是我的疏忽。现在就补上这道「as much as」的翻译题：",
		"现在真的发出去了——题目和四个选项都在卡片上，请点选与 360 对应的一项。",
		"这道题要完整走两遍流程（乘法算出总变化量，再加回初始量），现在重新发：",
		"规则我们刚讲过（同单位才能相减），直接在卡片上作答即可：",
		"你只需要留意回复后面出现的卡片并作答即可。",
	}
	for _, reply := range offered {
		require.NotEqual(t, NoCardAnnouncement, AnnouncesQuestionCard(reply), reply)
	}
	// An offer alone is not the card: it is sent back for, and left to stand
	// if it comes back.
	require.Equal(t, CardImplied, AnnouncesQuestionCard("One more scenario to seal it in."))
	require.Equal(t, CardImplied, AnnouncesQuestionCard("Let's combine both directions in one problem:"))
}

// A lesson is not an announcement. The cards and questions these mention
// are the material, an earlier card, or a point the tutor is making.
func TestAnnouncesQuestionCardReadsLessonsAsLessons(t *testing.T) {
	lessons := []string{
		"",
		"你刚才在卡片上答对了，这一步过了。",
		"上一轮卡片没送到，是我的问题。我们先把这一步讲清楚：先算总数，再减去已经知道的部分。",
		"题目里出现了两个 4，它们指的是两回事。",
		"这道题的关键就是**把每个条件都用在正确的位置上**。",
		"题目给了什么就用什么。记住：先找总量，再减部分。",
		"这道题马上就要做完了，别急。",
		"抱歉，上一轮卡片没送到——是我这边的问题。",
		"最后一步：把两部分加起来。",
		"最后一道题就是把它乘起来。",
		"现在请你用自己的话讲一遍：作者是怎么从一个普通发行版用户走到创立 LFS 的？他在这段经历里反复强调的那个理念，具体指什么？",
		"这一节讲完了。接下来你想继续读 1.1 节，还是先回头看看序言？",
		"你想先讲哪一部分？请选一个：1.1、1.2 或者 1.4。",
		"题目问的是**一年的**利润，所以「每月」算出来的数都要记得乘 12；另外利润 = 收入 − 他付的租金，两头都要算。",
		"这次我重新提交设计请求，如果这次卡片还是没出现，我会立刻把路线内容直接以文字形式写给你。",
		"Here is the problem with your approach.",
		"The card didn't go out with my last message.",
		"One more thing to keep in mind: always check your units.",
		"Keep that in mind for the next problem.",
		"In your own words, why does the author insist you remain in control?",
		"Let's look at your second line: 400 × 1.5 = 600.",
		"Here is the problem with that: you counted it twice.",
		"What about trying the next one yourself? Take your time.",
		strings.Repeat("这一段讲的是作者为什么要从源码构建自己的系统。", 20),
	}
	for _, reply := range lessons {
		require.Equal(t, NoCardAnnouncement, AnnouncesQuestionCard(reply), reply)
	}

	// A quoted passage is not the tutor's words, wherever it ends.
	quoted := "这一课讲的是怎么把天换算成小时。\n\n> 每周只有 4 天可以看。<ref id=\"chunk://7\"/>"
	require.Equal(t, NoCardAnnouncement, AnnouncesQuestionCard(quoted))
	require.Equal(t, CardPromised, AnnouncesQuestionCard(quoted+"\n\n题目卡片这就发给你："))
}

// A lesson with an announcement after it is an announcement.
func TestAnnouncesQuestionCardReadsLongReplies(t *testing.T) {
	lesson := strings.Repeat("这一段讲的是作者为什么要从源码构建自己的系统。", 30)
	require.Equal(t, NoCardAnnouncement, AnnouncesQuestionCard(lesson))
	require.Equal(t, CardPromised, AnnouncesQuestionCard(lesson+"题卡来了："))
	require.Equal(t, CardImplied, AnnouncesQuestionCard(lesson+"再来一道："))
}

// A route's card is announced the same way, with the route named.
func TestAnnouncesRouteCard(t *testing.T) {
	routes := []string{
		"我先看了你的尝试——思路方向是对的。现在我为你设计一条学习路线，卡片马上就到：",
		"我把你的目标交给引擎，基于你绑定的材料设计一条学习路线，很快会有一张路线卡片送到你面前，你确认后我们就开练。",
		"我已经根据这道题和你绑定的材料为你设计了一条精通之路，卡片就在你面前，请确认后我们就开始系统练习这类问题。",
		"I've designed a learning route for you based on the material bound to this conversation — it will appear " +
			"on a card now. Take a look, and confirm it when you're ready.",
		// What a real problem's turn ended on, after its first send-back: the route
		// promised over again, and no call that makes one.
		"That \"defined x but plugged in the wrong object's value\" move is exactly the most common trap — and it's " +
			"what we'll target. I'm designing a learning route for you based on the material you've bound, coming right up.",
		"Let me put together a learning path for this — one moment.",
		"我已经看清你错在哪一步了。我正在根据你绑定的材料设计一条学习路线，马上就好。",
		"我来根据这道题为你制定一条精通之路，请稍等。",
	}
	for _, reply := range routes {
		require.True(t, AnnouncesRouteCard(reply), reply)
		require.Equal(t, CardPromised, AnnouncesQuestionCard(reply), reply)
	}
	notRoutes := []string{
		"这次我把题卡直接发出来，不再只是预告：",
		"Here is the question:",
		"我先看了你的尝试，思路方向是对的，里面藏着一个单位错误。我们会在路线上把这类问题练扎实。",
		"如果这次卡片还是没出现，我会把路线内容直接以文字形式写给你。",
		// An offer is not a promise, and neither is a route put off.
		"I can design a learning route for you if you'd like — just say so.",
		"I'm not going to design a route for you before we've looked at this step.",
		"我先不急着设计路线，先把这一步看清楚。",
	}
	for _, reply := range notRoutes {
		require.False(t, AnnouncesRouteCard(reply), reply)
	}
}

// What is cut is the announcement and nothing before it. Only what says the
// card is there is cut: an offer ("let's check it:") is left to stand.
func TestWithoutCardAnnouncement(t *testing.T) {
	const apology = "My fault again — I said the next one was coming but didn't put it on a card."
	cases := []struct{ reply, kept string }{
		{"Here it is:", ""},
		{apology + " This time it's actually there, right below. Same skill, new numbers:", apology},
		{"The 400 is the count of photos already on the drive. Here it is:",
			"The 400 is the count of photos already on the drive."},
		{"抱歉，这次是我没把题目真正发出去——光写了引导语，卡片没跟上。现在补上，卡片应该和这条消息一起到：",
			"抱歉，这次是我没把题目真正发出去——光写了引导语，卡片没跟上。"},
		{"这次我会真正把卡片调出来——之前几次是我这边只写了引导语。现在请留意这张答题卡片。", ""},
		{"这一步你已经很稳了。题目卡片这就发给你：", "这一步你已经很稳了。"},
		{"你刚才在卡片上答对了，这一步过了。", "你刚才在卡片上答对了，这一步过了。"},
		{"The 400 is the count of photos already on the drive. Let's check it:",
			"The 400 is the count of photos already on the drive. Let's check it:"},
		// The lesson before a route promised is the tutor's, and the promise is not.
		{"The correct chain is banana 43, grape 48. I'm designing a learning route for you, coming right up.",
			"The correct chain is banana 43, grape 48."},
		{"我来为你设计一条学习路线，马上就好。", ""},
	}
	for _, test := range cases {
		require.Equal(t, test.kept, WithoutCardAnnouncement(test.reply), test.reply)
	}
	require.Equal(t, "题目卡片这次没有随这条消息发出。回复「继续」，我会再发一次。", CardUnavailableNotice("zh-CN"))
	require.Equal(t, cardUnavailableEN, CardUnavailableNotice("en-US"))
	require.Equal(t, "学习路线这次没有随这条消息发出。回复「继续」，我会重新设计。", RouteUnavailableNotice("zh-CN"))
	require.Equal(t, routeUnavailableEN,
		RouteUnavailableNotice(WrittenIn("I'm designing a learning route for you, coming right up.")))
}
