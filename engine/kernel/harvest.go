package kernel

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/red-copilot/harness/core"
)

// maxHarvestFileBytes bounds what the harvester will read. The objective
// artefact is a line of text; anything larger is a log or a binary.
const maxHarvestFileBytes = 4 << 20

// maxHarvestMatches bounds the evidence the harvester contributes; the
// objective artefact normally appears once, and the verifier judges the rest.
const maxHarvestMatches = 8

// harvestObjective looks for the objective's own shape in the session
// workspaces. It exists because the commonest bench failure was not a missed
// flag: it was a found flag the agent never archived, so the verifier could not
// see it. Harvest turns that file into evidence; the verifier still decides.
func (r *activeRun) harvestObjective(ctx context.Context) (int, error) {
	pattern := strings.TrimSpace(r.manifest.Task.AcceptPattern)
	if pattern == "" {
		return 0, nil
	}
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		return 0, fmt.Errorf("accept_pattern %q: %w", pattern, err)
	}

	var (
		matches []string
		sources []string
		host    string
	)
	seen := map[string]bool{}
	for _, sessionID := range r.sessionIDs {
		if sessionID == "planner" {
			continue
		}
		root := r.dirs.SessionDir(sessionID)
		if host == "" {
			host = sessionID
		}
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if entry.IsDir() {
				// Session-local runtime state, never evidence.
				if entry.Name() == ".pi" || entry.Name() == "harvest" {
					return filepath.SkipDir
				}
				return nil
			}
			info, infoErr := entry.Info()
			if infoErr != nil || info.Size() > maxHarvestFileBytes {
				return nil
			}
			content, readErr := os.ReadFile(path)
			if readErr != nil || !utf8.Valid(content) {
				return nil
			}
			found := matcher.FindAllString(string(content), maxHarvestMatches)
			if len(found) == 0 {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return nil
			}
			for _, value := range found {
				if seen[value] {
					continue
				}
				seen[value] = true
				matches = append(matches, value)
				sources = append(sources, rel)
			}
			if len(matches) >= maxHarvestMatches {
				return filepath.SkipAll
			}
			return nil
		})
		if len(matches) >= maxHarvestMatches {
			break
		}
	}
	if len(matches) == 0 {
		return 0, nil
	}

	// Materialise one evidence file so the artefact travels through the same
	// redaction, hashing and audit path as every other observation.
	root := r.dirs.SessionDir(host)
	relative := filepath.Join("harvest", "objective.txt")
	target := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return 0, fmt.Errorf("harvest dir: %w", err)
	}
	if err := os.WriteFile(target, []byte(strings.Join(matches, "\n")+"\n"), 0o600); err != nil {
		return 0, fmt.Errorf("harvest file: %w", err)
	}

	// Harvest evidence must belong to a real attempt: the board refuses an
	// observation whose intent does not exist, and inventing one would let the
	// kernel manufacture work that never happened. Without an attempt there is
	// nothing to attach to, so the harvester stays out of the way.
	board := r.writer.boardSnapshot()
	if len(board.Attempts) == 0 {
		return 0, nil
	}
	last := board.Attempts[len(board.Attempts)-1]

	observations, err := archiveEvidence(ctx, r.runner.store, r.writer.redactor, r.runner.workspace, core.EvidenceArchiveRequest{
		Now: r.now(), RunID: r.id, IntentID: last.IntentID, AttemptID: last.ID, SessionID: last.SessionID,
		WorkspaceDir: root, Target: r.target,
		Observations: []core.ObservationProposal{{
			LocalID: "harvest", Kind: "harvest",
			Summary: fmt.Sprintf("objective pattern matched in %s", strings.Join(unique(sources), ", ")),
			Target:  r.target.TargetID, EvidenceFiles: []string{relative},
		}},
		MaxFiles:     r.policy().Evidence.MaxEvidenceFilesPerAttempt,
		MaxFileBytes: r.policy().Evidence.MaxArtifactBytes, MaxTotalBytes: r.policy().Evidence.MaxAttemptArtifactBytes,
	}, nil)
	if err != nil {
		return 0, err
	}

	now := r.now()
	claimID, err := r.writer.entity("claim")
	if err != nil {
		return 0, err
	}
	entries, observationIDs, artifactIDs := observationEntries(observations)
	claim := core.Claim{
		ID: claimID, RunID: r.id, TaskID: r.manifest.Task.ID, Kind: core.ClaimFinding,
		Description: fmt.Sprintf("objective artefact harvested from %s (pattern %s): %s",
			strings.Join(unique(sources), ", "), pattern, firstMatch(matches)),
		ObservationIDs: observationIDs, ArtifactIDs: artifactIDs, CreatedAt: now,
		SourceIntentID: last.IntentID,
	}
	if err := core.ValidateClaim(claim); err != nil {
		return 0, fmt.Errorf("harvest claim: %w", err)
	}
	entries = append(entries, entry{core.RecordClaimCreated, core.ClaimCreatedRecord{Claim: claim}})
	if _, err := r.writer.append(ctx, now, entries...); err != nil {
		return len(matches), err
	}
	return len(matches), nil
}

func unique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// firstMatch keeps the claim readable without dumping every match into it.
func firstMatch(values []string) string {
	if len(values) == 0 {
		return ""
	}
	value := values[0]
	if utf8.RuneCountInString(value) > 12 {
		value = truncate(value, 12) + "..."
	}
	return value
}
