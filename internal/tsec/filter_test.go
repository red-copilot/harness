package tsec

import (
	"reflect"
	"testing"
)

func TestFilterChallengesIsDeterministic(t *testing.T) {
	challenges := []Challenge{
		{UniqueCode: "WEB-002", Difficulty: "hard", TotalScore: 200},
		{UniqueCode: "WEB-001", Difficulty: "easy", TotalScore: 100},
		{UniqueCode: "CRYPTO-001", Difficulty: "easy", TotalScore: 50},
	}
	got := FilterChallenges(challenges, ChallengeFilter{Difficulty: "EASY", MinScore: 50, MaxScore: 100, Limit: 1})
	if !reflect.DeepEqual(got, []Challenge{{UniqueCode: "CRYPTO-001", Difficulty: "easy", TotalScore: 50}}) {
		t.Fatalf("filtered = %+v", got)
	}
	got = FilterChallenges(challenges, ChallengeFilter{Codes: []string{"web-002", "web-001"}})
	if len(got) != 2 || got[0].UniqueCode != "WEB-001" || got[1].UniqueCode != "WEB-002" {
		t.Fatalf("codes = %+v", got)
	}
}
