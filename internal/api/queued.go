package api

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/red-copilot/harness/internal/workbench"
	"github.com/red-copilot/harness/internal/workbench/store"
)

func queuedRunView(record store.RunIndexRecord) runView {
	view := runView{
		RunID: record.RunID, Phase: string(record.Status), TargetID: record.TargetID,
		CreatedAt: record.QueuedAt, Live: true, PresetID: record.PresetID,
	}
	if count, err := time.Parse(time.RFC3339Nano, record.QueuedAt); err == nil {
		view.DurationMS = time.Since(count).Milliseconds()
		view.CreatedAt = count.UTC().Format(time.RFC3339)
	}
	var queued workbench.QueuedRequest
	if len(record.Request) > 0 && json.Unmarshal(record.Request, &queued) == nil {
		view.TaskID = queued.TaskID
	}
	return view
}

func matchesQueued(view runView, query map[string][]string) bool {
	get := func(key string) string {
		if values := query[key]; len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
		return ""
	}
	if phase := get("phase"); phase != "" && view.Phase != phase {
		return false
	}
	if outcome := get("outcome"); outcome != "" {
		return false
	}
	if target := get("target"); target != "" && view.TargetID != target {
		return false
	}
	if target := get("target_id"); target != "" && view.TargetID != target {
		return false
	}
	search := strings.ToLower(get("q"))
	if search != "" && !strings.Contains(strings.ToLower(view.RunID+" "+view.TaskID+" "+view.TargetID+" "+view.PresetID), search) {
		return false
	}
	return true
}
