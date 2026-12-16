package storeutil

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestGetHTML_RetriesOnceOn503AndSucceeds(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("<html>ok</html>"))
	}))
	defer srv.Close()

	body, err := GetHTML(context.Background(), srv.Client(), srv.URL)
	if err != nil {
		t.Fatalf("GetHTML expected success on retry, got err=%v", err)
	}
	if body != "<html>ok</html>" {
		t.Fatalf("unexpected body: %q", body)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

func TestGetHTML_FailFastOn429(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, err := GetHTML(context.Background(), srv.Client(), srv.URL)
	if err == nil {
		t.Fatalf("expected error on HTTP 429")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt (no retry on 429), got %d", got)
	}
}

func TestGetHTML_SkipsRetryWhenDeadlineShort(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err := GetHTML(ctx, srv.Client(), srv.URL)
	if err == nil {
		t.Fatalf("expected error on HTTP 503")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt when <2s budget left, got %d", got)
	}
}

func TestGetHTML_HonorsContextCancelDuringRetryBackoff(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(25*time.Millisecond, cancel)

	start := time.Now()
	_, err := GetHTML(ctx, srv.Client(), srv.URL)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected fast cancellation during retry backoff, took %v", elapsed)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt before cancel, got %d", got)
	}
}
