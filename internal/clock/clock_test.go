package clock

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestFakeAfterFiresOnlyWhenDue(t *testing.T) {
	start := time.Date(2026, 10, 11, 9, 0, 0, 0, time.UTC)
	f := NewFake(start)
	ch := f.After(time.Minute)
	if f.Waiters() != 1 {
		t.Fatalf("waiters = %d, want 1", f.Waiters())
	}

	f.Advance(59 * time.Second)
	select {
	case <-ch:
		t.Fatal("fired before it was due")
	default:
	}

	f.Advance(time.Second)
	select {
	case got := <-ch:
		if !got.Equal(start.Add(time.Minute)) {
			t.Fatalf("fired with %v", got)
		}
	default:
		t.Fatal("did not fire when due")
	}
	if f.Waiters() != 0 {
		t.Fatalf("waiters = %d, want 0", f.Waiters())
	}
}

func TestFakeAfterNonPositiveFiresImmediately(t *testing.T) {
	f := NewFake(time.Unix(0, 0))
	select {
	case <-f.After(0):
	default:
		t.Fatal("After(0) did not fire immediately")
	}
}

// asleepAfter starts a goroutine that sleeps d on f as work begun under
// ctx, and returns once the sleep is pending. The returned function waits
// for Sleep's result and then ends the work, so the work counts as awake
// from its wake-up until the test collects the result, and as ended right
// after: the counts a test reads never depend on when the goroutine runs.
func asleepAfter(t *testing.T, ctx context.Context, f *Fake, d time.Duration) func() error {
	t.Helper()
	ctx, end := BeginWork(ctx, f)
	n := f.Waiters()
	done := make(chan error, 1)
	go func() { done <- Sleep(ctx, f, d) }()
	for f.Waiters() == n {
		runtime.Gosched()
	}
	return func() error {
		defer end()
		return <-done
	}
}

func counts(f *Fake) [2]int {
	awake, asleep := f.Work()
	return [2]int{awake, asleep}
}

func TestStepMovesOnlyWhileAllWorkSleeps(t *testing.T) {
	start := time.Date(2026, 10, 11, 9, 0, 0, 0, time.UTC)
	f := NewFake(start)
	if f.Step() {
		t.Fatal("stepped with no work")
	}
	ambient := f.After(500 * time.Millisecond)
	_, endB := BeginWork(context.Background(), f)
	a := asleepAfter(t, context.Background(), f, time.Second)
	if got := counts(f); got != [2]int{1, 1} {
		t.Fatalf("work = %v, want one awake, one asleep", got)
	}
	if f.Step() {
		t.Fatal("stepped while work was awake")
	}

	// The other work ends: the clock steps through the ordinary wait first,
	// then to the sleep.
	endB()
	if !f.Step() || !f.Now().Equal(start.Add(500*time.Millisecond)) {
		t.Fatalf("first step to %v", f.Now())
	}
	select {
	case <-ambient:
	default:
		t.Fatal("the ordinary wait did not fire")
	}
	if got := counts(f); got != [2]int{0, 1} {
		t.Fatalf("work = %v after an ordinary wait fired", got)
	}
	if !f.Step() || !f.Now().Equal(start.Add(time.Second)) {
		t.Fatalf("second step to %v", f.Now())
	}
	// The woken work counts as awake before its goroutine runs.
	if got := counts(f); got != [2]int{1, 0} {
		t.Fatalf("work = %v right after the step", got)
	}
	if f.Step() {
		t.Fatal("stepped while the woken work runs")
	}
	if err := a(); err != nil {
		t.Fatal(err)
	}
}

func TestPassWaitsForWork(t *testing.T) {
	start := time.Date(2026, 10, 11, 9, 0, 0, 0, time.UTC)
	f := NewFake(start)
	if f.Pass(0) || !f.Pass(time.Minute) || !f.Now().Equal(start.Add(time.Minute)) {
		t.Fatalf("with no work the clock is at %v", f.Now())
	}
	start = f.Now()
	_, end := BeginWork(context.Background(), f)
	if f.Pass(time.Minute) || !f.Now().Equal(start) {
		t.Fatal("time passed while work was awake")
	}
	end()

	// It stops where the sleeping work wakes, not at the end of the step.
	asleep := asleepAfter(t, context.Background(), f, 2*time.Second)
	if !f.Pass(time.Second) || !f.Now().Equal(start.Add(time.Second)) {
		t.Fatalf("a short step led to %v", f.Now())
	}
	if !f.Pass(time.Hour) || !f.Now().Equal(start.Add(2*time.Second)) {
		t.Fatalf("a long step led to %v, want the wake-up", f.Now())
	}
	if err := asleep(); err != nil {
		t.Fatal(err)
	}
}

func TestSleepCancelled(t *testing.T) {
	f := NewFake(time.Unix(0, 0))
	ctx, cancel := context.WithCancel(context.Background())
	done := asleepAfter(t, ctx, f, time.Minute)
	cancel()
	if err := done(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep = %v", err)
	}
	if f.Waiters() != 0 || counts(f) != [2]int{0, 0} {
		t.Fatalf("waiters = %d, work = %v", f.Waiters(), counts(f))
	}
}

// A second goroutine sleeping on work that already sleeps did not begin
// its own: its wait is an ordinary one.
func TestSleepOnBorrowedWork(t *testing.T) {
	f := NewFake(time.Unix(0, 0))
	ctx, end := BeginWork(context.Background(), f)
	defer end()
	sleep := func(d time.Duration) <-chan error {
		n := f.Waiters()
		done := make(chan error, 1)
		go func() { done <- Sleep(ctx, f, d) }()
		for f.Waiters() == n {
			runtime.Gosched()
		}
		return done
	}
	first, second := sleep(time.Second), sleep(2*time.Second)
	if got := counts(f); got != [2]int{0, 1} {
		t.Fatalf("work = %v", got)
	}
	f.Advance(time.Second)
	if err := <-first; err != nil || counts(f) != [2]int{1, 0} {
		t.Fatalf("first: %v, work = %v", err, counts(f))
	}
	f.Advance(time.Second)
	if err := <-second; err != nil || counts(f) != [2]int{1, 0} {
		t.Fatalf("second: %v, work = %v", err, counts(f))
	}
}

func TestRealIgnoresWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ctx, end := BeginWork(ctx, Real{})
	defer end()
	cancel()
	if err := Sleep(ctx, Real{}, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep = %v", err)
	}
	if err := Sleep(context.Background(), Real{}, 0); err != nil {
		t.Fatalf("Sleep(0) = %v", err)
	}
}

// Work blocked on a lock the sleeping work holds lets the clock move: the
// sleeper wakes, lets go, and the blocked work goes on.
func TestBlockedWorkLetsTheClockMove(t *testing.T) {
	start := time.Date(2026, 10, 11, 9, 0, 0, 0, time.UTC)
	f := NewFake(start)
	holder := asleepAfter(t, context.Background(), f, 3*time.Second)
	ctx, end := BeginWork(context.Background(), f)
	defer end()
	if f.Step() {
		t.Fatal("stepped while the waiting work was awake")
	}
	unblock := Block(ctx)
	if got := counts(f); got != [2]int{0, 1} {
		t.Fatalf("work = %v while blocked, want none awake, one asleep", got)
	}
	if !f.Step() || !f.Now().Equal(start.Add(3*time.Second)) {
		t.Fatalf("did not step to the holder's wake-up: %v", f.Now())
	}
	if err := holder(); err != nil {
		t.Fatal(err)
	}
	unblock()
	unblock() // once only
	if got := counts(f); got != [2]int{1, 0} {
		t.Fatalf("work = %v after the lock was taken, want one awake", got)
	}
	// Without work, Block does nothing.
	Block(context.Background())()
}
