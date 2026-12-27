// Package clock is the injectable time source. Every rule that depends on
// time reads it from a Clock, so evaluations can drive a fake one.
package clock

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Clock tells the time and waits for it.
type Clock interface {
	Now() time.Time
	// After sends the current time on the returned channel once d has passed.
	After(d time.Duration) <-chan time.Time
}

// Real is the wall clock.
type Real struct{}

func (Real) Now() time.Time { return time.Now() }

func (Real) After(d time.Duration) <-chan time.Time { return time.After(d) }

// BeginWork marks what the calling goroutine does under the returned
// context, until it calls the returned function, as work on c. A Fake
// counts the work as awake except while it waits in Sleep, so whoever
// drives the Fake can let time pass only while all work waits on the clock.
// On any other clock it does nothing.
//
// Call it before starting the goroutine that does the work, as with
// sync.WaitGroup.Add. A goroutine started from work inherits its context;
// if it waits in Sleep, it begins work of its own first.
func BeginWork(ctx context.Context, c Clock) (context.Context, func()) {
	f, ok := c.(*Fake)
	if !ok {
		return ctx, func() {}
	}
	w := &work{f: f}
	f.mu.Lock()
	f.awake++
	f.mu.Unlock()
	var once sync.Once
	return context.WithValue(ctx, workKey{}, w), func() {
		once.Do(func() {
			f.mu.Lock()
			f.awake--
			f.mu.Unlock()
		})
	}
}

// Sleep waits until d has passed on c, or until ctx ends and then returns
// its error. Work begun with BeginWork counts as asleep meanwhile.
func Sleep(ctx context.Context, c Clock, d time.Duration) error {
	if f, ok := c.(*Fake); ok {
		return f.sleep(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.After(d):
		return nil
	}
}

// Block marks the work under ctx as blocked outside the clock until the
// returned function is called: waiting on a lock another goroutine holds.
// A Fake counts it as neither awake nor asleep meanwhile. The holder decides
// whether time may pass: awake, it keeps the clock still; asleep in Sleep,
// it needs the clock to move to ever let go. On any other clock, or without BeginWork, it does nothing.
func Block(ctx context.Context) func() {
	w, _ := ctx.Value(workKey{}).(*work)
	if w == nil {
		return func() {}
	}
	f := w.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if w.asleep || w.blocked {
		return func() {}
	}
	w.blocked = true
	f.awake--
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			w.blocked = false
			f.awake++
		})
	}
}

type workKey struct{}

// work is one goroutine's work on a Fake.
type work struct {
	f       *Fake
	asleep  bool // guarded by f.mu
	blocked bool // guarded by f.mu
}

// Fake is a manually advanced clock for tests and evaluations. It also
// keeps count of the work begun on it (BeginWork) and whether that work is
// awake or asleep in Sleep.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	waiters []*waiter
	awake   int
}

type waiter struct {
	at time.Time
	ch chan time.Time
	// work is the work asleep on this wait; nil for After.
	work *work
}

// NewFake returns a fake clock set to start.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start}
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *Fake) After(d time.Duration) <-chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- f.now
		return ch
	}
	f.waiters = append(f.waiters, &waiter{at: f.now.Add(d), ch: ch})
	return ch
}

func (f *Fake) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	w, _ := ctx.Value(workKey{}).(*work)
	f.mu.Lock()
	wt := &waiter{at: f.now.Add(d), ch: make(chan time.Time, 1)}
	// A second goroutine sleeping on the same work did not begin its own;
	// its wait is an ordinary one.
	if w != nil && w.f == f && !w.asleep {
		wt.work = w
		w.asleep = true
		f.awake--
	}
	f.waiters = append(f.waiters, wt)
	f.mu.Unlock()
	select {
	case <-wt.ch:
		return nil
	case <-ctx.Done():
		f.mu.Lock()
		defer f.mu.Unlock()
		// Unless the wait fired meanwhile, which woke the work already.
		if i := slices.Index(f.waiters, wt); i >= 0 {
			f.waiters = slices.Delete(f.waiters, i, i+1)
			f.wake(wt)
		}
		return ctx.Err()
	}
}

// wake counts the work asleep on wt as awake again. f.mu is held.
func (f *Fake) wake(wt *waiter) {
	if wt.work != nil {
		wt.work.asleep = false
		f.awake++
	}
}

// Advance moves the clock forward and fires every waiter that came due. What
// several goroutines advance at once adds up.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(f.now.Add(d))
}

// Set moves the clock to t and fires every waiter that came due. Moving it
// backwards fires nothing.
func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(t)
}

// set is Set with f.mu held. Work asleep on a wait that fires counts as
// awake before its goroutine runs, so the clock never looks idle while that
// goroutine is about to act.
func (f *Fake) set(t time.Time) {
	f.now = t
	kept := f.waiters[:0]
	for _, w := range f.waiters {
		if w.at.After(t) {
			kept = append(kept, w)
			continue
		}
		f.wake(w)
		w.ch <- t
	}
	clear(f.waiters[len(kept):])
	f.waiters = kept
}

// Step moves the clock to the earliest pending wait and fires the waits due
// then, but only while some work is asleep in Sleep and none is awake: time
// passes only while all the work waits on the clock. It reports whether the
// clock moved.
func (f *Fake) Step() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.awake > 0 || !slices.ContainsFunc(f.waiters, func(w *waiter) bool { return w.work != nil }) {
		return false
	}
	next := slices.MinFunc(f.waiters, func(a, b *waiter) int { return a.at.Compare(b.at) })
	f.set(next.at)
	return true
}

// Pass lets d go by, or only the time until the first work asleep in Sleep
// wakes when that is sooner. While any work is awake it leaves the clock
// alone, like Step: how long the work takes on the wall clock must not show
// in the time it reads. It reports whether the clock moved.
func (f *Fake) Pass(d time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.awake > 0 || d <= 0 {
		return false
	}
	to := f.now.Add(d)
	for _, w := range f.waiters {
		if w.work != nil && w.at.Before(to) {
			to = w.at
		}
	}
	f.set(to)
	return true
}

// Work reports how much of the work begun on the clock is awake, and how
// much is asleep in Sleep.
func (f *Fake) Work() (awake, asleep int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, w := range f.waiters {
		if w.work != nil {
			asleep++
		}
	}
	return f.awake, asleep
}

// Waiters reports how many After and Sleep calls are still pending, so
// tests can wait until the code under test is blocked on the clock.
func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waiters)
}
