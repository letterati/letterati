package wake

// Failures is of how many members the runner remembers that they failed.
func (r *Runner) Failures() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.failed)
}
