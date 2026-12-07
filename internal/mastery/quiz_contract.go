package mastery

/*
The data contract for multiple-choice mastery questions, and the quiz shape
it is normalized into.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5): deeptutor/capabilities/mastery/choices.py (read_option_objects,
labelled_options, split_label_and_body, strip_echoed_options) and the quiz
helpers of deeptutor/capabilities/mastery/tools.py (_normalize_difficulty,
_duplicate_option_body, _decode_json_options, _read_choice_options,
_normalize_quiz_contract, _shuffle_choice_options). Recovering option bodies
from a legacy ask_user turn is not ported: no path here predates the contract.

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

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/dlclark/regexp2"
)

// QuestionTypes lists the types a mastery question may take.
var QuestionTypes = []string{"choice", "short", "open"}

// Difficulties lists the badge values a question's difficulty may take.
var Difficulties = []string{"easy", "medium", "hard"}

// Where an option object keeps its answer text. "description" leads because
// it is ask_user's own key, which is where a model picks that shape up.
var optionBodyKeys = []string{"body", "description", "text", "content", "answer", "value", "option"}

// Where an option object keeps the label.
var optionLabelKeys = []string{"label", "key", "letter", "id"}

// bareLabelPattern matches a label carrying no answer text of its own: "A",
// "A.", "B)".
const bareLabelPattern = `^` + pySpace + `*([A-Za-z0-9])` + pySpace + `*[.、):：-]?` + pySpace + `*$`

// optionEchoTemplate matches a restated option inside prose: an optional
// bullet, the label, a separator, then the body. It is built per option, so
// the label and its own body must appear together.
const optionEchoTemplate = `(?:[-*+]\s*)?(?:\*\*)?{label}(?:\*\*)?\s*[.、):：）]\s*{body}`

// OrderedObject is a JSON object that kept the order its keys were written
// in. Option maps need it: {"A": "first", "B": "second"} reads as options in
// that order, and a Go map would not remember it.
type OrderedObject struct {
	Keys   []string
	Values map[string]any
}

// DecodeOrderedObject reads a JSON object, numbers as json.Number.
func DecodeOrderedObject(data []byte) (*OrderedObject, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decodeOrdered(decoder, &value); err != nil {
		return nil, err
	}
	object, isObject := value.(*OrderedObject)
	if !isObject {
		return nil, errors.New("not a JSON object")
	}
	return object, nil
}

// Range visits the entries in the order they were written.
func (o *OrderedObject) Range(visit func(key string, value any)) {
	for _, key := range o.Keys {
		visit(key, o.Values[key])
	}
}

// Len is the number of entries.
func (o *OrderedObject) Len() int { return len(o.Keys) }

// MarshalJSON writes the object with its keys in the order they were read.
func (o *OrderedObject) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for index, key := range o.Keys {
		if index > 0 {
			b.WriteByte(',')
		}
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		encodedValue, err := json.Marshal(o.Values[key])
		if err != nil {
			return nil, err
		}
		b.Write(encodedKey)
		b.WriteByte(':')
		b.Write(encodedValue)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// DecodeJSONOrdered parses JSON the way json.loads does as far as this
// contract cares: every object keeps the key order it was written in, and a
// number keeps its literal form. Text after the value is an error, as there.
func DecodeJSONOrdered(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decodeOrdered(decoder, &value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			err = errors.New("extra data after the JSON value")
		}
		return nil, err
	}
	return value, nil
}

func decodeOrdered(decoder *json.Decoder, target *any) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		*target = token
		return nil
	}
	if delim == '{' {
		object := &OrderedObject{Values: map[string]any{}}
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, isText := token.(string)
			if !isText {
				return errors.New("not a JSON object")
			}
			var item any
			if err := decodeOrdered(decoder, &item); err != nil {
				return err
			}
			// A repeated key keeps its place and takes the later value.
			if _, seen := object.Values[key]; !seen {
				object.Keys = append(object.Keys, key)
			}
			object.Values[key] = item
		}
		_, err = decoder.Token()
		*target = object
		return err
	}
	list := []any{}
	for decoder.More() {
		var item any
		if err := decodeOrdered(decoder, &item); err != nil {
			return err
		}
		list = append(list, item)
	}
	_, err = decoder.Token()
	*target = list
	return err
}

// scalarText is value as trimmed text, when it is a scalar an option can be
// made of.
func scalarText(value any) string {
	switch typed := value.(type) {
	case bool, nil, []any, map[string]any, *OrderedObject:
		return ""
	case string:
		return PyStrip(typed)
	case float64, json.Number, int:
		return PyStrip(pyStr(typed))
	}
	return ""
}

// firstText is the first of keys holding scalar text in entry.
func firstText(entry map[string]any, keys []string) string {
	for _, key := range keys {
		if text := scalarText(entry[key]); text != "" {
			return text
		}
	}
	return ""
}

// SplitLabelAndBody splits "A: body" into ("A", "body"); text with no label
// gives ("", text).
func SplitLabelAndBody(text string) (string, string) {
	match, err := matchOptionPrefix(text)
	if err != nil || match == nil {
		return "", text
	}
	return PyUpper(groupText(match, 1)), PyStrip(groupText(match, 2))
}

// optionObject is one option the model sent as {label, body}, or false when
// it is unreadable. A bare label with its text elsewhere is rejoined
// ({"label": "A", "description": "…"}). A label that already carries the
// answer text is split apart, and the description sent beside it is dropped:
// that describes what picking the option means, which belongs in explanation
// and not on a card still being answered. An option with a label and no text
// at all keeps the empty body so the caller can reject it as a bare label,
// which is a different mistake with its own message.
func optionObject(entry any) (OptionPair, bool) {
	switch typed := entry.(type) {
	case map[string]any:
		return mappingOption(typed)
	case *OrderedObject:
		return mappingOption(typed.Values)
	case string, float64, json.Number, int:
		text := scalarText(typed)
		if text == "" {
			return OptionPair{}, false
		}
		label, body := SplitLabelAndBody(text)
		return OptionPair{Label: label, Body: body}, true
	}
	return OptionPair{}, false
}

func mappingOption(entry map[string]any) (OptionPair, bool) {
	label := firstText(entry, optionLabelKeys)
	body := firstText(entry, optionBodyKeys)
	if label != "" {
		if match, err := matchAnchored(bareLabelPattern, label); err == nil && match != nil {
			return OptionPair{Label: PyUpper(groupText(match, 1)), Body: body}, true
		}
		splitLabel, splitBody := SplitLabelAndBody(label)
		return OptionPair{Label: splitLabel, Body: splitBody}, true
	}
	if body != "" {
		return OptionPair{Label: "", Body: body}, true
	}
	return OptionPair{}, false
}

// ReadOptionObjects reads options the model shaped as objects, and whether
// that is what they are. mastery_quiz asks for {label, body} options, but a
// model working inside one turn also sees ask_user — a different tool with a
// {label, description} parameter of the same name — and reaches for that
// shape here readily, so both are read. The entries it could not read are
// returned untouched so the caller's rejection can name the shape actually
// sent. ok is false when every entry is a plain string, which the legacy path
// (ParseOptions) infers labels for as a group instead.
func ReadOptionObjects(raw any) (options []OptionPair, unreadable []any, ok bool) {
	switch typed := raw.(type) {
	case *OrderedObject:
		// {"A": "first answer", …} — the internal map, sent as is.
		mapped := make([]OptionPair, 0, typed.Len())
		typed.Range(func(key string, value any) {
			label, body := scalarText(key), scalarText(value)
			if label != "" && body != "" {
				mapped = append(mapped, OptionPair{Label: label, Body: body})
			}
		})
		if len(mapped) == typed.Len() && len(mapped) > 0 {
			return mapped, nil, true
		}
		return nil, nil, false
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sortStrings(keys)
		mapped := make([]OptionPair, 0, len(keys))
		for _, key := range keys {
			label, body := scalarText(key), scalarText(typed[key])
			if label != "" && body != "" {
				mapped = append(mapped, OptionPair{Label: label, Body: body})
			}
		}
		if len(mapped) == len(keys) && len(mapped) > 0 {
			return mapped, nil, true
		}
		return nil, nil, false
	case []any:
		allStrings := true
		for _, entry := range typed {
			if _, isText := entry.(string); !isText {
				allStrings = false
				break
			}
		}
		if allStrings {
			return nil, nil, false
		}
		read := make([]OptionPair, 0, len(typed))
		for _, entry := range typed {
			if option, readable := optionObject(entry); readable {
				read = append(read, option)
			} else {
				unreadable = append(unreadable, entry)
			}
		}
		return read, unreadable, true
	}
	return nil, nil, false
}

// LabelledOptions gives every option that came without a label the one its
// position implies.
func LabelledOptions(options []OptionPair) []OptionPair {
	labelled := make([]OptionPair, len(options))
	for index, option := range options {
		label := option.Label
		if label == "" {
			label = PositionalLabel(index)
		}
		labelled[index] = OptionPair{Label: label, Body: option.Body}
	}
	return labelled
}

// StripEchoedOptions removes an option list the model also spelled out
// inside the question. The card renders options as its own labelled,
// clickable list, so a stem that restates them shows every choice twice.
// Repaired rather than rejected, unlike the other checks in this contract:
// this one is pure redundancy, and bouncing the call would cost the learner
// another round. Only a list is stripped, never a lone mention — a stem may
// quote one option — so two or more label-and-body pairs are required. A stem
// that is nothing but its options is left intact for the caller's own
// validation to rule on.
func StripEchoedOptions(question string, options []OptionPair) (string, bool) {
	if len(options) < 2 || PyStrip(question) == "" {
		return question, false
	}
	stem := []rune(question)
	echoStarts := make([]rune, 0, len(options))
	for _, option := range options {
		needle := PyStrip(option.Body)
		if needle == "" {
			continue
		}
		pattern := strings.NewReplacer(
			"{label}", PyEscape(PyStrip(option.Label)),
			"{body}", PyEscape(needle),
		).Replace(optionEchoTemplate)
		match, err := searchDynamic(pattern, question, regexp2.IgnoreCase)
		if err == nil && match != nil {
			echoStarts = append(echoStarts, rune(match.Index))
		}
	}
	if len(echoStarts) < 2 {
		return question, false
	}
	first := echoStarts[0]
	for _, start := range echoStarts[1:] {
		if start < first {
			first = start
		}
	}
	// stem[:first].rstrip().rstrip("-*+").rstrip(): the bullets an echoed list
	// left behind go with the whitespace around them, in that order.
	head := runeTrimRightFunc([]rune(PyStrip(string(stem[:first]))), isPySpace)
	head = runeTrimRight(head, "-*+")
	head = runeTrimRightFunc(head, isPySpace)
	if string(head) == "" {
		return question, false
	}
	return string(head), true
}

// runeTrimRight strips every trailing rune in cutset, like str.rstrip(cutset).
func runeTrimRight(runes []rune, cutset string) []rune {
	end := len(runes)
	for end > 0 && strings.ContainsRune(cutset, runes[end-1]) {
		end--
	}
	return runes[:end]
}

// runeTrimRightFunc strips every trailing rune the predicate accepts, like
// str.rstrip() with no argument does for Python whitespace.
func runeTrimRightFunc(runes []rune, isCut func(rune) bool) []rune {
	end := len(runes)
	for end > 0 && isCut(runes[end-1]) {
		end--
	}
	return runes[:end]
}

// NormalizeDifficulty maps the model's difficulty onto the badge values, or
// drops it. An unrecognised value is discarded rather than rejected: a
// mislabelled difficulty must never cost the learner a question.
func NormalizeDifficulty(raw any) string {
	value := PyLower(PyStrip(pyStr(raw)))
	for _, allowed := range Difficulties {
		if value == allowed {
			return value
		}
	}
	return ""
}

// DuplicateOptionBody is the first option body that appears twice, ignoring
// case and spacing. A choice card with identical options is unanswerable: the
// learner picks the one they believe is right and is graded wrong for picking
// the twin.
func DuplicateOptionBody(options []OptionPair) string {
	seen := map[string]bool{}
	for _, option := range options {
		key := PyFold(pyCollapseWhitespace(option.Body))
		if key == "" {
			continue
		}
		if seen[key] {
			return option.Body
		}
		seen[key] = true
	}
	return ""
}

// pyCollapseWhitespace is "".join(text.split()): Python whitespace is removed
// entirely, ends included.
func pyCollapseWhitespace(text string) string {
	return strings.Join(strings.FieldsFunc(text, isPySpace), "")
}

// DecodeJSONOptions unwraps options a model sent as a JSON-encoded string.
// The schema declares options as an array, but models intermittently
// serialise the array into a string; rejecting that cost whole turns, since a
// model that sent the string once often sent it again on every retry.
func DecodeJSONOptions(rawOptions string) (any, error) {
	text := PyStrip(rawOptions)
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		if decoded, err := DecodeJSONOrdered(text); err == nil {
			switch decoded.(type) {
			case []any, *OrderedObject:
				return decoded, nil
			}
		}
	}
	return nil, errors.New(
		"mastery_quiz.options must be an array, not a string — send " +
			"[{'label': 'A', 'body': 'first answer'}, …] directly instead of " +
			"encoding it as text.")
}

// ReadChoiceOptions is the options as sent, read into {label, body} order.
// Objects — the shape this contract asks for — are read per option, each
// carrying its own label. A list of plain strings is the older, flatter
// shape: labels are inferred for the group by ParseOptions, which is
// deliberately cautious about what counts as a label ("x - 1 = 0" is not
// option X).
func ReadChoiceOptions(rawOptions any) ([]OptionPair, error) {
	if rawOptions == nil {
		return []OptionPair{}, nil
	}
	if text, isText := rawOptions.(string); isText {
		decoded, err := DecodeJSONOptions(text)
		if err != nil {
			return nil, err
		}
		rawOptions = decoded
	}
	if read, unreadable, ok := ReadOptionObjects(rawOptions); ok {
		if len(unreadable) > 0 {
			// Naming the entry matters: a model that cannot see which one was
			// unusable rewrites the whole payload the same way and fails again.
			var repr strings.Builder
			pyRepr(&repr, unreadable[0])
			return nil, fmt.Errorf(
				"mastery_quiz.options entries must each be an option — "+
					"{'label': 'A', 'body': 'first answer'} or the string "+
					"'A: first answer'; got %s.", repr.String())
		}
		return LabelledOptions(read), nil
	}
	list, isList := rawOptions.([]any)
	if !isList {
		return nil, errors.New("mastery_quiz.options must be an array of non-empty strings.")
	}
	texts := make([]string, len(list))
	for index, option := range list {
		text, isText := option.(string)
		if !isText {
			return nil, errors.New("mastery_quiz.options must be an array of non-empty strings.")
		}
		texts[index] = PyStrip(text)
		if texts[index] == "" {
			return nil, errors.New("mastery_quiz.options must contain only non-empty strings.")
		}
	}
	intended := OptionLabelIntent(texts)
	if intended != nil && !sameLabelSet(intended, CanonicalLabels(len(intended))) {
		return nil, fmt.Errorf(
			"Choice option labels must run A, B, C… with one option each; got "+
				"%s. Retry mastery_quiz with one full body per label.", pyReprOf(intended))
	}
	return ParseOptions(texts), nil
}

// sameLabelSet reports whether labels are exactly the canonical set: as many
// as expected, no repeats, and nothing outside it.
func sameLabelSet(labels []string, expected map[string]bool) bool {
	if len(labels) != len(expected) || hasDuplicate(labels) {
		return false
	}
	for _, label := range labels {
		if !expected[label] {
			return false
		}
	}
	return true
}

func pyReprOf(value any) string {
	var b strings.Builder
	pyRepr(&b, value)
	return b.String()
}

// QuizContract is the persisted quiz shape: the question type, the options in
// label order, and the expected answer as the label it resolves to.
type QuizContract struct {
	QuestionType   string
	Options        []OptionPair
	ExpectedAnswer string
}

// NormalizeQuizContract validates and canonicalises the persisted quiz shape.
// A missing question type is inferred from the actual payload: options mean
// "choice" and no options mean "short". Once a caller explicitly chooses
// "short" or "open", options are rejected instead of being silently
// discarded. Choice answers are stored as labels so the interactive card and
// deterministic grader always compare the same representation. The error
// carries the message the model is shown.
func NormalizeQuizContract(rawQuestionType, rawOptions any, expectedAnswer string) (QuizContract, error) {
	options, err := ReadChoiceOptions(rawOptions)
	if err != nil {
		return QuizContract{}, err
	}
	suppliedType := PyLower(PyStrip(pyStr(rawQuestionType)))
	if suppliedType != "" && !containsString(QuestionTypes, suppliedType) {
		return QuizContract{}, fmt.Errorf("mastery_quiz.question_type must be one of: %s.",
			strings.Join(QuestionTypes, ", "))
	}
	questionType := suppliedType
	if questionType == "" {
		if len(options) > 0 {
			questionType = "choice"
		} else {
			questionType = "short"
		}
	}
	if questionType != "choice" {
		if len(options) > 0 {
			return QuizContract{}, fmt.Errorf(
				"mastery_quiz.options cannot be used with question_type=%s; "+
					"omit options or use question_type='choice'.", pyReprOf(questionType))
		}
		return QuizContract{QuestionType: questionType, Options: []OptionPair{}, ExpectedAnswer: expectedAnswer}, nil
	}
	labels := make([]string, len(options))
	for index, option := range options {
		labels[index] = option.Label
	}
	if hasDuplicate(labels) || !sameLabelSet(labels, CanonicalLabels(len(labels))) {
		return QuizContract{}, fmt.Errorf(
			"Choice option labels must run A, B, C… with one option each; got "+
				"%s. Retry mastery_quiz with one full body per label.", pyReprOf(labels))
	}
	if duplicate := DuplicateOptionBody(options); duplicate != "" {
		return QuizContract{}, fmt.Errorf(
			"Two or more choice options have the same answer (%s), so the "+
				"learner would be shown identical choices. Retry mastery_quiz with one "+
				"distinct body per option.", pyReprOf(duplicate))
	}
	if !HasOptionBodies(options) {
		return QuizContract{}, errors.New(
			"Choice questions need full option bodies in mastery_quiz.options " +
				"(for example {'label': 'A', 'body': 'first answer'}), not only " +
				"the labels A/B/C/D — the card renders the label itself, so a bare " +
				"label leaves the learner with nothing to read.")
	}
	normalized := map[string]bool{}
	for _, option := range options {
		normalized[PyFold(pyCollapseWhitespace(option.Body))] = true
	}
	if len(normalized) != len(options) {
		return QuizContract{}, errors.New(
			"Choice option bodies must be unique; retry mastery_quiz with " +
				"distinct answer text for every option.")
	}
	resolvedExpected := ResolveAnswer(expectedAnswer, options)
	if resolvedExpected == "" {
		return QuizContract{}, errors.New(
			"Choice expected_answer must be an option label such as A/B/C/D, " +
				"or uniquely match one full option body. Retry mastery_quiz with " +
				"the correct label.")
	}
	return QuizContract{QuestionType: questionType, Options: options, ExpectedAnswer: resolvedExpected}, nil
}

func hasDuplicate(values []string) bool {
	seen := map[string]bool{}
	for _, value := range values {
		if seen[value] {
			return true
		}
		seen[value] = true
	}
	return false
}

func containsString(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

// ShuffleChoiceOptions reorders choice options so the correct answer is not
// pinned to one label. Models put the correct option first the overwhelming
// majority of the time, and the registration order is exactly what the card
// renders — so an unmixed session reads A = correct on quiz after quiz. The
// shuffle runs after validation and echo stripping, so every contract
// invariant still holds on the payload that gets persisted: bodies stay
// unique, labels are re-issued positionally, and the expected answer follows
// its body to the new label. below draws a uniform index below n (rand.Intn
// in production); nothing else in here is random, so a test can drive it.
func ShuffleChoiceOptions(options []OptionPair, expected string, below func(n int) int) ([]OptionPair, string) {
	if len(options) < 2 {
		return options, expected
	}
	expectedBody := ""
	for _, option := range options {
		if option.Label == expected {
			expectedBody = option.Body
		}
	}
	shuffled := append([]OptionPair{}, options...)
	// Fisher–Yates, drawing in the order random.Random.shuffle does.
	for i := len(shuffled) - 1; i > 0; i-- {
		j := below(i + 1)
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	}
	remapped := make([]OptionPair, len(shuffled))
	newExpected := expected
	for index, option := range shuffled {
		remapped[index] = OptionPair{Label: PositionalLabel(index), Body: option.Body}
		if option.Body == expectedBody {
			newExpected = remapped[index].Label
		}
	}
	return remapped, newExpected
}
