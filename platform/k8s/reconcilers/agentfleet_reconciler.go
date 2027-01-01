// SPDX-License-Identifier: Apache-2.0
package reconcilers

import (
	"context"
	"slices"

	"github.com/muto-io/muto/platform/k8s/metrics"
	"github.com/muto-io/muto/platform/k8s/tracing"
	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

type AgentFleetReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func (r *AgentFleetReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return metrics.ObserveReconcile("agentfleet", func() (ctrl.Result, error) {
		fleet := &v1alpha1.AgentFleet{}
		if err := r.Get(ctx, req.NamespacedName, fleet); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}

		var total, running, completed int32
		for _, jobRef := range fleet.Spec.JobRefs {
			job := &v1alpha1.AgentJob{}
			if err := r.Get(ctx, client.ObjectKey{Name: jobRef, Namespace: req.Namespace}, job); err != nil {
				continue
			}
			total++
			switch job.Status.Phase {
			case "Running":
				running++
			case "Succeeded", "Failed":
				completed++
			}
		}

		fleet.Status.TotalJobs = total
		fleet.Status.RunningJobs = running
		fleet.Status.CompletedJobs = completed
		return ctrl.Result{}, r.Status().Update(ctx, fleet)
	})
}

// FleetsForJob returns the fleets that count job.
func (r *AgentFleetReconciler) FleetsForJob(ctx context.Context, job client.Object) []reconcile.Request {
	fleets := &v1alpha1.AgentFleetList{}
	if err := r.List(ctx, fleets, client.InNamespace(job.GetNamespace())); err != nil {
		log.FromContext(ctx).Error(err, "unable to list fleets", "agentjob", job.GetName())
		return nil
	}
	var requests []reconcile.Request
	for i := range fleets.Items {
		if slices.Contains(fleets.Items[i].Spec.JobRefs, job.GetName()) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&fleets.Items[i])})
		}
	}
	return requests
}

func (r *AgentFleetReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.AgentFleet{}).
		Watches(&v1alpha1.AgentJob{}, handler.EnqueueRequestsFromMapFunc(r.FleetsForJob)).
		Complete(tracing.WrapReconciler("AgentFleetReconciler.Reconcile", r))
}
