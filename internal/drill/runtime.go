package drill

import (
	"context"
	"os"
	"path/filepath"

	"github.com/red-copilot/harness/core"
	"github.com/red-copilot/harness/engine"
)

type scenarioRuntime struct{ fixture string }

func (r scenarioRuntime) NewSession(_ context.Context, req engine.RuntimeRequest) (engine.AgentSession, error) {
	if r.fixture != "" {
		if err := os.WriteFile(filepath.Join(req.WorkspaceDir, artifactName), []byte(r.fixture), 0o600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(req.WorkspaceDir, engine.ReportFileName), []byte(`{}`), 0o600); err != nil {
			return nil, err
		}
	}
	return &session{events: make(chan engine.AgentEvent, 1)}, nil
}

type session struct {
	events chan engine.AgentEvent
}

// Prompt does not interpret text. The recorder can only emit its registered fixture.
func (s *session) Prompt(ctx context.Context, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.events <- engine.AgentEvent{Type: "drill.settled", Kind: engine.AgentEventSettled}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*session) Reset(context.Context) error        { return nil }
func (*session) Abort(context.Context) error        { return nil }
func (*session) Close(context.Context) error        { return nil }
func (*session) Logs() <-chan core.LogEvent         { return nil }
func (*session) Usage() core.Usage                  { return core.Usage{} }
func (s *session) Events() <-chan engine.AgentEvent { return s.events }
