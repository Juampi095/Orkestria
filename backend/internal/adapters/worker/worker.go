// Package worker es el runtime del motor de ejecución: corre los loops que
// toman jobs de la cola durable y el reaper que recupera leases vencidos.
// Es un adaptador de entrada, como httpapi: recibe trabajo y llama a la
// aplicación, sin reglas de negocio propias. Corre dentro del proceso del API
// (decisión D1), pero su ciclo de vida es independiente: Run se puede mover a
// un proceso aparte sin cambios.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Juampi095/Orkestria/backend/internal/domain/execution"
)

// Processor procesa un job de la cola por llamada. Devuelve false si no había
// trabajo; un error con true indica que el job se tomó pero algo falló.
type Processor interface {
	ProcessNext(ctx context.Context) (bool, error)
}

// Reaper recupera los jobs cuyo worker dejó de responder.
type Reaper interface {
	RecoverExpiredLeases(ctx context.Context) (int, error)
}

// Config son los tiempos del runtime.
type Config struct {
	// PollInterval es la espera cuando la cola está vacía (decisión D2).
	PollInterval time.Duration
	// ReapInterval es cada cuánto corre el reaper.
	ReapInterval time.Duration
	// ShutdownTimeout es cuánto se espera a los jobs en curso al apagar
	// antes de cancelarlos.
	ShutdownTimeout time.Duration
}

// Run corre un loop por processor más el reaper hasta que ctx se cancele.
// Al apagar, ningún loop toma jobs nuevos y Run espera a que terminen los que
// están en curso, como máximo cfg.ShutdownTimeout; después les cancela el
// contexto. Un job cortado no se pierde: el reaper lo recupera cuando vence su
// lease, en este proceso o en otro.
func Run(ctx context.Context, logger *slog.Logger, processors []Processor, reaper Reaper, cfg Config) {
	// Los jobs corren con un contexto que no se cancela con la señal de
	// apagado: si lo hiciera, un nodo a punto de terminar perdería su
	// resultado y se repetiría entero después.
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()

	var wg sync.WaitGroup
	for _, p := range processors {
		wg.Go(func() { work(ctx, workCtx, logger, p, cfg.PollInterval) })
	}
	wg.Go(func() { reap(ctx, workCtx, logger, reaper, cfg.ReapInterval) })

	<-ctx.Done()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(cfg.ShutdownTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logger.Warn("worker shutdown timed out; cancelling in-flight jobs")
		cancelWork()
		<-done
	}
}

// work toma jobs mientras haya; con la cola vacía espera pollInterval.
func work(ctx, workCtx context.Context, logger *slog.Logger, p Processor, pollInterval time.Duration) {
	for ctx.Err() == nil {
		if processOne(workCtx, logger, p) {
			continue // puede haber más trabajo: se vuelve a consultar ya
		}
		sleep(ctx, pollInterval)
	}
}

// processOne procesa un job y registra lo que salió mal. El motor ya convierte
// el panic de un nodo en un fallo registrado; este recover es la última red
// para uno fuera de ese tramo (por ejemplo al tomar el job o al registrar el
// fallo): no tira el proceso y el job, si se tomó, lo recupera el reaper.
func processOne(ctx context.Context, logger *slog.Logger, p Processor) (processed bool) {
	defer func() {
		if v := recover(); v != nil {
			logger.Error("worker recovered from a panic", slog.Any("panic", v), slog.String("stack", string(debug.Stack())))
			processed = false // esperar antes de volver a intentar: un panic repetido no debe girar en vacío
		}
	}()
	processed, err := p.ProcessNext(ctx)
	switch {
	case err == nil:
	case errors.Is(err, execution.ErrLeaseLost):
		// Esperable si el nodo tardó más que el lease: otro worker lo retomó.
		logger.Warn("job lease lost; result discarded", slog.Any("error", err))
	default:
		logger.Error("job processing failed", slog.Any("error", err))
	}
	return processed
}

// reap corre el reaper al arrancar (recupera lo que dejó un proceso caído) y
// después cada interval.
func reap(ctx, workCtx context.Context, logger *slog.Logger, r Reaper, interval time.Duration) {
	for {
		// Con error puede haber recuperado otros jobs igual: se registran ambos.
		n, err := r.RecoverExpiredLeases(workCtx)
		if err != nil {
			logger.Error("lease recovery failed", slog.Any("error", err))
		}
		if n > 0 {
			logger.Warn("recovered jobs with expired leases", slog.Int("count", n))
		}
		if !sleep(ctx, interval) {
			return
		}
	}
}

// sleep espera d o hasta que ctx se cancele; devuelve false si se canceló.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
