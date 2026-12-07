package tsec

import (
	"sort"
	"strings"
)

// ChallengeFilter selects challenges before orchestration.
type ChallengeFilter struct {
	Codes      []string
	Difficulty string
	MinScore   int
	MaxScore   int
	Limit      int
}

// FilterChallenges applies a deterministic selection. Codes and difficulty are
// compared case-insensitively. A zero MaxScore means no upper bound.
func FilterChallenges(challenges []Challenge, filter ChallengeFilter) []Challenge {
	codes := make(map[string]struct{}, len(filter.Codes))
	for _, code := range filter.Codes {
		code = strings.TrimSpace(code)
		if code != "" {
			codes[strings.ToLower(code)] = struct{}{}
		}
	}
	difficulty := strings.ToLower(strings.TrimSpace(filter.Difficulty))
	selected := make([]Challenge, 0, len(challenges))
	for _, challenge := range challenges {
		if len(codes) > 0 {
			if _, ok := codes[strings.ToLower(strings.TrimSpace(challenge.UniqueCode))]; !ok {
				continue
			}
		}
		if difficulty != "" && strings.ToLower(strings.TrimSpace(challenge.Difficulty)) != difficulty {
			continue
		}
		if filter.MinScore > 0 && challenge.TotalScore < filter.MinScore {
			continue
		}
		if filter.MaxScore > 0 && challenge.TotalScore > filter.MaxScore {
			continue
		}
		selected = append(selected, challenge)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		return selected[i].UniqueCode < selected[j].UniqueCode
	})
	if filter.Limit > 0 && len(selected) > filter.Limit {
		selected = selected[:filter.Limit]
	}
	return selected
}
