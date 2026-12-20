package main

import (
	"context"
	"io"
)

// Keyring lookups and writes to inherited stdout can block in platform code
// without a cancellation API. This CLI runs one operation and exits on timeout.
// A late result must never start a request or block the worker sending it.
func awaitResult[T any](ctx context.Context, run func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, networkError(err)
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := run()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		if err := ctx.Err(); err != nil {
			return zero, networkError(err)
		}
		return r.value, r.err
	case <-ctx.Done():
		return zero, networkError(ctx.Err())
	}
}

type contextWriter struct {
	ctx context.Context
	out io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.Write(p)
}

func writeOutput(ctx context.Context, out io.Writer, stdout bool, write func(io.Writer) error) error {
	writer := contextWriter{ctx, out}
	if stdout {
		_, err := awaitResult(ctx, func() (struct{}, error) { return struct{}{}, write(writer) })
		return err
	}
	// Finish any outstanding file write before withOutput closes/removes the file.
	err := write(writer)
	if ctx.Err() != nil {
		return networkError(ctx.Err())
	}
	return err
}
