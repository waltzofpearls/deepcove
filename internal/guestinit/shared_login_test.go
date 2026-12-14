package guestinit

import (
	"testing"
	"time"
)

func TestAskDeadline(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	const limit = 8 * time.Second
	cases := []struct {
		name          string
		firstPassEnds time.Time
		want          time.Time
		wantNoTime    bool
	}{
		{name: "after the first pass, each ask has the whole limit", want: now.Add(limit)},
		{name: "the first ask of the first pass has the whole limit", firstPassEnds: now.Add(limit), want: now.Add(limit)},
		{name: "a later ask has only what is left of the pass", firstPassEnds: now.Add(3 * time.Second), want: now.Add(3 * time.Second)},
		{name: "with nothing left, the ask waits for the next round", firstPassEnds: now, wantNoTime: true},
		{name: "past the end of the pass too", firstPassEnds: now.Add(-time.Second), wantNoTime: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, hasTime := askDeadline(now, tc.firstPassEnds, limit)
			if hasTime == tc.wantNoTime || !got.Equal(tc.want) {
				t.Errorf("askDeadline = %s, has time %v; want %s, no time %v", got, hasTime, tc.want, tc.wantNoTime)
			}
		})
	}
}
