// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// leaseServer is an API server that only knows one Lease.
type leaseServer struct {
	mu    sync.Mutex
	lease *coordinationv1.Lease
	reads int
}

func (s *leaseServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.Contains(r.URL.Path, "/namespaces/muto-system/leases") {
		http.NotFound(w, r) // events
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.reads++
		if s.lease == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound,
			})
			return
		}
	case http.MethodPost, http.MethodPut:
		lease := &coordinationv1.Lease{}
		if err := json.NewDecoder(r.Body).Decode(lease); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.lease = lease
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.lease)
}

func (s *leaseServer) holder() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease == nil || s.lease.Spec.HolderIdentity == nil {
		return ""
	}
	return *s.lease.Spec.HolderIdentity
}

// startElectingManager closes started once the manager runs leader-only work.
func startElectingManager(t *testing.T, s *leaseServer) (started chan struct{}, stop func()) {
	t.Helper()
	api := httptest.NewServer(s)
	t.Cleanup(api.Close)

	cfg := &rest.Config{Host: api.URL, ContentConfig: rest.ContentConfig{ContentType: "application/json"}}
	mgr, err := newManager(cfg, "0", "0", true, "muto-system")
	if err != nil {
		t.Fatalf("newManager: %v", err)
	}
	started = make(chan struct{})
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return nil
	})); err != nil {
		t.Fatalf("Add: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("manager exited with error: %v", err)
		}
	})
	t.Cleanup(stop)
	return started, stop
}

func TestManagerWaitsWhileAnotherReplicaLeads(t *testing.T) {
	other, seconds, now := "other-replica", int32(15), metav1.NowMicro()
	s := &leaseServer{lease: &coordinationv1.Lease{
		TypeMeta:   metav1.TypeMeta{Kind: "Lease", APIVersion: "coordination.k8s.io/v1"},
		ObjectMeta: metav1.ObjectMeta{Name: "muto-operator.muto.io", Namespace: "muto-system"},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity: &other, LeaseDurationSeconds: &seconds, AcquireTime: &now, RenewTime: &now,
		},
	}}
	started, _ := startElectingManager(t, s)

	select {
	case <-started:
		t.Fatal("ran leader-only work while another replica holds the lease")
	case <-time.After(3 * time.Second):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads == 0 {
		t.Error("never looked at the lease")
	}
}

func TestManagerTakesFreeLeaseAndReleasesItOnStop(t *testing.T) {
	s := &leaseServer{}
	started, stop := startElectingManager(t, s)

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("never became leader")
	}
	if s.holder() == "" {
		t.Fatal("leading without holding the lease")
	}
	stop()
	if got := s.holder(); got != "" {
		t.Errorf("lease still held by %q after stop", got)
	}
}
