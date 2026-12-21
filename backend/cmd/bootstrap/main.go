// Command bootstrap crea una cuenta owner con su workspace. En el MVP no hay
// registro público (spec §7): es la forma de crear la primera cuenta.
//
// Uso: bootstrap -email ana@example.com -workspace "Acme"
//
// La contraseña se lee de stdin y nunca de un flag: un flag queda en el
// historial del shell y en la lista de procesos. Si stdin es una terminal se
// pide dos veces sin mostrarla; si no, se toma la primera línea.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Juampi095/Orkestria/backend/internal/adapters/postgres"
	"github.com/Juampi095/Orkestria/backend/internal/adapters/security"
	"github.com/Juampi095/Orkestria/backend/internal/application/auth"
	"github.com/Juampi095/Orkestria/backend/internal/domain/identity"
	"github.com/Juampi095/Orkestria/backend/internal/platform/config"
	"github.com/Juampi095/Orkestria/backend/internal/platform/ids"
)

const (
	dbTimeout = 10 * time.Second
	// Una contraseña válida ocupa a lo sumo 4 bytes por carácter, más el fin
	// de línea. Leer un byte más deja que la validación rechace las largas.
	maxPasswordInput = 4*identity.MaxPasswordLength + 2 + 1
)

// passwordReader obtiene la contraseña: de la terminal o de un pipe.
type passwordReader func() (string, error)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	readPassword := func() (string, error) { return readPasswordLine(os.Stdin) }
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		readPassword = func() (string, error) { return promptPassword(fd, os.Stderr) }
	}

	if err := run(ctx, logger, os.Args[1:], os.Stderr, readPassword); err != nil {
		logger.Error("bootstrap failed", slog.Any("error", err))
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger, args []string, usageOut io.Writer, readPassword passwordReader) error {
	flags := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	flags.SetOutput(usageOut)
	email := flags.String("email", "", "owner email (required)")
	workspaceName := flags.String("workspace", "", "workspace name (required)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 || *email == "" || *workspaceName == "" {
		flags.Usage()
		return errors.New("usage: bootstrap -email <email> -workspace <name> (password from stdin)")
	}

	cfg, err := config.LoadBase(os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	password, err := readPassword()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	pool, err := postgres.Connect(ctx, cfg.DatabaseURL, 0)
	if err != nil {
		return fmt.Errorf("connect to postgres: %w", err)
	}
	defer pool.Close()

	result, err := auth.BootstrapOwner(ctx, postgres.NewUserRepository(pool), security.Argon2idHasher{}, ids.NewUUID,
		auth.BootstrapInput{Email: *email, Password: password, WorkspaceName: *workspaceName})
	if err != nil {
		return err
	}
	// Solo IDs: el email es un dato personal y no hace falta repetirlo en el log.
	logger.Info("owner account created",
		slog.String("user_id", result.UserID),
		slog.String("workspace_id", result.WorkspaceID))
	return nil
}

// readPasswordLine lee la primera línea de r, sin el fin de línea (LF o CRLF).
// No recorta espacios: son caracteres válidos en una contraseña.
func readPasswordLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxPasswordInput)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read password: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// promptPassword pide la contraseña dos veces sin eco. Como no hay reset de
// contraseña en el MVP, un error de tipeo dejaría la cuenta inaccesible.
func promptPassword(fd int, prompt io.Writer) (string, error) {
	ask := func(label string) (string, error) {
		_, _ = fmt.Fprint(prompt, label)
		b, err := term.ReadPassword(fd)
		_, _ = fmt.Fprintln(prompt)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		return string(b), nil
	}
	first, err := ask("Password: ")
	if err != nil {
		return "", err
	}
	second, err := ask("Repeat password: ")
	if err != nil {
		return "", err
	}
	if first != second {
		return "", errors.New("passwords do not match")
	}
	return first, nil
}
