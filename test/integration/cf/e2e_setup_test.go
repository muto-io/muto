//go:build integration

package cf_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	cfclient "github.com/cloudfoundry/go-cfclient/v3/client"
	"github.com/cloudfoundry/go-cfclient/v3/config"
	"github.com/cloudfoundry/go-cfclient/v3/resource"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
)

// taskTimeout allows for a real CF to schedule a container and pull its image.
const taskTimeout = 2 * time.Minute

// CFCluster is the Cloud Foundry the suite runs against.
type CFCluster struct {
	APIURL   string
	Username string
	Password string
	Client   cf.CFClient
	// Admin creates and deletes the test org and spaces. It is nil when the
	// suite runs against the mock server.
	Admin *cfclient.Client
}

// StartCFCluster connects to the CF at CF_E2E_API_URL. It returns nil, meaning
// use the mock server, only when that is unset.
func StartCFCluster() (*CFCluster, error) {
	url := os.Getenv("CF_E2E_API_URL")
	if url == "" {
		return nil, nil
	}
	username, password := os.Getenv("CF_E2E_USERNAME"), os.Getenv("CF_E2E_PASSWORD")

	client, err := cf.NewRealCFClient(url, username, password)
	if err != nil {
		return nil, fmt.Errorf("create cf client: %w", err)
	}
	cfg, err := config.New(url, config.UserPassword(username, password))
	if err != nil {
		return nil, fmt.Errorf("cf config: %w", err)
	}
	admin, err := cfclient.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("cf admin client: %w", err)
	}
	return &CFCluster{APIURL: url, Username: username, Password: password, Client: client, Admin: admin}, nil
}

// testSpace returns the GUID of the named space in the test org, creating the
// space on a real CF.
func testSpace(name string) string {
	GinkgoHelper()
	if cfCluster.Admin == nil {
		space, err := cfCluster.Client.GetSpaceByName(ctx, cfTestOrgGUID, name)
		Expect(err).NotTo(HaveOccurred())
		return space.GUID
	}
	space, err := cfCluster.Admin.Spaces.Create(ctx, resource.NewSpaceCreate(name, cfTestOrgGUID))
	Expect(err).NotTo(HaveOccurred())
	return space.GUID
}

// pushApp pushes the app and waits for staging. It makes no assertions, so
// specs can call it from goroutines.
func pushApp(ctx context.Context, req cf.PushRequest) (*resource.App, error) {
	deadline := time.Now().Add(taskTimeout)
	for {
		app, err := cfCluster.Client.PushApp(ctx, req)
		if !errors.Is(err, agent.ErrNotReady) || time.Now().After(deadline) {
			return app, err
		}
		time.Sleep(time.Second)
	}
}

// WaitForTaskState polls until the task reaches the desired state.
func WaitForTaskState(ctx context.Context, client cf.CFClient, taskGUID, targetState string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	state := ""
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		task, err := client.GetTask(ctx, taskGUID)
		if err != nil {
			return fmt.Errorf("get task: %w", err)
		}
		if state = task.State; state == targetState {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for task %s to reach state %s, last seen %s", taskGUID, targetState, state)
}
