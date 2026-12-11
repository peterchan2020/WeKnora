package mastery

// Replay of the differential fixtures the minimal mastery loop is built from:
// the exact grader, the judge's instruction and reply parsing, the answer
// cards, the quiz contract, the status snapshot and the outline validators.
// Each fixture was produced by the upstream Python engine (see
// testdata/generate_cases.py); these tests run the Go port on the same inputs.

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func goldenObject(t *testing.T, name string) map[string]any {
	t.Helper()
	return parseFixtureJSON(t, loadGolden(t, name)).(map[string]any)
}

// fixtureEntries returns a fixture array as one document per entry.
func fixtureEntries(t *testing.T, list any) []map[string]any {
	t.Helper()
	items, ok := list.([]any)
	require.True(t, ok, "expected an array, got %T", list)
	entries := make([]map[string]any, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		require.True(t, ok, "expected an object, got %T", item)
		entries = append(entries, entry)
	}
	return entries
}

// decodeFixture reads a fixture document into a typed value.
func decodeFixture(t *testing.T, doc any, target any) {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, target))
}

// orderedFixture reads a fixture document the way a tool argument arrives
// from the model: objects keep their key order and numbers their literal form.
func orderedFixture(t *testing.T, doc any) any {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	value, err := DecodeJSONOrdered(string(data))
	require.NoError(t, err)
	return value
}

// numberedFixture reads a fixture document as model JSON that carries no
// order-sensitive object: plain maps, and numbers in their literal form.
func numberedFixture(t *testing.T, doc any) any {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	require.NoError(t, decoder.Decode(&value))
	return value
}

// fixtureOptions reads an option map, in the order it was written.
func fixtureOptions(t *testing.T, doc any) []OptionPair {
	t.Helper()
	pairs := []OptionPair{}
	if doc == nil {
		return pairs
	}
	object, ok := orderedFixture(t, doc).(*OrderedObject)
	require.True(t, ok, "expected an option map, got %T", doc)
	object.Range(func(key string, value any) {
		pairs = append(pairs, OptionPair{Label: key, Body: pyStr(orderedFixture(t, value))})
	})
	return pairs
}

// fixturePairs reads a fixture list of {label, body} objects.
func fixturePairs(t *testing.T, list []any) []OptionPair {
	t.Helper()
	pairs := make([]OptionPair, 0, len(list))
	for _, item := range list {
		entry := item.(map[string]any)
		pairs = append(pairs, OptionPair{
			Label: entry["label"].(string), Body: entry["body"].(string),
		})
	}
	return pairs
}

func pairsDocument(pairs []OptionPair) []map[string]string {
	document := make([]map[string]string, 0, len(pairs))
	for _, pair := range pairs {
		document = append(document, map[string]string{"label": pair.Label, "body": pair.Body})
	}
	return document
}

func fixtureQuestion(t *testing.T, doc any) *PendingQuestion {
	t.Helper()
	question := &PendingQuestion{}
	decodeFixture(t, doc, question)
	return question
}

func fixtureString(field map[string]any, key string) string {
	return pyStr(field[key])
}

func fixtureBool(field map[string]any, key string) bool {
	value, _ := field[key].(bool)
	return value
}

// fixtureBoolDefault reads a flag the fixture left out when it held the default.
func fixtureBoolDefault(field map[string]any, key string, fallback bool) bool {
	if value, ok := field[key].(bool); ok {
		return value
	}
	return fallback
}

func fixtureOptionalBool(field map[string]any, key string) *bool {
	if value, ok := field[key].(bool); ok {
		return &value
	}
	return nil
}

func fixtureOptionalFloat(field map[string]any, key string) *float64 {
	if value, ok := field[key].(float64); ok {
		return &value
	}
	return nil
}

// fixtureError is the failure a fixture step recorded: the Go type it maps
// to, with upstream's message verbatim.
func fixtureError(t *testing.T, doc map[string]any, err error) {
	t.Helper()
	require.Error(t, err, "expected %q", doc["message"])
	switch doc["error"] {
	case "TopicGenerationError":
		var outline *OutlineError
		require.ErrorAs(t, err, &outline)
	case "ObjectiveRelationError":
		var relation *RelationError
		require.ErrorAs(t, err, &relation)
	default:
		t.Fatalf("no Go type for %s", doc["error"])
	}
	require.EqualError(t, err, doc["message"].(string))
}

func TestExactVerdictGolden(t *testing.T) {
	fixture := goldenObject(t, "exact_cases.json")
	questions := map[string]any{}
	decodeFixture(t, fixture["questions"], &questions)
	contracts := fixture["contract"].(map[string]any)
	for name, doc := range questions {
		question := fixtureQuestion(t, doc)
		requireJSONEqual(t, name+".contract", contracts[name],
			toComparableDocument(t, QuestionContract(question)))
	}
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["question"].(string)
		question := fixtureQuestion(t, questions[name])
		for _, row := range entry["answers"].([]any) {
			pair := row.([]any)
			answer, _ := pair[0].(string)
			verdict, err := ExactVerdict(question, answer)
			require.NoError(t, err)
			if pair[1] == nil {
				// Nothing is settled without the judge.
				require.Nil(t, verdict, "%s: %q", name, answer)
				continue
			}
			require.NotNil(t, verdict, "%s: %q", name, answer)
			fields := pair[1].([]any)
			require.Equal(t, fields[0], string(verdict.Result), "%s: %q result", name, answer)
			require.Equal(t, fields[1], verdict.Confidence, "%s: %q confidence", name, answer)
			require.Equal(t, fields[2], verdict.Feedback, "%s: %q feedback", name, answer)
			require.Equal(t, fields[3], verdict.ReferenceAnswer, "%s: %q reference", name, answer)
			require.Equal(t, fields[4], verdict.Missing, "%s: %q missing", name, answer)
		}
	}
	for index, entry := range fixtureEntries(t, fixture["scopes"]) {
		items := []map[string]any{}
		decodeFixture(t, entry["items"], &items)
		require.Equal(t, entry["scope"], EvidenceScope(items), "scopes[%d]", index)
	}
}

func TestJudgeGolden(t *testing.T) {
	fixture := goldenObject(t, "judge_cases.json")
	instructions := fixture["instructions"].([]any)
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			items := []JudgeItem{}
			decodeFixture(t, entry["items"], &items)
			err := CheckJudgeItems(items)
			if entry["request"] == nil {
				// Too few or too many answers: refused before any request.
				var unavailable *AssessmentUnavailableError
				require.ErrorAs(t, err, &unavailable)
				require.Equal(t, entry["message"], unavailable.Reason)
				return
			}
			require.NoError(t, err)
			request := entry["request"].(map[string]any)
			require.Equal(t,
				instructions[int(request["instruction"].(float64))], JudgeInstruction(items))
			if request["payload"] != nil {
				requireJSONEqual(t, "payload", request["payload"],
					toComparableDocument(t, PublicJudgeItems(items)))
			}
			// The request carries every source page and image part of the batch.
			sources := []any{}
			images := []any{}
			for _, item := range items {
				evidence, _ := item["source_evidence"].(map[string]any)
				if list, ok := evidence["sources"].([]any); ok {
					sources = append(sources, list...)
				}
				if parts, ok := item["_visual_images"].([]any); ok {
					images = append(images, parts...)
				}
			}
			requireJSONEqual(t, "sources", request["sources"], toComparableDocument(t, sources))
			requireJSONEqual(t, "native_images", request["native_images"], toComparableDocument(t, images))

			verdicts, err := ParseJudgeVerdicts(entry["reply"], items)
			requireGoldenVerdicts(t, entry, verdicts, err)
		})
	}
}

// requireGoldenVerdicts checks a parsed judge reply against its fixture entry:
// the verdicts, each with the receipt a grade is built from, or the one
// message a reply that rules nothing fails with.
func requireGoldenVerdicts(t *testing.T, entry map[string]any,
	verdicts map[string]*Verdict, err error,
) {
	t.Helper()
	if entry["verdicts"] == nil {
		var unavailable *AssessmentUnavailableError
		require.ErrorAs(t, err, &unavailable)
		require.Equal(t, entry["message"], unavailable.Reason)
		return
	}
	require.NoError(t, err)
	expected := entry["verdicts"].(map[string]any)
	require.Len(t, verdicts, len(expected))
	for questionID, doc := range expected {
		verdict := verdicts[questionID]
		require.NotNil(t, verdict, questionID)
		parts := doc.(map[string]any)
		requireJSONEqual(t, questionID+".verdict", parts["verdict"],
			toComparableDocument(t, verdict))
		requireJSONEqual(t, questionID+".receipt", parts["receipt"],
			toComparableDocument(t, verdict.Receipt()))
	}
}

// TestJudgeReadsAModelReply is the judge over the golden replies as a model
// writes them: its reasoning first, the JSON in prose after. A reply read
// back from that text is an object keeping its key order at every depth, and
// must rule exactly as the document in the fixture does.
func TestJudgeReadsAModelReply(t *testing.T) {
	fixture := goldenObject(t, "judge_cases.json")
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		if _, isObject := entry["reply"].(map[string]any); !isObject {
			continue
		}
		t.Run(name, func(t *testing.T) {
			items := []JudgeItem{}
			decodeFixture(t, entry["items"], &items)
			data, err := json.Marshal(entry["reply"])
			require.NoError(t, err)
			reply := "<think>{\"draft\": true}</think>\nHere is my assessment:\n```json\n" +
				string(data) + "\n```"
			value, found := FirstJSONValue(reply)
			require.True(t, found)
			_, isObject := value.(*OrderedObject)
			require.True(t, isObject, "the reply's object, got %T", value)

			verdicts, err := ParseJudgeVerdicts(value, items)
			requireGoldenVerdicts(t, entry, verdicts, err)
		})
	}
}

func TestQuestionCardGolden(t *testing.T) {
	fixture := goldenObject(t, "card_cases.json")
	questions := map[string]any{}
	decodeFixture(t, fixture["questions"], &questions)

	progress := &LearningProgress{}
	decodeFixture(t, fixture["attempts_progress"], progress)
	for _, entry := range fixtureEntries(t, fixture["attempts"]) {
		kpID := fixtureString(entry, "kp_id")
		attempt := AttemptNumber(progress, kpID)
		require.Equal(t, entry["attempt"], float64(attempt), "attempt for %q", kpID)
	}

	for _, entry := range fixtureEntries(t, fixture["cards"]) {
		name := entry["name"].(string)
		doc := questions[name]
		if name == "group" {
			doc = fixture["group"]
		}
		card := BuildQuestionCard(fixtureQuestion(t, doc), entry["objective_name"].(string),
			int(entry["attempt"].(float64)))
		requireJSONEqual(t, name+".card", entry["card"], toComparableDocument(t, card))
	}

	for _, entry := range fixtureEntries(t, fixture["grades"]) {
		params := entry["params"].(map[string]any)
		result := BuildGradeResult(GradeResultParams{
			QuestionID:    fixtureString(params, "question_id"),
			IsCorrect:     fixtureOptionalBool(params, "is_correct"),
			LearnerAnswer: fixtureString(params, "learner_answer"),
			CorrectLabel:  fixtureString(params, "correct_label"),
			ChoiceOptions: fixtureOptions(t, params["choice_options"]),
			Explanation:   fixtureString(params, "explanation"),
			Result:        fixtureString(params, "result"),
			Independent:   fixtureOptionalBool(params, "independent"),
			// final and needs_clarification default to true and false upstream.
			Final:              fixtureBoolDefault(params, "final", true),
			NeedsClarification: fixtureBool(params, "needs_clarification"),
			Feedback:           fixtureString(params, "feedback"),
			Confidence:         fixtureOptionalFloat(params, "confidence"),
		})
		requireJSONEqual(t, entry["name"].(string), entry["result"],
			toComparableDocument(t, result))
	}
}

func TestQuizContractGolden(t *testing.T) {
	fixture := goldenObject(t, "quiz_cases.json")

	for _, entry := range fixtureEntries(t, fixture["contracts"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			// An option map reads in the order the fixture wrote it.
			rawOptions := orderedFixture(t, entry["raw_options"])
			if pairs, ok := entry["raw_options_pairs"].([]any); ok {
				object := &OrderedObject{Values: map[string]any{}}
				for _, pair := range pairs {
					fields := pair.([]any)
					label := fields[0].(string)
					object.Keys = append(object.Keys, label)
					object.Values[label] = orderedFixture(t, fields[1])
				}
				rawOptions = object
			}
			rawType := orderedFixture(t, entry["raw_question_type"])

			contract, err := NormalizeQuizContract(rawType, rawOptions, entry["expected_answer"].(string))
			if entry["result"] == nil {
				require.EqualError(t, err, entry["message"].(string))
			} else {
				require.NoError(t, err)
				requireJSONEqual(t, "contract", entry["result"], toComparableDocument(t, map[string]any{
					"question_type":   contract.QuestionType,
					"options":         pairsDocument(contract.Options),
					"expected_answer": contract.ExpectedAnswer,
				}))
			}

			read, err := ReadChoiceOptions(rawOptions)
			if entry["read_error"] != nil {
				require.EqualError(t, err, entry["read_error"].(map[string]any)["message"].(string))
			} else {
				require.NoError(t, err)
				requireJSONEqual(t, "read", entry["read"], toComparableDocument(t, pairsDocument(read)))
			}

			options, unreadable, ok := ReadOptionObjects(rawOptions)
			if entry["objects"] == nil {
				require.False(t, ok, "plain strings are left to ParseOptions")
				return
			}
			require.True(t, ok)
			expected := entry["objects"].([]any)
			requireJSONEqual(t, "objects", expected[0], toComparableDocument(t, pairsDocument(options)))
			if unreadable == nil {
				unreadable = []any{}
			}
			requireJSONEqual(t, "unreadable", expected[1], toComparableDocument(t, unreadable))
		})
	}

	for index, entry := range fixtureEntries(t, fixture["echoes"]) {
		question := entry["question"].(string)
		stripped, echoed := StripEchoedOptions(question, fixtureOptions(t, entry["options"]))
		result := entry["result"].([]any)
		require.Equal(t, result[0], stripped, "echoes[%d] %q", index, question)
		require.Equal(t, result[1], echoed, "echoes[%d] %q", index, question)
	}

	for index, entry := range fixtureEntries(t, fixture["difficulties"]) {
		require.Equal(t, entry["result"], NormalizeDifficulty(orderedFixture(t, entry["value"])),
			"difficulties[%d]", index)
	}

	for index, entry := range fixtureEntries(t, fixture["duplicates"]) {
		pairs := []OptionPair{}
		for _, pair := range entry["options"].([]any) {
			label := pair.([]any)
			pairs = append(pairs, OptionPair{
				Label: label[0].(string), Body: pyStr(orderedFixture(t, label[1])),
			})
		}
		require.Equal(t, entry["result"], DuplicateOptionBody(pairs), "duplicates[%d]", index)
	}

	for index, entry := range fixtureEntries(t, fixture["decoded"]) {
		decoded, err := DecodeJSONOptions(entry["text"].(string))
		if entry["result"] == nil {
			require.EqualError(t, err, entry["message"].(string), "decoded[%d]", index)
			continue
		}
		require.NoError(t, err)
		requireJSONEqual(t, entry["text"].(string), entry["result"], toComparableDocument(t, decoded))
	}

	labelled := LabelledOptions([]OptionPair{
		{Label: "", Body: "one"},
		{Label: "C", Body: "two"},
		{Label: "", Body: "three"},
	})
	requireJSONEqual(t, "labelled", fixture["labelled"], toComparableDocument(t, pairsDocument(labelled)))

	for _, entry := range fixtureEntries(t, fixture["shuffles"]) {
		name := entry["name"].(string)
		draws := entry["draws"].([]any)
		next := 0
		// The scripted draws stand in for random.Random._randbelow.
		below := func(n int) int {
			require.Less(t, next, len(draws), "%s: draw %d", name, next)
			draw := int(draws[next].(float64))
			next++
			require.Less(t, draw, n, "%s: draw %d", name, next-1)
			return draw
		}
		options := fixturePairs(t, entry["options"].([]any))
		shuffled, newExpected := ShuffleChoiceOptions(options, entry["expected"].(string), below)
		require.Equal(t, len(draws), next, "%s: draws used", name)
		require.Equal(t, options, fixturePairs(t, entry["options"].([]any)), "%s: input reordered", name)
		requireJSONEqual(t, name+".result", entry["result"], toComparableDocument(t, pairsDocument(shuffled)))
		require.Equal(t, entry["new_expected"], newExpected, name+".new_expected")
	}
}

func TestStatusGolden(t *testing.T) {
	fixture := goldenObject(t, "status_cases.json")
	now := fixture["now"].(float64)
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			progress := &LearningProgress{}
			decodeFixture(t, entry["progress"], progress)
			var active *Interaction
			if entry["active"] != nil {
				active = &Interaction{}
				decodeFixture(t, entry["active"], active)
			}
			identityDoc := entry["identity"].(map[string]any)
			identity := StatusIdentity{
				PathID:   identityDoc["path_id"].(string),
				PathName: identityDoc["path_name"].(string),
				Goal:     identityDoc["goal"].(string),
				Sources:  []map[string]any{},
			}
			decodeFixture(t, identityDoc["sources"], &identity.Sources)

			options := StatusOptions{Now: now, SessionID: entry["session_id"].(string)}
			payload := StatusPayload(progress, identity, active, options)
			requireJSONEqual(t, "payload", entry["payload"], toComparableDocument(t, payload))
			// The snapshot is taken of the payload this port produced, not of
			// the fixture's copy.
			compact := CompactStatus(payload)
			requireJSONEqual(t, "compact", entry["compact"], toComparableDocument(t, compact))
			brief := WorkingBrief(payload, progress, now, entry["focus_id"].(string))
			requireJSONEqual(t, "working_brief", entry["working_brief"], toComparableDocument(t, brief))
			requireJSONEqual(t, "brief_compact", entry["brief_compact"],
				toComparableDocument(t, CompactStatus(brief)))
			if fields, ok := entry["compact_fields"].(map[string]any); ok {
				for field, expected := range fields {
					requireJSONEqual(t, field, expected,
						toComparableDocument(t, CompactField(field, payload[field])))
				}
			}
		})
	}
}

func TestOutlineGolden(t *testing.T) {
	fixture := goldenObject(t, "outline_cases.json")
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			// The route arrives as model JSON: numbers keep their literals.
			raw := numberedFixture(t, entry["raw"]).([]any)
			options := MaterializeOptions{Strict: entry["strict"].(bool)}
			if entry["module_limit"] != nil {
				options.ModuleLimit = int(entry["module_limit"].(float64))
			}
			if entry["existing_module_ids"] != nil {
				decodeFixture(t, entry["existing_module_ids"], &options.ExistingModuleIDs)
			}
			if entry["existing_objective_ids"] != nil {
				decodeFixture(t, entry["existing_objective_ids"], &options.ExistingObjectiveIDs)
			}
			if entry["existing_objective_counts"] != nil {
				decodeFixture(t, entry["existing_objective_counts"], &options.ExistingObjectiveCount)
			}
			newIDs := []string{}
			decodeFixture(t, entry["new_ids"], &newIDs)
			allocated := 0
			// The ids upstream drew, in the order its allocator drew them.
			options.NewID = func(prefix string, reserved map[string]bool) string {
				require.Less(t, allocated, len(newIDs), "new id under %s", prefix)
				require.False(t, reserved[newIDs[allocated]])
				reserved[newIDs[allocated]] = true
				allocated++
				return newIDs[allocated-1]
			}
			discarded := []DiscardedModule{}
			options.Discarded = &discarded

			modules, err := MaterializeModules("draft", raw, options)
			if entry["error"] != nil {
				fixtureError(t, entry, err)
				require.Equal(t, len(newIDs), allocated, "ids drawn before the error")
				requireJSONEqual(t, "discarded", entry["discarded"],
					toComparableDocument(t, discarded))
				return
			}
			require.NoError(t, err)
			require.Equal(t, len(newIDs), allocated, "ids allocated")
			requireJSONEqual(t, "modules", entry["modules"], toComparableDocument(t, modules))
			requireJSONEqual(t, "discarded", entry["discarded"], toComparableDocument(t, discarded))
		})
	}

	for _, entry := range fixtureEntries(t, fixture["relations"]) {
		name := entry["name"].(string)
		t.Run("relations/"+name, func(t *testing.T) {
			modules := []*LearningModule{}
			decodeFixture(t, entry["input"], &modules)
			err := ValidateObjectiveRelations(modules, toStrings(t, entry["sources"]))
			if entry["error"] != nil {
				fixtureError(t, entry, err)
				return
			}
			require.NoError(t, err)
			// The id lists are normalized in place.
			requireJSONEqual(t, "modules", entry["modules"], toComparableDocument(t, modules))
		})
	}
}

func TestGraphCommunitiesGolden(t *testing.T) {
	fixture := goldenObject(t, "communities_cases.json")

	for _, entry := range fixtureEntries(t, fixture["landmarks"]) {
		title := entry["title"].(string)
		require.Equal(t, entry["result"], GraphLandmarkTitle(title), "landmark %q", title)
	}

	for _, entry := range fixtureEntries(t, fixture["communities"]) {
		name := entry["name"].(string)
		var neighbors [][]int
		decodeFixture(t, entry["neighbors"], &neighbors)
		require.Equal(t, entry["result"], toComparableDocument(t, GraphCommunities(neighbors)),
			"communities %s", name)
	}

	for _, entry := range fixtureEntries(t, fixture["anchors"]) {
		name := entry["name"].(string)
		t.Run(name, func(t *testing.T) {
			slugs := []string{}
			decodeFixture(t, entry["slugs"], &slugs)
			adjacency := map[string][]string{}
			decodeFixture(t, entry["adjacency"], &adjacency)
			pages := map[string]GraphPage{}
			for slug, doc := range entry["pages"].(map[string]any) {
				fields, _ := doc.(map[string]any)
				pageType, _ := fields["page_type"].(string)
				title, _ := fields["title"].(string)
				pages[slug] = GraphPage{PageType: pageType, Title: title}
			}
			requireJSONEqual(t, "anchors", entry["anchors"],
				toComparableDocument(t, SelectGraphAnchors(slugs, adjacency, pages)))
		})
	}
}

// What a model's reply yields as JSON, read as the upstream reader reads it.
func TestFirstJSONValueGolden(t *testing.T) {
	fixture := goldenObject(t, "reply_cases.json")
	for _, entry := range fixtureEntries(t, fixture["cases"]) {
		name, text := entry["name"].(string), entry["text"].(string)
		t.Run(name, func(t *testing.T) {
			value, found := FirstJSONValue(text)
			require.Equal(t, entry["found"], found, "text: %q", text)
			if found {
				requireJSONEqual(t, "value", entry["value"], toComparableDocument(t, value))
			}
		})
	}
}

func toStrings(t *testing.T, list any) []string {
	t.Helper()
	values := []string{}
	decodeFixture(t, list, &values)
	return values
}
