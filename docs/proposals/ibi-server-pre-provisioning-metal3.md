<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Proposal: Metal3 live ISO boot with configuration media

**Request: boot a live ISO with a second, per-server configuration ISO already
mounted.** Both images must be available before the first power-on. If the
required configuration cannot be attached, deployment must fail before boot.

For Image-Based Installation (IBI), this lets many servers reuse one boot ISO
while receiving their own networking and preparation data. The live ISO
contains the service that reads and applies that configuration.

One option would be to extend Bare Metal Operator's (BMO) live-ISO deployment
path and Ironic's existing ramdisk/configdrive support, using the demonstrated
development implementation as the basis for maintainer review.

## Why the existing paths are insufficient

Three gaps prevent the requested workflow:

- **BMO omits configuration for live-ISO deployments.** Its provisioner
  [deliberately skips configdrives][bmo-configdrive] because concurrent
  virtual media is not supported by every server.
- **An existing DataImage does not provide the initial-boot ordering.**
  BMO's ordinary [DataImage attachment path][bmo-power] runs during power
  management of an already provisioned host, after initial live-ISO deployment.
- **Configuration insertion can eject the boot ISO.** Ironic's
  [configdrive attachment hook][ironic-configdrive-attach] ejects USB-type
  media first. A BMC can advertise CD, DVD and USB support for the same
  device, so media type alone does not identify a separate slot.

## Proposed approach

Use **deployment-owned configuration media**: the live-ISO deployment manages
the boot and configuration images together. The DataImage supplies the
configuration input, and its status and deletion remain coordinated with
that deployment.

The resulting workflow is:

1. The IBI Operator (IBI-O) creates the per-server configuration ISO and DataImage,
   then explicitly requests live-ISO deployment with required configuration.
2. BMO claims that configuration and forwards its URL through Ironic's existing
   configdrive input.
3. Ironic prepares both images, establishes recoverable ownership with BMO,
   and attaches them to separate compatible devices. It powers on only after
   both required images are confirmed attached.
4. BMO reports attachment of the intended configuration. IBI-O separately
   monitors the guest's preparation result; a successful boot is not proof
   that disk preparation completed.
5. IBI-O coordinates shutdown and deployment teardown. Metal3 releases the
   owned media before the preparation DataImage finishes deleting and normal
   IBI disk-boot installation starts.

| Component | Required change |
| --- | --- |
| BMO | Add an explicit opt-in, pass the DataImage as deployment configuration, and coordinate its ownership, status and cleanup with Ironic. Ordinary DataImage operations must not compete with the deployment. |
| Ironic | Extend the pre-power-on configdrive hook to preserve boot media, select an empty compatible device, and publish BMC-compatible ISO filenames. Add identity-aware observation, teardown, recovery and useful failure reporting. |
| Ironic runtime image | Package the format-detection dependency needed by URL-based configuration images, or an agreed replacement. |

**Recovery is part of the proposed scope.** BMO and Ironic must retain enough
durable ownership information to resume or clean up an active deployment
after restarts or Ironic database loss. The development implementation's
coordination contract requires maintainer agreement.

The working approach requires agreement on controller annotations, Ironic node
metadata and API/conductor coordination. It requires no BMH or DataImage CRD
changes. Technical notes are in the optional appendix.

Extending ordinary DataImage handling is an alternative, provided it can
coordinate attachment before power-on and meet the same ownership and cleanup
requirements. The deployment/configdrive option builds on an existing
pre-power-on attachment point that has been exercised in development.

## Validation and compatibility

Development builds have demonstrated concurrent attachment before first boot,
unchanged configuration contents, IBI preparation and disk-boot handoff,
and selected interruption/recovery cases. A later O-Cloud Manager
ProvisioningRequest test also reached fulfillment.

This has only been demonstrated with Dell PowerEdge XR8620t hosts, using
iDRAC 7.30.30.51. Broader hardware, failure-boundary and independently
updated component combinations remain qualification work.

The feature must be opt-in. Existing workflows must continue to work when
only BMO or only Ironic is updated and the feature is unused. Enabling the
new workflow requires compatible components and hardware; unsupported
configuration delivery must fail clearly before power-on.

## Decisions requested from maintainers

- Agree whether deployment-owned configdrive delivery is the preferred
  approach, or identify an alternative with equivalent ordering and lifecycle guarantees.
- Agree the opt-in, ownership and recovery contract, including how DataImage
  deletion interacts with deployment teardown.
- Agree review boundaries and qualification targets. The generic Ironic
  media-preservation fix can be reviewed separately; enabling the complete
  workflow requires the agreed integration and recovery behavior.

The IBI-O and O-Cloud Manager work is described separately in the
[IBI pre-provisioning implementation plan][implementation-plan].

## Appendix: Optional implementation and validation notes

<!-- markdownlint-disable MD033 -->
<details>
<summary>Expand for code pointers, development contracts and test evidence</summary>
<!-- markdownlint-enable MD033 -->

### Existing building blocks and current source check

The proposed path reuses BMH live-ISO provisioning, a same-name and
same-namespace DataImage, URL-based configdrives, Ironic image publication,
and Redfish device discovery. Ironic's [ramdisk deployment][ironic-ramdisk-deploy]
already prepares boot media before requesting power-on. The Redfish boot
implementation inserts the boot ISO and then calls its configdrive hook.

The [configdrive helper][ironic-configdrive-source] accepts a prebuilt image
URL without rebuilding its filesystem. The lab verified preservation of
the IBI configuration label, contents and checksum. Maintainers should
confirm the supported contract for an IBI-specific label/layout and the
applicable drivers.

| Source checked on December 21, 2026 | Relevant finding |
| --- | --- |
| [Upstream BMO main][bmo-main] and [OpenShift BMO main][bmo-openshift-main] | Live-ISO configdrive guard and post-provisioning DataImage attachment remain. |
| [Upstream Ironic master][ironic-main] and [OpenShift Ironic main][ironic-openshift-main] | The relevant Redfish boot and image-publication helpers are identical; type-wide ejection remains. |

[Upstream BMO PR 3904][bmo-adoption-fix], merged December 18, restores
live-ISO instance information when adopting nodes after Ironic database
loss. Its [OpenShift cherry-pick][bmo-adoption-backport] was still open at
this source check. Reuse that fix when updating the development branches;
it does not implement concurrent configuration delivery or the complete
media-ownership recovery contract.

The experiments started from OpenShift release-5.0 baselines
[BMO `34bbeb376836`][bmo-baseline] and
[Ironic `7828a1008203`][ironic-baseline]. Final contributions need rebasing
and review against the agreed upstream and platform targets.

### Ownership, status and handoff

The implemented opt-in is
`baremetalhost.metal3.io/require-live-iso-dataimage: "true"`.
IBI-O sets it with the live-ISO deployment request. A DataImage's existence
alone does not enable the new path.

BMO binds the deployment to the BMH and DataImage identities and freezes the
consumed configuration. A missing, replaced, changed or deleting DataImage
must not silently turn required configuration into an optional input.
API read errors must remain distinct from absence.

While deployment ownership is active:

- Ordinary BMH DataImage handling must not attach, replace or eject the media.
  The separate DataImage reconciler observes status and manages finalizers;
  moving attachment there alone would not coordinate the BMH power path.
- Status must identify the configuration actually attached. The existing
  [any-media status check][bmo-dataimage-status] can mistake a boot ISO for
  configuration.
- The DataImage finalizer waits for producer-coordinated teardown. Whether
  deletion should instead request cancellation remains a maintainer decision.
- Removing request flags does not discard ownership or bypass cleanup.
  Only confirmed release permits normal DataImage management to resume.

The working code records controller-owned state in BMH annotations
`baremetalhost.metal3.io/live-iso-dataimage` and
`baremetalhost.metal3.io/live-iso-media`, plus the DataImage annotation
`dataimage.metal3.io/deployment-owner`. These proposed contracts bind the
host, deployment, configuration and publication identities; users must not
edit them as workflow controls.

Ironic API responses redact configuration URLs. The implementation uses
URL fingerprints and the existing virtual-media GET API, rather than
unredacting credentials. These fingerprints identify URLs, not ISO contents.
BMO's internal provisioner interfaces change, but the BMH/DataImage schemas
and Kubernetes RBAC do not.

### Durable publication and recovery

An Ironic-only ownership record is insufficient when its database is recreated.
The development protocol therefore:

1. Publishes both images and enters Ironic's existing deployment hold before
   insertion or power-on.
2. Lets BMO validate and persist the publication identity on the BMH.
3. Requires acknowledgement of that identity before unhold and boot.
4. Restores the original node identity and frozen inputs after database loss.
5. Retains ownership until power-off and release of the intended media are
   independently verified.

The proposed Ironic fields are `ramdisk_configuration_required`,
`ramdisk_media_ownership_version`, `ramdisk_media_id`,
`ramdisk_media_identity` and `ramdisk_media_cleanup` in `instance_info`,
with publication observations in
`driver_internal_info.ramdisk_virtual_media`.

This requires coordinated changes in BMO's deployment/DataImage paths and
Ironic's ramdisk, Redfish boot/power, node API and conductor code. Held
deployment updates, continuation and cancellation need an agreed contract.
Cancellation must not resume a pending boot; power-off must remain available
when adoption or recovery fails.

For an already running guest, recovery must not replace media or reboot it.
Cleanup must preserve unrelated media and must not infer release merely
because database records disappeared. An in-flight BMC operation can finish
before cancellation takes effect, so finalization waits for actual release.

The development protocol currently requires stable HTTP(S) publications and
recoverable sources/cache. Atomic publication protects existing readers.
Lost publication files, unavailable sources and whole-pod replacement remain
distinct failure boundaries. Independent configuration replacement while
the live environment runs is outside the proposed workflow.

### Media selection, publication and packaging

The Ironic insertion change preserves occupied devices, treats unknown
insertion state as unavailable, and uses existing System/Manager discovery
and vendor restrictions to select an empty compatible device. It does not
hardcode a second slot. No usable device means failure before power-on.
Ordinary boot-media replacement retains its existing eject/reinsert behavior.

The current configdrive hook requests USB-compatible media. Supporting a
second optical-only device needs its own compatibility decision and testing.

On the tested iDRAC, an extensionless configuration URL was rejected even
when it contained ISO bytes. Publish ISO payloads with an ISO filename and
retain their contents. The existing detected format and an explicit
media-format signal are implementation options for maintainer review;
cleanup must account for the chosen names and legacy publications.

The [URL-based image helper][ironic-image-preparation] already invokes
`file(1)` to distinguish encoded text from a binary image. The lab runtime
lacked that executable. The proposed packaging change adds `file` to
`openshift/ironic-image/main-packages-list.ocp`; an agreed replacement for
format detection is another option. The feature image needs the Python
changes and runtime dependency together. Local negative checks confirmed
failure before boot when the executable was absent; hardware cleanup was
mocked in those checks.

Configuration images contain per-attempt credentials. Image-service access,
transport trust, URL redaction and publication retention must preserve that
confidentiality. The callback endpoint must not expose image-serving paths.

### Development evidence and remaining qualification

The recorded hardware tests used a Dell PowerEdge XR8620t with iDRAC
7.30.30.51, an OpenShift 5.0.2 hub and modified component images.

| Checkpoint | Demonstrated result |
| --- | --- |
| November 23 | Fresh automated first boot with both ISOs attached and matching contents. The guest preparation service stayed inactive; this proved delivery only. |
| November 25 | Standalone preparation, authenticated completion, media cleanup and normal IBI disk boot completed without manual media or power actions. |
| November 30–December 1 | Selected legacy-workflow, cancellation/reuse, timeout/retry, guest failure, IBI-O/BMO replacement and Ironic database-loss recovery cases passed. |
| December 2 | An O-Cloud Manager ProvisioningRequest completed preparation, installation, registration and policy configuration through fulfillment; a post-fulfillment metadata update also passed. |

The December 2 deployment required a CRD-label setup repair before preparation
started. The subsequent preparation needed no manual power, media, status or
callback intervention. Active-preparation SiteConfig rerendering was not
qualified by the post-fulfillment metadata test.

Ironic recovery tests retained publication files; the actual container
restart was graceful and retained the pod. They do not qualify abrupt
failure, whole-pod replacement or lost publications.

The first forwarding/insertion prototype changed five source files, with
69 lines added and 24 removed. By the December 3 measurement, the lifecycle
and recovery implementation covered 23 non-test BMO/Ironic files, with
1,784 lines added and 56 removed. These are historical development
measurements, excluding tests, generated output, runtime packaging, IBI-O
and O-Cloud Manager; they are not an estimate of remaining upstream work.

Remaining qualification includes:

- Independently updated BMO/Ironic versions, existing running workloads,
  fresh non-IBI provisioning and ordinary DataImage/configdrive consumers.
- Additional hardware/firmware, media-type overlap, occupied/unknown slots,
  vendor restrictions and BMC-to-image-service connectivity.
- Interruption during publication acknowledgement, boot, cancellation and
  teardown; source/publication loss and further request-driven recovery.
- Exact configuration status, immutable-input enforcement, finalizer release
  and disk-preserving handoff.

Compatibility coverage must include updated BMO with existing Ironic,
existing BMO with updated Ironic, and both updated with existing IBI-O and
preparation unused. Existing deployments must remain adoptable and deletable
without records the earlier implementation never created.

Suggested review units are generic Ironic media preservation, publication
format/runtime packaging, and the coordinated BMO/Ironic ownership/recovery
contract. Passing the initial boot test alone is insufficient to enable
the supported feature.

[Earlier revisions of this proposal][detailed-history] retain the detailed
implementation tables, chronological test observations and historical
development measurements.

<!-- markdownlint-disable-next-line MD033 -->
</details>

[bmo-configdrive]: https://github.com/metal3-io/baremetal-operator/blob/2af977a5decf243807a30ece65a808b52431a6e4/pkg/provisioner/ironic/ironic.go#L1296-L1304
[bmo-power]: https://github.com/metal3-io/baremetal-operator/blob/2af977a5decf243807a30ece65a808b52431a6e4/internal/controller/metal3.io/baremetalhost_controller.go#L1853-L1869
[bmo-dataimage-status]: https://github.com/metal3-io/baremetal-operator/blob/2af977a5decf243807a30ece65a808b52431a6e4/pkg/provisioner/ironic/ironic.go#L2106-L2153
[bmo-main]: https://github.com/metal3-io/baremetal-operator/tree/2af977a5decf243807a30ece65a808b52431a6e4
[bmo-openshift-main]: https://github.com/openshift/baremetal-operator/tree/c54594119f637a1d3fbe92e0d4011d57187a2225
[bmo-adoption-fix]: https://github.com/metal3-io/baremetal-operator/pull/3904
[bmo-adoption-backport]: https://github.com/openshift/baremetal-operator/pull/548
[bmo-baseline]: https://github.com/openshift/baremetal-operator/tree/34bbeb376836bf01793d4e70d29065d619ebcaa1
[ironic-baseline]: https://github.com/openshift/openstack-ironic/tree/7828a10082034f48ca1d6d305a6766cddb160da4
[ironic-main]: https://github.com/openstack/ironic/tree/027491e29206162751c01dcfd713b004ee9dd1c8
[ironic-openshift-main]: https://github.com/openshift/openstack-ironic/tree/7d8a576399f933a607b5e86848f42f5b8ba338a8
[ironic-ramdisk-deploy]: https://github.com/openstack/ironic/blob/027491e29206162751c01dcfd713b004ee9dd1c8/ironic/drivers/modules/ramdisk.py#L106-L136
[ironic-configdrive-source]: https://github.com/openstack/ironic/blob/027491e29206162751c01dcfd713b004ee9dd1c8/ironic/conductor/configdrive_utils.py#L533-L545
[ironic-configdrive-attach]: https://github.com/openstack/ironic/blob/027491e29206162751c01dcfd713b004ee9dd1c8/ironic/drivers/modules/redfish/boot.py#L1283-L1301
[ironic-image-preparation]: https://github.com/openstack/ironic/blob/027491e29206162751c01dcfd713b004ee9dd1c8/ironic/drivers/modules/image_utils.py#L287-L322
[implementation-plan]: https://github.com/openshift-kni/oran-o2ims/pull/5357
[detailed-history]: https://github.com/openshift-kni/oran-o2ims/blob/13f112cd7131a8dab7e4073b0bb51efba9625b25/docs/proposals/ibi-server-pre-provisioning-metal3.md
