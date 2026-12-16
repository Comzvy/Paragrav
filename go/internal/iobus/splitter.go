package iobus

import (
	"bufio"
	"fmt"
	"io"
	"sync"
)

// ProcessStream tees lines from in to out while asynchronously dispatching filtered events to broker.
func ProcessStream(in io.Reader, out io.Writer, broker *EventBroker, maxLines int) (linesProcessed int, eventsEmitted int) {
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
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			if out != nil {
				_, _ = io.WriteString(out, line)
			}
			for _, filter := range DefaultFilters {
				if res := filter(line); res != nil {
					src := res.Source
					if src == "" {
						src = "stream"
					}
					if env, cerr := CreateEvent(res.Event, src, res.Data); cerr == nil {
						queue <- env
						eventsEmitted++
					}
				}
			}
			linesProcessed++
			if maxLines > 0 && linesProcessed >= maxLines {
				break
			}
		}
		if err != nil {
			break
		}
	}

	close(queue)
	wg.Wait()
	return linesProcessed, eventsEmitted
}
