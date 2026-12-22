package egress

import (
	"context"
	"errors"
	"net/http/httptrace"
	"sync"
)

var errUnfinished = errors.New("交換未完成")

// Start begins an exchange and returns once the transport has taken it. A
// caller that holds dispatch.lock thereby orders the exchange before any later
// withdrawal, without waiting for the network. The result waits for the end.
func Start[T any](ctx context.Context, exchange func(context.Context) (T, error)) func() (T, error) {
	var value T
	err := errUnfinished
	taken, done := make(chan struct{}), make(chan struct{})
	mark := sync.OnceFunc(func() { close(taken) })
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GetConn: func(string) { mark() }})
	go func() {
		// Nobody may wait forever, however the exchange ends.
		defer func() { mark(); close(done) }()
		value, err = exchange(ctx)
	}()
	<-taken
	return func() (T, error) { <-done; return value, err }
}
