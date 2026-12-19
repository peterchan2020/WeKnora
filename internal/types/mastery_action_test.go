package types

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// What the learner asked of a route's card is taken as the engine takes it:
// the action and the route, trimmed. Covering files names them, without the
// blank ones and forty at most — and an action that names none is no action.
func TestMasteryPathActionNormalize(t *testing.T) {
	require.Nil(t, (*MasteryPathAction)(nil).Normalize())
	for _, action := range []string{"", " ", "restart", "start-over"} {
		require.Nil(t, (&MasteryPathAction{Action: action, PathID: "path-1"}).Normalize(), action)
	}
	require.Equal(t, &MasteryPathAction{Action: MasteryPathActionStart, PathID: "path-1"},
		(&MasteryPathAction{Action: " start ", PathID: " path-1 "}).Normalize())

	for _, documents := range [][]string{nil, {}, {" ", ""}} {
		require.Nil(t, (&MasteryPathAction{
			Action: MasteryPathActionCover, PathID: "path-1", Documents: documents,
		}).Normalize(), "covering nothing asks nothing: %v", documents)
	}
	require.Equal(t, &MasteryPathAction{
		Action: MasteryPathActionCover, PathID: "path-1", Documents: []string{"Lecture 2"},
	}, (&MasteryPathAction{
		Action: "cover", PathID: " path-1 ", Documents: []string{" Lecture 2 ", " "},
	}).Normalize())

	// Going on from the route names it and nothing else.
	require.Equal(t, &MasteryPathAction{Action: MasteryPathActionContinue, PathID: "path-1"},
		(&MasteryPathAction{Action: " continue ", PathID: " path-1 "}).Normalize())

	names := make([]string, 0, 45)
	for i := range 45 {
		names = append(names, fmt.Sprintf("doc-%02d", i))
	}
	kept := MasteryCoverDocuments(names)
	require.Len(t, kept, MasteryMaxCoverDocuments)
	require.Equal(t, "doc-39", kept[MasteryMaxCoverDocuments-1], "the first forty are taken")
	require.Equal(t, []string{"Notes.pdf", "Scans"}, MasteryCoverDocuments([]string{" Notes.pdf ", " ", "Scans"}))

	// What rides with a request carries the files, and nothing of them when
	// there are none.
	encoded, err := json.Marshal(&MasteryPathAction{Action: MasteryPathActionCover, PathID: "path-1"})
	require.NoError(t, err)
	require.Equal(t, `{"action":"cover","path_id":"path-1"}`, string(encoded))

	// Pressing the card's button with nothing written says what was pressed,
	// in the learner's language and in English.
	require.Equal(t, "我在路线卡片上点了「继续向后设计」。",
		MasteryRouteActionQuestion(MasteryPathActionContinue, "zh-CN"))
	require.Equal(t, `I pressed "Go on from this route" on the route's card.`,
		MasteryRouteActionQuestion(MasteryPathActionContinue, "en-US"))
}
