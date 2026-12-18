package interop

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
)

// TestOpenWorkerPoolValidatesOptions verifies invalid pool construction inputs
// fail before any worker startup happens.
func TestOpenWorkerPoolValidatesOptions(parseT *testing.T) {
	if _, parseErr := OpenWorkerPool(context.Background(), WorkerPoolOptions{}); !IsCode(parseErr, CodeInvalid) {
		parseT.Fatalf("expected invalid worker pool size, got %v", parseErr)
	}
	if _, parseErr := OpenWorkerPool(context.Background(), WorkerPoolOptions{
		Size:       1,
		QueueLimit: -1,
		OpenWorker: func(context.Context) (Worker, error) { return Worker{}, nil },
	}); !IsCode(parseErr, CodeInvalid) {
		parseT.Fatalf("expected invalid worker pool queue limit, got %v", parseErr)
	}
	if _, parseErr := OpenWorkerPool(context.Background(), WorkerPoolOptions{
		Size: 1,
	}); !IsCode(parseErr, CodeInvalid) {
		parseT.Fatalf("expected invalid nil worker pool factory, got %v", parseErr)
	}
}

// TestOpenWorkerPoolRoutesRequestsAcrossWorkers verifies concurrent requests are
// distributed across the fixed worker set.
func TestOpenWorkerPoolRoutesRequestsAcrossWorkers(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		start := make(chan int, 2)
		release := make(chan struct{})
		nextWorkerID := 0

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       2,
			QueueLimit: 0,
			OpenWorker: func(context.Context) (Worker, error) {
				nextWorkerID++
				workerID := nextWorkerID
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						start <- workerID
						<-release
						return WorkerMessage{Phase: "result", Name: "task", Payload: map[string]any{"worker": workerID}}, nil
					},
					terminate: func() error { return nil },
				}, nil
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		resultACh := make(chan int, 1)
		go func() {
			result, reqErr := RequestWorkerDecoded[map[string]int, map[string]int, map[string]int](context.Background(), pool, "task", map[string]int{"job": 1}, nil)
			if reqErr != nil {
				s.T.Errorf("expected pooled decoded request A, got %v", reqErr)
				return
			}
			resultACh <- result["worker"]
		}()
		resultBCh := make(chan int, 1)
		go func() {
			result, reqErr := RequestWorkerDecoded[map[string]int, map[string]int, map[string]int](context.Background(), pool, "task", map[string]int{"job": 2}, nil)
			if reqErr != nil {
				s.T.Errorf("expected pooled decoded request B, got %v", reqErr)
				return
			}
			resultBCh <- result["worker"]
		}()

		workerA := readWorkerPoolInt(s.T, start, "first pooled worker start")
		workerB := readWorkerPoolInt(s.T, start, "second pooled worker start")
		if workerA == workerB {
			s.T.Fatalf("expected two distinct pooled workers, got %d and %d", workerA, workerB)
		}

		close(release)

		resultA := readWorkerPoolInt(s.T, resultACh, "first pooled request result")
		resultB := readWorkerPoolInt(s.T, resultBCh, "second pooled request result")
		if resultA == resultB {
			s.T.Fatalf("expected pooled requests to finish on distinct workers, got %d and %d", resultA, resultB)
		}
		if pool.GetSize() != 2 || pool.GetQueueLimit() != 0 {
			s.T.Fatalf("expected pooled limits size=2 queue=0, got size=%d queue=%d", pool.GetSize(), pool.GetQueueLimit())
		}
		if closeErr := pool.Close(); closeErr != nil {
			s.T.Fatalf("expected pooled close, got %v", closeErr)
		}
	})
}

// TestWorkerPoolHonorsQueueBackpressure verifies bounded queueing blocks later
// requests until capacity frees or the request context expires.
func TestWorkerPoolHonorsQueueBackpressure(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		release := make(chan struct{})
		started := make(chan struct{}, 1)

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 0,
			OpenWorker: func(context.Context) (Worker, error) {
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						started <- struct{}{}
						<-release
						return WorkerMessage{Phase: "result", Name: "task"}, nil
					},
					terminate: func() error { return nil },
				}, nil
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		firstDone := make(chan error, 1)
		go func() {
			_, reqErr := pool.Request(context.Background(), "task", nil, nil)
			firstDone <- reqErr
		}()
		readWorkerPoolSignal(s.T, started, "first pooled request start")

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if _, reqErr := pool.Request(ctx, "task", nil, nil); !IsCode(reqErr, CodeTimeout) {
			s.T.Fatalf("expected pooled queue timeout, got %v", reqErr)
		}

		close(release)
		if reqErr := readWorkerPoolError(s.T, firstDone, "first pooled request completion"); reqErr != nil {
			s.T.Fatalf("expected first pooled request to succeed, got %v", reqErr)
		}
		if closeErr := pool.Close(); closeErr != nil {
			s.T.Fatalf("expected pooled close, got %v", closeErr)
		}
	})
}

// TestWorkerPoolDrainWaitsForAcceptedWork verifies drain rejects new requests
// while allowing already accepted queued work to finish.
func TestWorkerPoolDrainWaitsForAcceptedWork(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		started := make(chan int, 2)
		releaseFirst := make(chan struct{})
		releaseSecond := make(chan struct{})
		requestCount := 0
		terminateCount := 0
		var terminateMu sync.Mutex

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 1,
			OpenWorker: func(context.Context) (Worker, error) {
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						requestCount++
						started <- requestCount
						if requestCount == 1 {
							<-releaseFirst
						} else {
							<-releaseSecond
						}
						return WorkerMessage{Phase: "result", Name: "task", Payload: map[string]any{"count": requestCount}}, nil
					},
					terminate: func() error {
						terminateMu.Lock()
						terminateCount++
						terminateMu.Unlock()
						return nil
					},
				}, nil
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		firstDone := make(chan error, 1)
		go func() {
			_, reqErr := pool.Request(context.Background(), "task", nil, nil)
			firstDone <- reqErr
		}()
		if startedCount := readWorkerPoolInt(s.T, started, "first pooled request start"); startedCount != 1 {
			s.T.Fatalf("expected first pooled request start marker 1, got %d", startedCount)
		}

		secondDone := make(chan error, 1)
		go func() {
			_, reqErr := pool.Request(context.Background(), "task", nil, nil)
			secondDone <- reqErr
		}()
		// Wait until the second request has acquired its admission slot and is queued.
		s.Wait()

		drainDone := make(chan error, 1)
		go func() {
			drainDone <- pool.Drain(context.Background())
		}()
		// Wait until Drain has closed admissions and is waiting on in-flight work.
		s.Wait()

		if _, reqErr := pool.Request(context.Background(), "task", nil, nil); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected pooled request rejection after drain, got %v", reqErr)
		}

		close(releaseFirst)
		if reqErr := readWorkerPoolError(s.T, firstDone, "first pooled request completion"); reqErr != nil {
			s.T.Fatalf("expected first pooled request to succeed, got %v", reqErr)
		}
		if startedCount := readWorkerPoolInt(s.T, started, "second pooled request start"); startedCount != 2 {
			s.T.Fatalf("expected second pooled request start marker 2, got %d", startedCount)
		}
		close(releaseSecond)
		if reqErr := readWorkerPoolError(s.T, secondDone, "second pooled request completion"); reqErr != nil {
			s.T.Fatalf("expected second pooled request to succeed, got %v", reqErr)
		}
		if drainErr := readWorkerPoolError(s.T, drainDone, "pooled drain completion"); drainErr != nil {
			s.T.Fatalf("expected pooled drain to succeed, got %v", drainErr)
		}

		terminateMu.Lock()
		closed := terminateCount
		terminateMu.Unlock()
		if closed != 1 {
			s.T.Fatalf("expected pooled drain to terminate one worker, got %d", closed)
		}
	})
}

// TestWorkerPoolCloseCancelsQueuedAndRunningRequests verifies immediate close
// interrupts active work and rejects queued or future requests.
func TestWorkerPoolCloseCancelsQueuedAndRunningRequests(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		started := make(chan struct{}, 1)
		terminated := make(chan struct{})
		terminateCount := 0
		var terminateMu sync.Mutex

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 1,
			OpenWorker: func(context.Context) (Worker, error) {
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						started <- struct{}{}
						select {
						case <-terminated:
							return WorkerMessage{}, wrapError("Worker.Request", "task", CodeDisposed, context.Canceled)
						case <-time.After(250 * time.Millisecond):
							return WorkerMessage{Phase: "result", Name: "task"}, nil
						}
					},
					terminate: func() error {
						terminateMu.Lock()
						terminateCount++
						terminateMu.Unlock()
						select {
						case <-terminated:
						default:
							close(terminated)
						}
						return nil
					},
				}, nil
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		firstDone := make(chan error, 1)
		go func() {
			_, reqErr := pool.Request(context.Background(), "task", nil, nil)
			firstDone <- reqErr
		}()
		readWorkerPoolSignal(s.T, started, "running pooled request start")

		secondDone := make(chan error, 1)
		go func() {
			_, reqErr := pool.Request(context.Background(), "task", nil, nil)
			secondDone <- reqErr
		}()
		s.Wait()

		if closeErr := pool.Close(); closeErr != nil {
			s.T.Fatalf("expected pooled close, got %v", closeErr)
		}
		if reqErr := readWorkerPoolError(s.T, firstDone, "running pooled request close result"); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected running pooled request disposed on close, got %v", reqErr)
		}
		if reqErr := readWorkerPoolError(s.T, secondDone, "queued pooled request close result"); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected queued pooled request disposed on close, got %v", reqErr)
		}
		if _, reqErr := pool.Request(context.Background(), "task", nil, nil); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected future pooled request disposed after close, got %v", reqErr)
		}

		terminateMu.Lock()
		closed := terminateCount
		terminateMu.Unlock()
		if closed != 1 {
			s.T.Fatalf("expected pooled close to terminate one worker, got %d", closed)
		}
	})
}

// TestWorkerPoolReplacesDisposedWorkers verifies unexpected worker disposal
// triggers automatic capacity repair for later requests.
func TestWorkerPoolReplacesDisposedWorkers(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		openCount := 0
		terminateCount := 0
		var terminateMu sync.Mutex

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 0,
			OpenWorker: func(context.Context) (Worker, error) {
				openCount++
				workerID := openCount
				if workerID == 1 {
					return Worker{
						request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
							return WorkerMessage{}, wrapError("Worker.Request", "task", CodeDisposed, errors.New("worker disposed"))
						},
						terminate: func() error {
							terminateMu.Lock()
							terminateCount++
							terminateMu.Unlock()
							return nil
						},
					}, nil
				}
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						return WorkerMessage{Phase: "result", Name: "task", Payload: map[string]any{"worker": workerID}}, nil
					},
					terminate: func() error {
						terminateMu.Lock()
						terminateCount++
						terminateMu.Unlock()
						return nil
					},
				}, nil
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		if _, reqErr := pool.Request(context.Background(), "task", nil, nil); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected first pooled request disposed, got %v", reqErr)
		}

		result, err := RequestWorkerDecoded[map[string]int, map[string]int, map[string]int](context.Background(), pool, "task", nil, nil)
		if err != nil {
			s.T.Fatalf("expected repaired pooled request to succeed, got %v", err)
		}
		if result["worker"] != 2 {
			s.T.Fatalf("expected repaired pooled request to use replacement worker 2, got %v", result)
		}
		if openCount != 2 {
			s.T.Fatalf("expected pooled replacement worker open count 2, got %d", openCount)
		}
		if closeErr := pool.Close(); closeErr != nil {
			s.T.Fatalf("expected pooled close after repair, got %v", closeErr)
		}

		terminateMu.Lock()
		closed := terminateCount
		terminateMu.Unlock()
		if closed != 1 {
			s.T.Fatalf("expected pooled close after repair to terminate one live worker, got %d", closed)
		}
	})
}

// TestWorkerPoolClosesWhenReplacementFails verifies replacement failure closes
// the pool so later requests fail fast with a clear repair error.
func TestWorkerPoolClosesWhenReplacementFails(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		openCount := 0
		terminateCount := 0
		replacementErr := errors.New("replacement failed")
		replacementStarted := make(chan struct{}, 1)
		var terminateMu sync.Mutex

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 0,
			OpenWorker: func(context.Context) (Worker, error) {
				openCount++
				if openCount == 1 {
					return Worker{
						request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
							return WorkerMessage{}, wrapError("Worker.Request", "task", CodeDisposed, errors.New("worker disposed"))
						},
						terminate: func() error {
							terminateMu.Lock()
							terminateCount++
							terminateMu.Unlock()
							return nil
						},
					}, nil
				}
				select {
				case replacementStarted <- struct{}{}:
				default:
				}
				return Worker{}, replacementErr
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		_, err = pool.Request(context.Background(), "task", nil, nil)
		if !IsCode(err, CodeDisposed) {
			s.T.Fatalf("expected disposed pooled request while repair is starting, got %v", err)
		}
		readWorkerPoolSignal(s.T, replacementStarted, "pooled replacement attempt")
		s.Wait()

		_, repairErr := pool.Request(context.Background(), "task", nil, nil)
		if !IsCode(repairErr, CodeRemote) {
			s.T.Fatalf("expected pooled repair failure to surface on later requests, got %v", repairErr)
		}
		if !strings.Contains(repairErr.Error(), "WorkerPool.ReplaceWorker") || !strings.Contains(repairErr.Error(), "replacement failed") {
			s.T.Fatalf("expected pooled replacement failure details, got %v", repairErr)
		}
		terminateMu.Lock()
		closed := terminateCount
		terminateMu.Unlock()
		if closed != 1 {
			s.T.Fatalf("expected pooled replacement failure to terminate tracked worker set, got %d", closed)
		}
	})
}

// TestWorkerPoolCancelsReplacementWhenClosed verifies shutdown cancels any
// in-flight worker repair so the pool does not keep booting a replacement
// after close.
func TestWorkerPoolCancelsReplacementWhenClosed(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		repairStarted := make(chan struct{}, 1)
		repairCanceled := make(chan struct{}, 1)
		openCount := 0
		terminateCount := 0
		var terminateMu sync.Mutex

		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 0,
			OpenWorker: func(ctx context.Context) (Worker, error) {
				openCount++
				if openCount == 1 {
					return Worker{
						request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
							return WorkerMessage{}, wrapError("Worker.Request", "task", CodeDisposed, errors.New("worker disposed"))
						},
						terminate: func() error {
							terminateMu.Lock()
							terminateCount++
							terminateMu.Unlock()
							return nil
						},
					}, nil
				}
				select {
				case repairStarted <- struct{}{}:
				default:
				}
				select {
				case <-ctx.Done():
					select {
					case repairCanceled <- struct{}{}:
					default:
					}
					return Worker{}, ctx.Err()
				case <-time.After(250 * time.Millisecond):
					return Worker{}, errors.New("repair worker open timed out waiting for cancellation")
				}
			},
		})
		if err != nil {
			s.T.Fatalf("expected worker pool, got %v", err)
		}

		if _, reqErr := pool.Request(context.Background(), "task", nil, nil); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected disposed pooled request before repair cancellation, got %v", reqErr)
		}
		readWorkerPoolSignal(s.T, repairStarted, "pooled repair start")

		if closeErr := pool.Close(); closeErr != nil {
			s.T.Fatalf("expected pooled close while cancelling repair, got %v", closeErr)
		}
		readWorkerPoolSignal(s.T, repairCanceled, "pooled repair cancellation")

		if _, reqErr := pool.Request(context.Background(), "task", nil, nil); !IsCode(reqErr, CodeDisposed) {
			s.T.Fatalf("expected disposed pooled request after close, got %v", reqErr)
		}

		terminateMu.Lock()
		closed := terminateCount
		terminateMu.Unlock()
		if closed != 1 {
			s.T.Fatalf("expected pooled close to terminate the live worker set once, got %d", closed)
		}
	})
}

// readWorkerPoolInt waits for one integer result from a test channel.
func readWorkerPoolInt(parseT *testing.T, parseValues <-chan int, parseLabel string) int {
	parseT.Helper()
	select {
	case parseValue := <-parseValues:
		return parseValue
	case <-time.After(200 * time.Millisecond):
		parseT.Fatalf("timed out waiting for %s", parseLabel)
		return 0
	}
}

// readWorkerPoolSignal waits for one signal from a test channel.
func readWorkerPoolSignal(parseT *testing.T, parseValues <-chan struct{}, parseLabel string) {
	parseT.Helper()
	select {
	case <-parseValues:
	case <-time.After(200 * time.Millisecond):
		parseT.Fatalf("timed out waiting for %s", parseLabel)
	}
}

// readWorkerPoolError waits for one error result from a test channel.
func readWorkerPoolError(parseT *testing.T, parseValues <-chan error, parseLabel string) error {
	parseT.Helper()
	select {
	case parseValue := <-parseValues:
		return parseValue
	case <-time.After(200 * time.Millisecond):
		parseT.Fatalf("timed out waiting for %s", parseLabel)
		return nil
	}
}
