package postgres

import (
	"io"
	"log/slog"
)

// discardLogger evita ensuciar la salida de los tests con logs de goose.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
