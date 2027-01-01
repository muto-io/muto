// SPDX-License-Identifier: Apache-2.0
package reconcilers

import (
	"context"
	goerrors "errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/core/scheduler"
	"github.com/muto-io/muto/platform/k8s/metrics"
	"github.com/muto-io/muto/platform/k8s/tracing"
	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// agentJobFinalizer is added to every AgentJob so that its spawned agents are
// explicitly terminated before the AgentJob object is removed. Dropping the
// Pods' OwnerReference (so agents can live on non-K8s platforms too) means
// Kubernetes garbage collection no longer cleans them up on delete; this
// finalizer replaces that, and works identically whether the agents were
// spawned on K8s or CF.
const agentJobFinalizer = "muto.io/agentjob-cleanup"

type AgentJobReconciler struct {
	client.Client
	Scheme  *runtime.Scheme
	Adapter scheduler.PlatformAdapter
}

func (r *AgentJobReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return metrics.ObserveReconcile("agentjob", func() (ctrl.Result, error) {
		job := &v1alpha1.AgentJob{}
		if err := r.Get(ctx, req.NamespacedName, job); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}

		if !job.DeletionTimestamp.IsZero() {
			return r.finalizeAgentJob(ctx, job)
		}

		if !controllerutil.ContainsFinalizer(job, agentJobFinalizer) {
			controllerutil.AddFinalizer(job, agentJobFinalizer)
			if err := r.Update(ctx, job); err != nil {
				return ctrl.Result{}, fmt.Errorf("add finalizer: %w", err)
			}
		}

		switch job.Status.Phase {
		case "", "Pending":
			return r.reconcilePending(ctx, job)
		case "Running":
			return r.reconcileRunning(ctx, job)
		case "Succeeded", "Failed":
			return r.reconcileTerminal(ctx, job)
		case "Terminating":
			return r.reconcileTerminating(ctx, job)
		}
		return ctrl.Result{}, nil
	})
}

func (r *AgentJobReconciler) reconcilePending(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	tenant := &v1alpha1.Tenant{}
	if err := r.Get(ctx, types.NamespacedName{Name: job.Spec.TenantRef}, tenant); err != nil {
		return ctrl.Result{}, fmt.Errorf("get tenant %q: %w", job.Spec.TenantRef, err)
	}

	// The adapter picks the tenant's compute (e.g. its CF space) from TenantRef
	// alone, so a job outside the tenant's namespace must not spawn anything.
	if job.Namespace != tenant.Spec.Namespace {
		return ctrl.Result{}, fmt.Errorf("agentjob namespace %q is not tenant %q's namespace %q",
			job.Namespace, tenant.Name, tenant.Spec.Namespace)
	}

	// Claim the job before spawning anything. The status write carries the
	// object's resourceVersion, so a stale cached copy fails here instead of
	// spawning from an outdated spec or status.
	job.Status.Phase = "Pending"
	if err := r.Status().Update(ctx, job); err != nil {
		return ctrl.Result{}, fmt.Errorf("claim agentjob: %w", err)
	}

	// Agents that an earlier, unfinished attempt already spawned. spent lists
	// every agent that may be alive; ids and keys are those the spec still wants.
	spent := slices.Clone(job.Status.AgentIDs)
	spentKeys := make([]string, len(spent))
	copy(spentKeys, job.Status.AgentKeys)
	saved := make(map[string]string, len(spent))
	for i, id := range spent {
		saved[spentKeys[i]] = id
	}

	// Count per role, not per entry, so repeated roles get unique names.
	roleTotals := map[string]int32{}
	for _, roleSpec := range job.Spec.Agents {
		roleTotals[roleSpec.Role] += max(roleSpec.MaxReplicas, 1)
	}

	var ids, keys []string
	perRole := map[string]int32{}
	for _, roleSpec := range job.Spec.Agents {
		replicas := roleSpec.MaxReplicas
		if replicas == 0 {
			replicas = 1
		}

		for i := int32(0); i < replicas; i++ {
			index := perRole[roleSpec.Role]
			key := fmt.Sprintf("%s/%d", roleSpec.Role, index)
			perRole[roleSpec.Role]++
			id, ok := saved[key]
			if !ok {
				var err error
				id, err = r.Adapter.SpawnAgent(ctx, r.buildAgentSpec(job, roleSpec, tenant, roleTotals[roleSpec.Role], index))
				if goerrors.Is(err, agent.ErrNotReady) {
					// Requeue rather than block; the job stays Pending.
					return ctrl.Result{RequeueAfter: 5 * time.Second}, r.trackAgents(ctx, job, spent, spentKeys)
				}
				if err != nil {
					return ctrl.Result{}, goerrors.Join(fmt.Errorf("spawn agent: %w", err), r.trackAgents(ctx, job, spent, spentKeys))
				}
				spent = append(spent, id)
				spentKeys = append(spentKeys, key)
			}
			ids = append(ids, id)
			keys = append(keys, key)
		}
	}

	// Roles or replicas removed from the spec since they were spawned.
	for _, id := range spent {
		if slices.Contains(ids, id) {
			continue
		}
		if err := r.terminateOwned(ctx, job, id); err != nil {
			return ctrl.Result{}, goerrors.Join(fmt.Errorf("terminate removed agent %s: %w", id, err),
				r.trackAgents(ctx, job, spent, spentKeys))
		}
	}
	totalAgents := len(ids)
	if totalAgents == 0 {
		return r.failEmptyJob(ctx, job)
	}
	now := metav1.Now()
	job.Status.Phase = "Running"
	job.Status.ActiveAgents = int32(totalAgents)
	job.Status.StartedAt = &now
	job.Status.AgentIDs = ids
	job.Status.AgentKeys = keys
	if err := r.Status().Update(ctx, job); err != nil {
		return ctrl.Result{}, goerrors.Join(err, r.trackAgents(ctx, job, ids, keys))
	}
	metrics.JobStarted(tenant.Name, int32(totalAgents))
	return ctrl.Result{}, nil
}

// trackAgents records spawned agents when reconcilePending cannot finish, so
// that a retry reuses them and deleting the job still terminates them. It
// patches only status.agentIDs and agentKeys, without an optimistic lock, so it also lands
// when the job was modified or marked for deletion while agents were spawning.
func (r *AgentJobReconciler) trackAgents(ctx context.Context, job *v1alpha1.AgentJob, agentIDs, agentKeys []string) error {
	if len(agentIDs) == 0 {
		return nil
	}
	base := job.DeepCopy()
	base.Status.AgentIDs = nil
	base.Status.AgentKeys = nil
	patched := base.DeepCopy()
	patched.Status.AgentIDs = agentIDs
	patched.Status.AgentKeys = agentKeys
	if err := r.Status().Patch(ctx, patched, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("track spawned agents %v: %w", agentIDs, err)
	}
	return nil
}

func (r *AgentJobReconciler) reconcileRunning(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	if len(job.Status.AgentIDs) == 0 {
		return r.adoptLegacyPods(ctx, job)
	}

	allDone, anyFailed, newResult := true, false, false
	for _, id := range job.Status.AgentIDs {
		if !inJobNamespace(job, id) {
			anyFailed = true
			continue
		}
		result, finished := job.Status.AgentResults[id]
		if !finished {
			owned, err := r.owns(ctx, job, id)
			if err == nil && !owned {
				anyFailed = true
				continue
			}
			var ev *agent.Event
			if err == nil {
				ev, err = r.Adapter.AgentStatus(ctx, id)
			}
			if err != nil {
				statusErr := fmt.Errorf("agent status %s: %w", id, err)
				if newResult {
					statusErr = goerrors.Join(statusErr, r.Status().Update(ctx, job))
				}
				return ctrl.Result{}, statusErr
			}
			if ev == nil {
				allDone = false
				continue
			}
			result = "Succeeded"
			if ev.Type == agent.EventFailed {
				result = "Failed"
			}
			// Keep it: the Pod may be removed.
			if job.Status.AgentResults == nil {
				job.Status.AgentResults = map[string]string{}
			}
			job.Status.AgentResults[id] = result
			newResult = true
		}
		if result == "Failed" {
			anyFailed = true
		}
	}

	if !allDone {
		if newResult {
			if err := r.Status().Update(ctx, job); err != nil {
				return ctrl.Result{}, fmt.Errorf("save agent results: %w", err)
			}
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	phase := "Succeeded"
	if anyFailed {
		phase = "Failed"
	}

	var startedAt time.Time
	if job.Status.StartedAt != nil {
		startedAt = job.Status.StartedAt.Time
	}
	activeAgents := job.Status.ActiveAgents

	now := metav1.Now()
	job.Status.CompletedAt = &now
	job.Status.ActiveAgents = 0
	job.Status.Phase = phase
	if err := r.Status().Update(ctx, job); err != nil {
		return ctrl.Result{}, err
	}

	metrics.JobFinished(job.Spec.TenantRef, strings.ToLower(phase), startedAt, activeAgents)
	return ctrl.Result{RequeueAfter: time.Duration(job.Spec.TTLAfterCompletion) * time.Second}, nil
}

// adoptLegacyPods tracks the Pods of a job that was already Running before
// status.agentIDs existed, which would otherwise never finish. Those Pods carry
// a controller OwnerReference to the job; Pods spawned through the adapter
// never do. The IDs use K8sAdapter's "<namespace>/<name>" form.
func (r *AgentJobReconciler) adoptLegacyPods(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(job.Namespace),
		client.MatchingLabels{"muto.io/job": job.Name}); err != nil {
		return ctrl.Result{}, fmt.Errorf("list pre-upgrade pods: %w", err)
	}
	for i := range pods.Items {
		if metav1.IsControlledBy(&pods.Items[i], job) {
			job.Status.AgentIDs = append(job.Status.AgentIDs, job.Namespace+"/"+pods.Items[i].Name)
		}
	}
	if len(job.Status.AgentIDs) > 0 {
		if err := r.Status().Update(ctx, job); err != nil {
			return ctrl.Result{}, err
		}
	} else if len(job.Spec.Agents) == 0 {
		return r.failEmptyJob(ctx, job)
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
}

// failEmptyJob fails an agentless job created before the CRD rejected them.
func (r *AgentJobReconciler) failEmptyJob(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	now := metav1.Now()
	job.Status.Phase = "Failed"
	job.Status.CompletedAt = &now
	job.Status.ActiveAgents = 0
	job.Status.AgentIDs = nil
	job.Status.AgentKeys = nil
	if err := r.Status().Update(ctx, job); err != nil {
		return ctrl.Result{}, err
	}
	// Both calls, so the failure is counted and the gauges don't change.
	metrics.JobStarted(job.Spec.TenantRef, 0)
	metrics.JobFinished(job.Spec.TenantRef, "failed", time.Time{}, 0)
	return ctrl.Result{RequeueAfter: time.Duration(job.Spec.TTLAfterCompletion) * time.Second}, nil
}

func (r *AgentJobReconciler) reconcileTerminal(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	if job.Spec.TTLAfterCompletion <= 0 {
		return ctrl.Result{}, nil
	}
	if job.Status.CompletedAt == nil {
		return ctrl.Result{}, nil
	}
	elapsed := time.Since(job.Status.CompletedAt.Time)
	ttl := time.Duration(job.Spec.TTLAfterCompletion) * time.Second
	if elapsed < ttl {
		return ctrl.Result{RequeueAfter: ttl - elapsed}, nil
	}
	job.Status.Phase = "Terminating"
	return ctrl.Result{RequeueAfter: 0}, r.Status().Update(ctx, job)
}

func (r *AgentJobReconciler) reconcileTerminating(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	if err := r.terminateAgents(ctx, job); err != nil {
		return ctrl.Result{}, err
	}
	// Remove the finalizer before deleting so this TTL-driven delete doesn't
	// re-enter finalizeAgentJob and terminate every agent a second time.
	if controllerutil.ContainsFinalizer(job, agentJobFinalizer) {
		controllerutil.RemoveFinalizer(job, agentJobFinalizer)
		if err := r.Update(ctx, job); err != nil {
			return ctrl.Result{}, fmt.Errorf("remove finalizer: %w", err)
		}
	}
	if err := r.Delete(ctx, job); err != nil && !errors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("delete agentjob: %w", err)
	}
	return ctrl.Result{}, nil
}

// finalizeAgentJob runs when an AgentJob has a DeletionTimestamp set (a
// direct delete, not the TTL->Terminating path). It terminates every
// tracked agent before removing the finalizer, since dropping the Pods'
// OwnerReference means nothing else will clean them up.
func (r *AgentJobReconciler) finalizeAgentJob(ctx context.Context, job *v1alpha1.AgentJob) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(job, agentJobFinalizer) {
		return ctrl.Result{}, nil
	}
	if err := r.terminateAgents(ctx, job); err != nil {
		return ctrl.Result{}, err
	}
	wasRunning := job.Status.Phase == "Running"
	controllerutil.RemoveFinalizer(job, agentJobFinalizer)
	if err := r.Update(ctx, job); err != nil {
		return ctrl.Result{}, fmt.Errorf("remove finalizer: %w", err)
	}
	// After the finalizer removal, so a retry counts once.
	if wasRunning {
		metrics.JobDeleted(job.Spec.TenantRef, job.Status.ActiveAgents)
	}
	return ctrl.Result{}, nil
}

// terminateAgents terminates every agent tracked for job.
func (r *AgentJobReconciler) terminateAgents(ctx context.Context, job *v1alpha1.AgentJob) error {
	for _, id := range job.Status.AgentIDs {
		if err := r.terminateOwned(ctx, job, id); err != nil {
			return fmt.Errorf("terminate agent %s: %w", id, err)
		}
	}
	return nil
}

// owns reports whether the tracked agent ID is one of job's own agents. Status
// is writable by more than the operator, so the ID alone is not trusted.
func (r *AgentJobReconciler) owns(ctx context.Context, job *v1alpha1.AgentJob, agentID string) (bool, error) {
	if !inJobNamespace(job, agentID) {
		return false, nil
	}
	owned, err := r.Adapter.OwnsAgent(ctx, agentID, agent.Owner{
		Namespace: job.Namespace, Job: job.Name, UID: string(job.UID),
	})
	if err == nil && !owned {
		log.FromContext(ctx).Info("ignoring an agent that is not this job's", "agentjob", job.Name, "agent", agentID)
	}
	return owned, err
}

// terminateOwned terminates the agent if it is one of job's own.
func (r *AgentJobReconciler) terminateOwned(ctx context.Context, job *v1alpha1.AgentJob, agentID string) error {
	owned, err := r.owns(ctx, job, agentID)
	if err != nil || !owned {
		return err
	}
	return r.Adapter.TerminateAgent(ctx, agentID)
}

// inJobNamespace reports whether the operator may act on a tracked agent ID.
// Status is writable by more than the operator, which can delete Pods in every
// namespace, so a "<namespace>/<name>" ID must not leave the job's namespace.
// IDs without a "/" (CF task GUIDs) pass.
func inJobNamespace(job *v1alpha1.AgentJob, agentID string) bool {
	namespace, _, namespaced := strings.Cut(agentID, "/")
	return !namespaced || namespace == job.Namespace
}

// buildAgentSpec translates one AgentJob role/replica into the generic
// agent.Spec the PlatformAdapter understands. The name is "<job>-<role>", plus
// "-<index>" when the job has several agents with that role.
func (r *AgentJobReconciler) buildAgentSpec(
	job *v1alpha1.AgentJob,
	roleSpec v1alpha1.AgentRoleSpec,
	tenant *v1alpha1.Tenant,
	replicas int32,
	replicaIndex int32,
) *agent.Spec {
	name := fmt.Sprintf("%s-%s", job.Name, roleSpec.Role)
	if replicas > 1 {
		name = fmt.Sprintf("%s-%s-%d", job.Name, roleSpec.Role, replicaIndex)
	}
	return &agent.Spec{
		TenantRef: job.Spec.TenantRef,
		Agents: []agent.AgentRole{{
			Role:        roleSpec.Role,
			Image:       roleSpec.Image,
			Command:     roleSpec.Command,
			MaxReplicas: roleSpec.MaxReplicas,
		}},
		Name:      name,
		Namespace: job.Namespace,
		JobID:     job.Name,
		JobUID:    string(job.UID),
		Labels: map[string]string{
			"muto.io/tenant": job.Spec.TenantRef,
			"muto.io/job":    job.Name,
			"muto.io/role":   roleSpec.Role,
		},
		MessageBus: agent.MessageBusConfig{
			Topic: job.Spec.MessageBus.Topic,
			Type:  tenant.Spec.MessageBus.Type,
		},
		TTLAfterCompletion: job.Spec.TTLAfterCompletion,
	}
}

func (r *AgentJobReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.AgentJob{}).
		Complete(tracing.WrapReconciler("AgentJobReconciler.Reconcile", r))
}
