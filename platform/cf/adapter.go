// SPDX-License-Identifier: Apache-2.0
package cf

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudfoundry/go-cfclient/v3/resource"
	"github.com/muto-io/muto/core/agent"
)

// CFAdapterConfig holds isolation settings for the CF adapter.
type CFAdapterConfig struct {
	IsolationTier string // "shared" | "dedicated"
	SharedOrgName string // required when IsolationTier == "shared"
}

// CFAdapter implements core/scheduler.PlatformAdapter for Cloud Foundry.
type CFAdapter struct {
	client CFClient
	config CFAdapterConfig
	cache  *guidCache
}

// NewCFAdapter creates a CFAdapter using the provided CFClient and config.
func NewCFAdapter(client CFClient, config CFAdapterConfig) *CFAdapter {
	return &CFAdapter{
		client: client,
		config: config,
		cache:  newGUIDCache(5 * time.Minute),
	}
}

// SpawnAgent resolves the tenant's CF space, ensures a runner app exists, then
// starts a one-off task on that app.
//
// With a Name and a JobUID, a retry reuses the earlier task in any state.
func (a *CFAdapter) SpawnAgent(ctx context.Context, spec *agent.Spec) (string, error) {
	if len(spec.Agents) == 0 {
		return "", fmt.Errorf("no agents in spec")
	}
	role := spec.Agents[0]

	spaceGUID, err := a.resolveSpaceGUID(ctx, spec.TenantRef)
	if err != nil {
		return "", fmt.Errorf("resolve space: %w", err)
	}

	runnerName := fmt.Sprintf("muto-%s-%s", spec.TenantRef, role.Role)
	app, err := a.ensureRunnerApp(ctx, runnerName, spaceGUID, spec.TenantRef, role.Role)
	if err != nil {
		return "", fmt.Errorf("ensure runner app: %w", err)
	}

	name := spec.TenantRef + "-" + role.Role
	if spec.Name != "" && spec.JobUID != "" {
		name = taskName(spec.Name, spec.JobUID)
		existing, err := a.client.FindTaskByName(ctx, app.GUID, name)
		if err != nil {
			return "", fmt.Errorf("find task: %w", err)
		}
		if existing != nil {
			return existing.GUID, nil
		}
	}

	task, err := a.client.RunTask(ctx, app.GUID, TaskRequest{
		Name:    name,
		Command: role.Command,
	})
	if err != nil {
		return "", fmt.Errorf("run task: %w", err)
	}
	return task.GUID, nil
}

// maxTaskNameLen is assumed, not verified against a live CF.
const maxTaskNameLen = 255

// taskName builds a unique, deterministic task name. CF splits its name filter
// at commas and URL-decodes each value, so "," and "%" are replaced.
func taskName(name, jobUID string) string {
	name = strings.NewReplacer(",", "_", "%", "_").Replace(name)
	full := name + "-" + jobUID
	if len(full) <= maxTaskNameLen {
		return full
	}
	sum := sha256.Sum256([]byte(name))
	suffix := fmt.Sprintf("-%x-%s", sum[:8], jobUID)
	return strings.ToValidUTF8(name[:maxTaskNameLen-len(suffix)], "") + suffix
}

// TerminateAgent cancels the CF task identified by agentID. Cancelling a task
// that has finished, is already canceling or no longer exists is not an error.
func (a *CFAdapter) TerminateAgent(ctx context.Context, agentID string) error {
	err := a.client.CancelTask(ctx, agentID)
	if err == nil {
		return nil
	}
	// Ask for the task's state instead of matching error text: unrelated
	// errors (e.g. "tls: failed to verify certificate") must not pass.
	if ev, statusErr := a.checkTaskStatus(ctx, agentID); statusErr == nil && ev != nil {
		return nil
	}
	return err
}

// AgentStatus returns nil, nil while the CF task is still running, or a
// terminal event once it reaches SUCCEEDED/FAILED/CANCELING.
func (a *CFAdapter) AgentStatus(ctx context.Context, agentID string) (*agent.Event, error) {
	return a.checkTaskStatus(ctx, agentID)
}

// checkTaskStatus fetches the CF task and returns a terminal event once it
// has finished (including a task that no longer exists, which is treated as a
// failure), or nil while it is still running.
func (a *CFAdapter) checkTaskStatus(ctx context.Context, agentID string) (*agent.Event, error) {
	task, err := a.client.GetTask(ctx, agentID)
	if err != nil {
		// A pruned task, or one whose app or space was deleted, never returns.
		if resource.IsResourceNotFoundError(err) {
			return &agent.Event{AgentID: agentID, Type: agent.EventFailed, Message: err.Error()}, nil
		}
		return nil, err
	}
	switch task.State {
	case "SUCCEEDED":
		return &agent.Event{AgentID: agentID, Type: agent.EventCompleted}, nil
	case "FAILED", "CANCELING":
		return &agent.Event{AgentID: agentID, Type: agent.EventFailed}, nil
	}
	return nil, nil
}

// WatchAgent polls the CF task state and emits a single event when the task
// reaches a terminal state, then closes the channel. Cancelling ctx causes the
// channel to close without an event.
func (a *CFAdapter) WatchAgent(ctx context.Context, agentID string) (<-chan agent.Event, error) {
	ch := make(chan agent.Event, 4)
	go func() {
		defer close(ch)
		for {
			ev, err := a.checkTaskStatus(ctx, agentID)
			if err != nil {
				// Don't report context cancellation as a failure
				if errors.Is(err, context.Canceled) {
					return
				}
				ch <- agent.Event{AgentID: agentID, Type: agent.EventFailed, Message: err.Error()}
				return
			}
			if ev != nil {
				ch <- *ev
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	return ch, nil
}

// resolveSpaceGUID maps a tenant identifier to a CF space GUID, using the GUID
// cache to avoid redundant API calls.
func (a *CFAdapter) resolveSpaceGUID(ctx context.Context, tenantID string) (string, error) {
	var orgName, spaceName string
	if a.config.IsolationTier == "dedicated" {
		orgName = tenantID
		spaceName = "muto-agents"
	} else {
		orgName = a.config.SharedOrgName
		spaceName = tenantID
	}

	orgKey := orgCacheKey(orgName)
	orgGUID, ok := a.cache.get(orgKey)
	if !ok {
		org, err := a.client.GetOrgByName(ctx, orgName)
		if err != nil {
			return "", fmt.Errorf("get org %q: %w", orgName, err)
		}
		orgGUID = org.GUID
		a.cache.set(orgKey, orgGUID)
	}

	spaceKey := spaceCacheKey(orgGUID, spaceName)
	spaceGUID, ok := a.cache.get(spaceKey)
	if !ok {
		space, err := a.client.GetSpaceByName(ctx, orgGUID, spaceName)
		if err != nil {
			return "", fmt.Errorf("get space %q: %w", spaceName, err)
		}
		spaceGUID = space.GUID
		a.cache.set(spaceKey, spaceGUID)
	}
	return spaceGUID, nil
}

type cfApp struct{ GUID string }

// ensureRunnerApp returns a handle to the named CF app, pushing it first if it
// does not yet exist in the given space.
func (a *CFAdapter) ensureRunnerApp(ctx context.Context, name, spaceGUID, tenantID, role string) (*cfApp, error) {
	app, err := a.client.GetAppByName(ctx, name, spaceGUID)
	if err == nil {
		return &cfApp{GUID: app.GUID}, nil
	}
	pushed, err := a.client.PushApp(ctx, PushRequest{
		Name:      name,
		SpaceGUID: spaceGUID,
		EnvVars:   map[string]string{"MUTO_TENANT": tenantID, "MUTO_ROLE": role},
	})
	if err != nil {
		return nil, fmt.Errorf("push runner app: %w", err)
	}
	return &cfApp{GUID: pushed.GUID}, nil
}
