<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Cluster Upgrade

- [Cluster Upgrade](#cluster-upgrade)
  - [Overview](#overview)
  - [SNO Image-Based Upgrade (IBU)](#sno-image-based-upgrade-ibu)
    - [Prerequisites](#prerequisites)
    - [Steps](#steps)
    - [Example ClusterTemplate and upgrade defaults for the new release](#example-clustertemplate-and-upgrade-defaults-for-the-new-release)
    - [Overriding Upgrade Parameters per ProvisioningRequest](#overriding-upgrade-parameters-per-provisioningrequest)
    - [Monitoring Upgrade Progress](#monitoring-upgrade-progress)
    - [Retry After Failure](#retry-after-failure)
    - [Retry After a Manual Rollback](#retry-after-a-manual-rollback)
  - [MNO ClusterVersion Upgrade](#mno-clusterversion-upgrade)
    - [MNO Prerequisites](#mno-prerequisites)
    - [Preparing the Upgrade ClusterTemplate](#preparing-the-upgrade-clustertemplate)
    - [Triggering the Upgrade](#triggering-the-upgrade)
    - [Timeout Configuration](#timeout-configuration)
    - [How It Works](#how-it-works)
    - [MNO Monitoring Upgrade Progress](#mno-monitoring-upgrade-progress)
    - [MNO Retry After Failure](#mno-retry-after-failure)
    - [MNO Leftover Spoke Access Resources](#mno-leftover-spoke-access-resources)

## Overview

The O-Cloud Manager supports two cluster upgrade methods:

- **SNO Image-Based Upgrade** — upgrades Single-Node OpenShift clusters via ImageBasedGroupUpgrade (IBGU).
- **MNO ClusterVersion upgrade** — upgrades Multi-Node OpenShift clusters via the ClusterVersion CR on the spoke cluster.

The upgrade type is determined by the upgrade configuration in the ClusterTemplate's `upgradeDefaults` and
the ProvisioningRequest's `upgradeParameters`: `clusterVersion` for MNO or `imageBasedGroupUpgrade` for SNO.
Only one upgrade type can be configured per ClusterTemplate.

## SNO Image-Based Upgrade (IBU)

This section describes how to perform an Image-Based Upgrade (IBU) of a spoke cluster
from one OCP version to a newer version using the O-Cloud Manager. IBU uses a seed
image containing a pre-installed OCP version to perform a fast, image-based upgrade with
automatic rollback on failure.

The upgrade is orchestrated through an ImageBasedGroupUpgrade (IBGU) CR, which is
created automatically by the O-Cloud Manager when a ProvisioningRequest is updated to
reference a ClusterTemplate with a higher OCP release version. The default IBGU parameters are
defined inline in the ClusterTemplate's `spec.templateDefaults.upgradeDefaults` field.
Individual ProvisioningRequests can override specific upgrade parameters via
`spec.templateParameters.upgradeParameters`.

### Prerequisites

- The OpenShift API for Data Protection (OADP) operator and the Lifecycle Agent (LCA)
  operator are installed on the spoke cluster, and the OADP backend is configured.
  See [Installing operators for IBU](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/edge_computing/image-based-upgrade-for-single-node-openshift-clusters).

- A compatible seed image for the target OCP version (`4.Y.Z+1`) has been created.
  Both the target cluster and the seed image must have a
  [shared container partition configured for IBU](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/edge_computing/image-based-upgrade-for-single-node-openshift-clusters).

- The spoke cluster is successfully deployed and configured:

```console
$ oc get provisioningrequests.clcm.openshift.io
NAME           AGE   PROVISIONSTATE   PROVISIONDETAILS
cluster-name   37m   fulfilled        Provisioning request has completed successfully
```

- The OADP and LCA operators are deployed via ACM policies in the PolicyGenerator:

```yaml
# policytemplates/version_4.Y.Z/sno-ran-du/sno-ran-du-pg-v4-Y-Z-v1.yaml

policies:
- name: operator-subscriptions
  manifests:
    # LCA (Lifecycle Agent)
    - path: source-crs/LcaOperatorStatus.yaml
    - path: source-crs/LcaSubscriptionNS.yaml
    - path: source-crs/LcaSubscriptionOperGroup.yaml
    - path: source-crs/LcaSubscription.yaml
    # OADP (OpenShift API for Data Protection)
    - path: source-crs/OadpOperatorStatus.yaml
    - path: source-crs/OadpSubscriptionNS.yaml
    - path: source-crs/OadpSubscriptionOperGroup.yaml
    - path: source-crs/OadpSubscription.yaml
- name: oadp-backend
  manifests:
    - path: source-crs/OadpSecret.yaml
      patches:
        - data: <FILL>
    - path: source-crs/OadpDataProtectionApplication.yaml
      patches:
        - spec:
            backupLocations:
            <FILL>
```

### Steps

1. Create new [clustertemplates](../samples/git-setup/clustertemplates/version_4.Y.Z+1/)
   and [policytemplates](../samples/git-setup/policytemplates/version_4.Y.Z+1/) directories
   for the new release according to the sample git-setup, if they are not already created.
   File names, namespaces, and names should match the new release version.
2. Update the release version in new clustertemplates files. If there are changes to the
   `templateParameterSchema` in the new ClusterTemplate version, update
   `templateParameters` to match the new schema. See the example below.
3. Wait for the GitOps repo to be synced to the hub cluster.
4. Update the ProvisioningRequest to reference the new ClusterTemplate. Set
   `spec.templateName` to `<namespace>~<name>` for the new template and set
   `spec.templateVersion` to its version. This triggers the image-based upgrade.

```console
oc patch provisioningrequests.clcm.openshift.io <name> --type merge \
  -p '{"spec":{"templateName":"sno-ran-du-v4-Y-Z+1~sno-ran-du","templateVersion":"v4-Y-Z+1-1"}}'
```

### Example ClusterTemplate and upgrade defaults for the new release

```yaml
# clustertemplates/version_4.Y.Z+1/sno-ran-du/clusterinstance-defaults-v1.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: clusterinstance-defaults-v1
  namespace: sno-ran-du-v4-Y-Z+1
data:
  clusterinstance-defaults: |
    clusterImageSetNameRef: "4.Y.Z+1"
```

> [!NOTE]
> The SiteConfig operator only permits updates to a limited
> subset of ClusterInstance fields after initial installation. The rest
> of the configuration must remain identical to the original ConfigMap
> used for provisioning. In particular, `extraManifestsRefs` must
> reference the same ConfigMap names as the original version — for
> example, if the original used `clustertemplate-sample.v1.0.0-extramanifests`,
> the new ConfigMap must also use `clustertemplate-sample.v1.0.0-extramanifests`.

```yaml
# clustertemplates/version_4.Y.Z+1/sno-ran-du/sno-ran-du-v4-Y-Z+1-1.yaml
kind: ClusterTemplate
metadata:
  name: sno-ran-du.v4-Y-Z+1-1
  namespace: sno-ran-du-v4-Y-Z+1
spec:
  name: sno-ran-du
  version: v4-Y-Z+1-1
  release: 4.Y.Z+1
  templateDefaults:
    clusterInstanceDefaults: clusterinstance-defaults-v1
    policyTemplateDefaults: policytemplate-defaults-v1
    # The upgrade step timeout needs to be 30 minutes longer than the auto
    # rollback timeout so that the abort/cleanup can be executed as part of IBGU.
    upgradeDefaults:
      imageBasedGroupUpgrade:
        ibuSpec:
          seedImageRef:
            image: "quay.io/seed-repo/seed-image:4.Y.Z+1"
            version: "4.Y.Z+1"
          oadpContent:
            - name: sno-ran-du-ibu-platform-backup-v4-Y-Z+1-1
              namespace: openshift-adp
          autoRollbackOnFailure:
            initMonitorTimeoutSeconds: 1800
        plan:
          - actions: ["Prep"]
            rolloutStrategy:
              maxConcurrency: 1
              timeout: 15
          - actions: ["AbortOnFailure"]
            rolloutStrategy:
              maxConcurrency: 1
              timeout: 5
          - actions: ["Upgrade"]
            rolloutStrategy:
              maxConcurrency: 1
              timeout: 60
          - actions: ["AbortOnFailure"]
            rolloutStrategy:
              maxConcurrency: 1
              timeout: 5
          - actions: ["FinalizeUpgrade"]
            rolloutStrategy:
              maxConcurrency: 1
              timeout: 5
  templateParameterSchema:
    properties:
      # ... other parameters ...
      # Paste the complete `upgradeParameters:` mapping from
      # docs/samples/schema/upgradeParameters-imageBasedGroupUpgrade.yaml
```

### Overriding Upgrade Parameters per ProvisioningRequest

ProvisioningRequests can override specific upgrade defaults by providing
`upgradeParameters` in `spec.templateParameters`. The values are deep-merged on
top of the ClusterTemplate's `upgradeDefaults`, with ProvisioningRequest values
taking precedence.

Both `upgradeDefaults` and `upgradeParameters` must conform to the
`upgradeParameters` sub-schema defined in the ClusterTemplate's
`templateParameterSchema`.

Note that `plan` is an array and is merged by index position — element 0 of
the override merges with element 0 of the defaults, element 1 with element 1,
and so on. If the override array is longer, extra elements are appended.

#### Example: Override the seed image and increase the Upgrade timeout

```yaml
apiVersion: clcm.openshift.io/v1alpha1
kind: ProvisioningRequest
metadata:
  name: cluster-name
spec:
  templateName: sno-ran-du-v4-Y-Z+1~sno-ran-du
  templateVersion: v4-Y-Z+1-1
  templateParameters:
    nodeClusterName: cluster-name
    oCloudSiteId: site-1
    upgradeParameters:
      imageBasedGroupUpgrade:
        ibuSpec:
          seedImageRef:
            image: "quay.io/seed-repo/seed-image:4.Y.Z+1-v2"
        plan:
          - actions: ["Prep"]
            rolloutStrategy:
              timeout: 15
          - actions: ["AbortOnFailure"]
          - actions: ["Upgrade"]
            rolloutStrategy:
              timeout: 90
    # ... other parameters ...
```

In this example:

- The seed image is overridden to use a different image tag.
- The Prep step timeout is set to 15 minutes and the Upgrade step timeout is
  increased to 90 minutes.
- Fields not specified in `upgradeParameters` (such as `oadpContent`,
  `autoRollbackOnFailure`, and remaining plan steps) are inherited from the
  ClusterTemplate's `upgradeDefaults`.

The resulting image-based upgrade plan must include `Prep` followed by `Upgrade`.

### Monitoring Upgrade Progress

Monitor the `UpgradeCompleted` condition on the ProvisioningRequest:

```console
oc get provisioningrequests.clcm.openshift.io <name> \
  -o jsonpath='{.status.conditions[?(@.type=="UpgradeCompleted")]}{"\n"}'
```

| Status | Reason | Meaning |
|---|---|---|
| False | InProgress | Upgrade is in progress |
| True | Completed | Upgrade completed successfully |
| False | Failed | Upgrade failed (see condition message for details) |
| False | PreconditionChecksFailed | Upgrade preconditions not met (schema validation, version mismatch) |

On successful completion, the ProvisioningRequest status returns to `fulfilled`:

```yaml
status:
  conditions:
    - message: Upgrade to version 4.Y.Z+1 completed
      reason: Completed
      status: "True"
      type: UpgradeCompleted
  provisioningStatus:
    provisioningDetails: Provisioning request has completed successfully
    provisioningPhase: fulfilled
```

After an upgrade completes, the ManagedCluster `openshiftVersion` label might not change right away. ACM
updates it asynchronously after the managed cluster reports its new version to the hub; this can take seconds
to minutes. A longer delay can indicate a connectivity or reporting issue. O-Cloud Manager compares the label
with the ClusterTemplate release to decide whether an upgrade is needed.

To prevent the completed upgrade from being requested again during that time, O-Cloud Manager records the
version it just upgraded to in `status.extensions.clusterDetails.clusterUpgradeStatus.lastUpgradedVersion`,
unless the label already reports that version, and treats it as the cluster's current version while the
label lags behind. The field is cleared once the label reports that version or a higher one. You can still
update the ProvisioningRequest to a higher version in the meantime. This applies to both upgrade methods.

### Retry After Failure

If the upgrade fails, the spoke cluster may be automatically rolled back depending on
how far the upgrade progressed. The IBGU plan includes `AbortOnFailure` actions to
handle rollback and cleanup. To retry after the rollback or abort completes:

1. Wait for the rollback to complete. The `UpgradeCompleted` condition will show
   `reason: Failed` with details in the message.

2. Revert the ProvisioningRequest to the original ClusterTemplate:

   ```console
   oc patch provisioningrequests.clcm.openshift.io <name> --type merge \
     -p '{"spec":{"templateName":"sno-ran-du-v4-Y-Z~sno-ran-du","templateVersion":"v4-Y-Z-1"}}'
   ```

3. Once the ProvisioningRequest returns to `fulfilled`, update it again to the new
   ClusterTemplate to reattempt the upgrade:

   ```console
   oc patch provisioningrequests.clcm.openshift.io <name> --type merge \
     -p '{"spec":{"templateName":"sno-ran-du-v4-Y-Z+1~sno-ran-du","templateVersion":"v4-Y-Z+1-1"}}'
   ```

### Retry After a Manual Rollback

O-Cloud Manager does not support rolling back an upgrade that has completed. If you roll the cluster back
manually and want it to stay managed by O-Cloud Manager, first revert the ProvisioningRequest to the
ClusterTemplate for the version you are rolling back to, and then roll back the cluster. See the patch
example in [Retry After Failure](#retry-after-failure). To upgrade again later, update the
ProvisioningRequest to the ClusterTemplate for the desired release.

> [!WARNING]
> Do not roll the cluster back without reverting the ProvisioningRequest first. O-Cloud Manager requests an
> upgrade whenever the ManagedCluster `openshiftVersion` label is lower than the ClusterTemplate release.
> Once the rollback completes and the label reports the rolled-back version, a new upgrade is triggered
> automatically, and the ProvisioningRequest cannot be switched to another ClusterTemplate while that
> upgrade is in progress.

#### Rolled Back Without Reverting the ProvisioningRequest First

In the normal case, the new upgrade is triggered automatically as described above. Check the version that
O-Cloud Manager recorded on the ProvisioningRequest to see which case applies:

```console
oc get provisioningrequests.clcm.openshift.io <name> \
  -o jsonpath='{.status.extensions.clusterDetails.clusterUpgradeStatus.lastUpgradedVersion}{"\n"}'
```

**The field is empty.** The label had already reported the upgraded version, so the rollback changes the
label to the rolled-back version and the new upgrade is requested automatically. Wait for that upgrade to
finish before changing the ClusterTemplate.

**The field still shows the upgraded version.** This is unlikely. It means the label never reported the
upgraded version before the rollback completed, which usually points to a problem with the label not being
updated, for example in ACM. The label then still shows the rolled-back version, and O-Cloud Manager cannot
tell this apart from a label that has not caught up yet. It treats the upgraded version as the cluster's
current version and does not request the upgrade again. To retry the upgrade:

1. Revert the ProvisioningRequest to the ClusterTemplate for the rolled-back version, which is the version
   the label reports. See the patch example in [Retry After Failure](#retry-after-failure).
2. Wait until the ProvisioningRequest returns to `fulfilled`. O-Cloud Manager clears `lastUpgradedVersion`
   during that reconciliation. Run the command above again to confirm that it is empty.
3. Check for an IBGU left over from the completed upgrade. It is normally deleted when the upgrade
   completes, and because the ProvisioningRequest is `fulfilled`, any IBGU that is still present is a
   leftover:

   ```console
   oc get ibgu -n <cluster-name>
   ```

   If one exists, delete it. Otherwise O-Cloud Manager takes it for the new attempt, reports the upgrade as
   completed, and does not upgrade the cluster:

   ```console
   oc delete ibgu -n <cluster-name> <provisioning-request-name>
   ```

4. Update the ProvisioningRequest to the ClusterTemplate for the desired release to request the upgrade
   again.

## MNO ClusterVersion Upgrade

This section describes how to upgrade Multi-Node OpenShift (MNO) clusters
using the O-Cloud Manager. The upgrade is performed by patching the
ClusterVersion CR on the spoke cluster, where the Cluster Version Operator
(CVO) orchestrates the component-by-component update of the control plane
and worker nodes.

### MNO Prerequisites

- The ManagedServiceAccount addon is enabled on the hub cluster. See
  [Hub Cluster Requirements](./prereqs.md#required-operators-and-addons-on-the-hub).

- Administrator pre-upgrade tasks are completed before triggering the upgrade.
  These are the administrator's responsibility and must be done before updating
  the ProvisioningRequest. See [Preparing to update a cluster](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/updating_clusters/preparing-to-update-a-cluster) for details including:
  - etcd backup
  - Reviewing deprecated APIs
  - Administrator acknowledgement for minor version upgrades
    This can be done by updating a ConfigMap on the spoke cluster via an ACM policy. Follow the pattern described in
    [Adding a new manifest to an existing ACM PolicyGenerator](./cluster-configuration.md#adding-a-new-manifest-to-an-existing-acm-policygenerator)
    to add the acknowledgement ConfigMap:

    ```yaml
    - name: v2-admin-acks-policy
      manifests:
        - path: source-crs/ConfigMapGeneric.yaml
          patches:
          - metadata:
              name: admin-acks
              namespace: openshift-config
            data:
              ack-4.18-kube-1.32-api-removals-in-4.19: "true"
    ```

    For EUS-to-EUS upgrades where both the intermediate and target versions require acknowledgement, include entries for both:

    ```yaml
            data:
              ack-4.18-kube-1.32-api-removals-in-4.19: "true"
              ack-4.19-admissionregistration-v1beta1-api-removals-in-4.20: "true"
    ```

  - The spoke cluster is successfully deployed via ProvisioningRequest.

### Preparing the Upgrade ClusterTemplate

Create a new ClusterTemplate version for the target OCP release. See the complete sample upgrade templates
for [std-ran-du](../samples/git-setup/clustertemplates/version_4.Y.Z+1/std-ran-du/)
and [3node-ran-du](../samples/git-setup/clustertemplates/version_4.Y.Z+1/3node-ran-du/).
This involves updating the sub-templates and creating the ClusterTemplate CR.

1. **Create a ClusterInstance defaults ConfigMap** in the target version namespace.
   Update `clusterImageSetNameRef` to the new OCP image version and update `extraLabels`
   to bind the cluster to the new version's policies:

   ```yaml
   apiVersion: v1
   kind: ConfigMap
   metadata:
     name: clusterinstance-defaults-v1
     namespace: std-ran-du-v4-22-0
   data:
     clusterinstance-defaults: |
       clusterImageSetNameRef: "4.22.0"
       extraLabels:
         ManagedCluster:
           cluster-version: "v4-22-0"
           std-ran-du-policy: "v1"
   ```

   > [!NOTE]
   > The SiteConfig operator only permits updates to a limited
   > subset of ClusterInstance fields after initial installation. The rest
   > of the configuration must remain identical to the original ConfigMap
   > used for provisioning. In particular, `extraManifestsRefs` must
   > reference the same ConfigMap names as the original version — for
   > example, if the original used `std-ran-extra-manifest-v1`, the new
   > ConfigMap must also use `std-ran-extra-manifest-v1`.

2. **Create policy templates** for the new OpenShift version. Create a new PolicyGenerator
   and policy template defaults ConfigMap in the target version namespace with the updated
   operator index image referencing the new release.

3. **Create the ClusterTemplate CR** referencing the new default configurations. Set `spec.release`
   to the target version, configure `upgradeDefaults` with the `clusterVersion` upgrade settings,
   and define `templateParameterSchema` to expose overridable upgrade fields. Hardware configuration
   parameters `hwMgmtDefaults` should remain the same as the original provisioning version.

```yaml
apiVersion: clcm.openshift.io/v1alpha1
kind: ClusterTemplate
metadata:
  name: std-ran-du.v4-22-0-v1
  namespace: std-ran-du-v4-22-0
spec:
  name: std-ran-du
  version: v4-22-0-v1
  release: "4.22.0"
  templateDefaults:
    # ... other default configurations ...
    upgradeDefaults:
      clusterVersion:
        # clusterUpgradeTimeout: "6h"          # optional; defaults to 4h (standard upgrades) or 8h (EUS upgrades)
        # intermediateVersion: "4.21.5"        # optional; for EUS upgrades (auto-selected if omitted)
        cvSpec:
          channel: "stable-4.22"              # required for minor version and EUS upgrades
          # upstream: "https://api.openshift.com/api/upgrades_info/v1/graph"  # optional
          desiredUpdate:
            version: "4.22.0"                 # must match spec.release
  templateParameterSchema:
    type: object
    properties:
      # ... other parameters ...
      # Paste the complete `upgradeParameters:` mapping from
      # docs/samples/schema/upgradeParameters-clusterVersion.yaml
```

**Notes:**

- `upgradeDefaults` must contain either `clusterVersion` or `imageBasedGroupUpgrade`, not both.
- `clusterVersion.cvSpec.desiredUpdate.version` must match the ClusterTemplate's `spec.release`.
- An EUS-to-EUS upgrade is detected when both the current and target cluster versions are even-numbered minor releases exactly 2 minor
  versions apart (e.g., 4.20 to 4.22). The upgrade proceeds through an intermediate version (e.g., 4.21.x) before reaching the target.
  If `clusterVersion.intermediateVersion` is specified, it is used directly and must be valid semver with the same major version and
  exactly one minor version below `clusterVersion.cvSpec.desiredUpdate.version`. If `clusterVersion.intermediateVersion` is not specified,
  the controller auto-selects the highest valid intermediate version from the configured `clusterVersion.cvSpec.upstream` and
  `clusterVersion.cvSpec.channel`, where the selected version has a valid upgrade path from the current version to the target version.
  `clusterVersion.cvSpec.channel` is required for auto-selection.

### Triggering the Upgrade

Update the ProvisioningRequest to reference the new ClusterTemplate to trigger the upgrade. The ProvisioningRequest can be updated via the
CLI or the [Provisioning REST API](./cluster-provisioning.md#provisioning-rest-apis).

ProvisioningRequests can also override specific upgrade defaults by providing `upgradeParameters` in `spec.templateParameters`. The values
are deep-merged on top of the ClusterTemplate's `upgradeDefaults`, with ProvisioningRequest values taking precedence.

#### Configuring worker MachineConfigPool rollout

The optional `workerPoolUpgrade` configuration is intended for clusters with
multiple worker MachineConfigPools when their rollout must be coordinated with
the control-plane upgrade. The default strategy is `OpenShiftDefault` for
non-EUS upgrades and `Parallel` for EUS upgrades.

Choose a strategy based on the required rollout:

- `OpenShiftDefault` uses the default OpenShift behavior, allowing the control
  plane and worker MachineConfigPools to upgrade together. The controller does
  not pause or order worker MachineConfigPools. This strategy is not supported
  for EUS upgrades.
- `Serial` upgrades the control plane first and then upgrades the remaining
  worker MachineConfigPools one at a time in alphabetical order.
- `Parallel` upgrades the control plane first and then upgrades all remaining
  worker MachineConfigPools together.
- `Custom` upgrades the control plane first, then rolls out the remaining
  worker MachineConfigPools in ordered, named `stages`. Pools in one stage
  upgrade together, and `upgradeThrough` controls how far the rollout proceeds.

For a non-EUS Serial, Parallel or Custom upgrade, `poolsWithControlPlane` can name
worker MachineConfigPools that should remain unpaused and upgrade with the
control plane. All other worker MachineConfigPools follow the selected strategy
after the control plane and the named pools have completed upgrading.
`poolsWithControlPlane` is not supported for EUS upgrades.

For a large cluster whose worker-pool upgrades span multiple maintenance
windows, `Custom` lets you pause at stage boundaries and authorize the next
stage when you are ready. The complete plan must be declared before the
ClusterVersion upgrade starts: every live worker MachineConfigPool must appear
exactly once across `poolsWithControlPlane` and `stages`, and stage names must
be unique. The plan is immutable after the upgrade starts. Omit
`upgradeThrough` (or set it to an empty string) to stop after the control plane
and any `poolsWithControlPlane`. Set it to a stage name to authorize the plan
through that stage. An initial value naming the final stage runs the whole plan
without an authorization stop. After the ClusterVersion upgrade starts,
`upgradeThrough` can advance after ClusterVersion has completed and
`UpgradeCompleted` reports `AwaitingStageAuthorization`.

##### Custom staged rollout example

This example declares the full plan but initially stops after the control
plane:

```yaml
spec:
  templateParameters:
    upgradeParameters:
      clusterVersion:
        workerPoolUpgrade:
          strategy: Custom
          stages:
            - name: canary
              pools:
                - worker-canary
            - name: remaining
              pools:
                - worker-a
                - worker-b
          # upgradeThrough is intentionally omitted
```

After the control-plane upgrade completes, the rollout stops before the canary
stage. The `UpgradeCompleted` condition shows the next stage and the action
needed to resume:

```yaml
status:
  conditions:
    - type: UpgradeCompleted
      status: "False"
      reason: AwaitingStageAuthorization
      message: >-
        ClusterVersion upgrade completed. Custom worker-pool rollout:
        awaiting authorization for stage "canary" (pools [worker-canary]).
        Set clusterVersion.workerPoolUpgrade.upgradeThrough to "canary" or a later stage to continue
```

When you are ready to run the canary stage, update `upgradeThrough` in the
existing ProvisioningRequest. Keep its declared strategy and stages; this
snippet shows only the field to change:

```yaml
spec:
  templateParameters:
    upgradeParameters:
      clusterVersion:
        workerPoolUpgrade:
          upgradeThrough: canary
```

After the canary completes, the condition reports another authorization stop.
When you are ready for the next maintenance window, set
`upgradeThrough: remaining` to run the rest of the declared plan. The
ProvisioningRequest stays `Progressing` at each stop point and becomes
`Fulfilled` only after every pool in the full plan is `Updated`.

##### Serial rollout with a control-plane worker pool

The following override is for a non-EUS cluster with multiple worker
MachineConfigPools. It upgrades `worker-canary` with the control plane, then
upgrades every remaining worker MachineConfigPool serially:

```yaml
spec:
  templateParameters:
    upgradeParameters:
      clusterVersion:
        clusterUpgradeTimeout: "6h"
        cvSpec:
          channel: "stable-4.22"
          upstream: "https://example.com/graph"
        workerPoolUpgrade:
          strategy: Serial
          poolsWithControlPlane:
            - worker-canary
```

### Timeout Configuration

The `clusterUpgradeTimeout` controls how long the controller waits for the upgrade to complete before marking it as `TimedOut`.

| Upgrade Type | Default Timeout |
|---|---|
| Standard (z-stream / y-stream) | 4 hours |
| EUS-to-EUS | 8 hours |

A single timeout covers the entire upgrade process, including both hops for EUS upgrades. The timeout is tracked from
`status.clusterDetails.clusterUpgradeStatus.startedAt`. An intentional Custom
stop at an authorization boundary suspends this clock while the controller
waits for authorization.
Advancing `upgradeThrough` resumes the same timeout budget; it does not start a
new timeout window. Status records the accumulated suspended duration so only
active upgrade time counts toward the timeout.

The timeout can be configured via `upgradeDefaults` or overridden per ProvisioningRequest via `upgradeParameters`.
`clusterUpgradeTimeout` can be changed at any point during the upgrade.

### How It Works

The MNO ClusterVersion upgrade follows these steps:

1. **Create spoke client** — the controller creates a ManagedServiceAccount
   named `<provisioning-request-name>-upgrade` and an RBAC ManifestWork named
   `<provisioning-request-name>-upgrade-rbac` in the managed cluster's
   namespace on the hub, for scoped access to the managed cluster's
   ClusterVersion and MachineConfigPool resources. If they already exist, for
   example after a precondition failure, the controller reuses them.

2. **Pre-upgrade checks** — for minor version upgrades, verifies the
   `Upgradeable` condition on the spoke ClusterVersion. Before the upgrade
   starts, all MachineConfigPools must be unpaused, regardless of worker-pool
   strategy. The Serial and Parallel strategies also require worker
   MachineConfigPools to report current-generation `Updated=True` before the
   controller takes ownership of their pause state.

3. **Set channel and upstream** — patches the spoke ClusterVersion with
   the configured channel and upstream if provided, then waits for the CVO
   to retrieve the update graph (`RetrievedUpdates=True`).

4. **Verify target available** — for version-based upgrades (no
   `desiredUpdate.image`), confirms the target version is listed in the
   spoke ClusterVersion's `status.availableUpdates`.

5. **Prepare worker MachineConfigPools** — immediately before triggering the
   ClusterVersion upgrade, the controller applies the selected rollout. The
   `OpenShiftDefault` strategy leaves worker MachineConfigPools unpaused. For a
   non-EUS `Serial` or `Parallel` rollout, the controller keeps the
   `poolsWithControlPlane` MachineConfigPools unpaused and pauses all remaining
   worker MachineConfigPools. For EUS, it pauses all worker MachineConfigPools.

6. **Trigger the ClusterVersion upgrade** — patches `spec.desiredUpdate` on the
   spoke ClusterVersion and monitors CVO progress through ClusterVersion
   history and conditions. For an EUS upgrade, the controller resolves the
   intermediate version from the configuration or the Cincinnati update graph,
   upgrades to the intermediate version first, and then upgrades to the target
   version while the worker MachineConfigPools remain paused.

7. **Roll out paused worker MachineConfigPools** — for any strategy other than
   `OpenShiftDefault`, the controller starts the worker rollout after the target
   ClusterVersion upgrade completes. It first waits for any MachineConfigPools
   upgrading with the control plane to finish, then unpauses the remaining
   MachineConfigPools one at a time in alphabetical order for `Serial`, or all
   together for `Parallel`. The controller waits for each rollout wave to
   report current-generation `Updated=True` before continuing. Each
   MachineConfigPool still honors its own `maxUnavailable`. The
   ProvisioningRequest is marked completed only after all worker
   MachineConfigPools have finished updating. For `Custom`, it runs named
   stages in declared order through `upgradeThrough`, reports intentional stop
   points and pending pools in status, and records each stage as
   `AwaitingAuthorization`, `Pending`, `InProgress`, or `Completed` with start
   and completion timestamps. The ProvisioningRequest remains progressing until
   the last declared stage is authorized and updated.

8. **Complete the upgrade** — after the target ClusterVersion upgrade and all
   worker MachineConfigPool updates have finished, the controller sets the
   `UpgradeCompleted` condition to `Completed` and deletes the
   ManagedServiceAccount and RBAC ManifestWork. The ProvisioningRequest then
   returns to `fulfilled`. If the deletion fails, see
   [MNO Leftover Spoke Access Resources](#mno-leftover-spoke-access-resources).

### MNO Monitoring Upgrade Progress

Monitor the `UpgradeCompleted` condition on the ProvisioningRequest:

```console
oc get provisioningrequests.clcm.openshift.io <name> \
  -o jsonpath='{.status.conditions[?(@.type=="UpgradeCompleted")]}'
```

| Status | Reason | Meaning | Common Causes |
|---|---|---|---|
| False | Pending | Upgrade not yet started or waiting | Spoke client setup in progress, waiting for CVO to retrieve update graph or image payload, `Upgradeable=False` on spoke (minor version upgrade) |
| False | InProgress | Upgrade is running | CVO updating control plane and worker nodes |
| False | AwaitingStageAuthorization | Custom rollout is paused between stages | Set `upgradeThrough` to the next stage when ready |
| False | Unknown | Upgrade stalled | CVO not progressing, possible `Failing` condition on spoke |
| False | PreconditionChecksFailed | Cannot proceed with upgrade | MachineConfigPools are paused or not updated, OpenShiftDefault or poolsWithControlPlane used on EUS, spoke client setup issue, invalid upgrade configuration |
| True | Completed | Upgrade finished successfully | — |
| False | TimedOut | Upgrade exceeded the configured timeout | Timeout too short for cluster size, spoke connectivity issues, upgrade stalled |

The condition message provides details about the current phase:

- Spoke client setup: `"Preparing upgrade resources"`
- Upgrade triggered, waiting for CVO to begin: `"Upgrade to [intermediate/desired] version X.Y.Z triggered. Waiting for upgrade to start"`
- Upgrade is in progress with CVO Progressing details: `"Upgrading to [intermediate/desired] version X.Y.Z: ..."`
- Waiting for worker pools (all strategies): the message says the cluster
  version upgrade completed, lists pools in finished rollout waves, and names
  the pools still updating. Custom also identifies the active stage.
- Custom paused at an authorization boundary: the message identifies the next
  stage and pools, and asks for a forward `clusterVersion.workerPoolUpgrade.upgradeThrough`
  update.
- Upgrade completed: `"Upgrade to version X.Y.Z completed"`
- Timeout with optional CVO Failing details: `"Upgrade timed out"` or `"Upgrade timed out: ..."`

The `ClusterUpgradeStatus` in the ProvisioningRequest status provides
additional upgrade state:

```yaml
status:
  extensions:
    clusterDetails:
      clusterUpgradeStatus:
        startedAt: "2026-07-20T15:30:00Z"
        startVersion: "4.18.25"
        intermediateVersion: "4.19.31"  # present for EUS upgrades
        workerPoolUpgrade:              # if multiple worker pools
          strategy: Custom
          upgradeThrough: canary
          stages:
            - name: canary
              pools:
                - worker-canary
              state: Completed
              startedAt: "2026-07-20T16:00:00Z"
              completedAt: "2026-07-20T16:45:00Z"
            - name: remaining
              pools:
                - worker-a
                - worker-b
              state: AwaitingAuthorization
```

The upgrade status is also reflected in the ProvisioningRequest's `provisioningPhase` and `provisioningDetails`. The message from the
`UpgradeCompleted` condition is propagated to `provisioningDetails`:

```console
oc get provisioningrequests.clcm.openshift.io
```

| UpgradeCompleted Reason | provisioningPhase |
|---|---|
| Pending, InProgress, AwaitingStageAuthorization, Unknown | progressing |
| PreconditionChecksFailed, TimedOut | failed |
| Completed | fulfilled |

As with SNO upgrades, the ManagedCluster `openshiftVersion` label can lag behind a completed upgrade. See
[Monitoring Upgrade Progress](#monitoring-upgrade-progress) for how the O-Cloud Manager handles this.

### MNO Retry After Failure

**Pending (requires attention):** Some `Pending` states indicate issues that may require
investigation. The controller continues to requeue in case the issue is temporary
(e.g., network connectivity), but if the condition persists, user action may be needed:

The `UpgradeCompleted` condition message includes the relevant spoke
ClusterVersion condition details (e.g., `Upgradeable`, `RetrievedUpdates`,
`ReleaseAccepted`). Check the message to determine the root cause —
for example, it may indicate a required administrator acknowledgement,
a degraded cluster operator, a channel/upstream misconfiguration, or
a payload verification failure.

The controller will automatically proceed once the issue is resolved.

**PreconditionChecksFailed:** The upgrade is stopped. Check the
`UpgradeCompleted` condition message for details, fix the underlying
cause, and update the ProvisioningRequest to retry.

**TimedOut:** The upgrade exceeded its timeout. The administrator should
investigate the spoke cluster to determine the root cause and resolve it.

- If the cluster is still on the original version and ready to retry:
  revert the ProvisioningRequest to the original ClusterTemplate, wait
  for `fulfilled`, then update it again to the upgrade ClusterTemplate
  to reattempt the upgrade.

- If the administrator managed to complete the upgrade to the target
  version outside of the O-Cloud Manager: add or update a ManagedCluster
  label through the ProvisioningRequest's `clusterInstanceParameters` to
  trigger reconciliation, and the ProvisioningRequest will detect the
  new version and transition to `fulfilled`.

### MNO Leftover Spoke Access Resources

The controller writes the `UpgradeCompleted` condition as `Completed` before it deletes the upgrade's
ManagedServiceAccount and RBAC ManifestWork, and retries transient errors a few times. If the deletion is
interrupted or keeps failing, the resources are left behind, and the controller does not retry the deletion on
later reconciliations. A leftover is harmless for the next upgrade, so you do not need to delete it:

- The next upgrade reuses it. The ManagedServiceAccount token rotates automatically while the account exists.
- The next upgrade's completion deletes it.
- Deleting the ProvisioningRequest also deletes it, together with the cluster namespace on the hub.

Until it is deleted, the scoped permissions remain active on the spoke. If you do not want them to stay that
long, you can check for leftovers and delete them manually, after confirming that no upgrade is in progress:

```console
oc get managedserviceaccount -n <cluster-name> <provisioning-request-name>-upgrade
oc get manifestwork -n <cluster-name> <provisioning-request-name>-upgrade-rbac
oc delete managedserviceaccount -n <cluster-name> <provisioning-request-name>-upgrade
oc delete manifestwork -n <cluster-name> <provisioning-request-name>-upgrade-rbac
```
