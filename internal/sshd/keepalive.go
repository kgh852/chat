package sshd

import (
	"context"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func keepAlive(ctx context.Context, conn gossh.Conn, every, reply time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !answers(ctx, conn, reply) {
			_ = conn.Close()
			return
		}
	}
}

func answers(ctx context.Context, conn gossh.Conn, within time.Duration) bool {
	answered := make(chan error, 1)
	go func() {
		_, _, err := conn.SendRequest("keepalive@openssh.com", true, nil)
		answered <- err
	}()
	timeout := time.NewTimer(within)
	defer timeout.Stop()
	select {
	case err := <-answered:
		return err == nil
	case <-timeout.C:
		return false
	case <-ctx.Done():
		return false
	}
}
