package mastery

// A reply that tells the learner a question is on its card, and posts none.
//
// The tutor's prompt has the rule: a question is posed through mastery_quiz
// in the same round as the words that introduce it, and a reply that ends on
// "here is the question" must be that call. Models break it by the hundred:
// the question is designed in the reasoning, the line that introduces it is
// written, and the reply stops — no tool call at all — and the learner reads
// "Here it is:" over nothing, then an apology over nothing, turn after turn.
// The reply is the only evidence of that, so its ending is read: a question
// is announced by how one is introduced.

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// CardAnnouncement is how a reply's ending stands on a question card.
type CardAnnouncement int

const (
	// NoCardAnnouncement is a reply that ends on something else.
	NoCardAnnouncement CardAnnouncement = iota
	// CardImplied is an ending that offers a question without saying where
	// it is: "one more to clear this objective:", "let's check it:", "再来一道：".
	CardImplied
	// CardPromised is an ending that says a question card is there or on its
	// way: "here is the question:", "the card should appear right below",
	// "题目卡片这就发给你：".
	CardPromised
)

// sentence is one of the reply's, and where it lies in the reply.
type sentence struct {
	text       string
	start, end int
}

// refTag is the source reference a quoted passage carries at its end.
var refTag = regexp.MustCompile(`<ref\s+id="[^"]*"\s*/>`)

// sentenceEnd is where a sentence ends: a CJK stop, or a Latin one set off
// from what follows, so "1.5" and "e.g." do not end a sentence.
var sentenceEnd = regexp.MustCompile(`[。！？；]+["”’')）\]]*|[.!?;]+["”’')）\]]*(?:\s+|$)`)

// How the ending is read: the last few sentences, a card read with the
// clause it stands in, a passage written out after a colon as the reply's
// content, and "here is…" as a card when it says little else.
const (
	tailSentences  = 3
	clauseRunes    = 16
	hereTailRunes  = 28
	hereShortRunes = 32
)

// introduced is a colon with a passage after it.
var introduced = regexp.MustCompile(`[:：][^\S\n]*\S[^\n]{11,}$`)

// sentenceStop is what ends a sentence, taken off before sentences are read
// together.
const sentenceStop = " \t\n。！？；.!?;\"”’')）"

// The introductions, in the two languages the tutor replies in. Each is read
// against the reply's ending, lowercased. A card with a negation in its
// clause — "the card didn't go out", "没把题目发出去" — is history, not a
// promise.

// cardSaidZH is a question's card, and what has become of it: "题卡马上就到",
// "卡片在下面". A card is nowhere but where the learner answers it, so any
// verb of arrival is read.
var cardSaidZH = regexp.MustCompile(`(?:这张|这个|这条|那张)?(?:题卡|卡片|答题卡[片]?|练习卡)[^。！？\n]{0,18}` +
	`(?:来了|到了?|就到|会到|快到|马上|这就|出现|弹出|发出|发给|送到|送上|跟上|就在|在下面|在下方)`)

// questionSaidZH is a question on its way. A question is also what the
// learner wrote and the material holds, so it is read by arrival alone, in
// words that can only mean it is being handed over.
var questionSaidZH = regexp.MustCompile(`(?:这道|这条|一张)?(?:题目|检查题|练习题|测试题|测验|新题|这?[道张][^，。！？\n]{0,8}题)` +
	`[^。！？\n]{0,18}(?:来了|就到|会到|快到|马上就?到|马上来|这就来|如下|在这里|在这边|发给|送到|放上|放进|就在|在下面|在下方|` +
	`(?:会|将|应该会?|即将|马上)[^。！？\n]{0,8}(?:出现|弹出|到|来|显示))`)

// cardComesZH is the bare word: "题来了", "题到了".
var cardComesZH = regexp.MustCompile(`题(?:来了|到了|马上就?到|这就来)`)

// cardAssuredZH is the tutor assuring the learner the card will arrive:
// "这次保证送到".
var cardAssuredZH = regexp.MustCompile(`(?:保证|一定|确保)[^。！？\n]{0,6}(?:送到|发出|发出去|发到|跟上|贴上|弹出)`)

// cardPutZH is the tutor putting the question out: "把题目补发给你：".
var cardPutZH = regexp.MustCompile(`(?:把|将)[^。！？\n]{0,18}(?:路线|[题卡它])[^。！？\n]{0,18}` +
	`(?:发给|发出|送出|送上|补发|放上|放到|放进|挂上|调出来|拿出来|重新发|正式发|提交)`)

// cardHandedZH hands a question over without a card word: "补发题目：".
var cardHandedZH = regexp.MustCompile(`(?:补上|补发|发题|发卡|出题|发出题|发出来|发出去|挂上去|重新发)[^。！？\n]{0,30}[:：]\s*$`)

// cardBelowZH points at what is under the reply.
var cardBelowZH = regexp.MustCompile(`(?:请看|看|见)(?:下面|下方)[^。！？\n]{0,4}(?:的)?(?:题目|题|卡片|题卡|问题)\s*[:：]?$` +
	`|(?:请|记得|记得去)?(?:看|查看|留意|查收)(?:一下)?(?:下面|下方)?(?:这张|这道)?(?:卡片|题卡|答题卡[片]?)[^。！？\n]{0,6}[:：]?\s*$`)

// cardHereEN names what is on the card; cardItselfEN names nothing and
// stops: "Here it is:", "Here they are, straight onto a fresh card:".
var cardHereEN = regexp.MustCompile(`\bhere(?:'s| is) (?:the |a |your |one |this |that |another )?` +
	`(question|problem|card|check|next one|quiz|practice|hiker problem|promised one|actual question|real question|` +
	`fresh (?:problem|one|instance|scenario|set of numbers)|new (?:problem|one|scenario|numbers|check))\b`)
var cardItselfEN = regexp.MustCompile(`\bhere (?:it is|are|they are|comes)\b[^.!?\n]{0,60}$`)

// cardSentEN is the tutor sending the card — named, or as the thing just
// spoken of ("sending it for real this time:") — cardPutEN putting it up,
// and cardAppearsEN the card that is to arrive.
var cardSentEN = regexp.MustCompile(`\b(?:send(?:ing)?|sent|post(?:ing)?|posted|attach(?:ing)?|resend(?:ing)?|re-send)\b` +
	`[^.;!?\n]{0,40}\b(?:card|question|quiz)\b`)
var cardSentItEN = regexp.MustCompile(`\b(?:send(?:ing)?|sent|resend(?:ing)?|posting|posted)\b[^.;!?\n]{0,12}\b(?:it|this|one|them)\b[^.;!?\n]{0,40}$`)
var cardPutEN = regexp.MustCompile(`\bput (?:it|the question|the card|this|them|one) (?:up|on the card|on a card|onto the card|in the card)\b`)
var cardAppearsEN = regexp.MustCompile(`\b(?:the |this |that |your |a )?(?:question |answer )?card\b[^.;!?\n]{0,40}` +
	`(?:should|will|would|is going to|is about to|is set to)\b[^.;!?\n]{0,40}\b(?:appear|show|pop|land|follow|come|arrive|display|go out|reach)\b`)
var cardItAppearsEN = regexp.MustCompile(`\bit (?:should|will) (?:appear|show up|pop up|land|follow|come up|be there|be right|be on|arrive|go out)\b`)

// cardBelowEN is the question, or the thing just mentioned, that is under
// the reply.
var cardBelowEN = regexp.MustCompile(`\b(?:it|this|that|the question|the problem|the card|one)(?: is|'s| are)?[^.;\n]{0,30}\bright below\b[^.!?\n]{0,30}$` +
	`|\b(?:question|problem|card|quiz)[^.;!?\n]{0,20}\b(?:on |in |right )?(?:the card |a card |an answer card )?(?:below|underneath)\b[^.;!?\n]{0,20}$`)

// cardAnsweredZH and cardAnsweredEN tell the learner to answer on the card.
var cardAnsweredZH = regexp.MustCompile(`(?:在|到)[^。！？\n]{0,4}(?:卡片|答题卡[片]?|题卡|这张卡|卡上)` +
	`[^。！？\n]{0,8}(?:作答|点选|提交|选择|填写|选出|点出)|(?:卡片|题卡|答题卡[片]?)[^。！？\n]{0,8}(?:作答|点选)`)
var cardAnsweredEN = regexp.MustCompile(`\b(?:answer|pick|choose|select|submit|reply|type)\b[^.;!?\n]{0,30}` +
	`(?:on|in|via|using|right on) (?:the |that |this |your |its |my )?(?:card|answer card|question card)\b`)

// cardImpliedZH offers another question; cardAnotherZH offers one with what
// it will be about; cardCheckZH and cardTryZH a check to run.
var cardImpliedZH = regexp.MustCompile(`^[^。！？\n]{0,12}?(?:再来|再考|再练|再试|继续|最后|换[一种]?[个种道][^。！？\n]{0,10}?)` +
	`[^。！？\n]{0,24}?(?:一?[道张条个][^。！？\n]{0,10}?[题卡]|一题|一[道张条个])[^。！？\n]{0,40}[:：]\s*$`)
var cardAnotherZH = regexp.MustCompile(`(?:再来|再考|再练|再试|继续)[^。！？\n]{0,24}?一[道张条个题][^。！？\n]{0,40}$`)
var cardCheckZH = regexp.MustCompile(`(?:来|现在|那么|接下来|我们)[^。！？\n]{0,12}` +
	`(?:检验|检查|验证|考一考|测一测|试一试|试试|算一次|算一道|做一次|做一道)[^。！？\n]{0,30}[:：]\s*$`)
var cardTryZH = regexp.MustCompile(`(?:我们|你|请|试着)[^。！？\n]{0,6}(?:做|试|练|挑战|完成|做做看)[^。！？\n]{0,6}` +
	`(?:一道|一个|这道|一道新)[^。！？\n]{0,6}(?:题|练习|检查)\s*[:：]?\s*$`)
var cardFreshZH = regexp.MustCompile(`做一[道张][^。！？\n]{0,10}?[题卡][^。！？\n]{0,16}$` +
	`|再换[^。！？\n]{0,10}(?:角度|说法|数字|场景|情境|一批|一个|一种)[^。！？\n]{0,14}(?:确认|检验|检查|考|练|试|算|做)`)
var cardWhenZH = regexp.MustCompile(`时候|之时|时[，,。]`)

// cardImpliedEN offers another question at the start of its sentence, and
// cardCheckEN a check to run; cardNotOfferedEN is the "one more" that is a
// point being made.
var cardImpliedEN = regexp.MustCompile(`^(?:ok(?:ay)?[,.!?]? |alright[,.!?]? |so |and |then |now |great[,.!?]? |good[,.!?]? |` +
	`exactly[,.!?]? |nice[,.!?]? |perfect[,.!?]? |correct[,.!?]? )*` +
	`(one more|another one|another|one last|one final|one quick check|a quick check|a check|a final check|the next one|` +
	`the practice (?:problem|question)|same structure|same skill)\b[^.;!?\n]{0,60}$`)
var cardCheckEN = regexp.MustCompile(`\blet(?:'s| us) (?:check|test|try|verify|practi[sz]e|run|do|answer|take)\b[^.;!?\n]{0,60}$`)
var cardNotOfferedEN = regexp.MustCompile(`\b(?:one more|another|one last|one final) (?:thing|point|note|tip|idea|rule|time|reminder|example|way|reason|part|aspect|case|step)\b`)

// hereCardWord is what a "here is…" ending says when it is about a card and
// does not end on the colon alone.
var hereCardWord = regexp.MustCompile(`\b(?:card|below|numbers|fresh|new|quiz|practice|check)\b`)

// A route's card is announced by the route being named beside the same
// introductions, and by its own: a route put in front of the learner.
var routeSaid = regexp.MustCompile(`路线|精通之路|学习路径|\broute\b|\blearning path\b`)
var routeHandedZH = regexp.MustCompile(`(?:路线|精通之路)[^。！？\n]{0,14}(?:发给|发出|发一次|发到|送到|放到|出现|弹出|提交)|` +
	`弹出[^。！？\n]{0,6}路线卡片|(?:生成|重新生成|设计出|设计好|建好)[^。！？\n]{0,10}(?:路线|精通之路)`)
var routeHandedEN = regexp.MustCompile(`\bit (?:will|should|is going to|'ll) (?:come|appear|show up|arrive|land)[^.;!?\n]{0,30}\bcard\b`)

// routeDesignedEN and routeDesignedZH are the tutor at work on a route the
// learner has nothing of yet: "I'm designing a learning route for you, coming
// right up", "正在为你设计学习路线，马上就好". What came back from the first
// send-back on a real problem: the route still promised, in other words. A
// route put off — "先不急着设计路线", "I'm not going to design a route" — is
// not one.
var routeDesignedEN = regexp.MustCompile(`\b(?:i'?m|i am|i'?ll|i will|i'?ve|i have|let me|we'?ll|we are|we'?ve)\b` +
	`[^.;!?\n]{0,30}\b(?:design(?:ing|ed)?|build(?:ing)?|creat(?:ing|e)|put(?:ting)? together|prepar(?:ing|e)|` +
	`map(?:ping)? out|set(?:ting)? up|draft(?:ing)?|generat(?:ing|e))\b[^.;!?\n]{0,50}\b(?:route|learning path)\b[^.;!?\n]{0,80}$`)
var routeDesignedZH = regexp.MustCompile(`(?:我|我们|让我|这就|现在|正在|接下来|先)[^。！？\n不没未别]{0,10}` +
	`(?:设计|生成|创建|制定|规划|搭建|准备|绘制)[^。！？\n]{0,14}(?:路线|精通之路|学习路径)[^。！？\n]{0,40}$`)

// A negation in a card's clause says the card did not come; saidAlready
// marks words about a card from an earlier turn.
var (
	negatedZH     = regexp.MustCompile(`没|未|无法|不能|不会|并非|不是|不在|并不|没办法`)
	negatedEN     = regexp.MustCompile(`\b(?:not|no|never|cannot)\b|n't\b`)
	saidAlreadyZH = regexp.MustCompile(`上次|上一?轮|刚才|之前|已经`)
	saidAlreadyEN = regexp.MustCompile(`\b(?:earlier|last time|previously|before|already|last turn)\b`)
)

// clauseStop is what ends the clause a card is named in.
var clauseStop = "，,；;。！？：:"

// ownWords is the reply with what is not the tutor's own words blanked —
// quoted passages, and the references on them — at the same length, so what
// is found in it lies where it lies in the reply.
func ownWords(text string) string {
	lines := strings.Split(PyStrip(text), "\n")
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), ">") {
			lines[index] = strings.Repeat(" ", len(line))
		}
	}
	return refTag.ReplaceAllStringFunc(strings.Join(lines, "\n"), func(tag string) string {
		return strings.Repeat(" ", len(tag))
	})
}

// sentences are the reply's sentences, and where each lies in the reply.
func sentences(text string) []sentence {
	body := ownWords(text)
	found := []sentence{}
	add := func(from, to int) {
		if said := PyStrip(body[from:to]); said != "" {
			found = append(found, sentence{text: said, start: from + strings.Index(body[from:to], said), end: to})
		}
	}
	for from := 0; from < len(body); {
		loc := sentenceEnd.FindStringIndex(body[from:])
		if loc == nil {
			add(from, len(body))
			break
		}
		add(from, from+loc[1])
		from += loc[1]
	}
	return found
}

// read is how a run of sentences is read together: lowercased, their stops
// taken off, joined so that a pattern that ends on one can see the sentence
// before it.
func read(run []sentence) string {
	parts := make([]string, 0, len(run))
	for _, said := range run {
		parts = append(parts, strings.ToLower(strings.Join(strings.Fields(
			strings.TrimRight(said.text, sentenceStop)), " ")))
	}
	return strings.Join(parts, ", ")
}

// promises reports whether a match of pattern in text is free of what rules
// it out, read over the clause the match stands in and the match itself.
func promises(pattern *regexp.Regexp, text string, ruledOut ...*regexp.Regexp) bool {
	for _, span := range pattern.FindAllStringIndex(text, -1) {
		edge := max(span[0]-clauseRunes*utf8.UTFMax, 0)
		for edge < span[0] && !utf8.RuneStart(text[edge]) {
			edge++
		}
		clause := text[edge:span[0]]
		if stop := strings.LastIndexAny(clause, clauseStop); stop >= 0 {
			clause = clause[stop+1:]
		}
		clause += text[span[0]:span[1]]
		clear := true
		for _, marker := range ruledOut {
			clear = clear && !marker.MatchString(clause)
		}
		if clear {
			return true
		}
	}
	return false
}

// AnnouncesQuestionCard reads how a reply ends and says whether it leaves
// the learner waiting for a question card. Only the ending is read: an
// announcement is how such a reply stops, and a card mentioned earlier —
// one answered last turn, one that failed to arrive — is history, not a
// promise. A question written out in prose is not read here: that is a
// different fault (see PosesQuestionInProse), and so is a request for the
// learner's own explanation, which is assessed through mastery_assess.
func AnnouncesQuestionCard(text string) CardAnnouncement {
	tail := tailOf(text)
	if len(tail) == 0 {
		return NoCardAnnouncement
	}
	if len(announced(tail)) > 0 {
		return CardPromised
	}
	last := read(tail[len(tail)-1:])
	if impliesCard(last, last) || impliesCard(read(tail[max(len(tail)-2, 0):]), last) {
		return CardImplied
	}
	return NoCardAnnouncement
}

// AnnouncesRouteCard reads how a reply ends and says whether it tells the
// learner a route's card is there or on its way.
func AnnouncesRouteCard(text string) bool {
	tail := tailOf(text)
	announcing := announced(tail)
	return len(announcing) > 0 && routeSaid.MatchString(read(announcing))
}

// tailOf is the last sentences of the reply.
func tailOf(text string) []sentence {
	all := sentences(text)
	if len(all) > tailSentences {
		return all[len(all)-tailSentences:]
	}
	return all
}

// announced is the run of sentences at the end of tail that announces a
// card, empty when the ending is no announcement.
func announced(tail []sentence) []sentence {
	last := len(tail) - 1
	start := last
	for start > 0 && leadsAnnouncement(tail, start-1) {
		start--
	}
	if start == last && !saysCard(tail, start, len(tail)) {
		return nil
	}
	return tail[start:]
}

// leadsAnnouncement is whether the sentence at index belongs to the
// announcement after it: announcing on its own, or the lead of one that
// needs the sentence after it ("…it's actually there, right below. Same
// skill, new numbers:").
func leadsAnnouncement(tail []sentence, index int) bool {
	if saysCard(tail, index, index+1) {
		return true
	}
	return index+2 <= len(tail) && saysCard(tail, index, index+2) && !saysCard(tail, index+1, index+2)
}

// saysCard is whether the sentences from up to to, not including it, are
// read as an announcement. The reply's final sentence is handed in with them
// when they reach the end: a lead-in is read as one only there.
func saysCard(tail []sentence, from, to int) bool {
	last := ""
	if to == len(tail) {
		last = read(tail[to-1:])
	}
	return announcesCard(read(tail[from:to]), last)
}

// announcesCard is whether what is read says a question card is there or on
// its way. last is the reply's final sentence on its own, "" for any other
// run: a lead-in is read as one only there.
func announcesCard(said, last string) bool {
	if promises(cardSaidZH, said, negatedZH) || promises(questionSaidZH, said, negatedZH) ||
		promises(cardPutZH, said, negatedZH) || promises(cardBelowZH, said, negatedZH) ||
		promises(cardAssuredZH, said, negatedZH) {
		return true
	}
	if promises(cardSentEN, said, negatedEN, saidAlreadyEN) || promises(cardSentItEN, said, negatedEN, saidAlreadyEN) ||
		promises(cardAppearsEN, said, negatedEN) || promises(routeHandedZH, said, negatedZH) ||
		promises(routeHandedEN, said, negatedEN) || promises(cardPutEN, said, negatedEN, saidAlreadyEN) ||
		promises(cardItAppearsEN, said, negatedEN, saidAlreadyEN) || promises(cardBelowEN, said, negatedEN) ||
		// A route promised is a card promised: nothing is under the learner's eyes.
		promises(routeDesignedEN, said, negatedEN) || promises(routeDesignedZH, said, negatedZH) ||
		cardComesZH.MatchString(said) {
		return true
	}
	// From here the ending is a lead-in and nothing else: what a colon
	// introduced was written out is a lesson, not a card. "Here it is" names
	// nothing, so it is the card and only the card; "here is the problem" is
	// one when it says little else.
	if introduced.MatchString(last) {
		return false
	}
	if cardItselfEN.MatchString(last) {
		return true
	}
	if !cardHereEN.MatchString(last) {
		return false
	}
	length := utf8.RuneCountInString(PyStrip(last))
	return length <= hereShortRunes || hereCardWord.MatchString(last) ||
		length <= hereTailRunes && strings.HasSuffix(PyStrip(last), ":")
}

// impliesCard is whether the ending offers a question, or answering on a
// card, without saying the card is there.
func impliesCard(said, last string) bool {
	if introduced.MatchString(last) {
		return false
	}
	if cardImpliedZH.MatchString(said) || cardCheckZH.MatchString(said) || cardTryZH.MatchString(said) ||
		cardAnotherZH.MatchString(said) || cardHandedZH.MatchString(said) ||
		promises(cardFreshZH, said, cardWhenZH) {
		return true
	}
	if promises(cardAnsweredZH, said, negatedZH, saidAlreadyZH) || promises(cardAnsweredEN, said, negatedEN) {
		return true
	}
	if cardNotOfferedEN.MatchString(said) {
		return false
	}
	if cardImpliedEN.MatchString(said) || cardCheckEN.MatchString(said) {
		return true
	}
	// The prompt's own mechanical rule: a reply that ends on a colon owes
	// the mastery_quiz call that puts what follows on a card.
	return strings.HasSuffix(PyStrip(last), ":") || strings.HasSuffix(PyStrip(last), "：")
}

// WithoutCardAnnouncement is the reply up to where it starts announcing the
// question card it did not post. The announcing sentences are cut from the
// end, back to where the announcement began and no further: a sentence
// before them is kept, whatever it says of cards. "", when the announcement
// is all the reply said.
func WithoutCardAnnouncement(text string) string {
	said := PyStrip(refTag.ReplaceAllString(text, ""))
	announcing := announced(tailOf(said))
	if len(announcing) == 0 {
		return said
	}
	return PyStripChars(said[:announcing[0].start], " \t\n:：—-–")
}

// The line a turn's answer closes with when its card did not go out, in the
// two languages the prompt pack is written in.
const (
	cardUnavailableEN  = "The question card did not go out with this message. Reply “continue” and it will be sent again."
	cardUnavailableZH  = "题目卡片这次没有随这条消息发出。回复「继续」，我会再发一次。"
	routeUnavailableEN = "The learning route did not go out with this message. Reply “continue” and it will be designed again."
	routeUnavailableZH = "学习路线这次没有随这条消息发出。回复「继续」，我会重新设计。"
)

// CardUnavailableNotice is that line, in the learner's language.
func CardUnavailableNotice(language string) string {
	return pickText(cardUnavailableZH, cardUnavailableEN, language)
}

// RouteUnavailableNotice is the line a turn's answer closes with when the
// route it said was coming did not, in the learner's language.
func RouteUnavailableNotice(language string) string {
	return pickText(routeUnavailableZH, routeUnavailableEN, language)
}
