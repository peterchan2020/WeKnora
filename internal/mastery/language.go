package mastery

// The language a piece of writing reads as, by its script. The tutor replies
// in one of the two the prompt pack is written in, and what it writes mixes
// them with the other's terms; a learner who writes in one is answered in
// that one (see the tutor's engine), and a line the engine itself adds to an
// answer is written in the answer's.

import (
	"regexp"
	"strings"
	"unicode"
)

// What is not the writer's own words in a reply: quoted passages, the
// references on them, formulas, code, and tags.
var (
	notWritten = []*regexp.Regexp{
		regexp.MustCompile(`(?s)\$\$.*?\$\$`),
		regexp.MustCompile(`\$[^$\n]*\$`),
		regexp.MustCompile("(?s)```.*?```"),
		regexp.MustCompile("`[^`\n]*`"),
		regexp.MustCompile(`<[^<>\n]{1,200}>`),
		regexp.MustCompile(`(?m)^[ \t]*>.*$`),
		regexp.MustCompile(`https?://\S+`),
	}
)

// scriptFloor is how many letters it takes to say which language a text is
// in.
const scriptFloor = 12

// writing is the text's own words: what the learner or the tutor wrote, in
// the script they wrote it in.
func writing(text string) string {
	for _, gone := range notWritten {
		text = gone.ReplaceAllString(text, " ")
	}
	return text
}

// scriptLetters counts the Han characters and the Latin letters of text.
func scriptLetters(text string) (han, latin int) {
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Han):
			han++
		case unicode.In(r, unicode.Latin):
			latin++
		}
	}
	return han, latin
}

// WrittenIn is the language text reads as — "zh" or "en" — and "" when it
// holds too little writing to say. One character of Chinese says about as
// much as a short word of English, so Han counts for two: a Chinese sentence
// that names its terms in English is still Chinese.
func WrittenIn(text string) string {
	han, latin := scriptLetters(writing(text))
	if han+latin < scriptFloor {
		return ""
	}
	if han > 0 && han*2 >= latin {
		return "zh"
	}
	return "en"
}

// RouteLanguage is the language a route is designed in: the interface's,
// unless the learner's goal is written in the other of the two. A route's
// card is the learner's to read and confirm.
func RouteLanguage(goal, ui string) string {
	written, chineseUI := WrittenIn(goal), strings.HasPrefix(strings.ToLower(ui), "zh")
	switch {
	case written == "zh" && !chineseUI:
		return "zh-CN"
	case written == "en" && chineseUI:
		return "en-US"
	}
	return ui
}

// LanguageName is what a language is called in a message to the model.
func LanguageName(language string) string {
	if language == "zh" {
		return "Chinese"
	}
	if language == "en" {
		return "English"
	}
	return "the learner's language"
}

// SetLearnerLanguageFrom records on the path the language its learner writes
// in, read off text. A text with too little writing to tell leaves what was
// recorded before.
func (p *LearningProgress) SetLearnerLanguageFrom(text string) {
	if written := WrittenIn(text); written != "" {
		p.LearnerLanguage = written
	}
}

// QuizLanguageRefusal is the result of a mastery_quiz call the engine puts
// back because its question is written in the other language: written is the
// language the question reads as and learner the one the learner writes in.
func QuizLanguageRefusal(written, learner string) string {
	return "The question was NOT posed: it is written in " + LanguageName(written) +
		", and the learner writes in " + LanguageName(learner) + ". Write the stem and the options in " +
		LanguageName(learner) + " — a course on a language keeps the words and sentences of the language " +
		"being learned as they are — and call mastery_quiz again with the same knowledge_point_id " +
		"and expected_answer."
}

// The line a turn ends on when it put its card in front of the learner and
// what it wrote beside the card is in another language than the learner's:
// the card, said in their own language.
const (
	routePresentedEN    = "I've put a learning route on your card for this. Look it over, and confirm it to start."
	routePresentedZH    = "我为你准备了一条学习路线，已经放在卡片上了。看过之后，确认即可开始。"
	questionPresentedEN = "Your question is on the card below. Answer it there."
	questionPresentedZH = "题目在下面的卡片上，请在卡片上作答。"
)

// RoutePresentedLine is the line for a route's card, in the learner's language.
func RoutePresentedLine(language string) string {
	return pickText(routePresentedZH, routePresentedEN, language)
}

// QuestionPresentedLine is the line for a posed question's card, in the learner's language.
func QuestionPresentedLine(language string) string {
	return pickText(questionPresentedZH, questionPresentedEN, language)
}

// ReplyLanguageNotice is what a round is sent back with when its reply is
// written in the other language than the learner's.
func ReplyLanguageNotice(written, learner string) string {
	return "<runtime_event>\n" +
		"{\"source\":\"runtime\",\"type\":\"reply_language\",\"message\":\"Your reply is written in " +
		LanguageName(written) + ", and the learner writes in " + LanguageName(learner) + ". Rewrite the " +
		"whole reply in " + LanguageName(learner) + " — the explanation, any question and its feedback, " +
		"and whatever else you say to the learner; formulas, code and the words of a language being " +
		"learned stay as they are — and end the turn with it. The language of the interface, of the " +
		"route's card and of the material does not change this.\"}\n</runtime_event>"
}

// InLanguage reports whether text reads as language, "zh" or "en": a reply
// in it may quote and name in the other. Text with too little writing to
// tell is in any language.
func InLanguage(text, language string) bool {
	written := writing(text)
	if strings.TrimSpace(written) == "" {
		return true
	}
	han, latin := scriptLetters(written)
	if han+latin < scriptFloor {
		return true
	}
	if language == "zh" {
		return han > 0 && han*2 >= latin
	}
	return han == 0 || latin > han*4
}
