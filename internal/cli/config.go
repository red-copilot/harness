package cli

import (
	"encoding/json"

	"github.com/red-copilot/harness"
	"github.com/red-copilot/harness/internal/config"
	"github.com/red-copilot/harness/pi"
)

// The CLI keeps aliases so existing callers and tests retain the package-local
// configuration names while the implementation lives in the composition
// package shared with the workbench control plane.
type PolicyFile = config.PolicyFile
type BudgetFile = config.BudgetFile
type TargetFileConfig = config.TargetFileConfig
type AgentFileSpec = config.AgentFileSpec
type FileConfig = config.FileConfig

// LoadConfig is the strict v4 run-config decoder.
func LoadConfig(path string) (*FileConfig, error) { return config.LoadConfig(path) }

func buildTarget(target TargetFileConfig, owner string) (harness.TargetProvisioner, error) {
	return config.BuildTarget(target, owner)
}

func buildRuntime(raw json.RawMessage, starter pi.Starter) (harness.AgentRuntimeFactory, error) {
	return config.BuildRuntime(raw, starter)
}
