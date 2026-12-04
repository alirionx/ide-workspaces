/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Command webui serves the REST API, the extAuth endpoint and the embedded single-page app.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alirionx/ide-workspaces/internal/version"
	"github.com/alirionx/ide-workspaces/internal/webui/server"
	"github.com/alirionx/ide-workspaces/web"
)

func main() {
	var listenAddr string
	var shutdownTimeout time.Duration
	flag.StringVar(&listenAddr, "listen-address", ":8080", "The address the web UI listens on.")
	flag.DurationVar(&shutdownTimeout, "shutdown-timeout", 15*time.Second,
		"How long to wait for open requests on shutdown.")
	flag.Parse()

	// Structured JSON logs (NF-21).
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	if err := run(listenAddr, shutdownTimeout, log); err != nil {
		log.Error("Web UI stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run(listenAddr string, shutdownTimeout time.Duration, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           server.New(web.Dist(), log),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("Starting web UI", "address", listenAddr, "version", version.Version, "commit", version.Commit)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("Shutting down web UI")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
