package space

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

func init() {
	keepalive = time.Second
	checkEvery = time.Second
}

// ClaimWhileReleasing gives up a Space's registration while its connection
// keeps checking it, over and over.
func (m *Manager) ClaimWhileReleasing(ctx context.Context, id uuid.UUID) error {
	conn, err := m.connection(id)
	if err != nil {
		return err
	}
	a := conn.access.(*sshAccess)
	checking, stop := context.WithCancel(ctx)
	defer stop()
	var claims sync.WaitGroup
	begun := make(chan struct{}, 4)
	for range cap(begun) {
		claims.Go(func() {
			for first := true; checking.Err() == nil; first = false {
				_ = a.claim(ctx)
				if first {
					begun <- struct{}{}
				}
			}
		})
	}
	for range cap(begun) {
		<-begun
	}
	err = a.release(ctx)
	// The checks go on for a while, as they do until the Space is let go.
	for range 5 {
		_ = a.claim(ctx)
	}
	stop()
	claims.Wait()
	return err
}
