package v6

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

func TestReplaySplitProperty(t *testing.T) {
	property := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		chain := newTestChain(t)
		count := r.Intn(6)
		for i := 0; i < count; i++ {
			at := chain.nextAt()
			hint := Hint{
				ID: fmt.Sprintf("h-%d", i), ProjectID: chain.project.ID, Author: "operator",
				Body: SealText(chain.redactor, fmt.Sprintf("hint %d", i)), State: HintActive, CreatedAt: at,
			}
			chain.append(EventHintCreated, fmt.Sprintf("c-hint-%d", i), "operator", HintCreatedPayload{Hint: hint})
		}
		full, err := Replay(chain.events)
		if err != nil {
			t.Logf("replay full: %v", err)
			return false
		}
		split := r.Intn(len(chain.events) + 1)
		incremental := NewProjection()
		for _, event := range chain.events[:split] {
			if err := incremental.Apply(event); err != nil {
				t.Logf("apply prefix: %v", err)
				return false
			}
		}
		for _, event := range chain.events[split:] {
			if err := incremental.Apply(event); err != nil {
				t.Logf("apply suffix: %v", err)
				return false
			}
		}
		if !reflect.DeepEqual(full, incremental) {
			t.Logf("projection mismatch at split %d", split)
			return false
		}
		fullDigest, err := full.Digest()
		if err != nil {
			return false
		}
		incrementalDigest, err := incremental.Digest()
		if err != nil {
			return false
		}
		return fullDigest == incrementalDigest
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatal(err)
	}
}
