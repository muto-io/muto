// SPDX-License-Identifier: Apache-2.0

// Package nsdiag renders why test namespaces are still being deleted.
package nsdiag

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// Describe returns each namespace's finalizers and true deletion conditions.
func Describe(namespaces []corev1.Namespace) string {
	lines := make([]string, 0, len(namespaces))
	for _, ns := range namespaces {
		var finalizers []string
		for _, f := range ns.Spec.Finalizers {
			finalizers = append(finalizers, string(f))
		}
		finalizers = append(finalizers, ns.Finalizers...)

		var conditions []string
		for _, c := range ns.Status.Conditions {
			if c.Status == corev1.ConditionTrue {
				conditions = append(conditions, fmt.Sprintf("%s: %s", c.Type, c.Message))
			}
		}
		if len(conditions) == 0 {
			conditions = []string{"no deletion conditions"}
		}

		lines = append(lines, fmt.Sprintf("%s: finalizers=[%s]; %s",
			ns.Name, strings.Join(finalizers, ","), strings.Join(conditions, "; ")))
	}
	return strings.Join(lines, "\n")
}
