// SPDX-License-Identifier: Apache-2.0

// Package clusterready waits for a new test cluster to be usable.
package clusterready

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// WaitForDefaultServiceAccount waits for the account without which the API
// server rejects Pods in the default namespace.
func WaitForDefaultServiceAccount(ctx context.Context, c client.Client) error {
	key := client.ObjectKey{Namespace: "default", Name: "default"}
	var last error
	err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		last = c.Get(ctx, key, &corev1.ServiceAccount{})
		return last == nil, nil
	})
	if err != nil {
		return fmt.Errorf("default service account: %w (last error: %v)", err, last)
	}
	return nil
}
