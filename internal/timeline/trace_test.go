package timeline

import (
	"testing"
	"time"

	"github.com/letterati/letterati/internal/db/dbq"
)

// internal/wake tests all endings that a runner comes to by itself. One that goes
// round in circles is too long for that.
func TestAWakeThatGoesRoundIsOverWithTheNextThingHeard(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	heard := int64(7)
	marks := []dbq.TimelineMarksRow{
		{Seq: 3, Kind: KindResult, KnownAt: at}, // the end of one that began before
		{Seq: 4, Kind: KindSummary, KnownAt: at},
		{Seq: 5, Kind: KindHeard, KnownAt: at, EventID: &heard, Wakes: true},
	}
	seq := int64(5)
	for range MaxSteps {
		marks = append(marks, dbq.TimelineMarksRow{Seq: seq + 1, Kind: KindStep, KnownAt: at, Calls: true}, dbq.TimelineMarksRow{Seq: seq + 2, Kind: KindResult, KnownAt: at, CallID: "a"})
		seq += 2
	}
	of, open := group(marks, nil)
	if open == nil || open.Steps != MaxSteps || open.Seq != 5 || of[3].wake != nil || of[4].wake != nil || of[seq].step != seq-1 || of[seq-1].answered[0] != "a" {
		t.Fatalf("it is %+v", open)
	}
	marks = append(marks, dbq.TimelineMarksRow{Seq: seq + 1, Kind: KindHeard, KnownAt: at, EventID: &heard})
	of, next := group(marks, nil)
	if of[seq].wake.State != WakeOver || next == nil || next.Seq != seq+1 || next.Steps != 0 {
		t.Errorf("it is %+v, and then %+v", of[seq].wake, next)
	}
	// A few steps less, and it goes on with what it heard.
	if _, same := group(append(marks[:3:3], marks[5:]...), nil); same == nil || same.Seq != 5 {
		t.Errorf("then %+v", same)
	}
}
