package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/red-copilot/harness/core"
)

// RunStats is the aggregate projection the run list needs. It is computed with
// SQL counts instead of reconstructing and validating each Run's whole board,
// which made listing O(runs x journal).
type RunStats struct {
	Claims     int
	Intents    int
	Attempts   int
	Nodes      int
	GoalsMet   int
	GoalsTotal int
}

// RunStats returns aggregate counts keyed by run id. Unknown ids are absent
// from the map. An empty id list returns an empty map without querying.
func (s *Store) RunStats(ctx context.Context, runIDs []string) (map[string]RunStats, error) {
	stats := make(map[string]RunStats, len(runIDs))
	if len(runIDs) == 0 {
		return stats, nil
	}
	placeholders, args := inPlaceholders(runIDs)
	counts := func(table string) error {
		query := fmt.Sprintf(`SELECT run_id, COUNT(*) FROM %s WHERE run_id IN (%s) GROUP BY run_id`, table, placeholders)
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("count %s: %w", table, err)
		}
		defer rows.Close()
		for rows.Next() {
			var runID string
			var count int
			if err := rows.Scan(&runID, &count); err != nil {
				return fmt.Errorf("count %s: %w", table, err)
			}
			entry := stats[runID]
			switch table {
			case "claims":
				entry.Claims = count
			case "intents":
				entry.Intents = count
			case "attempts":
				entry.Attempts = count
			}
			stats[runID] = entry
		}
		return rows.Err()
	}
	for _, table := range []string{"claims", "intents", "attempts"} {
		if err := counts(table); err != nil {
			return nil, err
		}
	}
	query := fmt.Sprintf(`SELECT run_id, COUNT(*),
		SUM(CASE WHEN kind=? THEN 1 ELSE 0 END),
		SUM(CASE WHEN kind=? AND state=? THEN 1 ELSE 0 END)
		FROM graph_nodes WHERE run_id IN (%s) GROUP BY run_id`, placeholders)
	nodeArgs := append([]any{string(core.NodeGoal), string(core.NodeGoal), string(core.NodeMet)}, args...)
	rows, err := s.db.QueryContext(ctx, query, nodeArgs...)
	if err != nil {
		return nil, fmt.Errorf("count graph nodes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var runID string
		var nodes, goalsTotal, goalsMet sql.NullInt64
		if err := rows.Scan(&runID, &nodes, &goalsTotal, &goalsMet); err != nil {
			return nil, fmt.Errorf("count graph nodes: %w", err)
		}
		entry := stats[runID]
		entry.Nodes = int(nodes.Int64)
		entry.GoalsTotal = int(goalsTotal.Int64)
		entry.GoalsMet = int(goalsMet.Int64)
		stats[runID] = entry
	}
	return stats, rows.Err()
}

func inPlaceholders(values []string) (string, []any) {
	marks := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		marks[i] = "?"
		args[i] = value
	}
	return strings.Join(marks, ","), args
}
