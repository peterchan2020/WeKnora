package mastery

import (
	"errors"
	"sort"
	"strings"

	"github.com/dlclark/regexp2"
)

/*
Learner-facing views of pending mastery questions, plus the pure
multiple-choice translations shared by registration, presentation, and
grading: option parsing, answer resolution, and the public projection that
never exposes the expected answer.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), files
deeptutor/learning/pending.py and deeptutor/utils/text_display.py, commit
a3bbcc70b (v1.7.5).

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// pySpace matches one whitespace character the way Python's \s does: regexp2's
// class plus the C0 separators U+001C–U+001F, which str.strip() treats as
// whitespace and .NET's \s does not.
const pySpace = `[\s\x1c-\x1f]`

// optionPrefixPattern matches a labelled option ("A: body").
const optionPrefixPattern = `^` + pySpace + `*([A-Z])` + pySpace + `*[.:：、)）-]` + pySpace + `*(.+)$`

// optionPrefixRE matches a labelled option ("A: body"); IgnoreCase + Singleline
// mirror re.IGNORECASE | re.DOTALL.
func matchOptionPrefix(text string) (*regexp2.Match, error) {
	return matchAnchored(optionPrefixPattern, text, regexp2.IgnoreCase, regexp2.Singleline)
}

// OptionPair is one {label, body} entry of a choice map, order preserved.
type OptionPair struct {
	Label string `json:"label"`
	Body  string `json:"body"`
}

// PositionalLabel is the label an option carries by its position: A, B, C, …
// then 27, 28, …
func PositionalLabel(index int) string {
	if index < 26 {
		return string(rune('A' + index))
	}
	return itoa(index + 1)
}

func itoa(value int) string {
	digits := ""
	if value == 0 {
		return "0"
	}
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}

// optionTexts keeps non-empty trimmed texts, like _option_texts.
func optionTexts(options []string) []string {
	texts := make([]string, 0, len(options))
	for _, raw := range options {
		text := PyStrip(raw)
		if text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

// splitLabelled returns (labels, bodies, true) when every option carries a
// single-letter prefix; legacy rows persisted the bare labels themselves.
func splitLabelled(texts []string) ([]string, []string, bool) {
	labels := make([]string, 0, len(texts))
	bodies := make([]string, 0, len(texts))
	for _, text := range texts {
		if len([]rune(text)) == 1 && PyAlnum(text) {
			labels = append(labels, PyUpper(text))
			bodies = append(bodies, text)
			continue
		}
		match, err := matchOptionPrefix(text)
		if err != nil || match == nil {
			return nil, nil, false
		}
		labels = append(labels, PyUpper(groupText(match, 1)))
		bodies = append(bodies, PyStrip(groupText(match, 2)))
	}
	return labels, bodies, true
}

// groupText returns the text of capture group n (1-based) of a match.
func groupText(m *regexp2.Match, n int) string {
	group := m.GroupByNumber(n)
	if group == nil || len(group.Captures) == 0 {
		return ""
	}
	return group.Captures[len(group.Captures)-1].String()
}

// OptionLabelIntent returns the A/B/C labels the caller *meant* to give, or
// nil when unlabelled. "Meant to" requires every option to carry a single-
// letter prefix and the first one to be A.
func OptionLabelIntent(options []string) []string {
	labels, _, ok := splitLabelled(optionTexts(options))
	if !ok || len(labels) == 0 || labels[0] != "A" {
		return nil
	}
	return labels
}

// CanonicalLabels is the label set a well-formed count-option question must
// carry.
func CanonicalLabels(count int) map[string]bool {
	labels := make(map[string]bool, count)
	for index := range count {
		labels[PositionalLabel(index)] = true
	}
	return labels
}

// ParseOptions maps persisted option strings to their stable label/body form,
// in original order. A prefix-labelled set is kept as labelled when the labels
// run A, B, C…; anything else is read positionally.
func ParseOptions(options []string) []OptionPair {
	texts := optionTexts(options)
	labels, bodies, ok := splitLabelled(texts)
	if ok && len(labels) > 0 && labels[0] == "A" && sameLabelsCanonical(labels) {
		pairs := make([]OptionPair, 0, len(labels))
		for i := range labels {
			pairs = append(pairs, OptionPair{Label: labels[i], Body: bodies[i]})
		}
		return pairs
	}
	pairs := make([]OptionPair, 0, len(texts))
	for index, text := range texts {
		pairs = append(pairs, OptionPair{Label: PositionalLabel(index), Body: text})
	}
	return pairs
}

// sameLabelsCanonical reports whether labels are exactly A, B, C… in some
// order, i.e. Python's set(labels) == canonical_labels(len(labels)). A
// repeated letter ("A: x", "A: y") fails, so the set is read positionally and
// the second option keeps its own label instead of overwriting the first.
func sameLabelsCanonical(labels []string) bool {
	if len(labels) == 0 {
		return false
	}
	seen := make(map[string]bool, len(labels))
	for _, label := range labels {
		seen[label] = true
	}
	if len(seen) != len(labels) {
		return false
	}
	canonical := CanonicalLabels(len(labels))
	for label := range canonical {
		if !seen[label] {
			return false
		}
	}
	return true
}

// HasOptionBodies reports whether a choice map holds real answer text, not
// only A/B/C labels.
func HasOptionBodies(pairs []OptionPair) bool {
	if len(pairs) < 2 {
		return false
	}
	for _, pair := range pairs {
		trimmed := PyStrip(pair.Body)
		if trimmed == "" || PyUpper(trimmed) == PyUpper(pair.Label) {
			return false
		}
	}
	return true
}

// squeezed is case-folded with all whitespace removed, for comparing formulas.
func squeezed(value string) string {
	var b strings.Builder
	for _, r := range value {
		if !isPySpace(r) {
			b.WriteRune(r)
		}
	}
	return PyFold(b.String())
}

// mentionedLabels lists labels named in text as standalone tokens, not glued
// to another latin letter or digit — \b is useless with Chinese word
// characters, so "选C" passes and the C inside "ABC" fails.
func mentionedLabels(text string, labels []string) []string {
	found := make([]string, 0, len(labels))
	for _, label := range labels {
		pattern := `(?<![0-9A-Za-z])` + PyEscape(label) + `(?![0-9A-Za-z])`
		matched, err := searchDynamic(pattern, text, regexp2.IgnoreCase)
		if err == nil && matched != nil {
			found = append(found, label)
		}
	}
	return found
}

// ResolveAnswer resolves a label, labelled option, or unique body to its
// stable label. Registration stays forgiving of a model-supplied body
// fragment.
func ResolveAnswer(answer string, options []OptionPair) string {
	candidate := PyStrip(answer)
	if candidate == "" {
		return ""
	}

	key := PyUpper(candidate)
	if hasLabel(options, key) {
		return key
	}

	prefixMatch, err := matchOptionPrefix(candidate)
	if err == nil && prefixMatch != nil {
		prefix := PyUpper(groupText(prefixMatch, 1))
		if hasLabel(options, prefix) {
			return prefix
		}
	}

	needle := PyFold(candidate)
	exact := pairLabels(options, func(p OptionPair) bool { return PyFold(p.Body) == needle })
	if len(exact) == 1 {
		return exact[0]
	}
	if len(exact) > 1 {
		return ""
	}

	if strings.Trim(squeezed(candidate), "*_`$") == "" || cleanAnswerBody(candidate) == "" {
		return ""
	}
	for _, normalize := range []func(string) string{squeezed, cleanAnswerBody} {
		normalized := normalize(candidate)
		matches := pairLabels(options, func(p OptionPair) bool { return normalize(p.Body) == normalized })
		if len(matches) > 0 {
			if len(matches) == 1 {
				return matches[0]
			}
			return ""
		}
	}

	// Keep legacy fragments without turning a wrapped variable into a
	// substring of an unrelated option (for example, $e$ into "the
	// derivative").
	contained := pairLabels(options, func(p OptionPair) bool {
		return strings.Contains(PyFold(p.Body), needle)
	})
	if len(contained) == 1 {
		return contained[0]
	}
	return ""
}

// ResolveChoiceSubmission resolves a learner submission to the option label
// it picked, or "". Every form that identifies exactly ONE option is
// accepted; anything ambiguous resolves to "", which the caller must treat as
// "unreadable", never as wrong.
func ResolveChoiceSubmission(answer string, options []OptionPair) string {
	candidate := PyStrip(answer)
	if candidate == "" {
		return ""
	}
	key := PyUpper(candidate)
	if hasLabel(options, key) {
		return key
	}
	prefixMatch, err := matchOptionPrefix(candidate)
	if err == nil && prefixMatch != nil {
		prefix := PyUpper(groupText(prefixMatch, 1))
		if hasLabel(options, prefix) {
			return prefix
		}
	}
	needle := squeezed(candidate)
	exact := pairLabels(options, func(p OptionPair) bool { return squeezed(p.Body) == needle })
	if len(exact) == 1 {
		return exact[0]
	}
	mentioned := mentionedLabels(candidate, pairLabels(options, func(OptionPair) bool { return true }))
	if len(mentioned) == 1 {
		return mentioned[0]
	}
	return ""
}

// IsReadableChoiceAnswer reports whether answer identifies exactly one option
// on a choice question. Composer text that is a clarifying question must not
// be treated as a committed pick.
func IsReadableChoiceAnswer(answer string, options []OptionPair) bool {
	if len(options) == 0 {
		return false
	}
	candidate := PyStrip(answer)
	resolved := ResolveChoiceSubmission(candidate, options)
	if resolved == "" {
		return false
	}

	// Exact labels (optionally followed by declarative punctuation), labelled
	// answers, and exact option bodies are unambiguous without extra wording.
	exact, err := fullMatchDynamic(PyEscape(resolved)+`[。.!！]?`, candidate, regexp2.IgnoreCase)
	if err == nil && exact {
		return true
	}
	prefixMatch, err := matchOptionPrefix(candidate)
	if err == nil && prefixMatch != nil && PyUpper(groupText(prefixMatch, 1)) == resolved {
		return true
	}
	body := ""
	for _, pair := range options {
		if pair.Label == resolved {
			body = pair.Body
			break
		}
	}
	if squeezed(candidate) == squeezed(body) {
		return true
	}

	// Merely mentioning one label is not an answer. In particular, questions
	// such as "why is B wrong?" used to resolve to B and freeze the gate.
	questionPattern := `[?？]|\b(?:why|what|how|can|could|would|explain)\b|` +
		`(?:为什么|为何|怎么|如何|什么|解释一下|请解释)`
	if matched, err := firstMatch(questionPattern, candidate, regexp2.IgnoreCase); err == nil && matched != nil {
		return false
	}

	label := PyEscape(resolved)
	answerPattern := `(?:\b(?:answer(?:\s+is)?|choose|pick|select|` +
		`think(?:\s+it(?:'s|\s+is))?|go\s+with)\s*(?:option\s*)?` + label + `\b|` +
		`(?:答案(?:是|为)?|我?选(?:择)?|应该是|我觉得是)\s*` + label + `)`
	matched, err := searchDynamic(answerPattern, candidate, regexp2.IgnoreCase)
	return err == nil && matched != nil
}

func hasLabel(pairs []OptionPair, label string) bool {
	for _, pair := range pairs {
		if pair.Label == label {
			return true
		}
	}
	return false
}

func pairLabels(pairs []OptionPair, keep func(OptionPair) bool) []string {
	labels := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if keep(pair) {
			labels = append(labels, pair.Label)
		}
	}
	return labels
}

// cleanAnswerBody folds whitespace, case, and benign Markdown/LaTeX wrapper
// tokens, matching _clean_answer_body. Markers are rune offsets, so this
// slices runes.
func cleanAnswerBody(value string) string {
	text := value
	markers := InlineFormattingMarkers(text)
	keys := make([]int, 0, len(markers))
	for start := range markers {
		keys = append(keys, start)
	}
	sort.Ints(keys)
	runes := []rune(text)
	var parts []string
	offset := 0
	for _, start := range keys {
		parts = append(parts, string(runes[offset:start]))
		offset = markers[start]
	}
	parts = append(parts, string(runes[offset:]))
	return squeezed(strings.Join(parts, ""))
}

// SupersedesUngradedReply returns the new reply that replaces one the judge
// already ruled non-final, or "" to keep the stored answer. The committed
// answer is authoritative until the learner has said something else *and* the
// stored reply was never ruled on.
func SupersedesUngradedReply(stored, incoming string, result map[string]any) string {
	if len(result) == 0 {
		return ""
	}
	final, ok := result["final"]
	if !ok || final != false {
		return ""
	}
	previous := strings.TrimSpace(stored)
	fresh := strings.TrimSpace(incoming)
	if fresh == "" || fresh == previous {
		return ""
	}
	return fresh
}

// PublicPendingOption is one learner-visible option; ID and Label are
// intentionally stable.
type PublicPendingOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Body  string `json:"body"`
}

// PublicPendingQuestion is learner-visible pending state, deliberately
// excluding the answer key.
type PublicPendingQuestion struct {
	QuestionID   string                   `json:"question_id"`
	Prompt       string                   `json:"prompt"`
	QuestionType string                   `json:"question_type"`
	Options      []*PublicPendingOption   `json:"options"`
	Questions    []*PublicPendingQuestion `json:"questions,omitempty"`
}

// ToDict renders the JSON document clients consume; the questions key is
// present only for groups.
func (p *PublicPendingQuestion) ToDict() map[string]any {
	result := map[string]any{
		"question_id":   p.QuestionID,
		"prompt":        p.Prompt,
		"question_type": p.QuestionType,
		"options":       publicOptionsDict(p.Options),
	}
	if len(p.Questions) > 0 {
		children := make([]any, 0, len(p.Questions))
		for _, question := range p.Questions {
			children = append(children, question.ToDict())
		}
		result["questions"] = children
	}
	return result
}

func publicOptionsDict(options []*PublicPendingOption) []any {
	list := make([]any, 0, len(options))
	for _, option := range options {
		list = append(list, map[string]any{
			"id":    option.ID,
			"label": option.Label,
			"body":  option.Body,
		})
	}
	return list
}

// PublicPendingQuestionOf projects persisted pending state without exposing
// the expected answer.
func PublicPendingQuestionOf(pending *PendingQuestion) *PublicPendingQuestion {
	var options []*PublicPendingOption
	if pending.QuestionType == "choice" {
		options = make([]*PublicPendingOption, 0, len(pending.Options))
		for _, option := range pending.Options {
			options = append(options, &PublicPendingOption{
				ID:    option.Label,
				Label: DecodeEscapedUnicodeForDisplay(option.Label),
				Body:  DecodeEscapedUnicodeForDisplay(option.Body),
			})
		}
	}
	projected := &PublicPendingQuestion{
		QuestionID:   pending.QuestionID,
		Prompt:       DecodeEscapedUnicodeForDisplay(pending.Prompt),
		QuestionType: pending.QuestionType,
		Options:      options,
	}
	for _, leaf := range pending.Questions {
		projected.Questions = append(projected.Questions, PublicPendingQuestionOf(leaf))
	}
	return projected
}

// WasPosedFrom reports whether question — a mastery_quiz call's question
// argument, as the model wrote it — is the text this question was posed from.
// The prompt the engine keeps is that argument stripped, or cut where the
// argument echoed its own options; in the latter case what follows the prompt
// in the argument is that list, so two of the choices must appear there. A
// text that merely opens with the prompt is another question's.
//
// A call made while another question was open re-presents that one's card and
// registers nothing, so its question is no record's; the key must not be read
// as that call's own.
func (p *PendingQuestion) WasPosedFrom(question string) bool {
	if p == nil {
		return false
	}
	question, prompt := PyStrip(question), PyStrip(p.Prompt)
	if question == "" || prompt == "" || !strings.HasPrefix(question, prompt) {
		return false
	}
	rest := strings.ToLower(PyStrip(question[len(prompt):]))
	if rest == "" {
		return true
	}
	mentioned := 0
	for _, option := range p.Options {
		if body := strings.ToLower(PyStrip(option.Body)); body != "" && strings.Contains(rest, body) {
			mentioned++
		}
	}
	return mentioned >= 2
}

// ── text_display helpers ─────────────────────────────────────────────────────

// escapedUnicodeRunPattern matches dense \uXXXX runs (3+ escapes), mirroring
// the web markdown decoder so cards do not leak literal escapes.
const escapedUnicodeRunPattern = `(?:\\u[0-9a-fA-F]{4}){3,}`

// DecodeEscapedUnicodeForDisplay decodes dense \uXXXX runs when they clearly
// represent non-ASCII text; unpaired-surrogate or pure-ASCII runs keep their
// escapes. Match offsets are rune-based, so splicing slices runes.
func DecodeEscapedUnicodeForDisplay(text string) string {
	if text == "" || !strings.Contains(text, `\u`) {
		return text
	}
	compiled := lazyPattern(escapedUnicodeRunPattern)
	m, err := compiled.FindStringMatch(text)
	if err != nil || m == nil {
		return text
	}
	runes := []rune(text)
	var b strings.Builder
	last := 0
	for ; m != nil; m, err = compiled.FindNextMatch(m) {
		if err != nil || m == nil {
			break
		}
		b.WriteString(string(runes[last:m.Index]))
		b.WriteString(decodeUnicodeRun(m.String()))
		last = m.Index + m.Length
	}
	b.WriteString(string(runes[last:]))
	return b.String()
}

// decodeUnicodeRun decodes one run of \uXXXX escapes as UTF-16, joining
// surrogate pairs like the web decoder's JSON.parse. Lone surrogates are not
// text, and ASCII-only runs keep their escapes.
func decodeUnicodeRun(run string) string {
	units := make([]uint16, 0, len(run)/6)
	for i := 0; i+6 <= len(run); i += 6 {
		if run[i] != '\\' || run[i+1] != 'u' {
			return run
		}
		value, err := strconvParseHex4(run[i+2 : i+6])
		if err != nil {
			return run
		}
		units = append(units, value)
	}
	runes := make([]rune, 0, len(units))
	for i := 0; i < len(units); i++ {
		unit := units[i]
		switch {
		case unit >= 0xD800 && unit < 0xDC00:
			if i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return run
			}
			combined := 0x10000 + (rune(unit)-0xD800)<<10 + (rune(units[i+1]) - 0xDC00)
			runes = append(runes, combined)
			i++
		case unit >= 0xDC00 && unit <= 0xDFFF:
			return run
		default:
			runes = append(runes, rune(unit))
		}
	}
	decoded := string(runes)
	for _, r := range decoded {
		if r > 0x7F {
			return decoded
		}
	}
	return run
}

func strconvParseHex4(digits string) (uint16, error) {
	var value uint16
	for i := 0; i < len(digits); i++ {
		d := digits[i]
		var nibble uint16
		switch {
		case d >= '0' && d <= '9':
			nibble = uint16(d - '0')
		case d >= 'a' && d <= 'f':
			nibble = uint16(d-'a') + 10
		case d >= 'A' && d <= 'F':
			nibble = uint16(d-'A') + 10
		default:
			return 0, errInvalidHex
		}
		value = value<<4 | nibble
	}
	return value, nil
}

// InlineFormattingMarkers maps inline wrapper starts to end offsets while
// keeping wrapped text: bold, italics, code, and LaTeX delimiters.
func InlineFormattingMarkers(text string) map[int]int {
	markers := make(map[int]int)
	patterns := []struct {
		pattern string
		options []regexp2.RegexOptions
	}{
		{
			`(?<![\\*A-Za-z0-9])(\*\*|__)(?=\S)(?:(?!\1).)+?(?<=\S)(\1)(?![*A-Za-z0-9])`,
			[]regexp2.RegexOptions{regexp2.Singleline},
		},
		{`(?<![\\\x60])(\x60+)[^\x60]+(\1)(?!\x60)`, nil},
		{`(?<![\\$])(\${1,2})[^$]+(\1)(?![$0-9])`, nil},
		{`(?<!\\)(\\\()(?:(?!\\[()]).)+?(\\\))`, []regexp2.RegexOptions{regexp2.Singleline}},
		{`(?<!\\)(\\\[)(?:(?!\\[\[\]]).)+?(\\\])`, []regexp2.RegexOptions{regexp2.Singleline}},
	}
	for _, wrapper := range patterns {
		compiled := lazyPattern(wrapper.pattern, wrapper.options...)
		m, err := compiled.FindStringMatch(text)
		if err != nil {
			continue
		}
		for ; m != nil; m, err = compiled.FindNextMatch(m) {
			if err != nil {
				break
			}
			for _, groupNumber := range []int{1, 2} {
				group := m.GroupByNumber(groupNumber)
				if group == nil || len(group.Captures) == 0 {
					continue
				}
				capture := group.Captures[len(group.Captures)-1]
				markers[capture.Index] = capture.Index + capture.Length
			}
		}
	}
	return markers
}

var errInvalidHex = errors.New("invalid hex digits in \\u escape")
