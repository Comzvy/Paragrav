//go:build windows

package iobus

import "context"

// WriteFifoNonBlocking returns false on Windows (POSIX FIFOs unavailable).
func WriteFifoNonBlocking(fifoPath, data string) bool {
	_ = GetSafePipePath(fifoPath)
	_ = data
	return false
}

// RunFifoListener returns ErrFifoUnsupported on Windows.
func RunFifoListener(ctx context.Context, fifoPath string, broker *EventBroker, maxEvents int) (int, error) {
	_ = ctx
	_ = GetSafePipePath(fifoPath)
	_ = broker
	_ = maxEvents
	return 0, ErrFifoUnsupported
}
