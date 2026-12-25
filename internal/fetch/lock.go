package fetch

import (
	"context"
	"sync"
)

// locks keeps two worlds from downloading or unpacking the same thing at once,
// without holding up worlds that need something else.
var locks struct {
	sync.Mutex
	held map[string]chan struct{}
}

func lock(ctx context.Context, key string, waiting func()) (unlock func(), err error) {
	locks.Lock()
	if locks.held == nil {
		locks.held = map[string]chan struct{}{}
	}
	c := locks.held[key]
	if c == nil {
		c = make(chan struct{}, 1)
		locks.held[key] = c
	}
	locks.Unlock()
	unlock = sync.OnceFunc(func() { <-c })
	select {
	case c <- struct{}{}:
		return unlock, nil
	default:
	}
	waiting()
	select {
	case c <- struct{}{}:
		return unlock, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// LockVersion must be held to call Ensure for a version, and for as long as a
// server may still be unpacking its files. It calls waiting if it has to wait.
// Unlocking twice does no harm.
func LockVersion(ctx context.Context, id string, waiting func()) (unlock func(), err error) {
	return lock(ctx, "version "+id, waiting)
}
