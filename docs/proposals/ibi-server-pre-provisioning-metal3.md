<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Proposal: Metal3 configuration delivery for IBI pre-provisioning

## Overview

The request to Metal3 is to **boot a live ISO with a secondary configuration
data ISO mounted at the same time**. Both images must be attached before the
first power-on so that the live environment can read its configuration as it
starts. This allows multiple servers to share one boot ISO while receiving
their own configuration, without rebuilding the boot ISO for each server.

For automated IBI pre-provisioning, Metal3 would coordinate attachment of
both images, report a failure before power-on if the required configuration
cannot be attached, and provide reliable attachment status and cleanup. The
sections below describe how existing BMO and Ironic functionality can support
this capability, the implemented lifecycle and hardware evidence, and the
remaining contracts and qualification needed for production use.

## Summary

The requested capability is to boot a live ISO with a second, per-host
configuration ISO already mounted. The development implementation reuses
BMH live-ISO provisioning, DataImage resources, URL-based configdrives,
Ironic image publication, and its existing pre-power-on configdrive hook.
BMO and Ironic retain ownership of BMC and power operations.

Development evidence now includes the November 23, 2026 delivery prototype,
November 25 standalone IBI preparation and installation, November 30 through
December 1 failure/recovery and legacy-workflow tests, and a December 2
O-Cloud Manager ProvisioningRequest through preparation and fulfillment.
These used one Dell/iDRAC combination. Standalone IBI-O/Metal3 tests and the
later request-driven test establish different integration coverage.

The working implementation requires explicit configuration opt-in and adds
durable ownership annotations, identity-aware observation and ordered release.
Before boot, Ironic publishes both images and holds deployment until BMO has
persisted and acknowledged their identities outside Ironic's database. This
supports recovery after database loss without restarting an already running
guest. BMH and DataImage CRDs remain unchanged. The protocol uses existing
Ironic node fields and deployment states, but adds metadata contracts and
node API/conductor behavior that require maintainer agreement. The separate
IBI-O changes include an ICI CRD extension, guest bootstrap and callback
processing; see the
[end-to-end implementation plan](https://github.com/openshift-kni/oran-o2ims/pull/5357).

The original five-file, 69-line addition count described forwarding and
insertion only. As measured on December 3, the non-test Metal3 source changes
span 23 files, with 1,784 lines added and 56 removed against the baselines
below, plus runtime packaging. Tests, generated output, IBI-O and
O-Cloud Manager are additional. Publication journaling and recovery account
for much of the growth; the forwarding prototype is not a total-cost estimate.

All implementation and hardware results described here use development
builds. Upstream acceptance, release integration and remaining qualification
are required before support. Explicit opt-in and legacy adoption/cleanup
handling are implemented, with selected ordinary-workflow hardware coverage.
The independent-component rollout matrix, whole-pod/publication loss,
additional failure boundaries and broader hardware coverage remain open.

## Problem and overall goal

Image-Based Installation (IBI) separates preparing a server's disk with an
OS and seed image from configuring its final OpenShift cluster. Automating
the preparation step should allow many servers to reuse one boot ISO while
receiving different configuration, without rebuilding that ISO per server.

Automated IBI preparation needs two different inputs:

- A shared, bootable IBI live ISO containing the OS, preparation tooling,
  and generic services needed by the workflow.
- A small per-server configuration ISO carrying data such as the preparation
  attempt's callback settings and credentials. The live environment must
  already contain a service that reads this data; a `DataImage` does not
  inject Ignition configuration or executable services into the boot ISO.

The original proposal assumes that the configuration can be delivered as a
BMH-associated `DataImage` alongside the live ISO. Investigation identified
three gaps in the tested release sources:

1. BMO's `getConfigDrive` deliberately omits a configdrive for live-ISO
   provisioning, [citing hardware limitations with concurrent virtual media][bmo-configdrive].
2. BMO's separate [DataImage attachment path runs during power management][bmo-power]
   of an already provisioned host that is currently off. Ironic's initial
   live-ISO deployment has already powered on the host before this path
   normally runs. Pre-creating a DataImage therefore did not attach it for
   the first boot in the stock-platform experiment.
3. [Ironic's configdrive attachment code][ironic-configdrive-attach] ejects USB-capable media before
   insertion. Some devices advertise CD, DVD, and USB support for the same
   slot, so this can eject the live boot ISO while adding configuration.

The goal is a coordinated deployment in which both required images are
attached before Ironic powers on the server. If the requested configuration
cannot be attached, deployment must report the failure before power-on.
This capability should be reusable by other live-ISO consumers.

## Existing functionality to reuse

The investigation and prototype used OpenShift `release-5.0` sources:

- BMO baseline: [`34bbeb376836`](https://github.com/openshift/baremetal-operator/tree/34bbeb376836bf01793d4e70d29065d619ebcaa1).
- Ironic baseline: [`7828a1008203`](https://github.com/openshift/openstack-ironic/tree/7828a10082034f48ca1d6d305a6766cddb160da4).

These identify the evaluated implementation; final patches need review
against the appropriate upstream branches and platform release targets.

| Existing capability | Use in this proposal |
| --- | --- |
| BMH `spec.image` with `format: live-iso` | Select the shared boot ISO and Ironic's existing ramdisk deployment path. |
| BMH-named, same-namespace `DataImage` | Identify the existing configuration ISO for that host. |
| Ironic's existing `configdrive` request field | Pass the configuration ISO URL as part of the deployment request. |
| URL-based configdrive handling | Fetch and publish the existing binary ISO without rebuilding its filesystem. |
| `RamdiskDeploy` and `RedfishVirtualMediaBoot.prepare_instance` | Prepare both media before the existing power-on operation. |
| Redfish virtual-media discovery and vendor restrictions | Select an available compatible device using the existing driver integration. |

The important ordering already exists in Ironic: its [ramdisk deployment][ironic-ramdisk-deploy]
calls `boot.prepare_instance` before powering on. The Redfish boot
implementation already calls `_attach_configdrive` after inserting the boot
ISO. The proposal connects BMO to that hook and makes the hook safe for
concurrent media; it does not introduce a new deployment engine.

### Configdrive input and guest layout

Ironic's [Redfish virtual-media ramdisk documentation][ironic-configdrive-doc]
supports a configdrive supplied as structured metadata or as a URL to a raw
configuration image, with that capability documented since Wallaby. The
existing [configdrive helper][ironic-configdrive-source] builds an image for
structured input and returns URL/raw-image input unchanged. Passing the
prebuilt configuration ISO URL uses that existing input form.

The IBI guest reads its own filesystem label and payload layout. The lab
already demonstrated that a `cluster-config` ISO retained its label, contents
and complete checksum through the exercised URL/ramdisk path. The remaining
maintainer question is whether differently labelled configuration images are
an agreed supported contract for this path across the relevant drivers and
versions.

## Proposed workflow

1. IBI-O binds a preparation attempt to its ICI and BMH identities. It
   freezes the attempt input and creates an immutable configuration ISO.
   The DataImage uses the BMH's name and namespace.
2. IBI-O requests live-ISO deployment with cleaning disabled. The host must
   permit actual provisioning; `externallyProvisioned: true` is restored
   for the later normal disk-boot installation. It sets the explicit
   required-configuration annotation in the same update as image and power.
3. Before issuing the provisioner request, BMO protects the DataImage with
   its finalizer and records the immutable deployment association. It
   forwards the configuration URL through the existing `configdrive` input,
   requests mandatory configuration, and selects media ownership protocol 1.
4. Ironic publishes the boot and configuration ISOs, records their identities,
   and enters its existing `deploy hold` state before insertion or power-on.
5. BMO validates the publication plan and persists it on the BMH, bound to the
   deployment claim. Only after that durable write does it acknowledge the
   identity in Ironic and request `unhold`. A failed journal write leaves the
   deployment held rather than allowing an unrecoverable boot.
6. Ironic inserts the images into compatible devices without replacing
   unrelated inserted media. Only after both required images are observed
   inserted does the existing ramdisk deployment path request power-on.
7. BMO observes the intended configuration through the Ironic virtual-media
   API, using redaction-safe URL fingerprints. DataImage status reports that
   configuration, independently of whether a boot ISO is also present.
8. The live environment applies the per-host network configuration, prepares
   the disk, and reports its terminal result to IBI-O over authenticated HTTPS.
9. IBI-O revokes the attempt token, requests power-off, confirms it, and
   clears the live deployment.
   Ironic ejects only owned media and cleans its publications. BMO persists
   release acknowledgement after independently verifying power-off and media
   release, then clears host ownership and the publication journal.
10. IBI-O deletes the preparation DataImage and waits for its finalizer,
    removes preparation artifacts, returns the host to an offline,
    externally provisioned state without a boot image, and releases its claim.
11. IBI-O acknowledges preparation completion only after its host claim is
    released. The existing IBI path creates a fresh normal configuration
    DataImage and requests disk boot.
    O-Cloud Manager observes the handoff and continues installation tracking,
    cluster registration and policy configuration through fulfillment.

The November 25 run exercised the earlier success path without the durable
publication handshake. The journaled implementation passed subsequent
standalone recovery tests and the December 2 request-driven run.
BMH `provisioned` and Ironic `active` still mean that live boot was arranged;
only IBI-O's authenticated guest result establishes disk-preparation success.
Successful handoff additionally requires cleanup and host-claim release.

## BMO changes

The current implementation retains the small forwarding change and adds its
ownership, observation and finalization contract:

| Location | Change and purpose |
| --- | --- |
| `internal/controller/metal3.io/baremetalhost_controller.go` | Claim configuration, journal publications before boot, isolate ordinary DataImage handling, and release ownership after teardown. |
| `internal/controller/metal3.io/liveiso_dataimage.go` | Versioned durable claim, immutable input checks, deployment-aware DataImage status and positive release acknowledgement. |
| `internal/controller/metal3.io/liveiso_media.go` | Persist publication identity on the BMH, bind it to the deployment claim and reconstruct recovery input after Ironic state loss. |
| `internal/controller/metal3.io/dataimage_controller.go` | Dispatch claimed images to deployment-aware observation/finalization instead of ordinary any-media status and ejection handling. |
| `internal/controller/metal3.io/host_state_machine.go` | Preserve the owned teardown path through deletion and deprovisioning. |
| `pkg/provisioner/provisioner.go`, `pkg/provisioner/liveiso_media.go` | Carry configuration, versioned publication identity and recovery data through the internal provisioner interfaces. |
| `pkg/provisioner/ironic/ironic.go` | Forward the unchanged configuration ISO URL for initial deployment/retry, preserve ordinary structured configdrive behavior, and check the owned configuration. |
| `pkg/provisioner/ironic/configdrive_status.go` | Compare recorded source/publication URL fingerprints with the requested configuration and actual inserted media through Ironic API 1.93. |
| `pkg/provisioner/ironic/liveiso_media.go` | Acknowledge journaled publication plans, restore frozen Ironic inputs, and independently verify physical release before discarding ownership. |
| `pkg/provisioner/ironic/register.go`, `pkg/provisioner/ironic/provision.go`, `pkg/provisioner/ironic/clients/updateopts.go` | Preserve the original node UUID during recovery and support held deployment, cancellation and instance-metadata updates. |
| `pkg/provisioner/demo/demo.go`, `pkg/provisioner/fixture/fixture.go` | Adapt provisioner implementations to the internal interface. |

The implemented opt-in is the BMH annotation
`baremetalhost.metal3.io/require-live-iso-dataimage: "true"`. IBI-O sets it
atomically with the live ISO and power request. BMO then requires a usable
same-name DataImage and passes `instance_info.ramdisk_configuration_required=true`
to Ironic. The DataImage's existence alone does not activate this path.
Without the request or an existing ownership claim, BMO retains the legacy
live-ISO path without reading or forwarding a DataImage.

Once BMO has claimed configuration, a missing or changed resource cannot
silently turn the request into a boot-only deployment. API lookup failure
is distinct from absence, and a deleting DataImage is not newly consumed.
Removing the request does not clear that ownership or bypass cleanup. The
annotation and metadata protocol remain proposed contracts; the opt-in is
not capability negotiation with an older Ironic implementation.

The ownership keys are controller-maintained durable state:

- BMH: `baremetalhost.metal3.io/live-iso-dataimage`.
- BMH: `baremetalhost.metal3.io/live-iso-media`, the publication journal.
- DataImage: `dataimage.metal3.io/deployment-owner`.

The version-1 JSON association binds host UID, BMC address and boot MAC,
DataImage UID/generation/source URL, and boot URL. BMO records it before
consumption and checks it during observation and cleanup. The DataImage
receives `released: true` only after successful provisioner teardown.
A missing host annotation alone is not evidence that media was released.
Users and GitOps must preserve these keys and must not edit them to request
or cancel a deployment.

The journal additionally binds the claim to the original Ironic node UUID,
deployment UUID and source/publication URL fingerprints. BMO persists it
before acknowledging Ironic's publication hold. Database loss cannot then
turn a newly registered empty Ironic record into evidence that deployment
media has been released. Missing or invalid durable identity prevents unsafe
adoption or release; the shutdown path remains available.

The URL passes through unchanged. Rebuilding an OpenStack-layout configdrive
would discard the IBI label and payload. This uses an internal Go interface
extension and existing Ironic endpoints, with new node metadata and
hold/acknowledgement semantics; BMH/DataImage CRDs and Kubernetes RBAC are
unchanged. Build the BMO executable and its provisioner plugin together
from the same revision and toolchain. IBI-O's separate ICI CRD changes are
outside this Metal3 API statement.

## Ironic changes

### Preserve boot media when inserting configuration

The working code in `ironic/drivers/modules/redfish/boot.py` adds an insertion
mode to `_insert_vmedia` and `_insert_vmedia_in_resource` that:

- Preserves already inserted media, including the boot ISO.
- Selects a known-empty compatible slot. An unknown insertion state does
  not count as empty.
- Uses the driver's existing System/Manager discovery and vendor slot
  restrictions, without hardcoding a second device or slot number.
- Reports an error when no usable slot exists instead of replacing the boot
  image or proceeding without the requested configuration.

The existing `_attach_configdrive` hook uses that mode without a type-wide USB
eject. The existing eject/reinsert behavior remains the default for ordinary
boot-media replacement, including its hardware workarounds.
Regression tests must verify both the configuration-preservation mode and
the unchanged default replacement path, plus their interaction during retry
and later handoff.

This matters on the tested iDRAC because both System-level slots advertise
CD, DVD, and USB capabilities. A USB request does not identify a distinct
physical device, and ejecting all media of that type can remove the boot ISO.
The existing `ramdisk_boot_configdrive` capability check still applies.

This is a candidate for a standalone generic Ironic fix: configuration-media
insertion can remove the boot ISO when advertised media types overlap, without
any IBI-specific payload being involved. Review and test the fix independently
of BMO forwarding, while retaining the default boot-media replacement path.
Acceptance and any upstream/downstream differences still need maintainer review.

### Publish configuration ISOs with an ISO filename

The first corrected lab image reached the second-slot insertion, but iDRAC
rejected Ironic's extensionless `configdrive-<node UUID>` URL with
`IDRAC.2.9.RAC0786`, "Unable to attach the folder of HTTP or HTTPS type."

The required behaviour is to publish ISO payloads with an ISO filename, such
as `configdrive-<node UUID>.iso`, while preserving their bytes and retaining
the existing handling of other binary formats.

The working implementation in `ironic/drivers/modules/image_utils.py` reuses
the result of the [existing MIME-type detection][ironic-image-preparation] to choose that
suffix. The helper already invokes `file(1)` to distinguish text-encoded
configuration from binary image content; the change adds no extra probe.
Its ISO decision uses the detected payload format rather than a source URL's
suffix.

Maintainers can select the existing detected format or an explicit media-format
signal available through an agreed interface. Any new signal needs a defined
producer-to-publisher contract and must preserve other supported formats.
Removing the `file(1)` dependency would separately require replacing the
helper's existing text/binary detection.

Update publication cleanup to account for the ISO filename and the legacy
extensionless filename belonging to that node. Cleaning published files is
separate from selecting which BMC device to eject; both operations need the
correct ownership and lifetime rules.

### Include the existing helper's runtime dependency

The existing URL-based configdrive helper invokes `file(1)` to detect the
payload format. The initial stock-based lab image lacked that executable,
so configuration preparation failed before power-on. The development image
now includes it, and the working `openshift/ironic-image` change adds `file`
with an explanatory comment to `main-packages-list.ocp`.

Ship that maintained packaging change, or an agreed replacement for the
existing detection requirement. The local Cachito checkout override used for
lab builds is not part of the contribution. The maintained image build and
CI must validate the final dependency pins and package list.

Adding the package is compatible with the earlier Ironic helper; it does not
require enabling preparation. The feature image must contain both the intended
Python changes and the package. Local negative checks confirmed that a missing
executable fails publication before insertion or boot. Those checks mocked
hardware cleanup and are not a BMC failure-recovery qualification.

### Required configuration, observation and teardown

With `instance_info.ramdisk_configuration_required=true`,
`ironic/drivers/modules/ramdisk.py` rejects missing configuration or a boot
interface without `ramdisk_boot_configdrive`, including validation again
when the deployment request arrives. Optional configuration retains legacy
warning-only handling for unsupported interfaces. The required path retains
the existing ordering:
prepare the instance and its media, then request power-on. The Redfish path
observes both expected URLs inserted before returning from preparation.

The working Redfish code records `driver_internal_info.ramdisk_virtual_media`
before insertion, so an interrupted insertion still has an ownership record
for cleanup. It retains the boot URL, published configuration URL and source
configuration URL, and records two SHA-256 URL fingerprints:

- `configuration_source_sha256`: the DataImage source URL identity.
- `configuration_media_sha256`: the published configuration URL identity.

Ironic masks `configdrive` and `configdrive_source` in API responses. BMO
compares these fingerprints with its claimed URL and the inserted device's
image URL, preserving redaction and existing API permissions. These are
URL identities, not ISO-content hashes; IBI-O separately verifies the boot
ISO's content digest before serving it to Ironic.

Teardown identifies owned URLs, ejects only matching devices and waits for
release before deleting publications/metadata. It preserves unrelated media
and fails closed when inserted media identity cannot be established. The
active-instance path observes the existing media instead of silently
replacing it or rebooting. Later development adds an externally persisted
publication identity, described below, so recovery is not dependent on this
Ironic-only record surviving.

### Durable publication before insertion or power-on

The tested OpenShift Ironic image recreates its SQLite database at container
startup. Persisting ownership only in `driver_internal_info` is insufficient
even when the pod and published ISO files survive. An initial record-loss
test exposed failed adoption and blocked power-off; it drove the following
additional protocol between BMO and Ironic.

The current implementation uses these existing node metadata containers:

| Field | Proposed meaning |
| --- | --- |
| `instance_info.ramdisk_configuration_required` | Require configuration delivery; unsupported delivery must fail before boot. |
| `instance_info.ramdisk_media_ownership_version` | Select controller-persisted ownership protocol 1. |
| `instance_info.ramdisk_media_id` | Identify this deployment; BMO uses the claimed DataImage UID. |
| `driver_internal_info.ramdisk_virtual_media.identity` | Published node/deployment identity and fingerprints of both source URLs and both publication URLs. |
| `instance_info.ramdisk_media_identity` | The caller's acknowledgement that the validated identity has been durably persisted outside Ironic. |
| `instance_info.ramdisk_media_cleanup` | Request teardown without fetching sources or resuming boot. |

Ironic publishes both images and enters its existing `deploy hold` state,
without inserting media or powering on. BMO reads and validates the plan,
writes its bound BMH journal, then acknowledges the exact identity and
requests `unhold`. Ironic refuses insertion or boot without that matching
acknowledgement. Its Redfish power interface also guards later power-on and
reboot; power-off remains available after adoption or recovery failure.

This is a cooperating-controller protocol, using boot and power interfaces
that advertise `ramdisk_durable_media` and requiring disabled automatic
cleaning. It introduces no endpoint or top-level node field, but it does
change shared API and conductor behavior: at this particular publication
hold, only the matching identity acknowledgement and irreversible cleanup
intent may be updated. Unhold directly schedules the next agentless deploy
step, including retry after an interrupted transition. Cancellation uses
`abort` and must not execute the pending boot step. Other held deployments
retain their existing update and heartbeat behavior.

The implementation spans `ironic/drivers/modules/ramdisk_media.py`, the ramdisk
and Redfish boot/power modules, `ironic/api/controllers/v1/node.py`, and
`ironic/conductor/manager.py`. The field names, versioning, hold exceptions,
continuation and cancellation semantics require upstream review as one
explicit contract, rather than being implied by forwarding a configdrive URL.

### Recovery and publication lifetime

After database loss, BMO restores the original node UUID, frozen source input
and journaled publication identity before adoption. For a running guest,
Ironic verifies mounted media and can restore publications without changing
media, boot order or power. For an offline host it can finish a partial
insertion. A changed identity or unknown media state fails closed. A
pre-journal prototype cannot reconstruct lost ownership from occupied slots.

The protocol currently requires prebuilt HTTP(S) sources and stable local
HTTP(S) publications. Publication names include the node and deployment UUIDs;
the boot ISO is cached locally. Expiring Swift URLs are rejected because the
same publication identity must remain recoverable. These are restrictions
of the opted-in protocol, not new restrictions on ordinary ramdisk consumers.

`ironic/common/image_publisher.py` and the image helpers use atomic publication
to preserve existing readers and prior files if republication fails. If a
cache hard link is unavailable, a staging copy needs additional space;
cleanup removes interrupted staging files. Recovery that must republish
still needs the verified sources/cache and reproducible publication URLs.

Teardown restores the journaled identity without downloading source images,
ejects only matching media and retains ownership until physical release is
verified. Missing database state alone cannot authorize release. Hardware
tests cover isolated record loss and one graceful container restart with
retained publications. Whole-pod replacement, publication loss, abrupt failure
and source-retention boundaries remain separate qualification work.

## Existing workflows and independent rollout

BMO and Ironic updates must preserve supported existing installations when
preparation is unused, including ordinary IBI, non-IBI provisioning, normal
DataImage management and existing ramdisk/configdrive consumers. Updating one
component must not require simultaneous updates to the other or to IBI-O for
those workflows. A compatible component set is required before enabling the
new deployment-owned configuration path. Define that feature requirement
separately from the ability to roll out each component independently.

The working branches now address the earlier implicit opt-in and legacy
adoption/cleanup gaps:

- BMO requires the explicit annotation before a new deployment claims a
  DataImage. An unrelated live-ISO/DataImage combination does not introduce
  new Ironic observation or ownership dependencies by itself.
- Ironic retains warning-only handling of optional configuration on an
  unsupported interface, plus legacy adoption and cleanup for deployments
  that never had the new ownership records.
- Once a deployment has entered the new protocol, its ownership remains
  authoritative even if request flags are removed. Lost or malformed new
  records must not be mistaken for a legacy deployment.

These paths have focused regressions and selected matched-stack hardware
coverage. They do not establish the independent-version matrix below. New
preparation requests require matching BMO and Ironic implementations; the
opt-in and protocol version do not negotiate capabilities with an older
component. Maintainers must agree the supported rollout and adoption contract.

### Mixed-version regression matrix

These are development tests with preparation unused. "Existing" refers to
the supported baseline, and "updated" to the proposed implementation. Record
exact versions and test both fresh requests and workloads that were already
running before each component update.

| BMO | Ironic/runtime image | Required existing-workflow result |
| --- | --- | --- |
| Updated | Existing | Ordinary IBI/non-IBI provisioning, normal DataImage attach/detach and boot-only live ISO work without the new observation metadata/API path. Existing live-ISO/DataImage consumers retain a supported path. |
| Existing | Updated | Ordinary provisioning, virtual-media replacement, existing ramdisk/configdrive requests and their cleanup retain supported behavior. Qualify any agreed change to previously ignored unsupported configdrive input. |
| Updated | Updated | With existing IBI-O and preparation unused, ordinary installation, power handling and cleanup remain functional; the component combination alone does not activate preparation. |
| Either supported version | Updated over an existing ramdisk/configdrive deployment | Restart/adoption and deletion/teardown remain supported without requiring records the old implementation never created. |

Include structured configdrive input, prebuilt URL-based images, supported
and unsupported boot interfaces, existing mounted media and default boot-media
replacement. Preserve image contents and supported publication/cleanup behavior.
Tests of the new concurrent-media path do not replace these regressions.

The November 30 hardware tests exercised the legacy live ISO without opt-in
and ordinary IBI with the preparation listener and certificate mount disabled.
Those tests still used updated Metal3 components. Neither those passes nor
the December 2 full request-driven run qualifies independently updated
component versions or fresh non-IBI provisioning. Keep those matrix entries
open; a shared API version alone does not establish protocol compatibility.

IBI-O's optional ICI API and callback Service/certificate deployment have
separate packaging and compatibility requirements in the
[end-to-end plan](https://github.com/openshift-kni/oran-o2ims/pull/5357).
Those resources do not create a dependency on new BMO/Ironic versions for
ordinary installation. The IBI-O image and its own deployment resources must
form a supported package, including ordinary image serving when its preparation
listener is disabled.

## Prototype size and validation

| Repository | Production source files | Lines added | Lines removed |
| --- | ---: | ---: | ---: |
| BMO | 3 | 28 | 7 |
| Ironic | 2 | 41 | 17 |
| **Total** | **5** | **69** | **24** |

These are measured prototype diffs, including comments and blank lines.
They exclude tests, generated artifacts, and runtime image packaging. The
net increase is 45 source lines. This is evidence that the bootstrap
integration itself is small, not an estimate or upper bound for the complete
production lifecycle or the broader IBI feature.

The lab experiment completed on November 23, 2026, using an OpenShift 5.0.2
hub and a Dell PowerEdge XR8620t with iDRAC 7.30.30.51:

1. A stock-platform boot established the gap: the live ISO booted, but the
   pre-created DataImage was not attached for that first boot.
2. A separate hardware check established that this BMC could present both
   readable ISOs concurrently.
3. The prototype then performed a fresh automated deployment from an
   available, powered-off host with both slots empty. Ironic inserted both
   ISOs before power-on, without manual BMC media attachment or an additional
   power cycle to obtain the result.
4. Both files published by Ironic matched their expected checksums. The fresh
   live guest read the configuration marker, manifest, and matching checksum
   from the `cluster-config` device.
5. The IBI preparation service remained masked and inactive, with no recorded
   execution. This verified media delivery without performing an installation.

The stock baseline and manual hardware checks preceded the successful
November 23 automated test. In the successful guest, configuration enumerated
as `/dev/sr0` and the live ISO as `/dev/sr1`, reinforcing the need to use
filesystem labels rather than assume a device index.

BMO unit suites passed for the prototype. The final Ironic changes passed
231 focused image-utils, Redfish boot, and ramdisk unit tests, with no skips
or failures, plus the configured Ironic lint checks. BMO checks on changed
code passed; its full lint run also reported pre-existing findings in unchanged
code. These results do not substitute for upstream CI and broader platform
and hardware qualification.

## Current source footprint and development validation

Measured on December 3 against the baseline commits in
[Existing functionality to reuse](#existing-functionality-to-reuse):

| Repository | Non-test source files | Lines added | Lines removed |
| --- | ---: | ---: | ---: |
| BMO | 15 | 1,085 | 13 |
| Ironic | 8 | 699 | 43 |
| **Total** | **23** | **1,784** | **56** |

Counts include comments, blank lines, new source files and provisioner adapters.
They exclude tests and test-server helpers, generated files, documentation,
IBI-O and the runtime package-list addition. The measured development heads
are BMO `be12f8d44a39` and Ironic `d747538930cf`. The counts describe the
committed working implementation, including the original prototype; they are
not a new estimate of all remaining production work. Publication format,
persisted metadata and ownership interfaces
may change during upstream review.

The earlier November 25 measurement was 12 source files, 697 added lines and
40 removed. The additional work makes opt-in explicit, preserves legacy
behavior, and adds durable publication/recovery across the controller, node
API, conductor and media paths. It reuses existing deployment machinery but
is a larger contribution than the initial forwarding/insertion prototype.

### November 25 standalone success checkpoint

The November 25 fresh run used an OpenShift 5.0.2 hub, ACM/MCE 5.0.0,
modified BMO/Ironic/IBI-O images, and a Dell PowerEdge XR8620t with iDRAC
7.30.30.51. The installed SNO ran OCP 4.22.15. These identify a development
test platform, not minimum supported release versions.

| Observation, workstation UTC | Result |
| --- | --- |
| 18:45:17 | Both new preparation ISOs inserted while the server was Off. |
| 18:46:23 | Automatic live-ISO power-on; BMO subsequently reached provisioned and DataImage attached status with zero errors. |
| During live preparation | Static networking with DHCP disabled; the guest's entire configuration ISO matched its immutable Secret; source/publication URL fingerprints matched while raw URLs stayed redacted. |
| 19:06:29 | IBI-O persisted the authenticated success result after seed restoration and 145 successful image pulls. |
| 19:06:41 / 19:06:47 | Physical Off, followed by both preparation images absent. |
| 19:07:11 / 19:09:16 | Fresh normal configuration ISO inserted while Off, followed by automatic normal power-on. |
| By 19:26:21 | ICI preparation and installation Completed; node Ready; ClusterVersion Available and not Failing; API cluster ID and disk boot ID matched the intended installation. |

The new disk's sysroot, boot and container storage were on the intended NVMe
partitions. Automatic cleaning stayed disabled through the handoff. Preparation
Secrets, token, verified cache and ownership claims were released; the normal
configuration DataImage remained under the ordinary installation lifecycle.
No manual reconcile, media attachment, power-on patch or finalizer bypass was
needed during this fresh attempt.

An earlier November 25 run exposed the API-redaction identity bug and an IBI-O
handoff bug: setting its normal managed marker too early suppressed the real
normal boot request. Both were corrected with failing-before/passing-after
regressions, rebuilt and exercised by the fresh run above. The initial run
with manual recovery is not counted as the unassisted pass.

BMO's full unit target passed at this checkpoint. The affected Ironic suites,
including the API redaction regression, passed 238 tests; affected IBI-O tests
and scoped/configured lint checks also passed. Pre-existing BMO full-lint findings remain separate
from changed-code validation. The subsequent qualification below supersedes
the then-outstanding standalone failure/restart and ordinary-IBI checks;
upstream CI and broader compatibility remain required.

### November 30 through December 2 qualification

The following tests extend that initial success checkpoint on the same
Dell PowerEdge XR8620t/iDRAC 7.30.30.51 platform. They are development evidence,
not a supported hardware matrix or proof of every interruption boundary.
They cover successive development revisions; an earlier pass is not a
retest of every later source change.

| Date | Executed case | Result and boundary |
| --- | --- | --- |
| November 30 | Legacy live ISO, without configuration opt-in or DataImage | Seed restoration and teardown passed, including a BMO pod replacement. Updated Metal3 components were used. |
| November 30 | Ordinary IBI without preparation | Installation completed with a Ready node and healthy cluster, with the preparation listener and certificate mount disabled. |
| November 30 | Cancellation after deployment began, followed by host reuse | Finalization released media, credentials and ownership; the host became available/offline and was reused successfully. |
| November 30 | IBI-O and BMO pod replacements during preparation | Attempt identity, deadline, immutable input and guest/service identities were retained; lost IBI-O cache was regenerated and verified. |
| November 30 | Timeout, one retry and exhausted overall budget | Two real boots used distinct attempt credentials; cleanup preceded retry. Exhaustion left the host off and normal installation gated. |
| November 30 | Real guest service failure and retry | Authenticated failure reporting, cleanup, fresh boot and successful retry passed, followed by normal IBI installation. |
| December 1 | Isolated target Ironic database-record loss | After recovery fixes, the original node UUID and journaled identity were restored without restarting the live guest; preparation and normal installation completed. |
| December 1 | Actual graceful Ironic container restart | SQLite was recreated; recovery was verified in 193 seconds with the pod and publications retained. The same attempt completed preparation and normal installation. |
| December 2 | O-Cloud Manager ProvisioningRequest | Allocation, generated-ISO preparation, callback, cleanup/handoff, normal installation, ACM registration and four compliant policies completed through fulfillment. |
| December 2 | Post-fulfillment metadata update and removal | Actual O-Cloud Manager/stock SiteConfig rerendering preserved power, preparation identity and completed installation. |

Cancellation does not instantly undo a BMC operation already in progress.
In the exercised deletion, an in-flight boot briefly powered on before
cleanup stopped and released it. Finalization waited for actual release;
no manual finalizer bypass or fabricated completion was used.

The isolated record-loss experiment deliberately retained physical media and
publication files. The later actual restart sent SIGTERM to the Ironic
container's main process; it did not replace the whole pod or remove
publications. Neither test qualifies abrupt power loss or publication-file
loss. The timeout test did not simulate loss of callback delivery after
otherwise successful preparation.

The December 2 test used an O-Cloud Manager-generated preparation-capable
ISO, the IBI-O creation gate and a preparation-specific BMH template with
stock SiteConfig. A missing Hive-contract label on the deployed ICI CRD was
repaired before preparation started; the deployment instructions were
corrected to apply the rendered CRD Kustomize output. This setup repair is
part of the result, not an unassisted-deployment claim. Once started, the
preparation attempt required no manual power, media, status or callback action.

Only a fresh normal-install configuration ISO remained mounted at disk-boot
handoff; preparation tokens, artifacts and ownership were released. The
normal installation timer began at IBI-O's durable handoff acknowledgement.
The post-fulfillment metadata test passed, but a request patch during active
preparation was intentionally not rerendered by O-Cloud Manager's existing
provisioning guard. Active-preparation SiteConfig rerendering remains unqualified.

Current BMO unit modules, focused race tests and changed-code lint passed.
The latest affected Ironic suite passed 1,085 tests with applicable pre-commit
checks. Full BMO checks retain recorded pre-existing lint failures. Tests of
the complete request-driven path do not qualify independent component
versions, fresh non-IBI provisioning, other BMC implementations or scale.

## Production lifecycle requirements

The working implementation covers ownership, observation, durable publication,
selected failure/recovery paths, release and disk-boot handoff below. These
remain proposed upstream contracts. Unit tests, standalone hardware tests and
the later complete ProvisioningRequest run establish different evidence;
the remaining interruption and compatibility cases are explicit release work.

### Existing management paths

Two BMO paths need coordination: provisioning forwards the configuration to
Ironic's deployment-time configdrive handling, while the BMH controller's
[ordinary DataImage handler][bmo-dataimage-handling] performs attachment and
detachment during power management.

The separate [DataImage reconciler][bmo-dataimage-controller] observes media,
updates status and manages owner references/finalizers. It does not itself
perform the hardware attach/detach operations. Changing only that reconciler
would therefore leave the competing BMH power-management path unresolved.

### Delivery and ownership options

The decision is how to coordinate the deployment and ordinary DataImage
operations, rather than whether per-host configuration is a legitimate
configdrive use. Consider both approaches:

| Approach | Delivery and lifecycle model | Work still required |
| --- | --- | --- |
| A: configdrive delivery, implemented direction | Deployment owns both images; DataImage is immutable input; BMO journals publication identity before boot. | Ownership, status, release and selected recovery tests are implemented; upstream contract review and remaining qualification are open. |
| B: coordinated DataImage attachment | Ordinary BMH DataImage handling owns configuration and coordinates with initial live-ISO deployment. | Order attachment with boot preparation and power-on; fix identity, cleanup and finalizers. |

Option A is preferred because it reuses a demonstrated coordination point:
Ironic already inserts configdrive media after setting up the live boot image
and before power-on. The working code supplies the annotation-based ownership
contract described above; the November 23 forwarding prototype alone did not
provide it.

Option B deserves review, but coherent status and cleanup do not follow from
moving attachment earlier. Existing status accepts any inserted image and
detachment targets all matching CD media. Those limitations need resolution
under either approach. In addition, Ironic's boot preparation ejects matching
media before inserting the boot ISO, so simply attaching configuration before
submitting the deployment can remove it again. Attaching independently after
submission can race power-on. B needs a supported coordination point after
boot-media preparation and before power-on, or boot preparation that explicitly
preserves configuration attached earlier.

Configdrive delivery and a coherent DataImage resource contract can coexist.
The BMO-facing API can report and finalize deployment-owned media while Ironic
performs the physical operations. Compare that integration with B before
accepting the upstream contract. Option A now has lifecycle/recovery implementation
and hardware evidence; option B remains an alternative rather than an
implemented and qualified path.

### Preferred direction: deployment-owned preparation media

Treat preparation configuration as an immutable input consumed by the
live-ISO deployment. The development implementation uses the following model;
its tested lifecycle and recovery cases remain subject to upstream acceptance:

1. Record the DataImage UID, requested version and source URL against the
   BMH/deployment identity before consuming it. Configuration required by a
   claimed deployment cannot silently become optional if the resource changes
   or disappears before attachment. Journal and acknowledge the published
   media identity before allowing the deployment to leave its pre-boot hold.
2. The deployment owns attachment and teardown of the boot ISO and its
   configuration media. While that ownership is active, ordinary BMH
   DataImage handling must not independently attach, replace or eject them.
3. Reject or explicitly fail in-place changes to configuration consumed by an
   active deployment. A new attempt uses new immutable configuration; a
   running guest must not be assumed to observe replacement contents.
4. DataImage status reports the actual deployment-owned configuration, and
   its finalizer waits for the owning deployment to release that media.
   The preferred deletion policy is to wait for producer-coordinated teardown;
   whether deletion should instead request deployment cancellation is an
   explicit maintainer decision. It must not fall through to ordinary
   DataImage ejection while deployment ownership is active.
5. After preparation completes or is cancelled, the producer coordinates
   power-off and deployment teardown. Release both owned preparation images
   and their publications when no longer needed, then allow the preparation
   DataImage to finish deleting. Do not require independent configuration
   replacement while that live environment continues to run.
6. Clear preparation ownership before creating the final IBI configuration
   DataImage and returning to ordinary DataImage management. A new resource
   must not inherit the previous deployment's attachment or completion state.

The implementation manages the two preparation images through deployment
teardown, with identity-aware ejection that preserves unrelated devices. It
adds no independent configuration-replacement API. Restart coverage and its
remaining limits are described above. If maintainers require
independent configuration replacement/ejection while the live boot remains
active, that is additional scope requiring identity-aware selective operations.

Ownership of two images does not authorize ejecting unrelated media. Any
reuse of type-wide deployment teardown needs an agreed exclusive-media
precondition, or identity-aware cleanup that preserves other devices. The
supported policy must be explicit and tested through final handoff.

### Configuration identity and status

The baseline [`GetDataImageStatus`][bmo-dataimage-status] accepts any inserted
virtual media, so the boot ISO alone cannot prove configuration attachment.
That ordinary helper is retained for the existing workflow. Deployment-owned
DataImages instead use the new `ConfigDriveProvisioner` observation path.

BMO verifies the source URL fingerprint against the claimed DataImage and the
published URL fingerprint against the actual inserted device image. Busy node
operations are retried. An absent media record on an active claimed deployment
is an error; a not-yet-recorded publication fingerprint is pending. A missing
or mismatched source fingerprint is an error rather than permission to
observe arbitrary media. The durable protocol additionally binds all four
source/publication fingerprints to node and deployment UUIDs in the BMH journal.
A mismatched or malformed claim does not fall back to ordinary attachment.
DataImage attached status records the claimed source URL only when the correct
published configuration is observed inserted.

This relies on existing Ironic virtual-media GET support at API version 1.93
and the new metadata keys in the matching Ironic build. Neither raw URL
unredaction nor a new permission is required. Supporting version skew and
stabilizing these metadata keys are delivery/maintainer decisions; ordinary
metadata presence is not a substitute for a supported component combination.

### Deletion and handoff semantics

The implemented DataImage finalizer waits for producer-coordinated deployment
teardown. It does not invoke ordinary type-wide ejection while ownership is
active. BMO records release on the matching DataImage after provisioner
teardown, then removes the host claim. A released deleting DataImage can finish
finalizing even if that host claim has already been cleared.

The immutable association prevents a missing/replaced configuration resource
from silently becoming optional. Changes to consumed generation or URL produce
an error, rather than independently replacing media beneath a running guest.
API read errors and unknown/malformed ownership retain the cleanup barrier.
Maintainers must review this deletion contract; deletion-as-cancellation would
be a different explicit policy.

IBI-O waits for physical power-off, clears the live deployment with automatic
cleaning disabled, waits for available/release, and deletes the preparation
DataImage. It then removes attempt artifacts and creates a fresh normal
configuration DataImage. The November 25 and subsequent runs verified that
handoff preserved the prepared NVMe contents and automatically completed
disk installation, including the later full ProvisioningRequest workflow.

Retain publications until the BMC no longer needs them. A held deployment is
cancelled with `abort`, not unhold. An already submitted BMC operation can
finish before cancellation takes effect; cleanup must wait for actual
power-off and media release. The exercised cancellation/reuse and retry
cases passed that barrier. Further interruption boundaries still require
qualification. No recovery path may simply remove a finalizer or infer
release from missing metadata.

### Failure reporting and restart recovery

Preserve actionable causes for download, TLS, format, slot-selection, and
BMC insertion failures. During the experiment, a generic "no suitable virtual
USB slot" error hid the more useful firmware response about an extensionless
URL. Configured-media failure must not result in power-on without that media.

The initial Ironic record-loss failure was a real implementation gap: BMO
re-registered an empty node without enough input to adopt the running guest,
and adoption failure prevented shutdown. Publication journaling, frozen-input
recovery and a reachable power-off path addressed it. The isolated record-loss
retest and later graceful container restart both completed on the same
preparation attempt without rebooting the live guest.

Keep that evidence distinct from whole-pod replacement, lost publications,
abrupt process/power loss and BMC unavailability. Those boundaries, callback
delivery loss after disk preparation, and additional request-driven
cancellation/restart cases remain open. No production recovery path should
depend on manually editing status or removing finalizers.

### Hardware and transport compatibility

The passed tests establish development evidence for one server/firmware combination.
Advertising multiple media slots does not by itself prove concurrent boot
and configuration delivery. Qualify the supported vendor/firmware matrix,
System- and Manager-level APIs, media-type overlap, vendor restrictions,
publication URLs, and BMC-to-Ironic connectivity and TLS trust.

The preparation configuration ISO contains a real per-attempt credential.
The full run exercised authenticated callbacks, Secret-backed immutable bytes
and token/artifact cleanup. Keep the internal image service private, use TLS
on the qualified fetch/publication paths, keep credentials out of logs, and
coordinate retention with the producer. The external callback endpoint must
not expose the credential-bearing image paths. This is functional validation,
not a claim that transport/access control is qualified for every deployment.

The current configdrive hook requests USB-compatible media; supporting a
second optical-only device would need its own compatibility decision and
testing. Hardware without a usable concurrent device must receive a clear
failure for a configuration-required boot. Any per-server combined-ISO
fallback remains a producer-level design decision, not an implicit fallback
inside the Metal3 delivery path.

## Component boundaries and discussion points

Metal3 owns delivery, boot ordering, media observation, and media cleanup.
IBI-O owns preparation-attempt data, completion monitoring, timeouts, and
the transition to normal IBI installation. The reusable live ISO still needs
its configuration-reader and callback services, and networking must work
early enough for preparation. The IBI-O/ISO implementation is covered by the
end-to-end plan in PR 5357. The November 25 and later standalone tests covered
IBI-O/Metal3 preparation and installation; the December 2 test additionally
covered O-Cloud Manager allocation and provisioning through fulfillment.
The original marker-only test remains limited to media delivery.

The working implementation supports the proposed deployment-owned direction.
Before finalizing contributions or enabling the supported feature, agree the
following contracts with maintainers:

1. Confirm the documented URL-based configdrive path's supported contract for
   prebuilt images with an IBI-specific label and payload layout.
2. Is deployment ownership the right model for preparation media, and what
   controller-owned annotation contract should be accepted? The implemented
   deletion policy waits for producer-coordinated teardown; should upstream
   retain that policy or make DataImage deletion request cancellation?
3. Is the explicit required-configuration annotation the appropriate opt-in,
   and how should the requirement remain binding after resource or request
   changes? How will supported component capabilities be established before
   enabling the new path?
4. Is the versioned publish/hold/journal/acknowledge/unhold protocol the right
   recovery contract? Review its metadata schema, restricted node updates,
   agentless continuation, cancellation, original node UUID and power guards.
5. Are the redaction-safe URL fingerprints and existing API 1.93 observation
   the appropriate identity interface? Agree stable HTTP(S) publication and
   source-retention requirements, and behavior when the journal, Ironic
   database or publication files are lost.
6. Does the implemented identity-aware deployment teardown provide the required
   release contract for both images and publications? Is independent replacement
   while live boot remains active required, or can it remain outside this scope?
7. Should publication naming use the existing detected format or an explicit
   format signal, and how should any such signal reach the publisher?
8. Which upstream and OpenShift release targets and hardware combinations
   support enabling the new path, and what legacy behavior/adoption contract
   permits independent component updates when preparation is unused?

### Proposed review and delivery breakdown

1. Review A and B with BMO/Ironic maintainers, including the recommended
   ownership model, explicit opt-in and durable publication/recovery contract.
   Agree lifecycle acceptance cases before treating the forwarding prototype
   as the complete BMO contribution.
2. Present the concurrent-media preservation fix as a generic Ironic change
   with overlapping-media-type, occupied/unknown-slot, vendor-restriction,
   default-replacement and failure-before-power-on coverage.
3. Declare the existing format-detection runtime dependency in the maintained
   Ironic image packaging, with its purpose documented, or agree an equivalent
   implementation. This packaging issue exists independently of IBI.
4. Agree the publication filename/format contract and its cleanup behaviour.
   Existing detection and an explicit signal are implementation choices to
   evaluate; neither should silently change other configdrive input forms.
5. Review BMO's durable journal and Ironic's metadata, API and conductor
   changes together, including failed journal writes, interrupted unhold,
   held-deployment cancellation, database recovery, guarded power operations
   and verified release. Delivery/status and recovery may be separate review
   units, but enabling the supported feature requires the agreed complete
   contract, rather than the earlier forwarding-only implementation.
6. Qualify the remaining failure boundaries and mixed-version matrix, fresh
   non-IBI provisioning, additional hardware and request-driven recovery.
   Retain the legacy-workflow regressions already added. Coordinate compatible
   versions for preparation without making ordinary installs depend on
   simultaneous component updates.

Required regression coverage includes live ISO with and without configuration,
ordinary provisioning, lookup failures and deleting resources, initial deploy
and retry, occupied/unknown/unavailable slots, preservation of boot media,
unchanged ISO contents, filename compatibility, rejection of required
configuration on unsupported boot interfaces, failure before power-on,
status identity, ownership isolation from ordinary DataImage handling,
updates/deletion during attachment, teardown of both owned preparation images,
finalizer release, publication hold/acknowledgement, database recovery,
atomic republication, power guards, and disk-preserving IBI handoff. Verify
that normal boot-media replacement retains its existing behaviour while
configuration insertion preserves the boot ISO. Keep standalone Metal3/IBI-O
evidence separate from complete ProvisioningRequest tests and from local
tests that mock hardware. The implemented lifecycle and dated passes provide
the baseline; remaining recovery, regression and compatibility cases are
release gates for the supported workflow.

[bmo-configdrive]: https://github.com/openshift/baremetal-operator/blob/34bbeb376836bf01793d4e70d29065d619ebcaa1/pkg/provisioner/ironic/ironic.go#L1169
[bmo-power]: https://github.com/openshift/baremetal-operator/blob/34bbeb376836bf01793d4e70d29065d619ebcaa1/internal/controller/metal3.io/baremetalhost_controller.go#L1680
[bmo-dataimage-handling]: https://github.com/openshift/baremetal-operator/blob/34bbeb376836bf01793d4e70d29065d619ebcaa1/internal/controller/metal3.io/baremetalhost_controller.go#L1825
[bmo-dataimage-controller]: https://github.com/openshift/baremetal-operator/blob/34bbeb376836bf01793d4e70d29065d619ebcaa1/internal/controller/metal3.io/dataimage_controller.go#L97
[bmo-dataimage-status]: https://github.com/openshift/baremetal-operator/blob/34bbeb376836bf01793d4e70d29065d619ebcaa1/pkg/provisioner/ironic/ironic.go#L1977
[ironic-configdrive-doc]: https://docs.openstack.org/ironic/latest/admin/drivers/redfish.html#virtual-media-ramdisk
[ironic-configdrive-source]: https://github.com/openshift/openstack-ironic/blob/7828a10082034f48ca1d6d305a6766cddb160da4/ironic/conductor/configdrive_utils.py#L531
[ironic-ramdisk-deploy]: https://github.com/openshift/openstack-ironic/blob/7828a10082034f48ca1d6d305a6766cddb160da4/ironic/drivers/modules/ramdisk.py#L106
[ironic-configdrive-attach]: https://github.com/openshift/openstack-ironic/blob/7828a10082034f48ca1d6d305a6766cddb160da4/ironic/drivers/modules/redfish/boot.py#L1210
[ironic-image-preparation]: https://github.com/openshift/openstack-ironic/blob/7828a10082034f48ca1d6d305a6766cddb160da4/ironic/drivers/modules/image_utils.py#L257
