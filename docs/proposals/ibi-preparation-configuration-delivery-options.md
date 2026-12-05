<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Discussion: Delivering IBI Preparation Configuration to ImageClusterInstall

## Purpose and status

This document compares two ways for O-Cloud Manager to supply automated IBI
server preparation configuration to an ImageClusterInstall (ICI) created by
SiteConfig:

1. Add a typed preparation field to ClusterInstance and render the complete ICI
   configuration at creation.
2. Use an IBI-O creation gate, carried through existing ClusterInstance
   annotations, while O-Cloud Manager supplies the ICI configuration afterward.

This is a discussion draft for
[CNF-30312](https://redhat.atlassian.net/browse/CNF-30312), within
[CNF-26353](https://redhat.atlassian.net/browse/CNF-26353). Neither delivery
option has been implemented or selected. API and annotation names below are
proposals, subject to agreement with the owning projects.

The [original proposal](./ibi-server-pre-provisioning.md) identifies both
creation-time rendering and a gated patch as possible approaches. The
[implementation plan](https://github.com/openshift-kni/oran-o2ims/pull/5357)
requires a safe creation-time contract before connecting target preparation to
ProvisioningRequests. This document focuses on that decision.

The development IBI-O implementation can already prepare a server and continue
through normal IBI installation when a standalone ICI is created with
`spec.preProvisioning`. An O-Cloud Manager-generated preparation-capable ISO has
been exercised through that standalone workflow. Those tests did not cover
target ProvisioningRequest orchestration or SiteConfig rendering of preparation
intent. They do not establish support in released OpenShift or ACM versions.

## The problem to solve

The desired target workflow is:

1. O-Cloud Manager validates the effective request and allocates hardware.
2. O-Cloud Manager creates a ClusterInstance; SiteConfig creates the ICI and
   associated installation resources.
3. IBI-O prepares the server using the live ISO and per-host configuration ISO.
4. After successful preparation and media cleanup, IBI-O performs normal IBI
   installation. O-Cloud Manager observes progress through fulfillment.

An ICI without `spec.preProvisioning` currently selects ordinary IBI
installation. Creating such an ICI and then patching preparation onto it races
IBI-O: its first reconciliation could start the ordinary workflow before the
patch arrives. A quick patch or favorable controller scheduling is not a
correctness guarantee.

At ICI creation, there must therefore be either complete preparation
configuration or an explicit instruction that prevents ordinary installation
until that configuration is available.

ClusterInstance currently has no typed field for ICI preparation configuration.
It does have `extraAnnotations`, which SiteConfig applies to rendered resources
by kind. These existing interfaces lead to the two options below.

## Option 1: Typed ClusterInstance configuration

### Workflow with ClusterInstance configuration

Add an optional field such as `ClusterInstance.spec.ibiPreProvisioning`. Its
contents would map to the IBI-O preparation API, and SiteConfig's IBI template
would render them into the initial ICI.

For example, the relevant part of the ClusterInstance could be:

```yaml
spec:
  ibiPreProvisioning:
    isoURL: https://iso.example.com/seedgen/run-id/rhcos-ibi.iso
    isoDigest: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    isoServerCACertRef:
      name: ibi-iso-ca
    timeout: 60m
    maxRetries: 0
    retryBackoff: 5m
```

SiteConfig would render the same configuration under
`ImageClusterInstall.spec.preProvisioning`. The example shows the proposed
ClusterInstance shape, not a field supported by the current SiteConfig API.

O-Cloud Manager would resolve defaults and permitted request overrides, validate
artifact compatibility, and prepare referenced resources before submitting the
ClusterInstance. It would translate its `preProvisioningTimeout` setting to the
ICI-facing `timeout` name. Producer bootstrap capability metadata can remain an
O-Cloud Manager validation input rather than being copied into every API.

The ownership model would be:

| Desired state | Writer |
| --- | --- |
| ClusterInstance preparation configuration | O-Cloud Manager |
| ICI preparation configuration | SiteConfig, through its template |
| Preparation attempts, status, DataImages and host operations | IBI-O, using BMO/Ironic for media and power |

O-Cloud Manager would observe the ICI rather than patch its preparation spec.

### Pros of typed configuration

- The ICI contains the intended configuration from its first creation. There is
  no additional configuration-delivery stage between creation and preparation.
- SiteConfig remains the writer of the rendered ICI spec. This follows the
  existing ClusterInstance-to-installer rendering model.
- The preparation intent is visible in the ClusterInstance, with a typed schema
  that can be documented and validated through the existing API tooling.
- Other ClusterInstance producers can use the same interface without
  implementing a separate ICI patching protocol.
- O-Cloud Manager does not need ICI patch permission solely to deliver this
  configuration. Observation and deletion still require their own permissions.

### Cons of typed configuration

- Requires a SiteConfig API/CRD extension, generated types and manifests,
  template changes, tests, and delivery through the relevant ACM release.
- O-Cloud Manager must consume compatible SiteConfig types and schema so its
  typed conversions and server-side validation retain the new field.
- Default and custom IBI templates must render the field correctly. Merely
  installing a CRD with the new field does not prove a selected template uses it.
- Adds a configuration mapping that must remain aligned with the IBI-O API as
  preparation settings evolve. Field placement and the appropriate amount of
  API reuse need SiteConfig maintainer agreement.
- Does not itself resolve BMH field ownership or deletion ordering; those remain
  integration requirements described below.

## Option 2: IBI-O creation gate

### Workflow with an IBI-O gate

Define a new annotation understood by IBI-O, for example
`imageclusterinstall.extensions.hive.openshift.io/preparation-required`.
O-Cloud Manager would use the existing ClusterInstance annotation interface:

```yaml
spec:
  extraAnnotations:
    ImageClusterInstall:
      imageclusterinstall.extensions.hive.openshift.io/preparation-required: "true"
```

SiteConfig would create the ICI with that annotation already present, while
`spec.preProvisioning` could initially be absent. The gate would work as follows:

1. IBI-O sees the marker and reports that it is waiting for preparation
   configuration. It performs no ordinary installation, host, media or power
   operations while waiting.
2. O-Cloud Manager prepares the referenced resources and verifies that the ICI
   belongs to its ProvisioningRequest and is still the expected gated object.
3. O-Cloud Manager supplies the complete `spec.preProvisioning` block in one
   atomic patch, with object-identity and concurrency checks.
4. IBI-O validates the configuration, satisfies the gate and starts preparation.
   From then on, its existing preparation lifecycle owns the operation.

The marker would remain present for the ICI's lifetime. Valid preparation
configuration satisfies the gate; removing the marker is not the release
mechanism. Otherwise, a later SiteConfig render could add it back and
unexpectedly pause an operation that had already been released.

This refines the gated-patch alternative in the original proposal. It is a new
IBI-O contract, not an existing BMH pause annotation or an assumption that
ClusterInstance's current `holdInstallation` field provides this behavior.

The ownership model would be:

| Desired state | Writer |
| --- | --- |
| ClusterInstance preparation-required annotation | O-Cloud Manager |
| ICI preparation-required annotation | SiteConfig, through existing annotation propagation |
| ICI preparation configuration | O-Cloud Manager, through a separate field manager or guarded patch |
| Preparation attempts, status, DataImages and host operations | IBI-O, using BMO/Ironic for media and power |

### Required gate behavior

- The marker must be present in the initial ICI creation. Adding it afterward
  would leave the original race in place.
- Enforce the gate before normal reconciliation side effects. Deletion and
  finalizer handling must still be possible while an ICI is gated.
- A gated ICI with absent or invalid configuration must never fall through to
  ordinary installation. Removing the marker must not provide a bypass.
- Once preparation starts, its frozen configuration and durable state remain
  authoritative. Removing or changing configuration must not turn the ICI into
  an ordinary install or reset the attempt.
- SiteConfig must retain the O-Cloud Manager-owned spec field during validation,
  apply and subsequent rerenders, without claiming it as its own configuration.
  This needs API-server tests using the actual apply behavior.
- Recovery must be idempotent. A restart before the patch leaves the ICI waiting;
  a restart after the patch observes the accepted configuration and continues
  the same operation.
- Waiting needs an observable status and a bounded orchestration policy so a
  failed configuration-delivery step does not strand the request indefinitely.
  It must not consume the normal cluster-installation timeout prematurely.
- Deleting an ICI that never passed the gate must not reboot a host or remove
  media belonging to another operation merely because it has a BMH reference.

### Pros of a creation gate

- Avoids adding a new ClusterInstance CRD field and corresponding SiteConfig
  typed configuration solely for delivering preparation settings.
- Reuses existing annotation propagation and the development ICI
  `spec.preProvisioning` API, without defining a second typed copy in SiteConfig.
- Can potentially deliver configuration through updated O-Cloud Manager and
  IBI-O components without waiting for the proposed ClusterInstance API
  extension, subject to the shared ownership and compatibility requirements.
- Other orchestrators could use the same generic gate through Kubernetes
  annotations and a configuration patch.

### Cons of a creation gate

- Requires additional IBI-O controller, admission, status and recovery behavior.
  Annotation propagation alone is insufficient.
- Splits writing of the ICI spec between SiteConfig and O-Cloud Manager. Their
  apply behavior must preserve each other's fields across rerenders and restarts.
- Adds a distinct waiting/delivery stage and associated failure cases between
  ICI creation and preparation. This is more orchestration to diagnose and test.
- Requires O-Cloud Manager to patch the ICI directly, with narrowly scoped RBAC,
  identity validation and protection against overwriting another operation.
- An IBI-O version that supports preparation but lacks the new gate could
  ignore the marker and start ordinary installation. Preparation support alone
  is insufficient; gate awareness must be established before allocation.
  Rollback and mixed component versions need an explicit supported policy.
- The initial ICI can be intentionally incomplete, so understanding its desired
  state requires inspecting both the gate and the configuring orchestrator.
- Avoiding a ClusterInstance field does not guarantee that no SiteConfig changes
  or release dependencies are needed for BMH ownership and cleanup.

## Requirements shared by both options

### BMH ownership during rerenders

The existing IBI BMH template initializes `online: false` and
`externallyProvisioned: true`. Preparation changes these values and temporarily
sets `spec.image`; normal installation changes them again after preparation.
SiteConfig must preserve the active IBI-O/BMO-owned state when unrelated
ClusterInstance labels or annotations are updated.

The power-field work in
[SiteConfig PR 1446](https://github.com/stolostron/siteconfig/pull/1446) addresses
`online` ownership. Its availability must be checked, and it must not be assumed
to cover `externallyProvisioned`, `image`, or preparation ownership annotations.
The field ownership contract and tests are required with either delivery option.
O-Cloud Manager should not take over BMH or Redfish operations to compensate.

### Compatibility, progress and deletion

Both choices assume O-Cloud Manager's new configuration support and the
development IBI-O preparation API/CRD. The gate avoids the additional
ClusterInstance API extension, not every API or CRD change in the feature.

- Validate merged configuration, references, artifact metadata and supported
  component capabilities before hardware allocation. API/schema presence alone
  does not establish that the running controllers and media pipeline support
  the operation. Neither option makes an arbitrary partially updated stack safe.
- Keep hardware allocation separate from ICI preparation progress. Waiting for
  preparation at a gate that prevents ICI creation would deadlock provisioning.
  Observe durable ICI state and retain timeout/retry budgets across restarts.
- Retain the BMH, allocation, BMC credentials and referenced configuration until
  IBI-O has finished the required media/power cleanup during cancellation.
  Coordinate this with SiteConfig's deletion and pruning behavior: it must
  neither recreate a cancelled ICI nor remove dependencies before cleanup.
- Preserve ordinary IBI behavior when preparation is omitted. An existing
  installation must not acquire preparation intent through an unrelated update.

Both options reuse the preparation-capable live ISO, generic bootstrap,
per-attempt configuration DataImage and authenticated callback workflow. This
delivery choice does not require a per-target ISO rebuild or a new Metal3 CRD
field.

## Comparison

| Aspect | Typed ClusterInstance field | IBI-O creation gate |
| --- | --- | --- |
| Safety at initial ICI creation | Complete preparation configuration is present. | An enforced wait marker is present. |
| New ClusterInstance API field | Required. | Not required for configuration delivery. |
| Writer of ICI preparation spec | SiteConfig. | O-Cloud Manager. |
| Extra configuration-delivery stage | None. | Wait, prepare references, patch, then proceed. |
| New IBI-O gate protocol | Not required. | Required, including admission and recovery rules. |
| ICI patch permission for delivery | Not required by this option. | Required by O-Cloud Manager. |
| Main additional delivery dependency | SiteConfig API and template support. | Gate-aware IBI-O and safe shared ICI field ownership. |
| BMH preservation and cleanup ordering | Required. | Required. |
| Current integrated lab qualification | Not performed. | Not performed. |

## Validation needed before adoption

These are proposed checks, not a record of executed tests for either option:

1. Exercise initial ICI creation with IBI-O reconciling immediately. Prove that
   ordinary installation cannot start without the intended preparation.
2. Rerender ClusterInstance metadata during preparation, teardown and normal
   installation. Verify preparation configuration, attempts, ownership and BMH
   state survive; repeat after installation completes.
3. For the gate, interrupt O-Cloud Manager before and after the configuration
   patch. Test missing/invalid configuration, attempted marker removal, a
   replacement ICI with the same name, and preservation of the patched field by
   real SiteConfig server-side applies.
4. Delete the ProvisioningRequest during gated waiting, active preparation and
   teardown. Verify no recreation, premature dependency removal, unrelated host
   actions or allocation release before cleanup completes.
5. Test unsupported and mixed component versions, missed status events, timeout
   accounting and ordinary IBI regression. For the selected option, complete a
   lab run driven by a target ProvisioningRequest through fulfillment.

## Discussion position and decisions

The initial preference is the typed ClusterInstance field because it preserves
the existing rendering ownership model and makes preparation configuration part
of the initial ICI. This is a preference for discussion, not an agreed decision
or a statement that its complete integration is already implemented.

The gate is a viable alternative if avoiding the ClusterInstance API extension
is important to maintainers or delivery scheduling, and the additional IBI-O
gate and shared-field ownership contract are accepted and tested. It should not
be treated as just an annotation plus a quick patch.

Maintainer discussion should settle the preferred delivery contract, the
ClusterInstance field shape or gate protocol, compatibility detection and
rollout policy, and the shared BMH/deletion ownership requirements before the
target ProvisioningRequest integration proceeds.
