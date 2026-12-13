package mastery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The language a text reads as is read off its script, not off the words of
// another language it quotes or names.
func TestWrittenIn(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"I want to master solving problems like this one.", "en"},
		{"penny 是 1 分（$0.01），dime 是 10 分（$0.10），两个数值都记得很准。", "zh"},
		{"这一步你已经很稳了：$1.5 \\times 400 = 600$ KB，和求总容量是同一个乘法。", "zh"},
		{"The 400 is the *count of photos already on the drive* — multiply it by $1.5$ KB.", "en"},
		// Quoted material and references are not the writer's words.
		{"The rule is simple.\n\n> 每周只有 4 天可以看，每天看 45 分钟。<ref id=\"chunk://7\"/> So it is 4 days.", "en"},
		{"这一课讲的是怎么换算。\n\n> Each week has 4 reading days.<ref id=\"chunk://7\"/>\n\n所以是 4 天。", "zh"},
		{"Run `pip install numpy` first, then check the output.", "en"},
		{"B", ""},
		{"继续", ""},
		{"", ""},
	}
	for _, test := range cases {
		require.Equal(t, test.want, WrittenIn(test.text), test.text)
	}
}

// A reply is in the learner's language when it is written in it, though it
// quote and name in the other; too little writing to tell is in any.
func TestInLanguage(t *testing.T) {
	chinese := "这一步的关键是把两个数量换成同一种单位再相减：题目里的 10 美分要换成 0.1 美元，" +
		"乘上 80 张以后得到 8 美元，而不是 800 美元。"
	english := "The step that slipped is the units: ten cents is $0.10, not $10, so eighty of them " +
		"are $8 and not $800."
	require.True(t, InLanguage(chinese, "zh"))
	require.False(t, InLanguage(chinese, "en"))
	require.True(t, InLanguage(english, "en"))
	require.False(t, InLanguage(english, "zh"))
	require.True(t, InLanguage(english+"\n\n> 十美分是 0.1 美元。<ref id=\"chunk://3\"/>", "en"),
		"a quoted passage is not the reply's language")
	require.True(t, InLanguage("好的。penny 是 1 分。", "en"), "too little writing to tell")
	require.True(t, InLanguage("", "zh"))

	// A Chinese reply that names its terms in English is still Chinese.
	mixed := "题目里的 penny 和 dime 是两种硬币：penny 是 1 分，dime 是 10 分，所以合起来是 11 分。" +
		"做这类题先把每一种硬币的面值写出来，再分别乘上数量，最后把两部分加在一起。"
	require.True(t, InLanguage(mixed, "zh"))
}

// A route is designed in the learner's language when their goal is written in
// the other one than the interface's.
func TestRouteLanguage(t *testing.T) {
	english := "A penny is 1 cent and a dime is 10 cents. I want to master solving problems like this one."
	chinese := "一美分硬币和十美分硬币合起来是多少钱，我想掌握这类题目的解法。"
	require.Equal(t, "en-US", RouteLanguage(english, "zh-CN"))
	require.Equal(t, "en-US", RouteLanguage(english, "en-US"))
	require.Equal(t, "zh-CN", RouteLanguage(chinese, "en-US"))
	require.Equal(t, "zh-CN", RouteLanguage(chinese, "zh-CN"))
	require.Equal(t, "zh-CN", RouteLanguage("继续", "zh-CN"), "too little writing to tell")
}

func TestLanguageMessages(t *testing.T) {
	require.Contains(t, QuizLanguageRefusal("zh", "en"),
		"it is written in Chinese, and the learner writes in English")
	require.Contains(t, QuizLanguageRefusal("zh", "en"), "call mastery_quiz again")
	notice := ReplyLanguageNotice("zh", "en")
	require.True(t, strings.HasPrefix(notice, "<runtime_event>\n"))
	require.Contains(t, notice, `"type":"reply_language"`)
	require.Contains(t, notice, "Your reply is written in Chinese, and the learner writes in English")
}
