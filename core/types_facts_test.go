package core_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/red-copilot/harness/core"
)

func factFixture() core.Fact {
	return core.Fact{
		Kind: "endpoint", Subject: "http://127.0.0.1:8080/login", Predicate: "method",
		Value: "POST", Confidence: 0.99, Taint: core.TaintClean,
		Source: core.FactSourceObservation, ObservationID: "attempt-1:obs:obs-1",
		ArtifactIDs: []string{"sha-1"},
	}
}

func TestValidateFact(t *testing.T) {
	if err := core.ValidateFact(factFixture()); err != nil {
		t.Fatalf("valid fact rejected: %v", err)
	}
	cases := map[string]func(*core.Fact){
		"no kind":         func(f *core.Fact) { f.Kind = "" },
		"no subject":      func(f *core.Fact) { f.Subject = " " },
		"no predicate":    func(f *core.Fact) { f.Predicate = "" },
		"no value":        func(f *core.Fact) { f.Value = "" },
		"oversized value": func(f *core.Fact) { f.Value = strings.Repeat("a", core.MaxFactValueBytes+1) },
		"bad confidence":  func(f *core.Fact) { f.Confidence = 1.5 },
		"unknown taint":   func(f *core.Fact) { f.Taint = core.Taint("trusted") },
		"wrong source":    func(f *core.Fact) { f.Source = "memory" },
		"no observation":  func(f *core.Fact) { f.ObservationID = "" },
		"no artifacts":    func(f *core.Fact) { f.ArtifactIDs = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			fact := factFixture()
			mutate(&fact)
			if err := core.ValidateFact(fact); err == nil {
				t.Fatal("invalid fact accepted")
			}
		})
	}
}

func TestTaintDefaultsToUntrusted(t *testing.T) {
	if got := core.Taint("").Effective(); got != core.TaintUntrusted {
		t.Fatalf("empty taint resolved to %q, want untrusted", got)
	}
	if got := core.TaintClean.Effective(); got != core.TaintClean {
		t.Fatalf("clean taint resolved to %q", got)
	}
}

func TestMaterializeFacts(t *testing.T) {
	files := []string{"probe/login.txt", "probe/headers.txt"}
	artifacts := []core.Artifact{{ID: "sha-a"}, {ID: "sha-b"}}
	proposals := []core.FactProposal{{
		Kind: "endpoint", Subject: "http://127.0.0.1:8080/login", Predicate: "method",
		Value: "POST", Taint: core.TaintClean, EvidenceFiles: []string{"probe/login.txt"},
	}}
	facts, err := core.MaterializeFacts(proposals, "attempt-1:obs:obs-1", files, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 {
		t.Fatalf("facts = %d, want 1", len(facts))
	}
	fact := facts[0]
	if fact.Source != core.FactSourceObservation || fact.ObservationID != "attempt-1:obs:obs-1" {
		t.Fatalf("fact provenance = %+v", fact)
	}
	if len(fact.ArtifactIDs) != 1 || fact.ArtifactIDs[0] != "sha-a" {
		t.Fatalf("fact artifacts = %v, want [sha-a]", fact.ArtifactIDs)
	}
	// A proposal without an explicit taint must land as untrusted.
	untainted := []core.FactProposal{{Kind: "page", Subject: "s", Predicate: "p", Value: "v", EvidenceFiles: []string{"probe/headers.txt"}}}
	facts, err = core.MaterializeFacts(untainted, "obs", files, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if facts[0].Taint != core.TaintUntrusted {
		t.Fatalf("taint = %q, want untrusted", facts[0].Taint)
	}
}

func TestMaterializeFactsRejectsBorrowedProvenance(t *testing.T) {
	files := []string{"probe/login.txt"}
	artifacts := []core.Artifact{{ID: "sha-a"}}
	cases := map[string][]core.FactProposal{
		"no evidence files": {{Kind: "page", Subject: "s", Predicate: "p", Value: "v"}},
		"file of another observation": {{
			Kind: "page", Subject: "s", Predicate: "p", Value: "v",
			EvidenceFiles: []string{"probe/other.txt"},
		}},
	}
	for name, proposals := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := core.MaterializeFacts(proposals, "obs", files, artifacts)
			if !errors.Is(err, core.ErrFactProvenance) {
				t.Fatalf("err = %v, want ErrFactProvenance", err)
			}
		})
	}
	if _, err := core.MaterializeFacts(nil, "obs", files, []core.Artifact{{ID: "a"}, {ID: "b"}}); err != nil {
		t.Fatalf("aligned mismatch without facts should be a no-op: %v", err)
	}
	if _, err := core.MaterializeFacts([]core.FactProposal{{Kind: "k", Subject: "s", Predicate: "p", Value: "v", EvidenceFiles: []string{"probe/login.txt"}}}, "obs", files, []core.Artifact{{ID: "a"}, {ID: "b"}}); !errors.Is(err, core.ErrFactProvenance) {
		t.Fatalf("mismatched archive alignment err = %v", err)
	}
}

// TestMaterializeFactsLenientKeepsTheGoodOnes is the fix for the run that lost a
// solved challenge: one fact with bad provenance must not take the others down.
func TestMaterializeFactsLenientKeepsTheGoodOnes(t *testing.T) {
	artifacts := []core.Artifact{{ID: "art-1"}}
	proposals := []core.FactProposal{
		{Kind: "endpoint", Subject: "s", Predicate: "method", Value: "POST", Taint: core.TaintClean, EvidenceFiles: []string{"evidence.txt"}},
		{Kind: "endpoint", Subject: "s", Predicate: "status", Value: "200", Taint: core.TaintClean, EvidenceFiles: []string{"missing.txt"}},
	}
	facts, rejected, err := core.MaterializeFactsLenient(proposals, "obs-1", "attempt:obs:obs-1", []string{"evidence.txt"}, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 || facts[0].Predicate != "method" {
		t.Fatalf("facts = %+v, want only the provenanced one", facts)
	}
	if len(rejected) != 1 || rejected[0].Index != 1 || !strings.Contains(rejected[0].Reason, "missing.txt") {
		t.Fatalf("rejected = %+v, want one rejection naming missing.txt", rejected)
	}
	// The strict form still refuses the whole set.
	if _, err := core.MaterializeFacts(proposals, "attempt:obs:obs-1", []string{"evidence.txt"}, artifacts); !errors.Is(err, core.ErrFactProvenance) {
		t.Fatalf("strict materialization error = %v, want ErrFactProvenance", err)
	}
}

// TestMaterializeFactsLenientStillFailsStructurally keeps the two failures that
// are not about content fatal: identity and index alignment.
func TestMaterializeFactsLenientStillFailsStructurally(t *testing.T) {
	proposals := []core.FactProposal{{Kind: "endpoint", Subject: "s", Predicate: "p", Value: "v", Taint: core.TaintClean, EvidenceFiles: []string{"e"}}}
	if _, _, err := core.MaterializeFactsLenient(proposals, "obs-1", "", []string{"e"}, []core.Artifact{{ID: "a"}}); !errors.Is(err, core.ErrFactProvenance) {
		t.Fatalf("missing observation id error = %v", err)
	}
	if _, _, err := core.MaterializeFactsLenient(proposals, "obs-1", "attempt:obs:obs-1", []string{"e"}, nil); !errors.Is(err, core.ErrFactProvenance) {
		t.Fatalf("misaligned artifacts error = %v", err)
	}
}
