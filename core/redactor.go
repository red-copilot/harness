package core

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Redactor removes known secret values from persisted and model-visible data.
//
// It redacts the values it was given, never a shape. An earlier version also
// erased anything matching flag{...}, which made the Run's own deliverable
// unverifiable: the flag is the answer a CTF Run exists to recover, so erasing
// it from archived evidence meant no Verifier could ever see it and the graph
// could never cite it. Callers that hold an actual secret pass it in.
const RedactedValue = "[REDACTED]"

type Redactor struct{ values []string }

func NewRedactor(values ...string) *Redactor {
	seen := map[string]struct{}{}
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	sort.Slice(unique, func(i, j int) bool { return len(unique[i]) > len(unique[j]) })
	return &Redactor{values: unique}
}

func (r *Redactor) Redact(value string) string {
	if r != nil {
		for _, secret := range r.values {
			value = strings.ReplaceAll(value, secret, RedactedValue)
		}
	}
	return value
}

func (r *Redactor) RedactJSON(value []byte) []byte { return redactJSONPreserve(r, value) }

// Contains reports whether value carries a known secret, a credential-shaped
// assignment, or an embedded bearer token. It does not treat a bare flag{...}
// as a secret: the flag is the evidence a security Run is supposed to produce.
func (r *Redactor) Contains(value string) bool {
	if r != nil {
		for _, secret := range r.values {
			if strings.Contains(value, secret) {
				return true
			}
		}
	}
	return containsSecretLikeValue(value)
}

func redactJSONPreserve(r *Redactor, value []byte) []byte {
	if len(value) == 0 {
		return value
	}
	var decoded any
	if err := json.Unmarshal(value, &decoded); err != nil {
		return []byte(r.Redact(string(value)))
	}
	encoded, err := json.Marshal(redactJSONValue(r, decoded))
	if err != nil {
		return []byte(r.Redact(string(value)))
	}
	return encoded
}

func redactJSONValue(r *Redactor, value any) any {
	switch typed := value.(type) {
	case string:
		return r.Redact(typed)
	case []any:
		for i := range typed {
			typed[i] = redactJSONValue(r, typed[i])
		}
		return typed
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		redacted := make(map[string]any, len(typed))
		for _, original := range keys {
			key := r.Redact(original)
			candidate := key
			for suffix := 2; ; suffix++ {
				if _, exists := redacted[candidate]; !exists {
					break
				}
				candidate = fmt.Sprintf("%s#%d", key, suffix)
			}
			redacted[candidate] = redactJSONValue(r, typed[original])
		}
		return redacted
	default:
		return value
	}
}

func containsSecretLikeValue(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password=", "token=", "benchmark_token", "authorization: bearer"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func RedactObservation(r *Redactor, observation Observation) Observation {
	observation.ID = r.Redact(observation.ID)
	observation.RunID = r.Redact(observation.RunID)
	observation.IntentID = r.Redact(observation.IntentID)
	observation.AttemptID = r.Redact(observation.AttemptID)
	observation.Kind = r.Redact(observation.Kind)
	observation.Summary = r.Redact(observation.Summary)
	observation.Target = r.Redact(observation.Target)
	for i := range observation.Evidence {
		observation.Evidence[i] = RedactArtifact(r, observation.Evidence[i])
	}
	return observation
}

func RedactArtifact(r *Redactor, artifact Artifact) Artifact {
	artifact.RunID = r.Redact(artifact.RunID)
	artifact.AttemptID = r.Redact(artifact.AttemptID)
	artifact.SessionID = r.Redact(artifact.SessionID)
	artifact.Name = r.Redact(artifact.Name)
	artifact.MediaType = r.Redact(artifact.MediaType)
	return artifact
}

func RedactResult(r *Redactor, result Result) Result {
	result.Error = r.Redact(result.Error)
	if result.Verdict != nil {
		result.Verdict.Message = r.Redact(result.Verdict.Message)
		result.Verdict.Evidence = redactJSONPreserve(r, result.Verdict.Evidence)
	}
	for i := range result.Observations {
		result.Observations[i] = RedactObservation(r, result.Observations[i])
	}
	for i := range result.Artifacts {
		result.Artifacts[i] = RedactArtifact(r, result.Artifacts[i])
	}
	for i := range result.Claims {
		result.Claims[i] = RedactClaim(r, result.Claims[i])
	}
	for i := range result.Intents {
		result.Intents[i] = RedactIntent(r, result.Intents[i])
	}
	for i := range result.IntentAttempts {
		result.IntentAttempts[i] = RedactIntentAttempt(r, result.IntentAttempts[i])
	}
	for i := range result.Sessions {
		result.Sessions[i].Error = r.Redact(result.Sessions[i].Error)
	}
	return result
}

func RedactClaim(r *Redactor, claim Claim) Claim {
	claim.ID = r.Redact(claim.ID)
	claim.RunID = r.Redact(claim.RunID)
	claim.TaskID = r.Redact(claim.TaskID)
	claim.Description = r.Redact(claim.Description)
	claim.SourceIntentID = r.Redact(claim.SourceIntentID)
	for i := range claim.ObservationIDs {
		claim.ObservationIDs[i] = r.Redact(claim.ObservationIDs[i])
	}
	for i := range claim.ArtifactIDs {
		claim.ArtifactIDs[i] = r.Redact(claim.ArtifactIDs[i])
	}
	return claim
}

func RedactIntent(r *Redactor, intent Intent) Intent {
	intent.ID = r.Redact(intent.ID)
	intent.RunID = r.Redact(intent.RunID)
	intent.Description = r.Redact(intent.Description)
	intent.ExecutorID = r.Redact(intent.ExecutorID)
	intent.ResultClaimID = r.Redact(intent.ResultClaimID)
	intent.Error = r.Redact(intent.Error)
	for i := range intent.FromClaimIDs {
		intent.FromClaimIDs[i] = r.Redact(intent.FromClaimIDs[i])
	}
	for i := range intent.AttemptIDs {
		intent.AttemptIDs[i] = r.Redact(intent.AttemptIDs[i])
	}
	return intent
}

func RedactIntentAttempt(r *Redactor, attempt IntentAttempt) IntentAttempt {
	attempt.ID = r.Redact(attempt.ID)
	attempt.RunID = r.Redact(attempt.RunID)
	attempt.IntentID = r.Redact(attempt.IntentID)
	attempt.SessionID = r.Redact(attempt.SessionID)
	attempt.Conclusion = r.Redact(attempt.Conclusion)
	attempt.Error = r.Redact(attempt.Error)
	return attempt
}

// RedactRunResult returns a deep-copied RunResult whose model-authored text is
// redacted. Code-assigned identifiers are preserved, and the input (including
// board slices it shares) is never mutated: ResultFrom aliases slice fields, so
// this function copies every slice before touching it.
func RedactRunResult(r *Redactor, result RunResult) RunResult {
	out := result
	out.Error = r.Redact(result.Error)
	if result.Verdict != nil {
		verdict := *result.Verdict
		verdict.Message = r.Redact(verdict.Message)
		if len(verdict.Evidence) > 0 {
			verdict.Evidence = append(json.RawMessage(nil), r.RedactJSON(verdict.Evidence)...)
		}
		out.Verdict = &verdict
	}
	if result.Claims != nil {
		out.Claims = make([]Claim, len(result.Claims))
		for i, claim := range result.Claims {
			claim.Description = r.Redact(claim.Description)
			claim.ObservationIDs = append([]string(nil), claim.ObservationIDs...)
			claim.ArtifactIDs = append([]string(nil), claim.ArtifactIDs...)
			out.Claims[i] = claim
		}
	}
	if result.Intents != nil {
		out.Intents = make([]Intent, len(result.Intents))
		for i, intent := range result.Intents {
			intent.Description = r.Redact(intent.Description)
			intent.Error = r.Redact(intent.Error)
			intent.FromClaimIDs = append([]string(nil), intent.FromClaimIDs...)
			intent.AttemptIDs = append([]string(nil), intent.AttemptIDs...)
			out.Intents[i] = intent
		}
	}
	if result.Attempts != nil {
		out.Attempts = make([]IntentAttempt, len(result.Attempts))
		for i, attempt := range result.Attempts {
			attempt.Conclusion = r.Redact(attempt.Conclusion)
			attempt.Error = r.Redact(attempt.Error)
			out.Attempts[i] = attempt
		}
	}
	if result.Observations != nil {
		out.Observations = make([]Observation, len(result.Observations))
		for i, observation := range result.Observations {
			observation.Summary = r.Redact(observation.Summary)
			observation.Target = r.Redact(observation.Target)
			if observation.Evidence != nil {
				evidence := make([]Artifact, len(observation.Evidence))
				for j, artifact := range observation.Evidence {
					artifact.Name = r.Redact(artifact.Name)
					artifact.MediaType = r.Redact(artifact.MediaType)
					evidence[j] = artifact
				}
				observation.Evidence = evidence
			}
			out.Observations[i] = observation
		}
	}
	if result.Artifacts != nil {
		out.Artifacts = make([]Artifact, len(result.Artifacts))
		for i, artifact := range result.Artifacts {
			artifact.Name = r.Redact(artifact.Name)
			artifact.MediaType = r.Redact(artifact.MediaType)
			out.Artifacts[i] = artifact
		}
	}
	return out
}
