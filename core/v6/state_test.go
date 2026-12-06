package v6

import (
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

func TestProjectTransitionProperty(t *testing.T) {
	states := []ProjectStatus{"", ProjectActive, ProjectStopped, ProjectCompleted}
	allowed := map[[2]ProjectStatus]bool{
		{"", ProjectActive}:                true,
		{ProjectActive, ProjectStopped}:    true,
		{ProjectActive, ProjectCompleted}:  true,
		{ProjectCompleted, ProjectStopped}: true,
		{ProjectCompleted, ProjectActive}:  true,
		{ProjectStopped, ProjectActive}:    true,
	}
	property := func(from, to uint) bool {
		f := states[int(from%uint(len(states)))]
		ts := states[int(to%uint(len(states)))]
		err := ValidateProjectTransition(f, ts)
		return (err == nil) == allowed[[2]ProjectStatus{f, ts}]
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
}

func TestProjectTransitionCauseProperty(t *testing.T) {
	causes := []EventType{
		EventProjectCreated, EventProjectCompleted, EventProjectStopped,
		EventProjectResumed, EventProjectReopened,
	}
	states := []ProjectStatus{"", ProjectActive, ProjectStopped, ProjectCompleted}
	property := func(from, to, cause uint) bool {
		f := states[int(from%uint(len(states)))]
		ts := states[int(to%uint(len(states)))]
		typ := causes[int(cause%uint(len(causes)))]
		err := ValidateProjectEventTransition(f, ts, typ)
		if err != nil {
			return true
		}
		switch typ {
		case EventProjectCreated:
			return f == "" && ts == ProjectActive
		case EventProjectCompleted:
			return f == ProjectActive && ts == ProjectCompleted
		case EventProjectStopped:
			return (f == ProjectActive || f == ProjectCompleted) && ts == ProjectStopped
		case EventProjectResumed:
			return f == ProjectStopped && ts == ProjectActive
		case EventProjectReopened:
			return f == ProjectCompleted && ts == ProjectActive
		default:
			return false
		}
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
}

func TestIntentTransitionProperty(t *testing.T) {
	states := []IntentState{"", IntentOpen, IntentClaimed, IntentConcluded, IntentReleased, IntentSuperseded}
	allowed := map[[2]IntentState]bool{
		{"", IntentOpen}:                    true,
		{IntentOpen, IntentClaimed}:         true,
		{IntentOpen, IntentReleased}:        true,
		{IntentClaimed, IntentOpen}:         true,
		{IntentClaimed, IntentConcluded}:    true,
		{IntentClaimed, IntentReleased}:     true,
		{IntentConcluded, IntentSuperseded}: true,
	}
	property := func(from, to uint) bool {
		f := states[int(from%uint(len(states)))]
		ts := states[int(to%uint(len(states)))]
		err := ValidateIntentTransition(f, ts)
		return (err == nil) == allowed[[2]IntentState{f, ts}]
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 2000}); err != nil {
		t.Fatal(err)
	}
}

func TestHintTransitionProperty(t *testing.T) {
	states := []HintState{"", HintActive, HintWithdrawn}
	allowed := map[[2]HintState]bool{
		{"", HintActive}:            true,
		{HintActive, HintWithdrawn}: true,
	}
	property := func(from, to uint) bool {
		f := states[int(from%uint(len(states)))]
		ts := states[int(to%uint(len(states)))]
		err := ValidateHintTransition(f, ts)
		return (err == nil) == allowed[[2]HintState{f, ts}]
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownStatesFailClosed(t *testing.T) {
	values := []string{"", "bogus"}
	for _, value := range values {
		if value == "" {
			continue
		}
		if ValidateProjectTransition("active", ProjectStatus(value)) == nil {
			t.Fatalf("project state %q accepted", value)
		}
		if ValidateIntentTransition("open", IntentState(value)) == nil {
			t.Fatalf("intent state %q accepted", value)
		}
		if ValidateHintTransition("active", HintState(value)) == nil {
			t.Fatalf("hint state %q accepted", value)
		}
	}
}

type projectStatusGenerator struct{}

func (projectStatusGenerator) Generate(r *rand.Rand, _ int) reflect.Value {
	values := []ProjectStatus{ProjectActive, ProjectStopped, ProjectCompleted}
	return reflect.ValueOf(values[r.Intn(len(values))])
}
