package iobus

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
)

const maxFilterLineBytes = 1024 * 1024

// ProcessStream tees lines from in to out while asynchronously dispatching filtered events to broker.
func ProcessStream(in io.Reader, out io.Writer, broker *EventBroker, maxLines int) (linesProcessed int, eventsEmitted int) {
	if in == nil {
		return 0, 0
	}
	queue := make(chan *Envelope, 256)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for env := range queue {
			if broker != nil {
				if _, err := broker.Publish(env, 0); err != nil && broker.Stderr != nil {
					fmt.Fprintf(broker.Stderr, "[StreamSplitter] Worker error publishing event: %v\n", err)
				}
			}
		}
	}()

	reader := bufio.NewReaderSize(in, 32*1024)
	var lineBuf bytes.Buffer
	for {
		lineBuf.Reset()
		hasBytes := false
		var readErr error
		for {
			chunk, err := reader.ReadSlice('\n')
			if len(chunk) > 0 {
				hasBytes = true
				if out != nil {
					_, _ = out.Write(chunk)
				}
				if rem := maxFilterLineBytes - lineBuf.Len(); rem > 0 {
					if len(chunk) <= rem {
						lineBuf.Write(chunk)
					} else {
						lineBuf.Write(chunk[:rem])
					}
				}
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			readErr = err
			break
		}
		if hasBytes {
			line := lineBuf.String()
			for _, filter := range DefaultFilters {
				if res := filter(line); res != nil {
					src := res.Source
					if src == "" {
						src = "stream"
					}
					if env, cerr := CreateEvent(res.Event, src, res.Data); cerr == nil {
						select {
						case queue <- env:
							eventsEmitted++
						default:
							if broker != nil && broker.Stderr != nil {
								fmt.Fprintf(broker.Stderr, "[StreamSplitter] Event queue full; dropping %s event to avoid backpressure\n", res.Event)
							}
						}
					}
				}
			}
			linesProcessed++
			if maxLines > 0 && linesProcessed >= maxLines {
				break
			}
		}
		if readErr != nil {
			break
		}
	}

	close(queue)
	wg.Wait()
	return linesProcessed, eventsEmitted
}
