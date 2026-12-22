package leadership

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

var ErrNotLeader = errors.New("leadership lock is held by another instance")

// Lease is a PostgreSQL session advisory lock held on a dedicated connection.
// Callers must keep the Lease alive for as long as they own the role.
type Lease struct {
	conn *sql.Conn
	key  int64
	name string
}

func lockKey(name string) int64 {
	sum := sha256.Sum256([]byte("tunneldeck:" + name))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

// Acquire tries to become the single owner for name across all API instances.
func Acquire(ctx context.Context, db *sql.DB, name string) (*Lease, error) {
	if db == nil {
		return nil, errors.New("leadership database is not configured")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	key := lockKey(name)
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, ErrNotLeader
	}
	return &Lease{conn: conn, key: key, name: name}, nil
}

// Verify confirms that the dedicated lock connection is still usable.
func (l *Lease) Verify(ctx context.Context) error {
	if l == nil || l.conn == nil {
		return errors.New("leadership lease is closed")
	}
	var one int
	if err := l.conn.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		return fmt.Errorf("verify %s leadership: %w", l.name, err)
	}
	return nil
}

// Release unlocks the advisory lock and closes its dedicated connection.
func (l *Lease) Release(ctx context.Context) error {
	if l == nil || l.conn == nil {
		return nil
	}
	var unlocked bool
	_ = l.conn.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", l.key).Scan(&unlocked)
	err := l.conn.Close()
	l.conn = nil
	return err
}

// WithExclusiveLock serializes startup work such as migrations and bootstrap.
// It waits for the named lock instead of failing, so a second instance proceeds
// after the first has completed the idempotent startup phase.
func WithExclusiveLock(ctx context.Context, db *sql.DB, name string, fn func() error) error {
	delay := 200 * time.Millisecond
	for {
		lease, err := Acquire(ctx, db, name)
		if err == nil {
			defer func() {
				releaseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_ = lease.Release(releaseCtx)
			}()
			return fn()
		}
		if !errors.Is(err, ErrNotLeader) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay < time.Second {
			delay *= 2
		}
	}
}

// Elect repeatedly acquires name, runs role while the lease is healthy, and
// releases it when the role exits or the lock connection is lost.
func Elect(ctx context.Context, db *sql.DB, name string, role func(context.Context)) error {
	delay := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return nil
		}
		lease, err := Acquire(ctx, db, name)
		if errors.Is(err, ErrNotLeader) {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			if delay < 2*time.Second {
				delay *= 2
			}
			continue
		}
		if err != nil {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue
		}
		delay = 500 * time.Millisecond
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			role(runCtx)
		}()
		verify := time.NewTicker(5 * time.Second)
		healthy := true
		for healthy {
			select {
			case <-ctx.Done():
				healthy = false
			case <-done:
				healthy = false
			case <-verify.C:
				checkCtx, stop := context.WithTimeout(runCtx, 3*time.Second)
				err := lease.Verify(checkCtx)
				stop()
				if err != nil {
					healthy = false
				}
			}
		}
		verify.Stop()
		cancel()
		<-done
		_ = lease.Release(context.Background())
		if ctx.Err() != nil {
			return nil
		}
	}
}
