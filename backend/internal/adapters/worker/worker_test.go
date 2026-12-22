package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

const (
	waitLimit = 2 * time.Second       // tope para esperar algo que tiene que pasar
	quietTime = 50 * time.Millisecond // ventana para comprobar que algo NO pasa
	forever   = time.Hour             // intervalo que el test nunca llega a esperar
)

// syncBuffer es un buffer de logs seguro para escrituras concurrentes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newLogger() (*slog.Logger, *syncBuffer) {
	buf := &syncBuffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

// processorFunc adapta una función al puerto Processor.
type processorFunc func(ctx context.Context) (bool, error)

func (f processorFunc) ProcessNext(ctx context.Context) (bool, error) { return f(ctx) }

// reaperFunc adapta una función al puerto Reaper.
type reaperFunc func(ctx context.Context) (int, error)

func (f reaperFunc) RecoverExpiredLeases(ctx context.Context) (int, error) { return f(ctx) }

var idleReaper = reaperFunc(func(context.Context) (int, error) { return 0, nil })

// scripted devuelve un processor que responde con script[i] en la llamada i
// (la última respuesta se repite) y avisa cada llamada por calls.
func scripted(calls chan<- int, script ...func() (bool, error)) Processor {
	var (
		mu sync.Mutex
		n  int
	)
	return processorFunc(func(context.Context) (bool, error) {
		mu.Lock()
		i := n
		n++
		mu.Unlock()
		calls <- i
		return script[min(i, len(script)-1)]()
	})
}

func result(processed bool, err error) func() (bool, error) {
	return func() (bool, error) { return processed, err }
}

// start corre Run en una goroutine y devuelve cómo apagarlo y esperar.
func start(t *testing.T, logger *slog.Logger, processors []Processor, reaper Reaper, cfg Config) (cancel func(), done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		Run(ctx, logger, processors, reaper, cfg)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	return cancel, finished
}

func waitCalls(t *testing.T, calls <-chan int, n int) {
	t.Helper()
	for range n {
		select {
		case <-calls:
		case <-time.After(waitLimit):
			t.Fatalf("expected %d processor calls", n)
		}
	}
}

func assertNoCall(t *testing.T, calls <-chan int, why string) {
	t.Helper()
	select {
	case i := <-calls:
		t.Fatalf("unexpected processor call #%d: %s", i, why)
	case <-time.After(quietTime):
	}
}

func waitDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatalf("Run did not return: %s", what)
	}
}

func TestRunDrainsTheQueueThenPolls(t *testing.T) {
	logger, _ := newLogger()
	calls := make(chan int, 10)
	p := scripted(calls, result(true, nil), result(true, nil), result(true, nil), result(false, nil))
	cancel, done := start(t, logger, []Processor{p}, idleReaper, Config{PollInterval: forever, ReapInterval: forever, ShutdownTimeout: time.Second})

	// Tres jobs seguidos sin esperar, y la cuarta consulta encuentra la cola vacía.
	waitCalls(t, calls, 4)
	assertNoCall(t, calls, "an empty queue must wait for the poll interval")

	cancel()
	waitDone(t, done, "the poll wait must end on shutdown")
}

func TestRunPollsAgainAfterTheInterval(t *testing.T) {
	logger, _ := newLogger()
	calls := make(chan int, 100)
	p := scripted(calls, result(false, nil))
	start(t, logger, []Processor{p}, idleReaper, Config{PollInterval: time.Millisecond, ReapInterval: forever, ShutdownTimeout: time.Second})
	waitCalls(t, calls, 3)
}

func TestRunSurvivesFailures(t *testing.T) {
	logger, logs := newLogger()
	calls := make(chan int, 100)
	p := scripted(calls,
		result(false, errors.New("claim job: connection refused")),
		result(true, fmt.Errorf("complete node x: %w", execution.ErrLeaseLost)),
		func() (bool, error) { panic("runner bug") },
		result(false, nil),
	)
	start(t, logger, []Processor{p}, idleReaper, Config{PollInterval: time.Millisecond, ReapInterval: forever, ShutdownTimeout: time.Second})

	// El loop sigue después de cada falla.
	waitCalls(t, calls, 5)
	out := logs.String()
	for _, want := range []string{
		`"level":"ERROR","msg":"job processing failed","error":"claim job: connection refused"`,
		`"level":"WARN","msg":"job lease lost; result discarded"`,
		`"level":"ERROR","msg":"worker recovered from a panic","panic":"runner bug"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs do not contain %s\nlogs:\n%s", want, out)
		}
	}
}

func TestRunWaitsForTheJobInFlight(t *testing.T) {
	logger, _ := newLogger()
	calls := make(chan int, 10)
	release := make(chan struct{})
	jobCtxErr := make(chan error, 1)
	p := scripted(calls, func() (bool, error) { <-release; return true, nil })
	// El processor de arriba no ve el contexto; este lo envuelve para registrarlo.
	wrapped := processorFunc(func(ctx context.Context) (bool, error) {
		processed, err := p.ProcessNext(ctx)
		jobCtxErr <- ctx.Err()
		return processed, err
	})
	cancel, done := start(t, logger, []Processor{wrapped}, idleReaper, Config{PollInterval: forever, ReapInterval: forever, ShutdownTimeout: time.Minute})

	waitCalls(t, calls, 1)
	cancel()
	select {
	case <-done:
		t.Fatal("Run returned while a job was still running")
	case <-time.After(quietTime):
	}

	close(release)
	waitDone(t, done, "after the job in flight finished")
	if err := <-jobCtxErr; err != nil {
		t.Errorf("the job's context was cancelled by the shutdown signal: %v", err)
	}
	assertNoCall(t, calls, "no new jobs after shutdown")
}

func TestRunCancelsJobsAfterTheShutdownTimeout(t *testing.T) {
	logger, logs := newLogger()
	started := make(chan struct{})
	p := processorFunc(func(ctx context.Context) (bool, error) {
		close(started)
		<-ctx.Done() // un nodo que no termina hasta que lo cancelan
		return true, ctx.Err()
	})
	cancel, done := start(t, logger, []Processor{p}, idleReaper, Config{PollInterval: forever, ReapInterval: forever, ShutdownTimeout: 20 * time.Millisecond})

	<-started
	cancel()
	waitDone(t, done, "the shutdown timeout must cancel the job")
	if !strings.Contains(logs.String(), "worker shutdown timed out") {
		t.Errorf("missing shutdown timeout warning; logs:\n%s", logs.String())
	}
}

func TestRunReapsAtStartAndPeriodically(t *testing.T) {
	logger, logs := newLogger()
	reaps := make(chan struct{}, 100)
	var (
		mu sync.Mutex
		n  int
	)
	reaper := reaperFunc(func(context.Context) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		reaps <- struct{}{}
		switch n {
		case 1:
			return 3, nil
		case 2:
			// Recuperó dos y falló con uno: se registran ambas cosas.
			return 2, errors.New("recover expired leases: job j-9: fail node: execution is FAILED, want RUNNING")
		default:
			return 0, nil
		}
	})
	cancel, done := start(t, logger, nil, reaper, Config{PollInterval: forever, ReapInterval: time.Millisecond, ShutdownTimeout: time.Second})

	for range 3 {
		select {
		case <-reaps:
		case <-time.After(waitLimit):
			t.Fatal("the reaper did not run periodically")
		}
	}
	cancel()
	waitDone(t, done, "the reaper must stop on shutdown")

	out := logs.String()
	for _, want := range []string{
		`"level":"WARN","msg":"recovered jobs with expired leases","count":3`,
		`"level":"ERROR","msg":"lease recovery failed"`,
		`"level":"WARN","msg":"recovered jobs with expired leases","count":2`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs do not contain %s\nlogs:\n%s", want, out)
		}
	}
}

func TestRunReapsImmediatelyOnStart(t *testing.T) {
	logger, _ := newLogger()
	reaped := make(chan struct{}, 1)
	reaper := reaperFunc(func(context.Context) (int, error) {
		select {
		case reaped <- struct{}{}:
		default:
		}
		return 0, nil
	})
	start(t, logger, nil, reaper, Config{PollInterval: forever, ReapInterval: forever, ShutdownTimeout: time.Second})
	select {
	case <-reaped:
	case <-time.After(waitLimit):
		t.Fatal("the reaper must run once at start, before the first interval")
	}
}
