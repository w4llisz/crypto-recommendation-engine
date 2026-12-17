package main

import (
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownWithIncompleteHeaders(t *testing.T) {
	if shutdownTimeout <= readHeaderTimeout {
		t.Fatal("shutdown budget must exceed the header timeout")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan struct{}, 1)
	srv := &http.Server{
		ReadHeaderTimeout: readHeaderTimeout,
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				select {
				case accepted <- struct{}{}:
				default:
				}
			}
		},
	}
	defer srv.Close()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not accept test connection")
	}
	// Leave the connection open without sending headers during shutdown.
	if err := shutdownHTTPServer(srv); err != nil {
		t.Fatalf("graceful shutdown with a new connection: %v", err)
	}
	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve returned %v, want ErrServerClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not exit after shutdown")
	}
}
