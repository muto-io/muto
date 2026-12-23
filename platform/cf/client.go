package cf

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	cfclient "github.com/cloudfoundry/go-cfclient/v3/client"
	"github.com/cloudfoundry/go-cfclient/v3/config"
	"github.com/cloudfoundry/go-cfclient/v3/resource"
	"github.com/muto-io/muto/core/agent"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// PushRequest carries the parameters needed to create/push a CF application.
type PushRequest struct {
	// Name is the application name.
	Name string
	// SpaceGUID is the GUID of the target space.
	SpaceGUID string
	// DockerImage, if non-empty, requests a docker lifecycle instead of buildpack.
	DockerImage string
	// Buildpacks is an optional list of buildpack names/URLs.
	Buildpacks []string
	// EnvVars are optional environment variables to set on the app.
	EnvVars map[string]string
}

// TaskRequest carries the parameters needed to run a one-off CF task.
type TaskRequest struct {
	// Command is the shell command to execute in the task container.
	Command string
	// Name is an optional human-readable task name.
	Name string
	// MemoryInMB overrides the default task memory allocation when > 0.
	MemoryInMB int
	// DiskInMB overrides the default task disk allocation when > 0.
	DiskInMB int
}

// stagingRetryDelay is the wait before a failed build is staged again.
const stagingRetryDelay = time.Minute

// CFClient is the interface through which the CF adapter interacts with the
// Cloud Foundry API. All methods follow the real go-cfclient v3 resource types
// so that production code and fakes share the same type vocabulary.
type CFClient interface {
	// GetAppByName returns the first app matching name in the given space.
	GetAppByName(ctx context.Context, name, spaceGUID string) (*resource.App, error)

	// PushApp returns the named app, creating it if needed. A DockerImage is
	// staged without waiting: call again while the error is agent.ErrNotReady.
	// Buildpack apps are not staged.
	PushApp(ctx context.Context, req PushRequest) (*resource.App, error)

	// RunTask starts a one-off task on the specified app.
	RunTask(ctx context.Context, appGUID string, req TaskRequest) (*resource.Task, error)

	// HasDroplet reports whether the app is staged, so that tasks can run on it.
	HasDroplet(ctx context.Context, appGUID string) (bool, error)

	// FindTaskByName returns the space's oldest task with exactly this name that
	// CF did not fail to start, or nil, nil.
	FindTaskByName(ctx context.Context, spaceGUID, name string) (*resource.Task, error)

	// GetTask fetches the current state of a task by its GUID.
	GetTask(ctx context.Context, taskGUID string) (*resource.Task, error)

	// CancelTask requests cancellation of a running task.
	CancelTask(ctx context.Context, taskGUID string) error

	// GetOrgByName returns the first organization matching the given name.
	GetOrgByName(ctx context.Context, name string) (*resource.Organization, error)

	// GetSpaceByName returns the first space matching name inside the given org.
	GetSpaceByName(ctx context.Context, orgGUID, name string) (*resource.Space, error)
}

// realCFClient wraps the official go-cfclient v3 Client and satisfies CFClient.
type realCFClient struct {
	cf *cfclient.Client
}

// NewRealCFClient constructs a CFClient that talks to a real CF API endpoint
// using username/password authentication.
func NewRealCFClient(apiURL, username, password string) (CFClient, error) {
	baseTransport := http.DefaultTransport
	cfg, err := config.New(apiURL, config.UserPassword(username, password),
		config.HttpClient(&http.Client{Transport: otelhttp.NewTransport(baseTransport)}))
	if err != nil {
		return nil, fmt.Errorf("cf config: %w", err)
	}
	cf, err := cfclient.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("cf client: %w", err)
	}
	return &realCFClient{cf: cf}, nil
}

// filterValue escapes a name for a CF list filter, which is split at commas and
// then URL-decoded.
func filterValue(name string) string {
	return strings.NewReplacer("%", "%25", ",", "%2C").Replace(name)
}

// GetAppByName returns the first app whose name matches in the specified space.
func (c *realCFClient) GetAppByName(ctx context.Context, name, spaceGUID string) (*resource.App, error) {
	opts := cfclient.NewAppListOptions()
	opts.Names.EqualTo(filterValue(name))
	opts.SpaceGUIDs.EqualTo(spaceGUID)
	app, err := c.cf.Applications.First(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("get app %q in space %q: %w", name, spaceGUID, err)
	}
	return app, nil
}

// PushApp implements CFClient.
func (c *realCFClient) PushApp(ctx context.Context, req PushRequest) (*resource.App, error) {
	app, err := c.GetAppByName(ctx, req.Name, req.SpaceGUID)
	if errors.Is(err, cfclient.ErrNoResultsReturned) {
		app, err = c.createApp(ctx, req)
	}
	if err != nil {
		return nil, fmt.Errorf("push app %q: %w", req.Name, err)
	}
	if req.DockerImage == "" {
		return app, nil
	}
	if err := c.ensureDroplet(ctx, app.GUID, req.DockerImage); err != nil {
		return nil, fmt.Errorf("push app %q: %w", req.Name, err)
	}
	return app, nil
}

// HasDroplet implements CFClient.
func (c *realCFClient) HasDroplet(ctx context.Context, appGUID string) (bool, error) {
	_, err := c.cf.Droplets.GetCurrentAssociationForApp(ctx, appGUID)
	if resource.IsResourceNotFoundError(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get current droplet of app %q: %w", appGUID, err)
	}
	return true, nil
}

// createApp creates the app, with a Docker lifecycle if DockerImage is set.
func (c *realCFClient) createApp(ctx context.Context, req PushRequest) (*resource.App, error) {
	createReq := &resource.AppCreate{
		Name: req.Name,
		Relationships: resource.SpaceRelationship{
			Space: resource.ToOneRelationship{
				Data: &resource.Relationship{GUID: req.SpaceGUID},
			},
		},
		EnvironmentVariables: req.EnvVars,
	}
	if req.DockerImage != "" {
		// The image itself goes in the package, not here.
		createReq.Lifecycle = &resource.Lifecycle{Type: "docker", Data: resource.DockerLifecycle{}}
	} else if len(req.Buildpacks) > 0 {
		createReq.Lifecycle = &resource.Lifecycle{
			Type: "buildpack",
			Data: resource.BuildpackLifecycle{Buildpacks: req.Buildpacks},
		}
	}
	return c.cf.Applications.Create(ctx, createReq)
}

// ensureDroplet advances staging from the app's newest build. It returns
// agent.ErrNotReady while CF is staging.
func (c *realCFClient) ensureDroplet(ctx context.Context, appGUID, image string) error {
	staged, err := c.HasDroplet(ctx, appGUID)
	if err != nil || staged {
		return err
	}
	opts := cfclient.NewBuildAppListOptions()
	opts.OrderBy = "-created_at"
	builds, _, err := c.cf.Builds.ListForApp(ctx, appGUID, opts)
	if err != nil {
		return fmt.Errorf("list builds: %w", err)
	}
	if len(builds) == 0 {
		return c.startBuild(ctx, appGUID, image)
	}

	switch build := builds[0]; {
	case build.State == resource.BuildStateStaging:
		return fmt.Errorf("staging image %q: %w", image, agent.ErrNotReady)
	case build.State == resource.BuildStateStaged && build.Droplet != nil:
		if _, err := c.cf.Droplets.SetCurrentAssociationForApp(ctx, appGUID, build.Droplet.GUID); err != nil {
			return fmt.Errorf("set current droplet: %w", err)
		}
		return nil
	case time.Since(build.UpdatedAt) < stagingRetryDelay:
		reason := ""
		if build.Error != nil {
			reason = *build.Error
		}
		return fmt.Errorf("stage image %q: build %s: %s", image, build.State, reason)
	default:
		return c.startBuild(ctx, appGUID, image)
	}
}

// startBuild asks CF to stage the image and returns agent.ErrNotReady.
func (c *realCFClient) startBuild(ctx context.Context, appGUID, image string) error {
	pkg, err := c.cf.Packages.Create(ctx, resource.NewDockerPackageCreate(appGUID, image, "", ""))
	if err != nil {
		return fmt.Errorf("create package: %w", err)
	}
	if _, err := c.cf.Builds.Create(ctx, resource.NewBuildCreate(pkg.GUID)); err != nil {
		return fmt.Errorf("create build: %w", err)
	}
	return fmt.Errorf("staging image %q: %w", image, agent.ErrNotReady)
}

// RunTask starts a one-off task on the given app.
func (c *realCFClient) RunTask(ctx context.Context, appGUID string, req TaskRequest) (*resource.Task, error) {
	create := resource.NewTaskCreateWithCommand(req.Command)
	if req.Name != "" {
		create.WithName(req.Name)
	}
	if req.MemoryInMB > 0 {
		create.WithMemoryInMB(req.MemoryInMB)
	}
	if req.DiskInMB > 0 {
		create.WithDiskInMB(req.DiskInMB)
	}
	task, err := c.cf.Tasks.Create(ctx, appGUID, create)
	if err != nil {
		return nil, fmt.Errorf("run task on app %q: %w", appGUID, err)
	}
	return task, nil
}

// FindTaskByName implements CFClient.
func (c *realCFClient) FindTaskByName(ctx context.Context, spaceGUID, name string) (*resource.Task, error) {
	opts := cfclient.NewTaskListOptions()
	opts.Names.EqualTo(name)
	opts.SpaceGUIDs.EqualTo(spaceGUID)
	opts.OrderBy = "created_at"
	tasks, err := c.cf.Tasks.ListAll(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("find task %q in space %q: %w", name, spaceGUID, err)
	}
	for _, task := range tasks {
		// CF matches names case-insensitively.
		if task.Name == name && !neverStarted(task) {
			return task, nil
		}
	}
	return nil, nil
}

// neverStarted reports whether CF failed the task before Diego ran it.
func neverStarted(task *resource.Task) bool {
	reason := task.Result.FailureReason
	if task.State != "FAILED" || reason == nil {
		return false
	}
	return *reason == "Unable to request task to be run" || *reason == "Task expired in PENDING state"
}

// GetTask returns the current state of a CF task.
func (c *realCFClient) GetTask(ctx context.Context, taskGUID string) (*resource.Task, error) {
	task, err := c.cf.Tasks.Get(ctx, taskGUID)
	if err != nil {
		return nil, fmt.Errorf("get task %q: %w", taskGUID, err)
	}
	return task, nil
}

// CancelTask requests cancellation of a running task; the returned task is
// discarded because the interface only surfaces an error.
func (c *realCFClient) CancelTask(ctx context.Context, taskGUID string) error {
	_, err := c.cf.Tasks.Cancel(ctx, taskGUID)
	if err != nil {
		return fmt.Errorf("cancel task %q: %w", taskGUID, err)
	}
	return nil
}

// GetOrgByName returns the first org matching name.
func (c *realCFClient) GetOrgByName(ctx context.Context, name string) (*resource.Organization, error) {
	opts := cfclient.NewOrganizationListOptions()
	opts.Names.EqualTo(filterValue(name))
	org, err := c.cf.Organizations.First(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("get org %q: %w", name, err)
	}
	return org, nil
}

// GetSpaceByName returns the first space matching name inside the given org.
func (c *realCFClient) GetSpaceByName(ctx context.Context, orgGUID, name string) (*resource.Space, error) {
	opts := cfclient.NewSpaceListOptions()
	opts.Names.EqualTo(filterValue(name))
	opts.OrganizationGUIDs.EqualTo(orgGUID)
	space, err := c.cf.Spaces.First(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("get space %q in org %q: %w", name, orgGUID, err)
	}
	return space, nil
}
