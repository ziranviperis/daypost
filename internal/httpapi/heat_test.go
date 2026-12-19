package httpapi

import "testing"

func TestHeatLevelForScore(t *testing.T) {
	cases := []struct {
		score int
		want  int
	}{
		{0, heatLevelScoreBase},
		{59, heatLevelScoreBase},
		{60, heatLevelScoreBase},
		{69, heatLevelScoreBase},
		{70, heatLevelScoreMid},
		{79, heatLevelScoreMid},
		{80, heatLevelScoreHigh},
		{89, heatLevelScoreHigh},
		{90, heatLevelScoreTop},
		{100, heatLevelScoreTop},
	}
	for _, c := range cases {
		if got := heatLevelForScore(c.score); got != c.want {
			t.Errorf("heatLevelForScore(%d) = %d, want %d", c.score, got, c.want)
		}
	}
}
