// SPDX-License-Identifier: Apache-2.0

package clusterready_test

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/muto-io/muto/test/internal/clusterready"
)

func defaultServiceAccount() *corev1.ServiceAccount {
	return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: "default"}}
}

func TestWaitReturnsOnceTheServiceAccountExists(t *testing.T) {
	gets := 0
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, w client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			// A new cluster creates the account a little after it starts.
			if gets++; gets == 3 {
				if err := w.Create(ctx, defaultServiceAccount()); err != nil {
					return err
				}
			}
			return w.Get(ctx, key, obj, opts...)
		},
	}).Build()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := clusterready.WaitForDefaultServiceAccount(ctx, c); err != nil {
		t.Fatal(err)
	}
	if gets < 3 {
		t.Errorf("returned after %d gets, before the account existed", gets)
	}
}

func TestWaitFailsWhenTheServiceAccountNeverAppears(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := clusterready.WaitForDefaultServiceAccount(ctx, fake.NewClientBuilder().Build()); err == nil {
		t.Fatal("no error")
	}
}
