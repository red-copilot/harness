package dispatch

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	core "github.com/red-copilot/harness/core/v6"
	"github.com/red-copilot/harness/platform/domain"
	"github.com/red-copilot/harness/platform/protocol"
	workercontract "github.com/red-copilot/harness/worker/contract"
)

func testKnowledgeBase(t *testing.T) *domain.KnowledgeBase {
	t.Helper()
	base, err := domain.NewKnowledgeBase([]domain.KnowledgeEntry{{
		ID:            "apache-traversal",
		CVE:           "CVE-2021-41773",
		Service:       "apache",
		VersionPrefix: "2.4.49",
		Description:   "path traversal probe",
		Command:       "curl -sS --path-as-is \"http://<target>/cgi-bin/.%2e/etc/passwd\"",
	}})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

type knowledgePack struct {
	syntheticPack
	base *domain.KnowledgeBase
}

func (p knowledgePack) Knowledge() *domain.KnowledgeBase { return p.base }

func TestKnowledgeBlockRendersContentAddressedEntries(t *testing.T) {
	base := testKnowledgeBase(t)
	entry := base.Entries()[0]
	ctx := domain.PromptContext{
		Project: core.Project{ID: "p-1", Target: core.Target{ID: "lab", Description: core.SealText(core.NewRedactor(), "lab")}},
		Intent:  core.Intent{ID: "i-1"},
		Facts: []core.Fact{{
			ID: "f-1", Kind: core.FactFinding,
			Description: core.SealText(core.NewRedactor(), "Apache/2.4.49 (Ubuntu) on :8080"),
		}},
	}
	block := knowledgeBlock(knowledgePack{base: base}, ctx)
	if !strings.Contains(block, "id=apache-traversal") {
		t.Fatalf("block missing entry id: %q", block)
	}
	if !strings.Contains(block, entry.CommandDigest()) {
		t.Fatalf("block missing command digest: %q", block)
	}
	if !strings.Contains(block, entry.Command) {
		t.Fatalf("block missing command: %q", block)
	}
	if block := knowledgeBlock(syntheticPack{}, ctx); block != "" {
		t.Fatalf("pack without knowledge produced a block: %q", block)
	}
}

func TestVerifyKnowledgePin(t *testing.T) {
	base := testKnowledgeBase(t)
	pack := knowledgePack{base: base}
	entry := base.Entries()[0]

	pinned := func(id, digest string) core.Intent {
		payload, err := core.SealJSON(core.NewRedactor(), []byte(`{"knowledge":{"id":"`+id+`","sha256":"`+digest+`"}}`))
		if err != nil {
			t.Fatal(err)
		}
		return core.Intent{ID: "i-1", Payload: &payload}
	}

	if err := verifyKnowledgePin(pack, core.Intent{ID: "i-bare"}); err != nil {
		t.Fatalf("intent without payload rejected: %v", err)
	}
	if err := verifyKnowledgePin(pack, pinned(entry.ID, entry.CommandDigest())); err != nil {
		t.Fatalf("correct pin rejected: %v", err)
	}
	if err := verifyKnowledgePin(pack, pinned("unknown-entry", entry.CommandDigest())); err == nil || !strings.Contains(err.Error(), "unknown knowledge") {
		t.Fatalf("unknown entry error = %v", err)
	}
	if err := verifyKnowledgePin(pack, pinned(entry.ID, "sha256:deadbeef")); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("digest mismatch error = %v", err)
	}
	if err := verifyKnowledgePin(syntheticPack{}, pinned(entry.ID, entry.CommandDigest())); err == nil || !strings.Contains(err.Error(), "carries none") {
		t.Fatalf("missing base error = %v", err)
	}
}

// TestDispatcherRejectsStaleKnowledgePin pins the end-to-end refusal: an Intent
// that pins a command the artifact does not carry is abandoned before any worker
// sees it.
func TestDispatcherRejectsStaleKnowledgePin(t *testing.T) {
	clock := newTestClock()
	fixture := newDispatchFixture(t, clock)
	base := testKnowledgeBase(t)
	pack := knowledgePack{base: base}
	registry := domain.NewRegistry()
	if err := registry.Register(pack); err != nil {
		t.Fatal(err)
	}

	request := protocol.IntentCreateRequest{
		CommandMetadata: protocol.CommandMetadata{CommandID: "scan"},
		From:            []string{fixture.projection(t).Project.OriginFactID},
		Kind:            core.IntentExplore,
		Action:          "scan",
		Payload:         json.RawMessage(`{"knowledge":{"id":"apache-traversal","sha256":"sha256:deadbeef"}}`),
	}
	if _, err := fixture.admin.Execute(context.Background(), mustEnvelope(t, protocol.CommandIntentCreate, fixture.project, "scan", request)); err != nil {
		t.Fatal(err)
	}

	mock := workercontract.NewMock(func(_ context.Context, task workercontract.Task) (workercontract.Result, error) {
		return resultFor(task), nil
	})
	dispatcher, err := New(baseConfig(fixture.admin, registry, []Worker{{
		ID: "worker-1", Capabilities: []string{"http"},
		Client: fixture.workerClient(t, "worker-1"), Worker: mock,
	}}, clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(mock.Tasks()) != 0 {
		t.Fatalf("worker received a task with a stale pin: %+v", mock.Tasks())
	}
	projection := fixture.projection(t)
	for _, intent := range projection.Intents {
		if intent.State != core.IntentReleased {
			t.Fatalf("intent state = %s, want released", intent.State)
		}
		if intent.Reason == nil || !strings.Contains(intent.Reason.String(), "knowledge pin rejected") {
			t.Fatalf("release reason = %v", intent.Reason)
		}
	}
}
