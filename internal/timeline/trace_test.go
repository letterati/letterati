package timeline

import (
	"testing"
	"time"

	"github.com/letterati/letterati/internal/db/dbq"
)

// internal/wake tests all endings that a runner comes to by itself. However long a
// wake goes on, what it hears meanwhile belongs to it, until the user stops it.
func TestALongWakeIsOne(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	heard := int64(7)
	marks := []dbq.TimelineMarksRow{
		{Seq: 3, Kind: KindResult, KnownAt: at}, // the end of one that began before
		{Seq: 4, Kind: KindSummary, KnownAt: at},
		{Seq: 5, Kind: KindHeard, KnownAt: at, EventID: &heard, Wakes: true},
	}
	seq, steps := int64(5), 1_000
	for range steps {
		marks = append(marks, dbq.TimelineMarksRow{Seq: seq + 1, Kind: KindStep, KnownAt: at, GoesOn: true}, dbq.TimelineMarksRow{Seq: seq + 2, Kind: KindResult, KnownAt: at, CallID: "a"})
		seq += 2
	}
	marks = append(marks, dbq.TimelineMarksRow{Seq: seq + 1, Kind: KindHeard, KnownAt: at.Add(time.Hour), EventID: &heard})
	of, open := group(marks, nil)
	if open == nil || open.Steps != steps || open.Seq != 5 || of[3].wake != nil || of[4].wake != nil || of[seq+1].wake != open || of[seq].step != seq-1 || of[seq-1].answered[0] != "a" {
		t.Fatalf("it is %+v", open)
	}
	of, next := group(marks, []dbq.HaltsRow{{OccurredAt: at.Add(time.Minute)}})
	if of[seq].wake.State != WakeStopped || next == nil || next.Seq != seq+1 || next.Steps != 0 {
		t.Errorf("it is %+v, and then %+v", of[seq].wake, next)
	}
}
