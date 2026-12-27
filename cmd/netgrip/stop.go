package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// stopGrace is what open requests get to finish. Event streams never do, so
// it has to stay under the 5 seconds procd waits before killing the process.
const stopGrace = 2 * time.Second

// serveUntil serves until ctx ends and then closes the panel. Something has to
// end the process: the agent and the history subscribe to SIGTERM for their
// own cleanup, and subscribing cancels the default action of exiting. The
// terminals go last, when no request is left that could start another one.
func serveUntil(ctx context.Context, srv *http.Server, serve func() error, closeTerminals func()) error {
	defer closeTerminals()
	failed := make(chan error, 1)
	go func() { failed <- serve() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.Background(), stopGrace)
	defer cancel()
	if err := srv.Shutdown(grace); errors.Is(err, context.DeadlineExceeded) {
		_ = srv.Close()
	}
	return nil
}
