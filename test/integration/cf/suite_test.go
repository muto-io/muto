//go:build integration

package cf_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cloudfoundry/go-cfclient/v3/resource"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var (
	mockServer    *MockCFServer
	ctx           context.Context
	cancelCtx     context.CancelFunc
	cfCluster     *CFCluster
	cfTestOrgGUID string
	cfHelper      *CFTestHelper
)

func TestCFIntegration(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "CF Integration Suite")
}

var _ = BeforeSuite(func() {
	ctx, cancelCtx = context.WithCancel(context.Background())
	mockServer = NewMockCFServer()

	// Unique per run and per parallel process, so a real CF can be reused.
	orgName := fmt.Sprintf("muto-e2e-%d-%d", time.Now().Unix(), GinkgoParallelProcess())
	cfHelper = NewCFTestHelper(orgName)

	var err error
	cfCluster, err = StartCFCluster()
	Expect(err).NotTo(HaveOccurred())

	if cfCluster == nil {
		fmt.Println("CF_E2E_API_URL not set, using the mock CF server")
		cfCluster = &CFCluster{APIURL: mockServer.URL, Client: NewMockCFClient(mockServer.URL)}
		org, err := cfCluster.Client.GetOrgByName(ctx, cfHelper.OrgName)
		Expect(err).NotTo(HaveOccurred())
		cfTestOrgGUID = org.GUID
		return
	}

	org, err := cfCluster.Admin.Organizations.Create(ctx, resource.NewOrganizationCreate(orgName))
	Expect(err).NotTo(HaveOccurred())
	cfTestOrgGUID = org.GUID
})

var _ = AfterSuite(func() {
	// Deleting the org also removes its spaces, apps and tasks.
	if cfCluster != nil && cfCluster.Admin != nil && cfTestOrgGUID != "" {
		jobGUID, err := cfCluster.Admin.Organizations.Delete(ctx, cfTestOrgGUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfCluster.Admin.Jobs.PollComplete(ctx, jobGUID, nil)).To(Succeed())
	}
	if cancelCtx != nil {
		cancelCtx()
	}
	if mockServer != nil {
		mockServer.Close()
	}
})
