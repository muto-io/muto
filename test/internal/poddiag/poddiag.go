// SPDX-License-Identifier: Apache-2.0

// Package poddiag renders why test Pods are not running.
package poddiag

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// Describe returns each Pod's phase, unmet conditions, waiting containers and events.
func Describe(pods []corev1.Pod, events []corev1.Event) string {
	if len(pods) == 0 {
		return "no pods"
	}
	lines := make([]string, 0, len(pods))
	for _, pod := range pods {
		parts := []string{fmt.Sprintf("%s: phase=%s", pod.Name, pod.Status.Phase)}
		for _, c := range pod.Status.Conditions {
			if c.Status != corev1.ConditionTrue && c.Message != "" {
				parts = append(parts, fmt.Sprintf("%s=%s: %s: %s", c.Type, c.Status, c.Reason, c.Message))
			}
		}
		for _, s := range pod.Status.ContainerStatuses {
			if w := s.State.Waiting; w != nil {
				parts = append(parts, fmt.Sprintf("%s waiting: %s: %s", s.Name, w.Reason, w.Message))
			}
		}
		for _, e := range events {
			if e.InvolvedObject.Kind == "Pod" && e.InvolvedObject.Name == pod.Name {
				reason := e.Reason
				if e.Count > 0 {
					reason = fmt.Sprintf("%s (x%d)", reason, e.Count)
				}
				parts = append(parts, fmt.Sprintf("event %s: %s", reason, e.Message))
			}
		}
		lines = append(lines, strings.Join(parts, "; "))
	}
	return strings.Join(lines, "\n")
}
