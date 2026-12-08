// Package report renders a self-contained, human- and machine-readable
// summary of one Run: outcome, verdict, goal proofs, evidence and chain status.
// It operates only on already-redacted read-model values.
package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/red-copilot/harness/core"
)

// ChainStatus is the report's view of the per-Run journal chain check.
type ChainStatus struct {
	RunID          string `json:"run_id,omitempty"`
	OK             bool   `json:"ok"`
	HeadSeq        uint64 `json:"head_seq"`
	HeadHash       string `json:"head_hash,omitempty"`
	ManifestDigest string `json:"manifest_digest,omitempty"`
	Records        int    `json:"records"`
	VerifiedAt     string `json:"verified_at,omitempty"`
	Error          string `json:"error,omitempty"`
}

// Input is everything a report needs. It never reads the store itself.
type Input struct {
	Run         core.RunRecord
	Board       core.Board
	Verdict     *core.VerdictRecord
	Chain       ChainStatus
	GeneratedAt time.Time
	// MinLevel is the success threshold the Run was created with. Zero means
	// the Run did not ask for a minimum, which is the historical behaviour.
	MinLevel core.VerificationLevel
	// Level and Claims are the verdict's evidence strength, read from the
	// run.finalized journal record. They describe how strongly the verdict was
	// checked; the verdicts table stores only success and message.
	Level  core.VerificationLevel
	Claims []core.ClaimVerdict
}

// BuildInput assembles the projection both the HTTP handler and the CLI report
// command serve. They read the same Run through different bridges; building the
// input here keeps the two surfaces from drifting.
func BuildInput(run core.RunRecord, board core.Board, records []core.Record, verdict *core.VerdictRecord, state *core.State, manifest *core.Manifest, chainOK bool) Input {
	level, claims := LevelsFromJournal(records)
	input := Input{
		Run: run, Board: board, Verdict: verdict, GeneratedAt: time.Now().UTC(),
		Level: level, Claims: claims,
	}
	if state != nil {
		input.Chain.HeadSeq = state.HeadSeq
		input.Chain.HeadHash = state.HeadHash
		input.Chain.Records = int(state.HeadSeq)
	}
	input.Chain.OK = chainOK
	if !chainOK {
		input.Chain.Error = "journal chain verification failed"
	}
	if manifest != nil {
		input.MinLevel = manifest.Policy.MinLevelForSuccess()
	}
	return input
}

// LevelsFromJournal extracts the verification level and per-claim judgements
// from the last run.finalized record. Old journals carry neither, and both come
// back zero-valued.
func LevelsFromJournal(records []core.Record) (core.VerificationLevel, []core.ClaimVerdict) {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Type != core.RecordRunFinalized {
			continue
		}
		payload, err := core.DecodeRecord(records[i])
		if err != nil {
			return core.VerifyLevelNone, nil
		}
		finalized, ok := payload.(core.RunFinalizedRecord)
		if !ok {
			return core.VerifyLevelNone, nil
		}
		return finalized.VerificationLevel, finalized.VerdictClaims
	}
	return core.VerifyLevelNone, nil
}

// Finding is one claim projected for a human: what was found, how strongly it
// was checked, and the exact evidence chain behind it.
type Finding struct {
	ClaimID        string                 `json:"claim_id"`
	Kind           string                 `json:"kind"`
	Description    string                 `json:"description"`
	Level          core.VerificationLevel `json:"level"`
	LevelName      string                 `json:"level_name"`
	Status         string                 `json:"status"`
	ObservationIDs []string               `json:"observation_ids,omitempty"`
	ArtifactIDs    []string               `json:"artifact_ids,omitempty"`
	Note           string                 `json:"note,omitempty"`
}

// Finding status values. Only a verdict that succeeded at the required level
// may call a finding confirmed; everything else is for a human to review.
const (
	FindingConfirmed   = "confirmed"
	FindingNeedsReview = "needs_review"
)

// Findings projects every finding and negative claim onto its evidence chain.
func Findings(in Input) []Finding {
	levels := make(map[string]core.ClaimVerdict, len(in.Claims))
	for _, claim := range in.Claims {
		levels[claim.ClaimID] = claim
	}
	out := make([]Finding, 0, len(in.Board.Claims))
	for _, claim := range in.Board.Claims {
		if claim.Kind != core.ClaimFinding && claim.Kind != core.ClaimNegative {
			continue
		}
		finding := Finding{
			ClaimID: claim.ID, Kind: string(claim.Kind), Description: claim.Description,
			ObservationIDs: claim.ObservationIDs, ArtifactIDs: claim.ArtifactIDs,
		}
		if entry, ok := levels[claim.ID]; ok {
			finding.Level, finding.Note = entry.Level, entry.Note
		} else if len(in.Claims) == 0 {
			// A verifier that reports one level for the whole verdict applies it
			// to every finding it confirmed.
			finding.Level = in.Level
		}
		confirmed := in.Verdict != nil && in.Verdict.Success &&
			len(claim.ObservationIDs) > 0 && len(claim.ArtifactIDs) > 0 &&
			finding.Level >= in.MinLevel
		if confirmed {
			finding.Status = FindingConfirmed
		} else {
			finding.Status = FindingNeedsReview
		}
		finding.LevelName = finding.Level.String()
		out = append(out, finding)
	}
	return out
}

// Markdown renders the report as Markdown.
func Markdown(in Input) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# 行动报告：%s\n\n", in.Run.ID)
	fmt.Fprintf(&b, "- 生成时间：%s\n", in.GeneratedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- 任务：%s\n", valueOrDash(taskID(in.Run)))
	fmt.Fprintf(&b, "- 目标：%s\n", valueOrDash(targetID(in.Run)))
	fmt.Fprintf(&b, "- 阶段：%s\n", valueOrDash(string(in.Run.Phase)))
	fmt.Fprintf(&b, "- 结果：%s\n", valueOrDash(string(in.Run.Outcome)))
	if in.Run.Error != "" {
		fmt.Fprintf(&b, "- 错误：%s\n", in.Run.Error)
	}
	b.WriteString("\n## 结论\n\n")
	if in.Verdict == nil {
		b.WriteString("无 verdict。\n")
	} else {
		fmt.Fprintf(&b, "- 权威：%s\n", valueOrDash(string(in.Verdict.Authority)))
		fmt.Fprintf(&b, "- 成功：%t\n", in.Verdict.Success)
		if in.Verdict.Score != 0 {
			fmt.Fprintf(&b, "- 评分：%.0f\n", in.Verdict.Score)
		}
		if in.Verdict.Message != "" {
			fmt.Fprintf(&b, "- 说明：%s\n", in.Verdict.Message)
		}
	}

	b.WriteString("\n## Goal 与证明\n\n")
	goals := 0
	for _, node := range in.Board.Nodes {
		if node.Kind != core.NodeGoal {
			continue
		}
		goals++
		fmt.Fprintf(&b, "- %s（%s）", node.ID, node.State)
		if node.Reason != "" {
			fmt.Fprintf(&b, "：%s", node.Reason)
		}
		b.WriteString("\n")
		for _, edge := range in.Board.Edges {
			if edge.Rel != core.EdgeProves || edge.To != node.ID {
				continue
			}
			fmt.Fprintf(&b, "  - proves ← %s", edge.From)
			if claim := claimForNode(in.Board, edge.From); claim != nil {
				fmt.Fprintf(&b, "（claim %s）", claim.ID)
				if len(claim.ArtifactIDs) > 0 {
					fmt.Fprintf(&b, " artifacts=%s", strings.Join(claim.ArtifactIDs, ","))
				}
			}
			b.WriteString("\n")
		}
	}
	if goals == 0 {
		b.WriteString("无 goal 节点。\n")
	}

	b.WriteString("\n## Findings\n\n")
	findings := Findings(in)
	if len(findings) == 0 {
		b.WriteString("无 finding。\n")
	} else {
		b.WriteString("| Claim | 类型 | 等级 | 状态 | 证据链 |\n|---|---|---|---|---|\n")
		for _, finding := range findings {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				finding.ClaimID, finding.Kind, finding.LevelName, finding.Status, findingTrace(finding))
		}
	}

	b.WriteString("\n## 证据\n\n")
	if len(in.Board.Artifacts) == 0 {
		b.WriteString("无归档证据。\n")
	} else {
		b.WriteString("| 名称 | 媒体类型 | 大小 | SHA-256 |\n|---|---|---:|---|\n")
		for _, artifact := range in.Board.Artifacts {
			fmt.Fprintf(&b, "| %s | %s | %d | `%s` |\n", escapePipes(artifact.Name), artifact.MediaType, artifact.Size, artifact.SHA256)
		}
	}

	b.WriteString("\n## 审计链\n\n")
	fmt.Fprintf(&b, "- 校验通过：%t\n", in.Chain.OK)
	fmt.Fprintf(&b, "- head_seq：%d\n", in.Chain.HeadSeq)
	if in.Chain.HeadHash != "" {
		fmt.Fprintf(&b, "- head_hash：`%s`\n", in.Chain.HeadHash)
	}
	fmt.Fprintf(&b, "- 记录数：%d\n", in.Chain.Records)
	if in.Chain.Error != "" {
		fmt.Fprintf(&b, "- 错误：%s\n", in.Chain.Error)
	}
	return []byte(b.String())
}

// JSON renders the report as indented JSON.
func JSON(in Input) ([]byte, error) {
	document := struct {
		GeneratedAt time.Time           `json:"generated_at"`
		RunID       string              `json:"run_id"`
		TaskID      string              `json:"task_id,omitempty"`
		TargetID    string              `json:"target_id,omitempty"`
		Phase       string              `json:"phase"`
		Outcome     string              `json:"outcome,omitempty"`
		Error       string              `json:"error,omitempty"`
		Verdict     *core.VerdictRecord `json:"verdict,omitempty"`
		Level       string              `json:"verification_level,omitempty"`
		MinLevel    string              `json:"min_level_for_success,omitempty"`
		Findings    []Finding           `json:"findings"`
		Goals       []GoalReport        `json:"goals"`
		Artifacts   []core.Artifact     `json:"artifacts"`
		Chain       ChainStatus         `json:"chain"`
	}{
		GeneratedAt: in.GeneratedAt.UTC(),
		RunID:       in.Run.ID,
		TaskID:      taskID(in.Run),
		TargetID:    targetID(in.Run),
		Phase:       string(in.Run.Phase),
		Outcome:     string(in.Run.Outcome),
		Error:       in.Run.Error,
		Verdict:     in.Verdict,
		Level:       in.Level.String(),
		MinLevel:    in.MinLevel.String(),
		Findings:    Findings(in),
		Goals:       goals(in.Board),
		Artifacts:   in.Board.Artifacts,
		Chain:       in.Chain,
	}
	if document.Artifacts == nil {
		document.Artifacts = []core.Artifact{}
	}
	if document.Findings == nil {
		document.Findings = []Finding{}
	}
	return json.MarshalIndent(document, "", "  ")
}

// GoalReport is the JSON projection of one goal and its proving edges.
type GoalReport struct {
	ID     string  `json:"id"`
	State  string  `json:"state"`
	Reason string  `json:"reason,omitempty"`
	Proofs []Proof `json:"proofs"`
}

// Proof is one proves edge, resolved to a claim and its artifacts.
type Proof struct {
	EvidenceID  string   `json:"evidence_id"`
	ClaimID     string   `json:"claim_id,omitempty"`
	ArtifactIDs []string `json:"artifact_ids,omitempty"`
}

func goals(board core.Board) []GoalReport {
	out := []GoalReport{}
	for _, node := range board.Nodes {
		if node.Kind != core.NodeGoal {
			continue
		}
		entry := GoalReport{ID: node.ID, State: string(node.State), Reason: node.Reason, Proofs: []Proof{}}
		for _, edge := range board.Edges {
			if edge.Rel != core.EdgeProves || edge.To != node.ID {
				continue
			}
			proof := Proof{EvidenceID: edge.From}
			if claim := claimForNode(board, edge.From); claim != nil {
				proof.ClaimID = claim.ID
				proof.ArtifactIDs = claim.ArtifactIDs
			}
			entry.Proofs = append(entry.Proofs, proof)
		}
		out = append(out, entry)
	}
	return out
}

func claimForNode(board core.Board, nodeID string) *core.Claim {
	for i := range board.Claims {
		if board.Claims[i].ID == nodeID {
			return &board.Claims[i]
		}
	}
	return nil
}

func taskID(record core.RunRecord) string {
	var descriptor struct {
		Task struct{ ID string } `json:"task"`
	}
	if len(record.Spec) == 0 {
		return ""
	}
	if json.Unmarshal(record.Spec, &descriptor) != nil {
		return ""
	}
	return descriptor.Task.ID
}

func targetID(record core.RunRecord) string {
	var descriptor struct {
		Target struct{ ID string } `json:"target"`
	}
	if len(record.Spec) == 0 {
		return ""
	}
	if json.Unmarshal(record.Spec, &descriptor) != nil {
		return ""
	}
	return descriptor.Target.ID
}

func valueOrDash(value string) string {
	if value == "" {
		return "—"
	}
	return value
}

func escapePipes(value string) string {
	return strings.ReplaceAll(value, "|", "\\|")
}

// findingTrace renders the claim -> observation -> artifact chain in one cell so
// a reader can follow a finding to the bytes behind it.
func findingTrace(finding Finding) string {
	if len(finding.ObservationIDs) == 0 && len(finding.ArtifactIDs) == 0 {
		return "—"
	}
	trace := strings.Join(finding.ObservationIDs, ",")
	if len(finding.ArtifactIDs) > 0 {
		trace += " → " + strings.Join(finding.ArtifactIDs, ",")
	}
	return escapePipes(trace)
}
