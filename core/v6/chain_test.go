package v6

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"testing/quick"
)

func TestChainVerificationProperty(t *testing.T) {
	property := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		chain := newTestChain(t)
		count := 1 + r.Intn(5)
		for i := 0; i < count; i++ {
			chain.append(EventWorkerRegistered, fmt.Sprintf("c-worker-%d", i), "server", WorkerRegisteredPayload{
				WorkerID: fmt.Sprintf("w-%d", i), Kind: "mock", Capabilities: []string{"explore"},
			})
		}
		if err := VerifyProjectChain(chain.events); err != nil {
			t.Logf("valid chain rejected: %v", err)
			return false
		}
		target := r.Intn(len(chain.events))
		tampered := append([]Event(nil), chain.events...)
		tampered[target].Actor = "attacker"
		return VerifyProjectChain(tampered) != nil
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatal(err)
	}
}

func TestChainDetectsMissingAndDuplicatedEvents(t *testing.T) {
	chain := newTestChain(t)
	chain.addFinding("f-1", "one")
	chain.addFinding("f-2", "two")
	if err := VerifyProjectChain(chain.events); err != nil {
		t.Fatal(err)
	}
	missing := append([]Event(nil), chain.events...)
	missing = append(missing[:1], missing[2:]...)
	if err := VerifyProjectChain(missing); err == nil {
		t.Fatal("missing event was accepted")
	}
	duplicated := append([]Event(nil), chain.events...)
	duplicated = append(duplicated, duplicated[1])
	if err := VerifyProjectChain(duplicated); err == nil {
		t.Fatal("duplicated event was accepted")
	}
}

func TestChainRejectsWrongGenesisAndPayloadMutation(t *testing.T) {
	chain := newTestChain(t)
	chain.addFinding("f-1", "one")
	wrongGenesis := append([]Event(nil), chain.events...)
	wrongGenesis[0].PrevHash = "sha256:" + fmt.Sprintf("%064x", 7)
	if err := VerifyProjectChain(wrongGenesis); err == nil {
		t.Fatal("wrong genesis was accepted")
	}
	mutated := append([]Event(nil), chain.events...)
	mutated[1].Payload = []byte(`{"fact":{"id":"f-1"}}`)
	if err := VerifyProjectChain(mutated); err == nil {
		t.Fatal("payload mutation was accepted")
	}
}

func TestProjectionRejectsNonCanonicalHash(t *testing.T) {
	chain := newTestChain(t)
	projection := NewProjection()
	event := chain.events[0]
	replacement := "0"
	if event.Hash[len(event.Hash)-1:] == replacement {
		replacement = "1"
	}
	event.Hash = event.Hash[:len(event.Hash)-1] + replacement
	if reflect.DeepEqual(event.Hash, chain.events[0].Hash) {
		t.Fatal("test mutation did not change hash")
	}
	if err := projection.Apply(event); err == nil {
		t.Fatal("projection accepted a mismatched hash")
	}
}
