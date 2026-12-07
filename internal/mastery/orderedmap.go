package mastery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

/*
Insertion-ordered map for repetition states.

Python dicts preserve insertion order, and the review-queue construction
iterates the repetition-states dict: when two tasks tie on the sort key, the
queue keeps dict insertion order. Go maps iterate randomly, so the port keeps
the order explicitly. JSON round-trips preserve document key order.

Ported for DeepTutor (https://github.com/HKUDS/DeepTutor), the
repetition_states field of deeptutor/learning/models.py, commit a3bbcc70b
(v1.7.5).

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

// StateMap is an insertion-ordered map from knowledge point id to its
// repetition state. Assigning to an existing key keeps its position; a fresh
// key is appended, matching Python dict semantics. The zero value is usable.
type StateMap struct {
	order  []string
	states map[string]*RepetitionState
}

func (m *StateMap) ensure() {
	if m.states == nil {
		m.states = make(map[string]*RepetitionState)
	}
}

// Get returns the state for id, and whether it was present.
func (m *StateMap) Get(id string) (*RepetitionState, bool) {
	if m == nil || m.states == nil {
		return nil, false
	}
	state, ok := m.states[id]
	return state, ok
}

// Set inserts or updates id. A new key is appended to the insertion order.
func (m *StateMap) Set(id string, state *RepetitionState) {
	m.ensure()
	if _, exists := m.states[id]; !exists {
		m.order = append(m.order, id)
	}
	m.states[id] = state
}

// SetDefault inserts state only when id is absent (Python setdefault).
func (m *StateMap) SetDefault(id string, state *RepetitionState) *RepetitionState {
	if existing, ok := m.Get(id); ok {
		return existing
	}
	m.Set(id, state)
	return state
}

// Delete removes id and its position, like dict.pop.
func (m *StateMap) Delete(id string) {
	if m == nil || m.states == nil {
		return
	}
	if _, exists := m.states[id]; !exists {
		return
	}
	delete(m.states, id)
	for i, key := range m.order {
		if key == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}

// Keys returns the insertion-ordered key list (a copy).
func (m *StateMap) Keys() []string {
	if m == nil || len(m.order) == 0 {
		return nil
	}
	keys := make([]string, len(m.order))
	copy(keys, m.order)
	return keys
}

// Len returns the number of entries.
func (m *StateMap) Len() int {
	if m == nil {
		return 0
	}
	return len(m.order)
}

// Clone deep-copies the map and its states.
func (m *StateMap) Clone() *StateMap {
	copied := &StateMap{}
	if m == nil {
		return copied
	}
	for _, id := range m.order {
		copied.Set(id, m.states[id].Clone())
	}
	return copied
}

// MarshalJSON emits the states as a JSON object preserving insertion order.
// The receiver is the value so a LearningProgress copied by value still
// serializes its states; a nil map is an empty object.
func (m StateMap) MarshalJSON() ([]byte, error) {
	if len(m.order) == 0 {
		return []byte("{}"), nil
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, id := range m.order {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		value, err := json.Marshal(m.states[id])
		if err != nil {
			return nil, err
		}
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON reads a JSON object preserving document key order. Anything
// other than an object is an error, as it is for the upstream model: silently
// accepting it would wipe every state of the path being loaded.
func (m *StateMap) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("repetition_states must be an object, not null")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	token, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return errors.New("repetition_states must be a JSON object")
	}
	m.order = nil
	m.states = nil
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return err
		}
		var state RepetitionState
		if err := dec.Decode(&state); err != nil {
			return fmt.Errorf("repetition_states[%s]: %w", key, err)
		}
		m.Set(key, &state)
	}
	if _, err = dec.Token(); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after the repetition_states object")
	}
	return nil
}
