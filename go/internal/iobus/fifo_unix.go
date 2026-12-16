//go:build !windows

package iobus

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// WriteFifoNonBlocking writes one line to a named FIFO using O_WRONLY|O_NONBLOCK.
// Returns false immediately (ENXIO) if no reader is open, preventing hangs.
func WriteFifoNonBlocking(fifoPath, data string) bool {
	safePath := GetSafePipePath(fifoPath)
	if _, err := os.Stat(safePath); err != nil {
		return false
	}
	fd, err := syscall.Open(safePath, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)

	payload := data
	if !strings.HasSuffix(payload, "\n") {
		payload += "\n"
	}
	_, err = syscall.Write(fd, []byte(payload))
	return err == nil
}

// RunFifoListener creates (if needed) and listens on a named FIFO, publishing JSON envelopes to broker.
func RunFifoListener(ctx context.Context, fifoPath string, broker *EventBroker, maxEvents int) (int, error) {
	safePath := GetSafePipePath(fifoPath)
	if _, err := os.Stat(safePath); os.IsNotExist(err) {
		if err := syscall.Mkfifo(safePath, 0o600); err != nil {
			safePath = filepath.Join(GetSafeRuntimeDir(), filepath.Base(fifoPath))
			if _, serr := os.Stat(safePath); os.IsNotExist(serr) {
				if merr := syscall.Mkfifo(safePath, 0o600); merr != nil {
					return 0, merr
				}
			}
		}
	}

	eventsRead := 0
	for {
		if ctx != nil && ctx.Err() != nil {
			return eventsRead, nil
		}
		f, err := os.Open(safePath)
		if err != nil {
			return eventsRead, err
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if ctx != nil && ctx.Err() != nil {
				_ = f.Close()
				return eventsRead, nil
			}
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			env, derr := DeserializeEvent(line)
			if derr != nil {
				if broker != nil && broker.Stderr != nil {
					fmt.Fprintf(broker.Stderr, "[FifoInput] Bad event skipped: %v\n", derr)
				}
				continue
			}
			if broker != nil {
				_, _ = broker.Publish(env, 0)
			}
			eventsRead++
			if maxEvents > 0 && eventsRead >= maxEvents {
				_ = f.Close()
				return eventsRead, nil
			}
		}
		_ = f.Close()
	}
}
