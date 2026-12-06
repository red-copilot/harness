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
			proof, ok := edge.GoalProof()
			if !ok || proof.GoalID != node.ID {
				continue
			}
			fmt.Fprintf(&b, "  - proves ← %s", proof.EvidenceID)
			if claim := claimForNode(in.Board, proof.EvidenceID); claim != nil {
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
		Goals:       goals(in.Board),
		Artifacts:   in.Board.Artifacts,
		Chain:       in.Chain,
	}
	if document.Artifacts == nil {
		document.Artifacts = []core.Artifact{}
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
