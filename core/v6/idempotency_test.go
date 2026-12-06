package v6

import (
	"fmt"
	"testing"
	"testing/quick"
)

func TestCommandIdempotencyProperty(t *testing.T) {
	property := func(seed uint64) bool {
		commandID := fmt.Sprintf("c-%d", seed)
		index := NewCommandIndex()
		first, replayed, err := index.Observe(CommandRecord{
			CommandID: commandID, Fingerprint: testFingerprint("first"), Receipt: CommandReceipt{
				ProjectID: "p-1", EventSeq: 1, Revision: 1,
			},
		})
		if err != nil || replayed {
			t.Logf("first observe = %+v replayed=%v err=%v", first, replayed, err)
			return false
		}
		duplicate, replayed, err := index.Observe(CommandRecord{
			CommandID: commandID, Fingerprint: testFingerprint("changed"), Receipt: CommandReceipt{
				ProjectID: "p-2", EventSeq: 9, Revision: 9,
			},
		})
		if err != nil {
			t.Logf("duplicate observe: %v", err)
			return false
		}
		lookup, ok := index.Lookup(commandID)
		return replayed && duplicate == first && ok && lookup == first && index.Len() == 1
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 1000}); err != nil {
		t.Fatal(err)
	}
}

func testFingerprint(value string) string {
	fingerprint, err := CommandFingerprint(map[string]string{"value": value})
	if err != nil {
		panic(err)
	}
	return fingerprint
}

func TestCommandIndexDedupesBeforeValidatingReplay(t *testing.T) {
	index := NewCommandIndex()
	first := CommandRecord{
		CommandID: "c-1", Fingerprint: testFingerprint("first"),
		Receipt: CommandReceipt{ProjectID: "p-1", EventSeq: 1, Revision: 1},
	}
	if _, replayed, err := index.Observe(first); err != nil || replayed {
		t.Fatalf("first observe replayed=%v err=%v", replayed, err)
	}
	replayedRecord, replayed, err := index.Observe(CommandRecord{CommandID: "c-1", Fingerprint: "invalid"})
	if err != nil || !replayed || replayedRecord != first {
		t.Fatalf("malformed replay = %+v replayed=%v err=%v", replayedRecord, replayed, err)
	}
}
