//go:build integration

package k8s_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/testcontainers/testcontainers-go"
	tck3s "github.com/testcontainers/testcontainers-go/modules/k3s"

	k8sadapter "github.com/muto-io/muto/platform/k8s"
	"github.com/muto-io/muto/platform/k8s/reconcilers"
	v1alpha1 "github.com/muto-io/muto/platform/k8s/types/v1alpha1"
	"github.com/muto-io/muto/test/internal/clusterlogs"
	"github.com/muto-io/muto/test/internal/clusterready"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

var (
	cfg          *rest.Config
	k8sClient    client.Client
	testEnv      *envtest.Environment
	cancelMgr    context.CancelFunc
	k3sContainer *tck3s.K3sContainer
)

func TestK8sIntegration(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "K8s Integration Suite")
}

func boolPtr(b bool) *bool { return &b }

// buildScheme constructs the runtime scheme
func buildScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("failed to add corev1 to scheme: %w", err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("failed to add appsv1 to scheme: %w", err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("failed to add v1alpha1 to scheme: %w", err)
	}
	return scheme, nil
}

// reachCluster starts k3s, or finds the existing cluster, and waits for its API
// server. Only its errors may skip the suite.
func reachCluster(ctx context.Context) (kubeconfigPath string, restCfg *rest.Config, err error) {
	// Check if using existing cluster (e.g., kind cluster from CI)
	useExistingCluster := os.Getenv("MUTO_USE_EXISTING_CLUSTER") == "true"

	if useExistingCluster {
		// Use existing cluster (kind or other)
		kubeconfigPath = os.Getenv("KUBECONFIG")
		if kubeconfigPath == "" {
			kubeconfigPath = filepath.Join(os.Getenv("HOME"), ".kube", "config")
		}
		// Verify kubeconfig exists
		if _, err := os.Stat(kubeconfigPath); err != nil {
			return "", nil, fmt.Errorf("kubeconfig not found at %s: %w", kubeconfigPath, err)
		}
		GinkgoLogr.Info("Using existing cluster", "kubeconfig", kubeconfigPath)
	} else {
		// Start k3s cluster via testcontainers k3s module
		GinkgoLogr.Info("Starting k3s cluster via testcontainers")
		// Disable the bundled metrics-server: until its APIService is available
		// (~1 min after start), discovery is incomplete and namespace deletion
		// blocks (NamespaceDeletionDiscoveryFailure). No test uses it.
		// Disable the network policy controller: no spec needs it, and its
		// iptables-restore calls are among the processes seen stuck when the
		// kernel stops creating network namespaces (#185).
		k3sContainer, err = tck3s.Run(ctx, "rancher/k3s:v1.27.1-k3s1",
			testcontainers.WithCmdArgs("--disable=metrics-server", "--disable-network-policy"))
		if err != nil {
			return "", nil, fmt.Errorf("failed to start k3s container: %w", err)
		}

		// Get kubeconfig, write to temp file, set KUBECONFIG env var
		kubeConfigBytes, err := k3sContainer.GetKubeConfig(ctx)
		if err != nil {
			return "", nil, fmt.Errorf("failed to get kubeconfig: %w", err)
		}

		tmpFile, err := os.CreateTemp("", "k3s-kubeconfig-*.yaml")
		if err != nil {
			return "", nil, fmt.Errorf("failed to create temp kubeconfig file: %w", err)
		}
		_, err = tmpFile.Write(kubeConfigBytes)
		if err != nil {
			tmpFile.Close()
			return "", nil, fmt.Errorf("failed to write kubeconfig: %w", err)
		}
		if err := tmpFile.Close(); err != nil {
			return "", nil, fmt.Errorf("failed to close kubeconfig file: %w", err)
		}

		kubeconfigPath = tmpFile.Name()
		if err := os.Setenv("KUBECONFIG", kubeconfigPath); err != nil {
			return "", nil, fmt.Errorf("failed to set KUBECONFIG env var: %w", err)
		}
	}

	// Build rest.Config from kubeconfig
	restCfg, err = clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return "", nil, fmt.Errorf("failed to build kubeconfig: %w", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := clusterready.WaitForAPIServer(waitCtx, restCfg); err != nil {
		return "", nil, err
	}
	return kubeconfigPath, restCfg, nil
}

var _ = SynchronizedBeforeSuite(func() []byte {
	ctx := context.Background()

	// Initialize logger to suppress controller-runtime warnings
	ctrl.SetLogger(logr.Discard())

	// The TenantReconciler requires a gateway image for A2A tenants
	if os.Getenv("MUTO_A2A_GATEWAY_IMAGE") == "" {
		Expect(os.Setenv("MUTO_A2A_GATEWAY_IMAGE", "registry.k8s.io/pause:3.10")).To(Succeed(), "failed to set required environment variables")
	}

	var kubeconfigPath string
	var restCfg *rest.Config
	err := clusterready.Attempt(func() (err error) {
		kubeconfigPath, restCfg, err = reachCluster(ctx)
		return err
	})
	if clusterready.MaySkip(err) {
		Skip("Kubernetes cluster not available: " + err.Error())
	}
	Expect(err).NotTo(HaveOccurred(), "Kubernetes cluster not available; set %s=true to skip", clusterready.SkipEnv)

	// Connect via envtest.Environment with UseExistingCluster and CRD paths
	crdPath, err := filepath.Abs("../../../deploy/crds")
	Expect(err).NotTo(HaveOccurred(), "failed to resolve CRD path")

	testEnv = &envtest.Environment{
		UseExistingCluster:    boolPtr(true),
		CRDDirectoryPaths:     []string{crdPath},
		Config:                restCfg,
		ErrorIfCRDPathMissing: false,
	}

	restCfg, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred(), "failed to start envtest environment")
	Expect(restCfg).NotTo(BeNil(), "envtest config is nil")

	scheme, err := buildScheme()
	Expect(err).NotTo(HaveOccurred())

	// Match cmd/muto-operator, where ctrl.GetConfig disables client-side rate
	// limiting; the default 5 QPS would starve the agent status polls.
	restCfg.QPS = -1

	// Start controller-runtime manager with all three reconcilers registered.
	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{
			BindAddress: "0",
		},
	})
	Expect(err).NotTo(HaveOccurred(), "failed to create controller manager")

	Expect((&reconcilers.TenantReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr)).To(Succeed(), "failed to setup TenantReconciler")

	// Like cmd/muto-operator, give the adapter an uncached client: a Pod that
	// has not reached the cache yet would read as deleted and fail its job.
	adapterClient, err := client.New(restCfg, client.Options{Scheme: scheme})
	Expect(err).NotTo(HaveOccurred(), "failed to create adapter client")

	// Specs create Pods in default as soon as the suite starts.
	saCtx, cancelSA := context.WithTimeout(ctx, time.Minute)
	defer cancelSA()
	Expect(clusterready.WaitForDefaultServiceAccount(saCtx, adapterClient)).To(Succeed())

	Expect((&reconcilers.AgentJobReconciler{
		Client:  mgr.GetClient(),
		Scheme:  mgr.GetScheme(),
		Adapter: k8sadapter.NewK8sAdapter(adapterClient, "default"),
	}).SetupWithManager(mgr)).To(Succeed(), "failed to setup AgentJobReconciler")

	Expect((&reconcilers.AgentFleetReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
	}).SetupWithManager(mgr)).To(Succeed(), "failed to setup AgentFleetReconciler")

	// Start manager in goroutine, save cancel func
	var mgrCtx context.Context
	mgrCtx, cancelMgr = context.WithCancel(context.Background())
	go func() {
		Expect(mgr.Start(mgrCtx)).To(Succeed())
	}()

	kubeconfigBytes, err := os.ReadFile(kubeconfigPath)
	Expect(err).NotTo(HaveOccurred(), "failed to read kubeconfig to share with parallel processes")
	return kubeconfigBytes
}, func(kubeconfigBytes []byte) {
	restCfg, err := clientcmd.RESTConfigFromKubeConfig(kubeconfigBytes)
	Expect(err).NotTo(HaveOccurred(), "failed to parse shared kubeconfig")

	scheme, err := buildScheme()
	Expect(err).NotTo(HaveOccurred())

	cfg = restCfg
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	Expect(err).NotTo(HaveOccurred(), "failed to create k8s client")
})

// SynchronizedAfterSuite mirrors the before-suite split
var _ = SynchronizedAfterSuite(func() {
	// Wait while the manager still runs: it removes the AgentJob finalizers.
	if k8sClient != nil {
		waitForTestNamespaces(context.Background())
	}
}, func() {
	ctx := context.Background()

	// Stop the manager
	if cancelMgr != nil {
		cancelMgr()
	}

	// Allow manager goroutine to exit
	time.Sleep(200 * time.Millisecond)

	// Stop envtest
	if testEnv != nil {
		Expect(testEnv.Stop()).To(Succeed())
	}

	// Terminate k3s cluster
	if k3sContainer != nil {
		// Save the logs for CI before they are gone.
		if err := clusterlogs.Save(ctx, k3sContainer, "../../../test-results/k8s"); err != nil {
			GinkgoWriter.Printf("could not save all cluster logs: %v\n", err)
		}
		Expect(k3sContainer.Terminate(ctx)).To(Succeed())
	}
})

// waitForPhase is a helper retained from the original suite for use by sub-tests.
func waitForPhase(t GinkgoTInterface, ctx context.Context, name, namespace, phase string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job := &v1alpha1.AgentJob{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, job); err == nil {
			if job.Status.Phase == phase {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("job %s/%s did not reach phase %s within %s", namespace, name, phase, timeout)
}
