package space

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/rpc/letterati/space/v1/spacev1connect"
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

// Hear has another daemon answer for a Space from now on, as one that is not to be
// trusted, or of another version, would.
func (m *Manager) Hear(id uuid.UUID, daemon spacev1connect.DaemonServiceClient) {
	m.mu.Lock()
	defer m.mu.Unlock()
	conn := *m.machines[id].live.conn
	conn.client = daemon
	m.machines[id].live.conn = &conn
}
