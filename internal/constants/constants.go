/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package constants

// O2 IMS API path prefixes
const (
	O2IMSInventoryAPIPath    = "/O2ims_infrastructureInventory"
	O2IMSClusterAPIPath      = "/O2ims_infrastructureCluster"
	O2IMSMonitoringAPIPath   = "/O2ims_infrastructureMonitoring"
	O2IMSArtifactsAPIPath    = "/O2ims_infrastructureArtifacts"
	O2IMSProvisioningAPIPath = "/O2ims_infrastructureProvisioning"
)

// Hardware Manager API path prefixes
const (
	HardwareManagerInventoryAPIPath = "/hardware-manager/inventory"
)

// API version suffixes
const (
	APIVersionV1 = "/v1"
	APIVersionV2 = "/v2"
)

// Full API base URLs (computed constants)
var (
	O2IMSInventoryBaseURL           = O2IMSInventoryAPIPath + APIVersionV2
	O2IMSClusterBaseURL             = O2IMSClusterAPIPath + APIVersionV1
	O2IMSMonitoringBaseURL          = O2IMSMonitoringAPIPath + APIVersionV2
	O2IMSArtifactsBaseURL           = O2IMSArtifactsAPIPath + APIVersionV1
	O2IMSProvisioningBaseURL        = O2IMSProvisioningAPIPath + APIVersionV1
	HardwareManagerInventoryBaseURL = HardwareManagerInventoryAPIPath + APIVersionV1
)

// API endpoint path segments
const (
	// Inventory/Resources API paths
	ResourceTypesPath      = "/resourceTypes"
	ResourcePoolsPath      = "/resourcePools"
	ResourcesPath          = "/resources"
	DeploymentManagersPath = "/deploymentManagers"
	LocationsPath          = "/locations"
	OCloudSitesPath        = "/oCloudSites"

	// Cluster API paths
	ClusterResourceTypesPath  = "/clusterResourceTypes"
	ClusterResourceGroupsPath = "/clusterResourceGroups"
	ClusterResourcePath       = "/clusterResource"
	NodeClusterTypesPath      = "/nodeClusterTypes"
	NodeClustersPath          = "/nodeClusters"

	// Monitoring/Alarms API paths
	AlarmsPath = "/alarms"
)

// Alarm objectClass fully-qualified names. These are derived from the alarm
// source (see internal/service/alarms/internal/alertmanager). They are consts
// (not vars) to prevent accidental mutation from other packages.
const (
	// ObjectClassCluster is the objectClass FQN for CaaS (cluster) alarms.
	ObjectClassCluster = "oran.o2ims.cluster.NodeCluster"
	// ObjectClassResource is the objectClass FQN for hardware (resource) alarms.
	ObjectClassResource = "oran.o2ims.resource.Resource"
)

// Command line argument constants
const (
	HealthProbeFlag = "--health-probe-bind-address"
	MetricsFlag     = "--metrics-bind-address"
	LeaderElectFlag = "--leader-elect"
)

// Port constants
const (
	MetricsPort     = ":8080"
	HealthProbePort = ":8081"
)

// Server command names
const (
	AlarmsServerCmd       = "alarms-server"
	ArtifactsServerCmd    = "artifacts-server"
	ClusterServerCmd      = "cluster-server"
	ProvisioningServerCmd = "provisioning-server"
	ResourceServerCmd     = "resource-server"
)

// Hardware manager command names
const (
	HardwareManagerCmd = "hardwaremanager"
)

// TLS/Certificate field names
const (
	TLSCertField  = "tls.crt"
	TLSKeyField   = "tls.key"
	CABundleField = "ca-bundle"
)

// Kubernetes service domains
const (
	ClusterLocalDomain   = "svc.cluster.local"
	KubernetesAPIService = "kubernetes.default.svc"
)

// DefaultKubernetesAudience is the default audience carried by service account
// tokens mounted via the standard volume projection. It matches the API
// server's --service-account-issuer value.
const DefaultKubernetesAudience = "https://" + KubernetesAPIService

// Network addresses
const (
	Localhost = "127.0.0.1"
)

// Common server arguments
const (
	ServeSubcommand = "serve"
	StartSubcommand = "start"
)

// Executable paths
const (
	ManagerExec = "/usr/bin/oran-o2ims"
	PsqlExec    = "psql"
)

// Default namespace and environment variables
const (
	DefaultNamespace        = "oran-o2ims"
	DefaultNamespaceEnvName = "OCLOUD_MANAGER_NAMESPACE"
	ImagePullPolicyEnvName  = "IMAGE_PULL_POLICY"
)

// ResourceNamePrefix is the prefix that kustomize (namePrefix in
// config/default) adds to the operator's resource names, including its service
// accounts. It does not depend on the namespace the operator is installed in.
const ResourceNamePrefix = "oran-o2ims-"

// Application and resource names
const (
	DefaultAppName     = "o2ims"
	DefaultInventoryCR = "default"
	DefaultOCloudID    = "undefined"
)

// Port constants
const (
	DefaultServicePort   = 8443
	DefaultContainerPort = 8443
	DatabaseServicePort  = 5432
)

// Container names
const (
	MigrationContainerName = "migration"
	ServerContainerName    = "server"
)

// TLS mount paths
const (
	TLSServerMountPath = "/secrets/tls"
	TLSClientMountPath = "/secrets/smo/tls"
	CABundleMountPath  = "/secrets/smo/certs"
	CABundleFilename   = "ca-bundle.crt"
)

// Standard Kubernetes service account paths
const (
	DefaultBackendTokenFile = "/var/run/secrets/kubernetes.io/serviceaccount/token" // nolint: gosec // hardcoded path only
	DefaultServiceCAFile    = "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt"
)

// Environment variable names
const (
	ServerImageName         = "IMAGE"
	PostgresImageName       = "POSTGRES_IMAGE"
	InternalServicePortName = "INTERNAL_SERVICE_PORT"
)

// Label prefixes
const (
	LabelPrefixInterfaces = "interfacelabel.clcm.openshift.io/"
	LabelPrefixResources  = "resources.clcm.openshift.io/"
	LabelResourcePoolName = LabelPrefixResources + "resourcePoolName"
)

// Boot interface configuration
const (
	BootInterfaceLabel        = "boot-interface"
	BootInterfaceLabelFullKey = LabelPrefixInterfaces + BootInterfaceLabel
)

// Required template schema parameters
const (
	TemplateParamNodeClusterName = "nodeClusterName"
	TemplateParamOCloudSiteId    = "oCloudSiteId"
	TemplateParamClusterInstance = "clusterInstanceParameters"
	TemplateParamPolicyConfig    = "policyTemplateParameters"
	TemplateParamHwMgmt          = "hwMgmtParameters"
	TemplateParamUpgrade         = "upgradeParameters"
)

// UpgradeDefaultsSeedGenerationKey is the seed generation key nested in upgradeParameters.
const UpgradeDefaultsSeedGenerationKey = "seedGeneration"

// Worker MachineConfigPool rollout strategies used by cluster upgrades with ClusterVersion.
const (
	// Control-plane and worker pools are upgraded together.
	WorkerPoolUpgradeStrategyOpenShiftDefault = "OpenShiftDefault"
	// Control-plane is upgraded first, then the worker pools in serial ordered by name.
	WorkerPoolUpgradeStrategySerial = "Serial"
	// Control-plane is upgraded first, then the worker pools in parallel.
	WorkerPoolUpgradeStrategyParallel = "Parallel"
	// Control-plane is upgraded first, then user-defined worker pool stages.
	WorkerPoolUpgradeStrategyCustom = "Custom"
)

// ClusterInstance input field names used in ClusterInstanceParameters / ClusterInstance data.
const (
	// ClusterInstanceNodesKey is the per-host list under each nodeGroups entry and the
	// flat ClusterInstance spec.nodes list produced by expanding nodeGroups.
	ClusterInstanceNodesKey = "nodes"
	// ClusterInstanceNodeGroupsKey is the grouped node config list.
	ClusterInstanceNodeGroupsKey = "nodeGroups"
)
