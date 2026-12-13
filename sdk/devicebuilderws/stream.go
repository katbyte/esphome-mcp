package devicebuilderws

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Event is one event of a stream: output for a line a command printed, result for how it ended, and others named by the command (job_queued,
// reachability_state).
type Event struct {
	Name string
	Data json.RawMessage
}

// stopWait is how long a stream that is given up on waits for the dashboard to take the request to stop it.
const stopWait = 5 * time.Second

// Stream sends a command that answers with events (devices/logs, devices/validate, firmware/follow_job) and hands each event to onEvent, in order
// and from the calling goroutine, until the command's result comes. It answers that result, read into what into points at unless into is nil.
//
// A stream that never ends by itself (firmware/follow_jobs, subscribe_events) ends when ctx does: the dashboard is told to stop it, and the
// context's error is answered. onEvent may also end it early by answering an error, which is answered in turn.
func (c *Conn) Stream(ctx context.Context, method string, params []any, onEvent func(Event) error, into any) error {
	args, err := record(method, params)
	if err != nil {
		return err
	}
	if c.isRead != nil && !c.isRead(method) {
		return fmt.Errorf("%s: %w", method, ErrOnlyReads)
	}

	l, err := c.connected(ctx)
	if err != nil {
		return err
	}

	events := newQueue()
	id, p, err := l.send(ctx, method, args, events)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}

	stop := func(cause error) error {
		l.forget(id)
		// the caller's context is done, so the request to stop is sent under one of its own that keeps its values
		l.stop(context.WithoutCancel(ctx), id)

		return fmt.Errorf("%s: %w", method, cause)
	}

	for {
		select {
		case <-ctx.Done():
			return stop(ctx.Err())

		case <-events.ready:
			for _, e := range events.take() {
				if err := onEvent(e); err != nil {
					return stop(err)
				}
			}

		case got, ok := <-p.result:
			if !ok {
				return fmt.Errorf("%s: %w", method, l.lost)
			}
			// every event came before the result, so what is queued is handed over first
			for _, e := range events.take() {
				if err := onEvent(e); err != nil {
					return fmt.Errorf("%s: %w", method, err)
				}
			}

			return c.answer(method, got, into)
		}
	}
}

// stop asks the dashboard to stop the stream under id, without waiting to hear that it did. A stream is stopped by the id it was sent under.
func (l *link) stop(ctx context.Context, id string) {
	select {
	case <-l.done:
		return
	default:
	}

	ctx, cancel := context.WithTimeout(ctx, stopWait)
	defer cancel()

	sent, p, err := l.send(ctx, "devices/stop_stream", map[string]json.RawMessage{"stream_id": json.RawMessage(`"` + id + `"`)}, nil)
	if err != nil {
		return
	}

	select {
	case <-p.result:
	case <-ctx.Done():
		l.forget(sent)
	}
}

// queue holds a stream's events between the listener, which must never wait on a slow reader, and the stream's own goroutine.
type queue struct {
	mu     sync.Mutex
	events []Event
	ready  chan struct{} // has something in it whenever events does
}

func newQueue() *queue {
	return &queue{ready: make(chan struct{}, 1)}
}

// push adds an event and wakes the reader.
func (q *queue) push(e Event) {
	q.mu.Lock()
	q.events = append(q.events, e)
	q.mu.Unlock()

	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// take answers every event waiting, oldest first, and empties the queue.
func (q *queue) take() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()

	out := q.events
	q.events = nil

	return out
}
