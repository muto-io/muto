//go:build integration

package cf_test

import (
	"context"
	"errors"
	"time"

	"github.com/cloudfoundry/go-cfclient/v3/resource"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
)

// Includes staging the image; far above the usual time.
const shortTaskLimit = 90 * time.Second

var _ = Describe("CF tenancy and failures", func() {
	spec := func(tenant, image string) *agent.Spec {
		return &agent.Spec{
			TenantRef: tenant,
			Agents:    []agent.AgentRole{{Role: "worker", Image: image, Command: "true"}},
			Name:      "job-worker",
			JobUID:    tenant,
		}
	}

	shared := func() *cf.CFAdapter {
		return cf.NewCFAdapter(cfCluster.Client, cf.CFAdapterConfig{
			IsolationTier: "shared",
			SharedOrgName: cfHelper.OrgName,
		})
	}

	// run starts the agent, waits for it to finish and returns its task GUID.
	run := func(adapter *cf.CFAdapter, s *agent.Spec) string {
		GinkgoHelper()
		var id string
		Eventually(func() (err error) {
			id, err = adapter.SpawnAgent(ctx, s)
			return err
		}, taskTimeout, "1s").Should(Succeed())
		Eventually(func() (agent.EventType, error) {
			ev, err := adapter.AgentStatus(ctx, id)
			if err != nil || ev == nil {
				return "", err
			}
			return ev.Type, nil
		}, taskTimeout, "1s").Should(Equal(agent.EventCompleted))
		return id
	}

	// onlyRealCF skips specs the mock cannot answer: it creates any org or
	// space that is looked up and stages any image.
	onlyRealCF := func() {
		if cfCluster.Admin == nil {
			Skip("needs a real Cloud Foundry")
		}
	}

	It("runs shared-tier tenants in their own spaces", func() {
		adapter := shared()
		tenantA, tenantB := cfHelper.NextSpace(), cfHelper.NextSpace()
		spaceA, spaceB := testSpace(tenantA), testSpace(tenantB)

		idA := run(adapter, spec(tenantA, "busybox:latest"))
		idB := run(adapter, spec(tenantB, "busybox:latest"))

		found := func(spaceGUID, tenant string) string {
			GinkgoHelper()
			task, err := cfCluster.Client.FindTaskByName(ctx, spaceGUID, "job-worker-"+tenant)
			Expect(err).NotTo(HaveOccurred())
			if task == nil {
				return ""
			}
			return task.GUID
		}
		Expect(found(spaceA, tenantA)).To(Equal(idA))
		Expect(found(spaceB, tenantB)).To(Equal(idB))
		Expect(found(spaceB, tenantA)).To(BeEmpty())
		Expect(found(spaceA, tenantB)).To(BeEmpty())
	})

	It("runs a dedicated-tier tenant in its own org", func() {
		tenant := cfHelper.OrgName + "-dedicated"
		if cfCluster.Admin != nil {
			org, err := cfCluster.Admin.Organizations.Create(ctx, resource.NewOrganizationCreate(tenant))
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func(ctx context.Context) {
				job, err := cfCluster.Admin.Organizations.Delete(ctx, org.GUID)
				Expect(err).NotTo(HaveOccurred())
				Expect(cfCluster.Admin.Jobs.PollComplete(ctx, job, nil)).To(Succeed())
			})
			_, err = cfCluster.Admin.Spaces.Create(ctx, resource.NewSpaceCreate("muto-agents", org.GUID))
			Expect(err).NotTo(HaveOccurred())
		}

		run(cf.NewCFAdapter(cfCluster.Client, cf.CFAdapterConfig{IsolationTier: "dedicated"}),
			spec(tenant, "busybox:latest"))
	})

	It("fails for a tenant without a space", func() {
		onlyRealCF()

		_, err := shared().SpawnAgent(ctx, spec(cfHelper.NextSpace(), "busybox:latest"))
		Expect(err).To(MatchError(ContainSubstring("get space")))
	})

	It("fails for an image that does not exist", func() {
		onlyRealCF()
		adapter := shared()
		tenant := cfHelper.NextSpace()
		testSpace(tenant)

		var err error
		Eventually(func() bool {
			_, err = adapter.SpawnAgent(ctx, spec(tenant, "muto.invalid/no-such-image:latest"))
			return err != nil && !errors.Is(err, agent.ErrNotReady)
		}, taskTimeout, "1s").Should(BeTrue(), "still not a real error")
		Expect(err).To(MatchError(ContainSubstring("stage image")))
	})

	It("completes a short task within the time limit", Serial, func() {
		tenant := cfHelper.NextSpace()
		testSpace(tenant)

		start := time.Now()
		run(shared(), spec(tenant, "busybox:latest"))
		elapsed := time.Since(start)

		AddReportEntry("duration", elapsed.Round(time.Millisecond).String())
		Expect(elapsed).To(BeNumerically("<", shortTaskLimit))
	})
})
