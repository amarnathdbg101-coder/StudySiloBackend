package servers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/amarnathdbg101-coder/gox/concx"
	"github.com/amarnathdbg101-coder/gox/httpx"
	"go.uber.org/zap"
)

// NewServer configures a high-performance HTTP server with production timeouts to prevent Slowloris attacks.
func NewServer(port string, handler http.Handler) *http.Server {
	return httpx.NewServer(
		fmt.Sprintf(":%s", port),
		handler,
		httpx.WithReadTimeout(60*time.Second),
		httpx.WithWriteTimeout(300*time.Second),
		httpx.WithIdleTimeout(120*time.Second),
	)
}

// StartServer launches the HTTP server in a separate goroutine.
func StartServer(server *http.Server, logger *zap.Logger) {
	go func() {
		logger.Info("server starting", zap.String("addr", server.Addr))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal("server failed to start", zap.Error(err))
		}
	}()
}

// GracefulShutdown waits for SIGINT or SIGTERM and cleanly shuts down active connections and background workers.
func GracefulShutdown(server *http.Server, stopApp context.CancelFunc, logger *zap.Logger) {
	sd := concx.NewShutdown()

	// Registered in reverse of execution order (concx.Shutdown runs hooks in LIFO order).
	sd.Register("http-server", func(ctx context.Context) error {
		return server.Shutdown(ctx)
	})
	if stopApp != nil {
		sd.Register("app-workers", func(_ context.Context) error {
			stopApp()
			return nil
		})
	}

	if err := sd.WaitForSignal(context.Background(), 10*time.Second); err != nil {
		logger.Error("server forced to shutdown", zap.Error(err))
	} else {
		logger.Info("server exited cleanly")
	}
}