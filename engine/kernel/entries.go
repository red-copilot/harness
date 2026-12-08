package kernel

import "github.com/red-copilot/harness/core"

// observationEntries turns archived observations into the journal entries that
// record them. The same artifact may be evidence for two observations; it is
// still one artifact, and the board refuses a second store event for it.
func observationEntries(observations []core.Observation) (entries []entry, observationIDs, artifactIDs []string) {
	entries = make([]entry, 0, len(observations)*2)
	observationIDs = make([]string, 0, len(observations))
	artifactIDs = make([]string, 0, len(observations)*2)
	seenArtifacts := make(map[string]bool, len(observations)*2)
	for _, observation := range observations {
		for _, artifact := range observation.Evidence {
			if seenArtifacts[artifact.ID] {
				continue
			}
			seenArtifacts[artifact.ID] = true
			artifactIDs = append(artifactIDs, artifact.ID)
			entries = append(entries, entry{core.RecordArtifactStored, core.ArtifactStoredRecord{Artifact: artifact}})
		}
		observationIDs = append(observationIDs, observation.ID)
		entries = append(entries, entry{core.RecordObservationCreated, core.ObservationCreatedRecord{Observation: observation}})
	}
	return entries, observationIDs, artifactIDs
}
