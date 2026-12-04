/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package envtest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	bmhv1alpha1 "github.com/metal3-io/baremetal-operator/apis/metal3.io/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/mod/module"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	k8senvtest "sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	hwmgmtv1alpha1 "github.com/openshift-kni/oran-o2ims/api/hardwaremanagement/v1alpha1"
	inventoryv1alpha1 "github.com/openshift-kni/oran-o2ims/api/inventory/v1alpha1"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/controllers"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	configv1 "github.com/openshift/api/config/v1"
)

const testNamespace = "test-controllers"

var (
	testEnv   *k8senvtest.Environment
	k8sClient client.Client
	ctx       context.Context
	cancel    context.CancelFunc
	logger    *slog.Logger
)

const (
	bmhCRDURLTemplate       = "https://raw.githubusercontent.com/metal3-io/baremetal-operator/%s/config/base/crds/bases/metal3.io_baremetalhosts.yaml"
	apiServerCRDURLTemplate = "https://raw.githubusercontent.com/openshift/api/%s/config/v1/zz_generated.crd-manifests/0000_10_config-operator_01_apiservers-Default.crd.yaml"
)

// getVersionFromGoMod reads go.mod and returns the first capture group matched by the given regex.
func getVersionFromGoMod(pattern string) (string, error) {
	goModPath := filepath.Join("..", "..", "..", "go.mod")
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return "", fmt.Errorf("failed to read go.mod: %w", err)
	}

	re := regexp.MustCompile(pattern)
	matches := re.FindSubmatch(data)
	if len(matches) < 2 {
		return "", fmt.Errorf("no match for %q in go.mod", pattern)
	}
	return string(matches[1]), nil
}

// downloadCRD fetches a CRD from the given URL, validates it, and writes it to testdata/<filename>.
func downloadCRD(url, filename string) error {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url) //nolint:gosec // URL is constructed from trusted template
	if err != nil {
		return fmt.Errorf("failed to download CRD: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d from %s", resp.StatusCode, url)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	content := string(data)
	if strings.HasPrefix(strings.TrimSpace(content), "<") {
		return fmt.Errorf("received HTML instead of YAML")
	}
	if !strings.Contains(content, "kind: CustomResourceDefinition") {
		return fmt.Errorf("missing 'kind: CustomResourceDefinition'")
	}

	if err := os.WriteFile(filepath.Join("testdata", filename), data, 0o600); err != nil {
		return fmt.Errorf("failed to write %s: %w", filename, err)
	}
	return nil
}

func bmhCRDRef(version string) string {
	if revision, err := module.PseudoVersionRev(version); err == nil {
		return revision
	}
	return version
}

func TestBMHCRDRef(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    string
	}{
		{version: "v0.14.3", want: "v0.14.3"},
		{version: "v0.14.0-rc.0", want: "v0.14.0-rc.0"},
		{version: "v0.14.0-rc.0.0.20261105180712-76ec85ff6a62", want: "76ec85ff6a62"},
	} {
		t.Run(tt.version, func(t *testing.T) {
			if got := bmhCRDRef(tt.version); got != tt.want {
				t.Errorf("bmhCRDRef(%q) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}

// downloadBMHCRD downloads the BareMetalHost CRD from the upstream repository
func downloadBMHCRD() (string, error) {
	version, err := getVersionFromGoMod(`github\.com/metal3-io/baremetal-operator/apis\s+(v\S+)`)
	if err != nil {
		return "", fmt.Errorf("failed to get BMH version: %w", err)
	}
	url := fmt.Sprintf(bmhCRDURLTemplate, bmhCRDRef(version))
	if err := downloadCRD(url, "metal3.io_baremetalhosts.yaml"); err != nil {
		return "", err
	}
	return version, nil
}

// downloadAPIServerCRD downloads the APIServer CRD from the upstream repository
func downloadAPIServerCRD() (string, error) {
	commitSHA, err := getVersionFromGoMod(`github\.com/openshift/api\s+v\d+\.\d+\.\d+-\d{14}-([0-9a-f]+)`)
	if err != nil {
		return "", fmt.Errorf("failed to get openshift/api version: %w", err)
	}
	url := fmt.Sprintf(apiServerCRDURLTemplate, commitSHA)
	if err := downloadCRD(url, "0000_10_config-operator_01_apiservers-Default.crd.yaml"); err != nil {
		return "", err
	}
	return commitSHA, nil
}

func TestControllersEnvtest(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Controllers Envtest Suite")
}

var _ = BeforeSuite(func() {
	ctx, cancel = context.WithCancel(context.Background())

	// Create a logger for tests
	options := &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}
	handler := slog.NewJSONHandler(GinkgoWriter, options)
	logger = slog.New(handler)

	// Configure controller runtime to use our logger
	adapter := logr.FromSlogHandler(logger.Handler())
	ctrl.SetLogger(adapter)
	klog.SetLogger(adapter)

	// Download BMH CRD from upstream (matching go.mod version)
	if version, err := downloadBMHCRD(); err != nil {
		logger.Warn("Failed to download BMH CRD from upstream", slog.Any("error", err))
		Fail(fmt.Sprintf("Failed to download BMH CRD: %v", err))
	} else {
		logger.Info("Downloaded BMH CRD from upstream", slog.String("version", version))
	}

	// Download APIServer CRD from upstream (matching go.mod pseudo-version)
	if commitSHA, err := downloadAPIServerCRD(); err != nil {
		logger.Warn("Failed to download APIServer CRD from upstream", slog.Any("error", err))
		Fail(fmt.Sprintf("Failed to download APIServer CRD: %v", err))
	} else {
		logger.Info("Downloaded APIServer CRD from upstream", slog.String("commit", commitSHA))
	}

	scheme := runtime.NewScheme()
	Expect(corev1.AddToScheme(scheme)).To(Succeed())
	Expect(inventoryv1alpha1.AddToScheme(scheme)).To(Succeed())
	Expect(bmhv1alpha1.AddToScheme(scheme)).To(Succeed())
	Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
	Expect(hwmgmtv1alpha1.AddToScheme(scheme)).To(Succeed())
	Expect(configv1.Install(scheme)).To(Succeed())

	testEnv = &k8senvtest.Environment{
		CRDDirectoryPaths: []string{
			filepath.Join("..", "..", "..", "config", "crd", "bases"),
			"testdata", // External CRDs downloaded at test time
		},
		ErrorIfCRDPathMissing: true,
		Scheme:                scheme,
	}

	cfg, err := testEnv.Start()
	Expect(err).ToNot(HaveOccurred())
	Expect(cfg).ToNot(BeNil())

	// Create a manager for the controllers
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{
			BindAddress: "0", // Disable metrics server for tests
		},
	})
	Expect(err).ToNot(HaveOccurred())

	// Register field indexes for hierarchy CRs (required for indexed queries)
	err = ctlrutils.SetupHierarchyIndexers(ctx, mgr)
	Expect(err).ToNot(HaveOccurred())

	// Register the Location controller
	err = (&controllers.LocationReconciler{
		Client: mgr.GetClient(),
		Logger: logger.With(slog.String("controller", "Location")),
	}).SetupWithManager(mgr)
	Expect(err).ToNot(HaveOccurred())

	// Register the OCloudSite controller
	err = (&controllers.OCloudSiteReconciler{
		Client: mgr.GetClient(),
		Logger: logger.With(slog.String("controller", "OCloudSite")),
	}).SetupWithManager(mgr)
	Expect(err).ToNot(HaveOccurred())

	// Register the ResourcePool controller
	err = (&controllers.ResourcePoolReconciler{
		Client: mgr.GetClient(),
		Logger: logger.With(slog.String("controller", "ResourcePool")),
	}).SetupWithManager(mgr)
	Expect(err).ToNot(HaveOccurred())

	// Start the manager in a goroutine
	go func() {
		defer GinkgoRecover()
		err := mgr.Start(ctx)
		Expect(err).ToNot(HaveOccurred())
	}()

	// Create a client for tests
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	Expect(err).ToNot(HaveOccurred())

	// Create test namespace
	ns := &corev1.Namespace{}
	ns.Name = testNamespace
	Expect(k8sClient.Create(ctx, ns)).To(Succeed())

	// Set environment variable for default namespace
	os.Setenv("ORAN_O2IMS_NAMESPACE", testNamespace)
})

var _ = AfterSuite(func() {
	cancel()
	if testEnv != nil {
		Expect(testEnv.Stop()).To(Succeed())
	}
})

// Common timeout and interval for Eventually/Consistently assertions
const (
	defaultTimeout  = 10 * time.Second
	defaultInterval = 250 * time.Millisecond
)

// waitForReady is a generic helper that waits for any hierarchy CR to have Ready=True condition.
// T is the underlying struct type (e.g., Location), PT is the pointer type that implements client.Object.
func waitForResourceReady[T any, PT interface {
	client.Object
	*T
}](obj PT, getConditions func(PT) []metav1.Condition) {
	Eventually(func() bool {
		fetched := PT(new(T))
		if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), fetched); err != nil {
			return false
		}
		for _, cond := range getConditions(fetched) {
			if cond.Type == inventoryv1alpha1.ConditionTypeReady &&
				cond.Status == metav1.ConditionTrue {
				return true
			}
		}
		return false
	}, defaultTimeout, defaultInterval).Should(BeTrue(), "%T should become Ready", obj)
}

// Convenience wrappers for readability at call sites
func waitForLocationReady(location *inventoryv1alpha1.Location) {
	waitForResourceReady(location, func(l *inventoryv1alpha1.Location) []metav1.Condition { return l.Status.Conditions })
}

func waitForOCloudSiteReady(site *inventoryv1alpha1.OCloudSite) {
	waitForResourceReady(site, func(s *inventoryv1alpha1.OCloudSite) []metav1.Condition { return s.Status.Conditions })
}

func waitForResourcePoolReady(pool *inventoryv1alpha1.ResourcePool) {
	waitForResourceReady(pool, func(p *inventoryv1alpha1.ResourcePool) []metav1.Condition { return p.Status.Conditions })
}
