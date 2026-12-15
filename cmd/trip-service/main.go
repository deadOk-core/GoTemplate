package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	grpclib "google.golang.org/grpc"

	"github.com/deadOk-core/GoTemplate/internal/config"
	"github.com/deadOk-core/GoTemplate/internal/container"
)

func main() {
	if err := run(context.Background()); err != nil {
		logger := slog.New(
			slog.NewJSONHandler(os.Stdout, nil),
		)

		logger.Error(
			"application failed",
			"service", "trip-service",
			"trace_id", "",
			"span_id", "",
			"error", err,
		)

		os.Exit(1)
	}
}

func run(rootCtx context.Context) error {
	ctx, stop := signal.NotifyContext(
		rootCtx,
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	app, err := container.NewContainer(ctx, cfg)
	if err != nil {
		return fmt.Errorf("create application: %w", err)
	}

	httpListener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		return startupError(rootCtx, app, cfg, fmt.Errorf("listen HTTP: %w", err))
	}
	grpcListener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		_ = httpListener.Close()
		return startupError(rootCtx, app, cfg, fmt.Errorf("listen gRPC: %w", err))
	}
	serverErrors := make(chan error, 2)

	go func() {
		err := app.Server.Serve(httpListener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		if err != nil {
			err = fmt.Errorf("HTTP server error: %w", err)
		}
		serverErrors <- err
	}()

	app.Logger.InfoContext(
		ctx,
		"HTTP server started",
		"address", cfg.HTTPAddr,
	)

	go func() {
		err := app.GRPCServer.Serve(grpcListener)
		if errors.Is(err, grpclib.ErrServerStopped) {
			err = nil
		}
		if err != nil {
			err = fmt.Errorf("gRPC server error: %w", err)
		}
		serverErrors <- err
	}()
	app.Logger.InfoContext(ctx, "gRPC server started", "address", cfg.GRPCAddr)

	app.Logger.InfoContext(ctx, "service started")
	var serveErr error

	select {
	case serveErr = <-serverErrors:

	case <-ctx.Done():
		app.Logger.InfoContext(rootCtx, "shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.WithoutCancel(rootCtx),
		cfg.ShutdownTimeout,
	)
	defer cancel()

	shutdownDone := make(chan error, 1)

	go func() {
		transportErr := app.Shutdown(shutdownCtx)
		if shutdownCtx.Err() != nil {
			shutdownDone <- transportErr
			return
		}
		closeErr := app.Close(shutdownCtx)
		shutdownDone <- errors.Join(transportErr, closeErr)
	}()

	select {
	case err := <-shutdownDone:
		if err != nil {
			return errors.Join(serveErr, fmt.Errorf("application shutdown: %w", err))
		}

	case <-shutdownCtx.Done():
		return errors.Join(serveErr, fmt.Errorf("application shutdown: %w", shutdownCtx.Err()))
	}

	if serveErr != nil {
		return serveErr
	}

	app.Logger.InfoContext(rootCtx, "HTTP and gRPC servers stopped")
	app.Logger.InfoContext(rootCtx, "service stopped")

	return nil
}

func startupError(ctx context.Context, app *container.Container, cfg config.Config, cause error) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	return errors.Join(cause, app.Close(cleanupCtx))
}
