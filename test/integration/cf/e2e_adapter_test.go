//go:build integration

package cf_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
)

// These specs drive the adapter the operator uses, not just the CF client.
var _ = Describe("CF adapter agent lifecycle", func() {
	var (
		adapter *cf.CFAdapter
		tenant  string
		space   string
	)

	BeforeEach(func() {
		tenant = cfHelper.NextSpace()
		space = testSpace(tenant)
		adapter = cf.NewCFAdapter(cfCluster.Client, cf.CFAdapterConfig{
			IsolationTier: "shared",
			SharedOrgName: cfHelper.OrgName,
		})
	})

	spec := func(image, command string) *agent.Spec {
		return &agent.Spec{
			TenantRef: tenant,
			Agents:    []agent.AgentRole{{Role: "worker", Image: image, Command: command}},
			Name:      "job-worker",
			JobUID:    tenant,
		}
	}

	// spawn retries while CF stages the image, as the reconciler does.
	spawn := func(s *agent.Spec) string {
		GinkgoHelper()
		var id string
		Eventually(func() (err error) {
			id, err = adapter.SpawnAgent(ctx, s)
			return err
		}, taskTimeout, "1s").Should(Succeed())
		return id
	}

	eventOf := func(id string) func() (agent.EventType, error) {
		return func() (agent.EventType, error) {
			ev, err := adapter.AgentStatus(ctx, id)
			if err != nil || ev == nil {
				return "", err
			}
			return ev.Type, nil
		}
	}

	It("runs an agent from its image to completion", func() {
		id := spawn(spec("busybox:latest", "echo hello"))
		Eventually(eventOf(id), taskTimeout, "1s").Should(Equal(agent.EventCompleted))

		// Another image must not start the job's agent a second time.
		again, err := adapter.SpawnAgent(ctx, spec("alpine:latest", "echo hello"))
		Expect(err).NotTo(HaveOccurred())
		Expect(again).To(Equal(id))
	})

	It("reports a failing agent", func() {
		id := spawn(spec("busybox:latest", "exit 1"))
		Eventually(eventOf(id), taskTimeout, "1s").Should(Equal(agent.EventFailed))
	})

	It("terminates a running agent", func() {
		id := spawn(spec("busybox:latest", "sleep 300"))

		Expect(adapter.TerminateAgent(ctx, id)).To(Succeed())
		Eventually(eventOf(id), taskTimeout, "1s").Should(Equal(agent.EventFailed))
	})

	It("uses an existing runner app for a role without an image", func() {
		_, err := pushApp(ctx, cf.PushRequest{
			Name:        "muto-" + tenant + "-worker",
			SpaceGUID:   space,
			DockerImage: "busybox:latest",
		})
		Expect(err).NotTo(HaveOccurred())

		id := spawn(spec("", "true"))
		Eventually(eventOf(id), taskTimeout, "1s").Should(Equal(agent.EventCompleted))
	})
})
