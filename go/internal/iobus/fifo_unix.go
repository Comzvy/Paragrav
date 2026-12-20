//go:build !windows

package iobus

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// WriteFifoNonBlocking writes one line to a named FIFO using O_WRONLY|O_NONBLOCK|O_NOFOLLOW.
// Returns false immediately (ENXIO) if no reader is open, preventing hangs.
func WriteFifoNonBlocking(fifoPath, data string) bool {
	safePath := GetSafePipePath(fifoPath)
	info, err := os.Lstat(safePath)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return false
	}
	fd, err := syscall.Open(safePath, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)

	payload := data
	if !strings.HasSuffix(payload, "\n") {
		payload += "\n"
	}
	buf := []byte(payload)
	for len(buf) > 0 {
		n, werr := syscall.Write(fd, buf)
		if errors.Is(werr, syscall.EINTR) {
			continue
		}
		if werr != nil || n <= 0 {
			return false
		}
		buf = buf[n:]
	}
	return true
}

func ensureFifo(fifoPath string) (string, error) {
	safePath := GetSafePipePath(fifoPath)
	info, err := os.Lstat(safePath)
	if err == nil {
		if info.Mode()&os.ModeNamedPipe == 0 {
			return "", fmt.Errorf("path %q exists and is not a FIFO", safePath)
		}
		return safePath, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	_ = os.MkdirAll(filepath.Dir(safePath), 0o700)
	if merr := syscall.Mkfifo(safePath, 0o600); merr == nil {
		return safePath, nil
	}
	fallback := filepath.Join(GetSafeRuntimeDir(), filepath.Base(fifoPath))
	if finfo, ferr := os.Lstat(fallback); ferr == nil {
		if finfo.Mode()&os.ModeNamedPipe == 0 {
			return "", fmt.Errorf("fallback path %q exists and is not a FIFO", fallback)
		}
		return fallback, nil
	} else if !os.IsNotExist(ferr) {
		return "", ferr
	}
	_ = os.MkdirAll(filepath.Dir(fallback), 0o700)
	if merr := syscall.Mkfifo(fallback, 0o600); merr != nil {
		return "", merr
	}
	return fallback, nil
}

// RunFifoListener creates (if needed) and listens on a named FIFO, publishing JSON envelopes to broker.
func RunFifoListener(ctx context.Context, fifoPath string, broker *EventBroker, maxEvents int) (int, error) {
	safePath, err := ensureFifo(fifoPath)
	if err != nil {
		return 0, err
	}

	if ctx != nil && ctx.Err() != nil {
		return 0, nil
	}

	// Open with O_RDWR|O_NONBLOCK so:
	// 1. Open never blocks waiting for a writer (allowing immediate ctx cancellation).
	// 2. Writers never race against ENXIO between reopen cycles.
	// 3. Go's netpoller registers the non-blocking FIFO fd, enabling SetReadDeadline wakeup on ctx.Done().
	fd, err := syscall.Open(safePath, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	f := os.NewFile(uintptr(fd), safePath)
	defer f.Close()

	done := make(chan struct{})
	var watchDone chan struct{}
	if ctx != nil {
		watchDone = make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-ctx.Done():
				if derr := f.SetReadDeadline(time.Now()); derr != nil {
					_ = f.Close()
				}
			case <-done:
			}
		}()
	}
	defer func() {
		close(done)
		if watchDone != nil {
			<-watchDone
		}
	}()

	eventsRead := 0
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if ctx != nil && ctx.Err() != nil {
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
			return eventsRead, nil
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return eventsRead, nil
	}
	if serr := scanner.Err(); serr != nil {
		return eventsRead, serr
	}
	return eventsRead, nil
}
