package automation

import (
	"strings"
	"testing"
	"time"
)

// A review's note does not tell the tutor nobody is watching and to finish
// the task — read as a reason to sum the review up instead of posing it. It
// says the learner will come to answer, and still dates the run as the
// unattended note does.
func TestReviewRunNoteLeavesTheTurnToTheLearner(t *testing.T) {
	at := time.Date(2026, 12, 16, 7, 35, 56, 0, time.UTC)
	note := ReviewRunNote("精通之路复习 · 线性代数", at, time.UTC)
	if !strings.Contains(note, `"精通之路复习 · 线性代数"`) || !strings.Contains(note, "2026-12-16T07:35:56Z") {
		t.Fatalf("the note does not name the review and when it fired: %s", note)
	}
	for _, unattended := range []string{"No user is watching", "finish the task"} {
		if strings.Contains(note, unattended) {
			t.Fatalf("a review's note says %q: %s", unattended, note)
		}
	}
	for _, asked := range []string{"mastery_quiz", "answer there"} {
		if !strings.Contains(note, asked) {
			t.Fatalf("the note does not say %q: %s", asked, note)
		}
	}
	if unattended := RunNote("daily", at, nil); !strings.Contains(unattended, "No user is watching") {
		t.Fatalf("a run of any other automation is still told nobody is watching: %s", unattended)
	}
}
