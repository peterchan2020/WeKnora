package agent

/*
Lossless sharing of repeated mastery state inside one model request.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70
(v1.7.5): deeptutor/capabilities/mastery/history.py (share_mastery_history).
Only the tool-result part is ported: a status snapshot is kept whole with the
turn that read it (see TurnOpening), and there are no archive reads to
reference.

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
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/models/chat"
)

// This is a request projection, not session compaction: the history it reads
// is left as it is, and no message is removed from the request. A status read
// that repeats state an earlier result already carried in full goes out as a
// reference to that result, so a long tutoring session does not pay for the
// same map twice. Recomputed on every call, so a reference never outlives the
// result it points at.

// masteryStateMinRunes is how far a value must reach before a reference to it
// is the shorter text: small values cost less verbatim than a locator and the
// notice that explains it.
const masteryStateMinRunes = 512

// masteryStateFields are the mastery_status payload fields that hold state a
// later read repeats exactly.
var masteryStateFields = []string{"map", "learning_stages", "sources"}

// masterySameValueKey marks a shared value in a tool result;
// mastery.StateReferenceNotice says how the model reads it.
const masterySameValueKey = "$mastery_same_value"

// stateAnchor is where the full value a reference names was sent: the tool
// result, and the pointer to the value inside it.
type stateAnchor struct {
	toolCallID string
	pointer    string
}

// tutorsMastery reports a run with the tutor's status tool mounted: the one
// whose requests carry the state shareMasteryState references, and whose
// prompt (mastery.StatusGuide) says how a reference is read.
func (e *AgentEngine) tutorsMastery() bool {
	if e.toolRegistry == nil {
		return false
	}
	_, err := e.toolRegistry.GetTool(agenttools.ToolMasteryStatus)
	return err == nil
}

// shareMasteryState projects the conversation a tutor run is about to send.
// Inside mastery_status results, a value that repeats exactly — at 512
// characters or more — one an earlier result carried in full is replaced by a
// reference to it. The first occurrence stays whole and is what later ones
// point at; a reference never points at another reference. Nothing is added or
// removed, so turn boundaries and the tool protocol are unchanged, and a result
// whose call id names more than one call or result in this request is left
// alone. The messages handed in are not changed.
func shareMasteryState(messages []chat.Message) []chat.Message {
	calls := make(map[string]int)
	results := make(map[string]int)
	for i := range messages {
		for _, call := range messages[i].ToolCalls {
			calls[call.ID]++
		}
		if messages[i].Role == "tool" {
			results[messages[i].ToolCallID]++
		}
	}
	// A result is read through the call it answers; an id that does not name
	// exactly one of each is not one to point at.
	statusResults := make(map[string]bool)
	for i := range messages {
		for _, call := range messages[i].ToolCalls {
			if call.Function.Name == agenttools.ToolMasteryStatus &&
				calls[call.ID] == 1 && results[call.ID] == 1 {
				statusResults[call.ID] = true
			}
		}
	}
	if len(statusResults) == 0 {
		return messages
	}

	// Anchors are met in order, so a message's projection depends only on what
	// precedes it and appending messages never rewrites a prefix already sent.
	anchors := make(map[string]stateAnchor)
	var out []chat.Message
	for i := range messages {
		if messages[i].Role != "tool" || !statusResults[messages[i].ToolCallID] {
			continue
		}
		content, changed := sharedStatusContent(messages[i].Content, messages[i].ToolCallID, anchors)
		if !changed {
			continue
		}
		if out == nil {
			out = append([]chat.Message(nil), messages...)
		}
		out[i].Content = content
	}
	if out == nil {
		return messages
	}
	return out
}

// sharedStatusContent is one mastery_status result with its repeated state
// referenced, and whether anything in it was. A result that is not a JSON
// object, or that already holds a reference, is never rewritten.
func sharedStatusContent(content, callID string, anchors map[string]stateAnchor) (string, bool) {
	if strings.Contains(content, strconv.Quote(masterySameValueKey)) {
		return content, false
	}
	payload := map[string]any{}
	decoder := json.NewDecoder(strings.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return content, false
	}
	changed := false
	for _, field := range masteryStateFields {
		value, ok := payload[field]
		if !ok {
			continue
		}
		projected, shared := shareStateValue(value, callID, "/"+field, anchors)
		payload[field] = projected
		changed = changed || shared
	}
	if !changed {
		return content, false
	}
	return encodeJSONText(payload), true
}

// shareStateValue projects one value: a reference when an anchor holds exactly
// it, else the value rebuilt from its children, so that a large child that
// repeats is referenced where it sits. A value left whole, and large enough,
// is the anchor for the ones after it — unless one of its children was
// referenced, since a projected parent is not a full value.
func shareStateValue(value any, callID, pointer string, anchors map[string]stateAnchor) (any, bool) {
	dict, isDict := value.(map[string]any)
	list, isList := value.([]any)
	if !isDict && !isList {
		return value, false
	}
	encoded := encodeJSONText(value)
	size := utf8.RuneCountInString(encoded)
	if size >= masteryStateMinRunes {
		if anchor, ok := anchors[encoded]; ok {
			reference := map[string]any{masterySameValueKey: map[string]any{
				"tool_call_id": anchor.toolCallID, "pointer": anchor.pointer,
			}}
			if utf8.RuneCountInString(encodeJSONText(reference)) < size {
				return reference, true
			}
		}
	}

	changed := false
	if isDict {
		out := make(map[string]any, len(dict))
		for key, child := range dict {
			projected, shared := shareStateValue(child, callID, pointer+"/"+statePointerToken(key), anchors)
			out[key] = projected
			changed = changed || shared
		}
		value = out
	} else {
		out := make([]any, len(list))
		for index, child := range list {
			projected, shared := shareStateValue(child, callID, fmt.Sprintf("%s/%d", pointer, index), anchors)
			out[index] = projected
			changed = changed || shared
		}
		value = out
	}
	if !changed && size >= masteryStateMinRunes {
		if _, ok := anchors[encoded]; !ok {
			anchors[encoded] = stateAnchor{toolCallID: callID, pointer: pointer}
		}
	}
	return value, changed
}

// statePointerToken is a key as a JSON pointer names it: nothing in a key can
// be mistaken for the pointer's own separators.
func statePointerToken(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

// encodeJSONText is a value as the compact JSON text two of them are compared
// by: keys sorted, characters as they are, numbers as they were written.
func encodeJSONText(value any) string {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return ""
	}
	return strings.TrimSuffix(text.String(), "\n")
}
