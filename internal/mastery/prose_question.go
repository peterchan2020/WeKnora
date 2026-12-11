package mastery

// A question the tutor wrote in the body of its reply, where no card can
// show it.
//
// This is the repository's own. The tutor's prompt says a question is posed
// through mastery_quiz or not at all, and the engine already sends back a
// round that selected mastery_quiz, got no card, and stopped to answer in
// prose. What that does not catch is a round that never selected the tool: a
// model that had designed a question in its reasoning, wrote the line that
// introduces it, and stopped — with no tool call at all. The learner read
// "pick the group in which all three match" over nothing: no stem, no
// options, no card. The reply is the only evidence of that, so it is read:
// a choice question asked in prose is recognised by how one is worded.

import "regexp"

// proseQuestionZH is a choice question asked in Chinese: a stem that asks
// which of a set is right, or an instruction to pick the one that is.
var proseQuestionZH = regexp.MustCompile(
	`下列哪|哪一?[项个组条步][^。！？\n]{0,25}(?:正确|一致|对应|属于|符合|不对|错误|不是)|` +
		`请(?:你)?(?:选|选出|选择|回答|判断)[^。！？\n]{0,30}(?:正确|对应|符合|一致|属于|答案)`)

// proseQuestionEN is the same in English.
var proseQuestionEN = regexp.MustCompile(`(?i)\bwhich of the following\b|` +
	`\bwhich (?:option|statement|choice|answer|pair|group)\b[^.\n]{0,40}\b(?:correct|right|true|matches)\b|` +
	`\b(?:choose|select|pick)\b[^.\n]{0,40}\b(?:correct|right|best)\b`)

// optionRow is one line of an option list written in prose: A. / A) / A、 /
// (A) / （A）, each followed by something.
var optionRow = regexp.MustCompile(`(?m)^[ \t>]*(?:[-*][ \t]+)?(?:[A-D][.)、:：]|[（(][A-D][）)])[ \t]*\S`)

// optionRun is an option list written along one line: A. … B. … C. …, each
// label set off from a word by punctuation and followed by something.
var optionRun = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])A[.)、:：][ \t]*\S[^\n]{0,80}?` +
	`[^\p{L}\p{N}]B[.)、:：][ \t]*\S[^\n]{0,80}?[^\p{L}\p{N}]C[.)、:：][ \t]*\S`)

// optionRows is how many lettered lines make an option list: two could be a
// numbered pair of anything, three are a question's choices.
const optionRows = 3

// PosesQuestionInProse reports whether a reply asks a choice question in its
// own text. It reads what such a question is worded by — a stem ("which of
// the following…", "下列哪一项…"), an instruction to pick the right one, or
// a lettered list of options — so a lesson that merely mentions a choice, or
// asks the learner in conversation which part to read next, is not mistaken
// for one. An explanation the tutor asks the learner to give in their own
// words is not read here: that is a legitimate question in prose, answered
// in the next message and assessed through mastery_assess.
func PosesQuestionInProse(text string) bool {
	if PyStrip(text) == "" {
		return false
	}
	if proseQuestionZH.MatchString(text) || proseQuestionEN.MatchString(text) {
		return true
	}
	return len(optionRow.FindAllStringIndex(text, -1)) >= optionRows || optionRun.MatchString(text)
}
