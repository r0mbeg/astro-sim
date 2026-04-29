// Gateway: HTTP + WebSocket server that bridges browser clients to sim-service via gRPC.
//
// Environment variables:
//
//	GATEWAY_ADDR        listen address          (default: :8080)
//	SIM_SERVICE_ADDR    sim-service gRPC target (default: localhost:50051)
//	STATIC_DIR          directory to serve as /  (default: "" — disabled)
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"astro-sim/gateway/internal/handler"
)

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	addr := getenv("GATEWAY_ADDR", ":8080")
	simAddr := getenv("SIM_SERVICE_ADDR", "localhost:50051")
	staticDir := getenv("STATIC_DIR", "")

	// -----------------------------------------------------------------------
	// gRPC connection to sim-service (shared across all WS connections).
	// -----------------------------------------------------------------------
	grpcConn, err := grpc.NewClient(
		simAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	if err != nil {
		log.Fatalf("gateway: grpc dial %s: %v", simAddr, err)
	}
	defer grpcConn.Close()
	log.Printf("gateway: connected to sim-service at %s", simAddr)

	// -----------------------------------------------------------------------
	// HTTP routes
	// -----------------------------------------------------------------------
	mux := http.NewServeMux()

	// Health check — used by docker-compose / load balancers.
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	// WebSocket endpoint — one stream per connection.
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		handler.Handle(w, r, grpcConn)
	})

	// Optional static file serving (frontend assets).
	if staticDir != "" {
		log.Printf("gateway: serving static files from %s", staticDir)
		mux.Handle("/", http.FileServer(http.Dir(staticDir)))
	}

	// -----------------------------------------------------------------------
	// HTTP server with graceful shutdown
	// -----------------------------------------------------------------------
	srv := &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0, // WebSocket connections are long-lived
		IdleTimeout:  60 * time.Second,
	}

	// Start server in background.
	serverErr := make(chan error, 1)
	go func() {
		log.Printf("gateway: listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Wait for OS signal or server error.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		log.Fatalf("gateway: server error: %v", err)
	case sig := <-quit:
		log.Printf("gateway: received signal %s, shutting down…", sig)
	}

	// Graceful shutdown: give in-flight WebSocket handlers up to 10 s to finish.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("gateway: shutdown error: %v", err)
	}
	log.Println("gateway: stopped")
}
