// SPDX-License-Identifier: Apache-2.0

package clusterready

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
)

// SkipEnv lets a run without a cluster skip the suite instead of failing it.
const SkipEnv = "MUTO_SKIP_WITHOUT_CLUSTER"

// SkipRequested reports whether SkipEnv opts in.
func SkipRequested() bool { return os.Getenv(SkipEnv) == "true" }

// errAnswered marks a failure of an API server that did respond.
var errAnswered = errors.New("the API server answered")

// MaySkip reports whether err may skip the suite instead of failing it: only on
// opt-in, and only while no API server has answered.
func MaySkip(err error) bool {
	return err != nil && SkipRequested() && !errors.Is(err, errAnswered)
}

// Attempt runs reach and returns a panic as an error: testcontainers panics
// when it finds no Docker host.
func Attempt(reach func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return reach()
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// WaitForAPIServer waits until the API server answers successfully.
func WaitForAPIServer(ctx context.Context, cfg *rest.Config) error {
	// The client's rate limit would replace the request's error with its own.
	cfg = rest.CopyConfig(cfg)
	cfg.QPS = -1
	// Any HTTP response is an answer. The request's error cannot tell: while
	// client-go waits to retry a 429 or 503, the deadline hides the status.
	var answered atomic.Bool
	cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			resp, err := next.RoundTrip(r)
			if resp != nil {
				answered.Store(true)
			}
			return resp, err
		})
	})
	c, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("API server: %w", err)
	}
	var last error
	err = wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		err := c.RESTClient().Get().AbsPath("/version").Do(ctx).Error()
		// A request cut off by the deadline says less than the one before it.
		if last == nil || ctx.Err() == nil {
			last = err
		}
		return err == nil, nil
	})
	if err != nil {
		err = fmt.Errorf("API server: %w (last error: %w)", err, last)
		if answered.Load() {
			return fmt.Errorf("%w: %w", errAnswered, err)
		}
		return err
	}
	return nil
}
