# Unit Tests

Comprehensive guide to writing unit tests in Muto.

## Overview

Unit tests verify individual functions and types in isolation. They are:

- **Fast** - Run in milliseconds
- **Isolated** - No external dependencies
- **Deterministic** - Same input always gives same output
- **Focused** - Test one behavior per test

## Test Structure

Unit tests use the standard `testing` package. (The integration suites use Ginkgo; see [Integration Tests](./integration-tests.md).)

```go
package tenant_test

import (
	"testing"

	"github.com/muto-io/muto/core/tenant"
)

func TestValidateRejectsUnknownTier(t *testing.T) {
	err := tenant.Validate(tenant.Tenant{
		ID:            "acme",
		Namespace:     "acme-agents",
		IsolationTier: "gold",
	})
	if err == nil {
		t.Fatal("expected an error for an unknown isolation tier")
	}
}
```

## Test File Organization

Unit tests live next to source code:

```
core/
├── scheduler/
│   ├── scheduler.go
│   ├── scheduler_test.go
│   ├── statemachine.go
│   └── statemachine_test.go
└── tenant/
    ├── validator.go
    └── validator_test.go
```

**Naming convention:** `_test.go` suffix

## Writing Effective Unit Tests

### 1. Test One Behavior Per Test

Each test should verify exactly one behavior, and its name should say which: `TestScheduleDuplicateJobIDRejected` is better than `TestSchedule2`.

### 2. Table-Driven Tests

Use table tests for multiple related test cases:

```go
func TestTransition(t *testing.T) {
	tests := []struct {
		name    string
		from    agent.Phase
		event   scheduler.Event
		want    agent.Phase
		wantErr bool
	}{
		{"spawned", agent.PhasePending, scheduler.EventSpawned, agent.PhaseRunning, false},
		{"agent failed", agent.PhaseRunning, scheduler.EventAgentFailed, agent.PhaseFailed, false},
		{"invalid", agent.PhasePending, scheduler.EventAllComplete, agent.PhasePending, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := scheduler.Transition(tt.from, tt.event)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("Transition() = %v, %v", got, err)
			}
		})
	}
}
```

### 3. Arrange-Act-Assert Pattern

Set up the input, execute the behavior, then check the result, in that order.

### 4. Test Error Cases

Always test both success and failure paths.

## Mocking Dependencies

Replace external systems with small hand-written fakes. The scheduler talks to a platform only through `scheduler.PlatformAdapter`:

```go
type fakeAdapter struct{ spawned int }

func (f *fakeAdapter) SpawnAgent(context.Context, *agent.Spec) (string, error) {
	f.spawned++
	return "agent-1", nil
}

func (f *fakeAdapter) TerminateAgent(context.Context, string) error { return nil }

func (f *fakeAdapter) WatchAgent(context.Context, string) (<-chan agent.Event, error) {
	ch := make(chan agent.Event)
	close(ch)
	return ch, nil
}

func (f *fakeAdapter) AgentStatus(context.Context, string) (*agent.Event, error) {
	return nil, nil // still running
}

func (f *fakeAdapter) OwnsAgent(context.Context, string, agent.Owner) (bool, error) {
	return true, nil
}

func TestScheduleSpawnsOneAgent(t *testing.T) {
	adapter := &fakeAdapter{}
	s := scheduler.NewDefaultScheduler(adapter)
	job := &agent.Job{
		ID:       "job-1",
		TenantID: "acme",
		Spec:     agent.Spec{TenantRef: "acme", Agents: []agent.AgentRole{{Role: "worker", MaxReplicas: 1}}},
	}

	if err := s.Schedule(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if adapter.spawned != 1 {
		t.Errorf("spawned %d agents, want 1", adapter.spawned)
	}
}
```

More fakes are in `core/scheduler/scheduler_test.go`.

## Test Helpers

Put helpers in the `_test.go` files of the package that uses them, and call `t.Helper()` so failures point at the caller.

## Running Unit Tests

### Run All Unit Tests

```bash
make test-unit
```

### Run Specific Package

```bash
go test ./core/agent -v
```

### Run Single Test

```bash
go test ./core/tenant -run TestValidateTenant -v
```

### With Coverage

```bash
# Generate coverage report
go test ./... -coverprofile=coverage.out

# View in browser
go tool cover -html=coverage.out
```

### With Race Detector

Detect race conditions:

```bash
go test -race ./...
```

## Best Practices Checklist

- [ ] One behavior per test
- [ ] Descriptive test names
- [ ] Mock external dependencies
- [ ] Test both success and failure
- [ ] Use table tests for variants
- [ ] Arrange-Act-Assert pattern
- [ ] Clean up with `t.Cleanup`
- [ ] Use test helpers for DRY code
- [ ] Test error messages
- [ ] Keep tests deterministic (no random data)

## Troubleshooting

### Test Fails Intermittently (Flaky)

**Causes:**
- Non-deterministic test data
- Missing synchronization
- Time-dependent logic

**Solutions:**
```go
// Wait for a condition with a deadline instead of sleeping a fixed time
deadline := time.Now().Add(5 * time.Second)
for !done() {
	if time.Now().After(deadline) {
		t.Fatal("condition not met")
	}
	time.Sleep(10 * time.Millisecond)
}
```

### Test Can't Find Import

```bash
# Make sure dependencies are installed
go mod tidy
go mod download

# Run test again
go test ./...
```

### Too Many Mocks

If you're mocking more than 2 dependencies, it's a sign the unit is too coupled:

- Break into smaller units
- Consider integration test instead
- Refactor to reduce dependencies

---

## Related Documentation

- [:octicons-book-24: **Testing Overview**](./overview.md) - Testing strategy
- [:octicons-book-24: **Integration Tests**](./integration-tests.md) - Component integration
- [:octicons-book-24: **Code Style Guide**](../development/style.md) - Code quality standards
- [:octicons-book-24: **Contributing Guide**](../development/contributing.md) - Contribution workflow

---
