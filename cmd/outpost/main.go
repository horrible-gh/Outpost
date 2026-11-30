// Command outpost runs the Outpost server: patrol playbooks, missions and
// journals for AI patrollers, with a web console for the operator.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/horrible-gh/Outpost/internal/core"
	"github.com/horrible-gh/Outpost/internal/httpapi"
	"github.com/horrible-gh/Outpost/internal/webui"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:6877", "address to listen on; use 0.0.0.0:6877 to serve the local network")
	dataDir := flag.String("data", "outpost-data", "data directory (state file, journals, setup token)")
	secure := flag.Bool("secure-cookies", false, "mark the session cookie Secure (set when served over HTTPS)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	if err := run(*listen, *dataDir, *secure); err != nil {
		slog.Error("outpost stopped", "error", err)
		os.Exit(1)
	}
}

func run(listen, dataDir string, secure bool) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	svc, err := core.Open(core.Options{Dir: dataDir})
	if err != nil {
		return err
	}
	setupPath := filepath.Join(dataDir, "setup-token")
	needsSetup, err := httpapi.EnsureSetupToken(svc, setupPath)
	if err != nil {
		return err
	}
	if needsSetup {
		abs, _ := filepath.Abs(setupPath)
		slog.Warn("no administrator yet: open the web console and enter the setup token from this file", "file", abs)
	}

	api := httpapi.New(httpapi.Config{Service: svc, SetupTokenPath: setupPath, UI: webui.Handler(), SecureCookies: secure})
	server := &http.Server{
		Addr:              listen,
		Handler:           api,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := svc.Sweep(); err != nil {
					slog.Warn("sweep failed", "error", err)
				}
				if err := svc.FlushUsage(); err != nil {
					slog.Warn("token usage flush failed", "error", err)
				}
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	slog.Info("outpost started", "listen", listen, "data", dataDir)

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = server.Shutdown(shutdownCtx)
	if flushErr := svc.FlushUsage(); flushErr != nil {
		slog.Warn("token usage flush failed", "error", flushErr)
	}
	return err
}
