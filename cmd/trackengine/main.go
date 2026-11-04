// TrackEngine is a REST API that turns the XML Irish Rail realtime API into
// clean JSON.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"git.rjm.ie/rjmurg/trackengine/internal/api"
	"git.rjm.ie/rjmurg/trackengine/internal/irishrail"
)

func envInt(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number, got '%s'", name, value)
	}
	return parsed, nil
}

// envTrustProxy accepts a hop count, with "false" meaning 0
func envTrustProxy() (int, error) {
	value := os.Getenv("TRUST_PROXY")
	if value == "false" {
		return 0, nil
	}

	hops, err := envInt("TRUST_PROXY", 0)
	if err != nil || hops < 0 {
		return 0, fmt.Errorf("TRUST_PROXY must be a number of proxies, got '%s'", value)
	}
	return hops, nil
}

// healthcheck is what the container's HEALTHCHECK runs, as the image has no
// shell or curl
func healthcheck(port int) error {
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz responded with %d", res.StatusCode)
	}
	return nil
}

// BASE_PATH defaults to where api.murga.cloud mounts us; set it empty to disable
func envBasePath() (string, error) {
	value, set := os.LookupEnv("BASE_PATH")
	if !set {
		return "/trackengine", nil
	}

	base := strings.TrimRight(value, "/")
	if base != "" && !strings.HasPrefix(base, "/") {
		return "", fmt.Errorf("BASE_PATH must start with '/', got '%s'", value)
	}
	return base, nil
}

func run() error {
	port, err := envInt("PORT", 3555)
	if err != nil {
		return err
	}

	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		return healthcheck(port)
	}

	rateLimit, err := envInt("RATE_LIMIT_PER_MINUTE", 120)
	if err != nil {
		return err
	}
	trustProxy, err := envTrustProxy()
	if err != nil {
		return err
	}
	timeoutMs, err := envInt("UPSTREAM_TIMEOUT_MS", 10_000)
	if err != nil {
		return err
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	basePath, err := envBasePath()
	if err != nil {
		return err
	}

	client := irishrail.New(irishrail.Options{Timeout: timeout})
	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           api.New(api.Options{Client: client, RateLimitPerMinute: rateLimit, TrustProxyHops: trustProxy, BasePath: basePath}),
		ReadHeaderTimeout: 5 * time.Second,
		// A request can wait on two upstream calls in a row
		WriteTimeout: 2*timeout + 5*time.Second,
		IdleTimeout:  time.Minute,
	}

	// Docker sends SIGTERM on stop; let in-flight requests finish first
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	go client.Run(ctx)

	failed := make(chan error, 1)
	go func() {
		slog.Info("listening", "port", port)
		failed <- server.ListenAndServe()
	}()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if err := run(); err != nil {
		slog.Error("exiting", "error", err)
		os.Exit(1)
	}
}
