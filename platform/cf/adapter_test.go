package cf_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	cfclient "github.com/cloudfoundry/go-cfclient/v3/client"
	"github.com/cloudfoundry/go-cfclient/v3/resource"
	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
)

type mockCFClient struct {
	apps      map[string]*resource.App
	tasks     map[string]*resource.Task
	orgs      map[string]*resource.Organization
	spaces    map[string]*resource.Space
	pushCalls int
	pushes    []cf.PushRequest
	droplets  map[string]bool // app GUIDs with a staged droplet
	appErr    error           // returned by GetAppByName when set
	taskCalls int
	orgCalls  int
	getErr    error // returned by GetTask when set
	cancelErr error // returned by CancelTask when set
	findErr   error // returned by FindTaskByName when set
}

func newMockCFClient() *mockCFClient {
	return &mockCFClient{
		apps:     make(map[string]*resource.App),
		tasks:    make(map[string]*resource.Task),
		orgs:     make(map[string]*resource.Organization),
		spaces:   make(map[string]*resource.Space),
		droplets: make(map[string]bool),
	}
}

func (m *mockCFClient) GetOrgByName(_ context.Context, name string) (*resource.Organization, error) {
	m.orgCalls++
	if o, ok := m.orgs[name]; ok {
		return o, nil
	}
	return nil, fmt.Errorf("org %q not found", name)
}

func (m *mockCFClient) GetSpaceByName(_ context.Context, orgGUID, name string) (*resource.Space, error) {
	key := orgGUID + ":" + name
	if s, ok := m.spaces[key]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("space %q not found", name)
}

func (m *mockCFClient) GetAppByName(_ context.Context, name, spaceGUID string) (*resource.App, error) {
	if m.appErr != nil {
		return nil, m.appErr
	}
	key := name + ":" + spaceGUID
	if a, ok := m.apps[key]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("app %q: %w", name, cfclient.ErrNoResultsReturned)
}

func (m *mockCFClient) PushApp(_ context.Context, req cf.PushRequest) (*resource.App, error) {
	m.pushCalls++
	m.pushes = append(m.pushes, req)
	app := &resource.App{Name: req.Name}
	app.GUID = "app-" + req.Name
	m.apps[req.Name+":"+req.SpaceGUID] = app
	return app, nil
}

func (m *mockCFClient) RunTask(_ context.Context, _ string, req cf.TaskRequest) (*resource.Task, error) {
	m.taskCalls++
	task := &resource.Task{Name: req.Name, State: "RUNNING"}
	task.GUID = "task-" + req.Name
	m.tasks[task.GUID] = task
	return task, nil
}

func (m *mockCFClient) HasDroplet(_ context.Context, appGUID string) (bool, error) {
	return m.droplets[appGUID], nil
}

func (m *mockCFClient) FindTaskByName(_ context.Context, _, name string) (*resource.Task, error) {
	if m.findErr != nil {
		return nil, m.findErr
	}
	for _, t := range m.tasks {
		if t.Name == name {
			return t, nil
		}
	}
	return nil, nil
}

func (m *mockCFClient) GetTask(_ context.Context, taskGUID string) (*resource.Task, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	if t, ok := m.tasks[taskGUID]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("task %q not found", taskGUID)
}

func (m *mockCFClient) CancelTask(_ context.Context, taskGUID string) error {
	if m.cancelErr != nil {
		return m.cancelErr
	}
	if t, ok := m.tasks[taskGUID]; ok {
		t.State = "CANCELING"
		return nil
	}
	return fmt.Errorf("task %q not found", taskGUID)
}

func setupMock() (*mockCFClient, *cf.CFAdapter) {
	mock := newMockCFClient()
	org := &resource.Organization{Name: "acme"}
	org.GUID = "org-acme"
	mock.orgs["acme"] = org
	space := &resource.Space{Name: "muto-agents"}
	space.GUID = "space-acme"
	mock.spaces["org-acme:muto-agents"] = space

	adapter := cf.NewCFAdapter(mock, cf.CFAdapterConfig{
		IsolationTier: "dedicated",
	})
	return mock, adapter
}

func TestSpawnAgentRunnerExists(t *testing.T) {
	mock, adapter := setupMock()
	existing := &resource.App{Name: "muto-acme-worker"}
	existing.GUID = "app-existing"
	mock.apps["muto-acme-worker:space-acme"] = existing

	spec := &agent.Spec{
		TenantRef:  "acme",
		Agents:     []agent.AgentRole{{Role: "worker", Command: "run-agent", MaxReplicas: 1}},
		MessageBus: agent.MessageBusConfig{Topic: "tenant.acme.job1"},
	}
	id, err := adapter.SpawnAgent(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Error("expected non-empty task GUID")
	}
	if mock.pushCalls != 0 {
		t.Errorf("expected no push, got %d", mock.pushCalls)
	}
	if mock.taskCalls != 1 {
		t.Errorf("expected 1 task, got %d", mock.taskCalls)
	}
}

func imageSpec(image string) *agent.Spec {
	return &agent.Spec{
		TenantRef: "acme",
		Agents:    []agent.AgentRole{{Role: "worker", Image: image, Command: "run-agent"}},
	}
}

func TestSpawnAgentPushesImage(t *testing.T) {
	mock, adapter := setupMock()
	spawn(t, adapter, imageSpec("busybox:1"))

	if len(mock.pushes) != 1 || mock.pushes[0].DockerImage != "busybox:1" {
		t.Fatalf("expected a push of busybox:1, got %+v", mock.pushes)
	}
	if mock.taskCalls != 1 {
		t.Errorf("expected 1 task, got %d", mock.taskCalls)
	}
}

// PushApp finishes a half-done push, so it must run even if the app exists.
func TestSpawnAgentPushesImageEveryTime(t *testing.T) {
	mock, adapter := setupMock()
	spawn(t, adapter, imageSpec("busybox:1"))
	spawn(t, adapter, imageSpec("busybox:1"))

	if len(mock.pushes) != 2 || mock.pushes[0].Name != mock.pushes[1].Name {
		t.Fatalf("expected two pushes of one app, got %+v", mock.pushes)
	}
}

func TestSpawnAgentUsesOneRunnerPerImage(t *testing.T) {
	mock, adapter := setupMock()
	spawn(t, adapter, imageSpec("busybox:1"))
	spawn(t, adapter, imageSpec("busybox:2"))

	if mock.pushes[0].Name == mock.pushes[1].Name {
		t.Errorf("both images share the runner app %q", mock.pushes[0].Name)
	}
}

func TestSpawnAgentNoImageNoRunner(t *testing.T) {
	mock, adapter := setupMock()

	_, err := adapter.SpawnAgent(context.Background(), imageSpec(""))
	if err == nil || !strings.Contains(err.Error(), "muto-acme-worker") {
		t.Fatalf("expected an error naming the missing runner app, got %v", err)
	}
	if mock.pushCalls != 0 || mock.taskCalls != 0 {
		t.Errorf("expected no push and no task, got %d and %d", mock.pushCalls, mock.taskCalls)
	}
}

func TestWatchAgentSucceeded(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "SUCCEEDED"}
	task.GUID = "task-done"
	mock.tasks["task-done"] = task

	ch, err := adapter.WatchAgent(context.Background(), "task-done")
	if err != nil {
		t.Fatal(err)
	}
	ev := <-ch
	if ev.Type != agent.EventCompleted {
		t.Errorf("expected EventCompleted, got %v", ev.Type)
	}
}

func TestWatchAgentFailed(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "FAILED"}
	task.GUID = "task-fail"
	mock.tasks["task-fail"] = task

	ch, err := adapter.WatchAgent(context.Background(), "task-fail")
	if err != nil {
		t.Fatal(err)
	}
	ev := <-ch
	if ev.Type != agent.EventFailed {
		t.Errorf("expected EventFailed, got %v", ev.Type)
	}
}

func TestWatchAgentContextCancel(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "RUNNING"}
	task.GUID = "task-running"
	mock.tasks["task-running"] = task

	ctx, cancel := context.WithCancel(context.Background())
	ch, err := adapter.WatchAgent(ctx, "task-running")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Error("channel did not close after context cancel")
	}
}

func TestTerminateAgentHappyPath(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "RUNNING"}
	task.GUID = "task-alive"
	mock.tasks["task-alive"] = task

	if err := adapter.TerminateAgent(context.Background(), "task-alive"); err != nil {
		t.Fatal(err)
	}
	if mock.tasks["task-alive"].State != "CANCELING" {
		t.Errorf("expected CANCELING, got %s", mock.tasks["task-alive"].State)
	}
}

func TestTerminateAgentAlreadyDone(t *testing.T) {
	_, adapter := setupMock()
	err := adapter.TerminateAgent(context.Background(), "nonexistent-task")
	if err == nil {
		t.Error("expected error for nonexistent task")
	}
}

func TestGUIDCacheHit(t *testing.T) {
	mock, adapter := setupMock()
	existing := &resource.App{Name: "muto-acme-worker"}
	existing.GUID = "app-existing"
	mock.apps["muto-acme-worker:space-acme"] = existing

	spec := &agent.Spec{
		TenantRef:  "acme",
		Agents:     []agent.AgentRole{{Role: "worker", Command: "run-agent"}},
		MessageBus: agent.MessageBusConfig{Topic: "tenant.acme.j1"},
	}
	_, err := adapter.SpawnAgent(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	firstOrgCalls := mock.orgCalls

	spec.MessageBus.Topic = "tenant.acme.j2"
	_, err = adapter.SpawnAgent(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if mock.orgCalls != firstOrgCalls {
		t.Errorf("expected no additional org lookups on cache hit, got %d extra", mock.orgCalls-firstOrgCalls)
	}
}

func TestAgentStatusStillRunning(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "RUNNING"}
	task.GUID = "task-running-status"
	mock.tasks["task-running-status"] = task

	ev, err := adapter.AgentStatus(context.Background(), "task-running-status")
	if err != nil {
		t.Fatal(err)
	}
	if ev != nil {
		t.Fatalf("expected nil event for a running task, got %v", ev)
	}
}

func TestAgentStatusSucceeded(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "SUCCEEDED"}
	task.GUID = "task-status-done"
	mock.tasks["task-status-done"] = task

	ev, err := adapter.AgentStatus(context.Background(), "task-status-done")
	if err != nil {
		t.Fatal(err)
	}
	if ev == nil || ev.Type != agent.EventCompleted {
		t.Fatalf("expected EventCompleted, got %v", ev)
	}
}

func TestAgentStatusFailed(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "FAILED"}
	task.GUID = "task-status-fail"
	mock.tasks["task-status-fail"] = task

	ev, err := adapter.AgentStatus(context.Background(), "task-status-fail")
	if err != nil {
		t.Fatal(err)
	}
	if ev == nil || ev.Type != agent.EventFailed {
		t.Fatalf("expected EventFailed, got %v", ev)
	}
}

func TestAgentStatusCanceling(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "CANCELING"}
	task.GUID = "task-status-canceling"
	mock.tasks["task-status-canceling"] = task

	ev, err := adapter.AgentStatus(context.Background(), "task-status-canceling")
	if err != nil {
		t.Fatal(err)
	}
	if ev == nil || ev.Type != agent.EventFailed {
		t.Fatalf("expected EventFailed, got %v", ev)
	}
}

func TestPrunedTaskIsTerminal(t *testing.T) {
	mock, adapter := setupMock()
	mock.getErr = fmt.Errorf("get task: %w", resource.NewResourceNotFoundError())
	mock.cancelErr = fmt.Errorf("cancel task: %w", resource.NewResourceNotFoundError())

	ev, err := adapter.AgentStatus(context.Background(), "pruned")
	if err != nil || ev == nil || ev.Type != agent.EventFailed {
		t.Fatalf("expected EventFailed, got %v, %v", ev, err)
	}
	if err := adapter.TerminateAgent(context.Background(), "pruned"); err != nil {
		t.Fatalf("expected terminating a pruned task to succeed, got %v", err)
	}
}

func TestTerminateAgentCancelErrorDependsOnTaskState(t *testing.T) {
	mock, adapter := setupMock()
	task := &resource.Task{State: "RUNNING"}
	task.GUID = "task-cancel-err"
	mock.tasks[task.GUID] = task

	mock.cancelErr = fmt.Errorf("tls: failed to verify certificate")
	if err := adapter.TerminateAgent(context.Background(), task.GUID); err == nil {
		t.Fatal("expected the error while the task is still running")
	}

	task.State = "SUCCEEDED"
	if err := adapter.TerminateAgent(context.Background(), task.GUID); err != nil {
		t.Fatalf("expected nil for a finished task, got %v", err)
	}
}

// addRunner provisions the runner app that specs without an image rely on.
func addRunner(mock *mockCFClient) {
	app := &resource.App{Name: "muto-acme-worker"}
	app.GUID = "app-existing"
	mock.apps["muto-acme-worker:space-acme"] = app
}

func TestSpawnAgentPrefersStagedRunnerOverImage(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	mock.droplets["app-existing"] = true
	spawn(t, adapter, imageSpec("busybox:1"))

	if mock.pushCalls != 0 || mock.taskCalls != 1 {
		t.Errorf("expected the existing runner to be used, got %d pushes", mock.pushCalls)
	}
}

// An app that was never staged cannot run tasks.
func TestSpawnAgentIgnoresUnstagedRunnerWithImage(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	spawn(t, adapter, imageSpec("busybox:1"))

	if mock.pushCalls != 1 {
		t.Errorf("expected the image to be pushed, got %d pushes", mock.pushCalls)
	}
}

func TestSpawnAgentLookupOutageIsNotAMissingRunner(t *testing.T) {
	for _, image := range []string{"", "busybox:1"} {
		mock, adapter := setupMock()
		mock.appErr = fmt.Errorf("503 service unavailable")
		_, err := adapter.SpawnAgent(context.Background(), imageSpec(image))
		if err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "must already exist") {
			t.Errorf("image %q: expected the lookup error, got %v", image, err)
		}
		if mock.pushCalls != 0 {
			t.Errorf("image %q: pushed despite the failed lookup", image)
		}
	}
}

func TestSpawnAgentReusesTaskAfterImageChange(t *testing.T) {
	mock, adapter := setupMock()
	spec := namedSpec()
	spec.Agents[0].Image = "busybox:1"
	first := spawn(t, adapter, spec)
	spec.Agents[0].Image = "busybox:2"

	if again := spawn(t, adapter, spec); again != first || mock.taskCalls != 1 || mock.pushCalls != 1 {
		t.Errorf("expected task %q reused without a push, got %q, %d tasks, %d pushes", first, again, mock.taskCalls, mock.pushCalls)
	}
}

// namedSpec is a spec as the AgentJob reconciler sends it.
func namedSpec() *agent.Spec {
	return &agent.Spec{
		TenantRef: "acme",
		Agents:    []agent.AgentRole{{Role: "worker", Command: "run-agent"}},
		Name:      "job-worker",
		JobUID:    "uid-1",
	}
}

func spawn(t *testing.T, adapter *cf.CFAdapter, spec *agent.Spec) string {
	t.Helper()
	id, err := adapter.SpawnAgent(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSpawnAgentReusesTaskOnRetry(t *testing.T) {
	for _, state := range []string{"RUNNING", "SUCCEEDED", "FAILED"} {
		t.Run(state, func(t *testing.T) {
			mock, adapter := setupMock()
			addRunner(mock)
			first := spawn(t, adapter, namedSpec())
			mock.tasks[first].State = state

			if again := spawn(t, adapter, namedSpec()); again != first {
				t.Errorf("expected task %q reused, got %q", first, again)
			}
			if mock.taskCalls != 1 {
				t.Errorf("expected 1 task, got %d", mock.taskCalls)
			}
			if name := mock.tasks[first].Name; name != "job-worker-uid-1" {
				t.Errorf("task name = %q", name)
			}
		})
	}
}

func TestSpawnAgentNewJobUIDStartsNewTask(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	spawn(t, adapter, namedSpec())
	spec := namedSpec()
	spec.JobUID = "uid-2"
	spawn(t, adapter, spec)
	if mock.taskCalls != 2 {
		t.Errorf("expected 2 tasks, got %d", mock.taskCalls)
	}
}

func TestSpawnAgentLookupErrorStartsNoTask(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	mock.findErr = fmt.Errorf("cf unavailable")
	if _, err := adapter.SpawnAgent(context.Background(), namedSpec()); err == nil {
		t.Fatal("expected the lookup error")
	}
	if mock.taskCalls != 0 {
		t.Errorf("expected no task, got %d", mock.taskCalls)
	}
}

func TestSpawnAgentWithoutIdentityAlwaysRuns(t *testing.T) {
	cases := map[string]func(*agent.Spec){
		"no name":    func(s *agent.Spec) { s.Name = "" },
		"no job UID": func(s *agent.Spec) { s.JobUID = "" },
	}
	for label, strip := range cases {
		t.Run(label, func(t *testing.T) {
			mock, adapter := setupMock()
			addRunner(mock)
			mock.findErr = fmt.Errorf("must not be looked up")
			spec := namedSpec()
			strip(spec)
			id := spawn(t, adapter, spec)
			spawn(t, adapter, spec)
			if mock.taskCalls != 2 {
				t.Errorf("expected 2 tasks, got %d", mock.taskCalls)
			}
			if name := mock.tasks[id].Name; name != "acme-worker" {
				t.Errorf("task name = %q", name)
			}
		})
	}
}

func TestSpawnAgentReusesTaskAfterCommandChange(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	first := spawn(t, adapter, namedSpec())
	spec := namedSpec()
	spec.Agents[0].Command = "other"
	if again := spawn(t, adapter, spec); again != first || mock.taskCalls != 1 {
		t.Errorf("expected task %q reused, got %q after %d runs", first, again, mock.taskCalls)
	}
}

func TestSpawnAgentTaskNameHasNoComma(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	spec := namedSpec()
	spec.Name = "job-a,b"
	id := spawn(t, adapter, spec)
	spawn(t, adapter, spec)
	if name := mock.tasks[id].Name; name != "job-a_b-uid-1" {
		t.Errorf("task name = %q", name)
	}
	if mock.taskCalls != 1 {
		t.Errorf("expected 1 task, got %d", mock.taskCalls)
	}
}

func TestSpawnAgentTaskNameHasNoPercent(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	spec := namedSpec()
	spec.Name = "job-a%41"
	id := spawn(t, adapter, spec)
	if name := mock.tasks[id].Name; name != "job-a_41-uid-1" {
		t.Errorf("task name = %q", name)
	}
}

func TestSpawnAgentLongTaskName(t *testing.T) {
	mock, adapter := setupMock()
	addRunner(mock)
	for _, suffix := range []string{"a", "b"} {
		spec := namedSpec()
		spec.Name = strings.Repeat("x", 299) + suffix
		spawn(t, adapter, spec)
		spawn(t, adapter, spec)
	}
	if mock.taskCalls != 2 {
		t.Errorf("expected 2 tasks, got %d", mock.taskCalls)
	}
	for _, task := range mock.tasks {
		if len(task.Name) > 255 || !strings.HasSuffix(task.Name, "-uid-1") {
			t.Errorf("task name (%d bytes) = %q", len(task.Name), task.Name)
		}
	}
}

func TestSpawnAgentUnknownOrgStartsNoTask(t *testing.T) {
	mock, adapter := setupMock()
	spec := imageSpec("busybox:1")
	spec.TenantRef = "ghost"

	_, err := adapter.SpawnAgent(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "get org") {
		t.Fatalf("expected an org lookup error, got %v", err)
	}
	if mock.pushCalls != 0 || mock.taskCalls != 0 {
		t.Errorf("expected no push and no task, got %d and %d", mock.pushCalls, mock.taskCalls)
	}
}

func TestSpawnAgentUnknownSpaceStartsNoTask(t *testing.T) {
	mock, adapter := setupMock()
	delete(mock.spaces, "org-acme:muto-agents")

	_, err := adapter.SpawnAgent(context.Background(), imageSpec("busybox:1"))
	if err == nil || !strings.Contains(err.Error(), "get space") {
		t.Fatalf("expected a space lookup error, got %v", err)
	}
	if mock.pushCalls != 0 || mock.taskCalls != 0 {
		t.Errorf("expected no push and no task, got %d and %d", mock.pushCalls, mock.taskCalls)
	}
}
