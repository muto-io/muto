// SPDX-License-Identifier: Apache-2.0

package clusterready_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"k8s.io/client-go/rest"

	"github.com/muto-io/muto/test/internal/clusterready"
)

func TestSkipIsRequestedOnlyByTrue(t *testing.T) {
	for value, want := range map[string]bool{"true": true, "": false, "1": false, "TRUE": false, "false": false} {
		t.Setenv(clusterready.SkipEnv, value)
		if got := clusterready.SkipRequested(); got != want {
			t.Errorf("%q: got %v, want %v", value, got, want)
		}
	}
}

func TestAttemptReturnsAPanicAsAnError(t *testing.T) {
	err := clusterready.Attempt(func() error { panic("rootless Docker not found") })
	if err == nil || !strings.Contains(err.Error(), "rootless Docker not found") {
		t.Fatalf("got %v", err)
	}
}

func TestAttemptReturnsTheError(t *testing.T) {
	want := errors.New("no cluster")
	if err := clusterready.Attempt(func() error { return want }); !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
}

func TestWaitForAPIServerRetriesUntilItAnswers(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"gitVersion":"v1.27.1"}`))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := clusterready.WaitForAPIServer(ctx, &rest.Config{Host: server.URL}); err != nil {
		t.Fatal(err)
	}
	if requests.Load() < 3 {
		t.Errorf("returned after %d requests", requests.Load())
	}
}

func TestWaitForAPIServerGivesUpOnAServerThatNeverAnswers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := clusterready.WaitForAPIServer(ctx, &rest.Config{Host: server.URL}); err == nil {
		t.Fatal("no error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("took %s", elapsed)
	}
}

func waitBriefly(t *testing.T, cfg *rest.Config) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	return clusterready.WaitForAPIServer(ctx, cfg)
}

func TestWaitForAPIServerReportsWhyItCannotConnect(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	// A tight rate limit must not replace the request's own error.
	err := waitBriefly(t, &rest.Config{Host: server.URL, QPS: 1, Burst: 1})
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("got %v", err)
	}
}

func TestSkipIsAllowedOnlyWhileTheServerHasNotAnswered(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer refusing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	answered := waitBriefly(t, &rest.Config{Host: refusing.URL})
	unreachable := waitBriefly(t, &rest.Config{Host: closed.URL})

	t.Setenv(clusterready.SkipEnv, "true")
	if clusterready.MaySkip(answered) {
		t.Errorf("may skip although the server answered: %v", answered)
	}
	if !clusterready.MaySkip(unreachable) {
		t.Errorf("may not skip an unreachable server: %v", unreachable)
	}
	if clusterready.MaySkip(nil) {
		t.Error("may skip without an error")
	}

	t.Setenv(clusterready.SkipEnv, "")
	if clusterready.MaySkip(unreachable) {
		t.Error("may skip without the opt-in")
	}
}

// client-go sleeps on Retry-After before it reports the status, so the deadline
// can end the request with no status at all.
func TestSkipIsNotAllowedWhileTheClientWaitsToRetry(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(code)
		}))
		defer server.Close()

		err := waitBriefly(t, &rest.Config{Host: server.URL})

		t.Setenv(clusterready.SkipEnv, "true")
		if err == nil || clusterready.MaySkip(err) {
			t.Errorf("%d: may skip although the server answered: %v", code, err)
		}
	}
}
