<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Proposal: Coordinate ProvisioningRequest Deletion with SiteConfig

Status: discussion proposal. No pause-acknowledgement implementation is included.

## Summary

Before releasing hardware for a deleted ProvisioningRequest (PR), O-Cloud
Manager should ask SiteConfig to pause the corresponding ClusterInstance and
wait for confirmation that SiteConfig has stopped applying its manifests.
SiteConfig already supports a pause annotation. The proposed SiteConfig change
is to acknowledge a particular pause request after any earlier reconciliation
has finished. O-Cloud Manager would use that acknowledgement to order cleanup.

This addresses a deletion race that is possible with existing provisioning,
including both IBI and non-IBI installations. It was identified while developing
automated IBI preparation, which adds another reason to coordinate cleanup:
IBI-O must finish cleaning up an ImageClusterInstall before its allocated
hardware and credentials are released.

The proposed acknowledgement can use annotations, without adding a SiteConfig
CRD field. Its exact representation and rollout policy require agreement
between the projects.

## Existing Deletion Workflow

O-Cloud Manager's `handleProvisioningRequestDeletion` currently:

1. Marks the PR as deleting and performs applicable seed-generation cleanup.
2. Requests deletion of the NodeAllocationRequest (NAR) and waits for it to
   disappear. Its AllocatedNodes perform hardware cleanup through finalizers.
3. Deletes the ClusterInstance and waits for SiteConfig to finalize it.
4. Deletes the remaining cluster namespace and finishes PR deletion.

### Rendering Before ClusterInstance Deletion

Completing initial provisioning does not remove the BMH template from the
ClusterInstance's node template references. PR deletion also does not remove
that template before releasing hardware. O-Cloud Manager's automatic upgrade
suppression covers `AgentClusterInstall` and `ImageClusterInstall`; it does not
include `BareMetalHost`.

SiteConfig normally skips rendering when it has already observed the current
ClusterInstance generation. However, while the NAR is being deleted, the
ClusterInstance still exists and an earlier render/apply, pending update or
retry can still be outstanding. There is no shared deletion barrier confirming
that those writes have stopped before hardware cleanup begins.

### Pruning During ClusterInstance Finalization

Finalization is a separate operation from rendering the current templates.
SiteConfig builds its deletion list from the ClusterInstance's recorded
`status.manifestsRendered` references and checks each live resource's ownership
label before deleting it. A BMH created or updated earlier can therefore remain
a finalization candidate even when its template is no longer being applied.
Removing or suppressing the template does not by itself remove that recorded
reference or relinquish ownership of the existing BMH.

During hardware deallocation, `finalizeBMHDeallocation` removes allocation
labels and the BMH's `siteconfig.open-cluster-management.io/owned-by` label.
Depending on the cleanup options, it also clears deployment fields and
restores the inventory network-data reference. Power handling depends on the
BMH state and the AllocatedNode's provisioning condition.

Removing SiteConfig's ownership label is intentional: SiteConfig checks that
label when pruning the ClusterInstance's rendered resources. The inventory
BMH must survive ClusterInstance deletion so that it can be allocated again.
The race is an outstanding apply restoring that label before the later
finalizer checks it. It does not require SiteConfig to continuously render an
unchanged, fulfilled ClusterInstance, or to render the BMH again during
finalization itself.

## The Race Condition

An example interleaving is:

| Step | O-Cloud Manager / hardware-manager | SiteConfig |
| --- | --- | --- |
| 1 | The user deletes the PR. | A reconciliation for its ClusterInstance is already running, or awaiting a retry. |
| 2 | NAR deletion starts hardware deallocation. | The ClusterInstance still exists and requests the original manifests. |
| 3 | Hardware-manager removes SiteConfig's ownership label and updates the BMH for release. | An outstanding apply restores the ownership label or other template-defined fields. |
| 4 | O-Cloud Manager sees the NAR disappear and deletes the ClusterInstance. | Finalization examines the BMH's current ownership label and may treat the inventory host as a resource to delete. |

SiteConfig uses server-side apply with forced field ownership. Hardware-manager
changing a field or removing a label does not prevent a later SiteConfig apply
from restoring the desired value from its template.

The window matters during an initial render, a partially failed apply, or an
outstanding update. A fulfilled ClusterInstance with no pending changes normally
skips rendering when its generation has already been observed; the race does
not occur on every deletion.

### How It Could Present

Possible consequences of the interleaving include:

- The inventory BMH becomes associated with a ClusterInstance that is being
  deleted, or enters deletion when it should have remained in inventory.
- BMH fields changed during deallocation are restored to their provisioning
  values, interfering with cleanup or later reuse.
- Resource reconciliation and cleanup compete, leaving a PR or a dependent
  resource waiting for a state that is being changed by another controller.

These are consequences identified from the code paths, not a claim that each
has been reproduced. The underlying interleaving still needs a controlled
regression test. A slow or stalled PR deletion alone does not establish that
this race occurred; the day0 case below is an important alternative explanation.
Existing Metal3 Secret-finalizer cleanup problems also require their own
diagnosis and are not assumed to be fixed by this proposal.

## Reuse SiteConfig's Existing Pause

SiteConfig treats the presence of this ClusterInstance annotation as a pause:

```yaml
metadata:
  annotations:
    clusterinstance.siteconfig.open-cluster-management.io/paused: "<pause-owner-and-token>"
```

At the start of a reconciliation, SiteConfig checks the annotation and returns
without normal processing when it is present. This also holds its
ClusterInstance finalizer. O-Cloud Manager can therefore retain the
ClusterInstance while other controllers finish cleanup, then allow SiteConfig
to finalize it after hardware release.

The pause should be owned by the particular PR deletion operation. O-Cloud
Manager must preserve an existing pause set by another actor, and remove only
its own pause when the cleanup ordering permits it.

### Why the Annotation Alone Is Insufficient

Writing the annotation does not interrupt a SiteConfig reconciliation that
already read the ClusterInstance. That reconciliation can still apply objects
before returning. O-Cloud Manager needs evidence that SiteConfig has processed
the pause after that earlier work has ended.

The existing API does not provide this evidence:

- An external pause does not populate `status.paused`. SiteConfig's own
  `ApplyPause` helper can populate that status with an error reason, but the
  status does not acknowledge a uniquely identified external request.
- `status.observedGeneration` records successful processing of a spec
  generation. A failed render or apply may never advance it.
- Waiting for a fixed time or reading back our own annotation does not prove
  that another controller has stopped writing.

Changing `suppressedManifests` also cannot stop a render already in progress,
and SiteConfig can reject such spec changes while provisioning is active.
Deleting the ClusterInstance first would allow its finalizer to prune the BMH
before hardware-manager removes SiteConfig ownership. The existing pause is
the appropriate control to reuse, provided its completion can be observed.

The current IBI preparation development code uses a narrower safeguard: wait
for SiteConfig to observe the current generation, then acquire the pause with
an optimistic metadata patch. This covers completed renders, but keeps cleanup
waiting indefinitely if the initial generation never completes. That safeguard
is currently limited to IBI preparation; this proposal moves the coordination
into the shared PR deletion workflow.

An isolated test on stock SiteConfig confirmed the acknowledgement deficiency.
A deliberately failing, ConfigMap-only template left a ClusterInstance at
generation 1 with observed generation 0. SiteConfig logged that it processed
an externally applied pause, but published no pause acknowledgement. The test
did not involve physical hardware or reproduce a concurrent BMH apply.

## Proposed Pause-Acknowledgement Contract

Use the existing pause annotation and a new, SiteConfig-owned acknowledgement
annotation. The following names and encoding are illustrative:

```yaml
metadata:
  uid: "<clusterinstance-uid>"
  generation: 3
  annotations:
    clusterinstance.siteconfig.open-cluster-management.io/paused: "o-cloud-manager:pr-deletion:<pr-uid>:<unique-nonce>"
    clusterinstance.siteconfig.open-cluster-management.io/pause-observed: '{"token":"o-cloud-manager:pr-deletion:<pr-uid>:<unique-nonce>","uid":"<clusterinstance-uid>","generation":3}'
```

The contract must provide these guarantees:

1. SiteConfig acknowledges the pause from its serialized reconciliation path,
   after earlier render/apply work for that ClusterInstance has returned.
   Setting the pause from a helper inside an active render is not sufficient.
2. Before acknowledging, SiteConfig verifies the current ClusterInstance UID,
   generation and pause value. The acknowledgement write uses optimistic
   concurrency; a failed or conflicting write is not an acknowledgement.
3. O-Cloud Manager accepts only an acknowledgement matching the exact pinned
   ClusterInstance UID, current generation and active pause token. It persists
   the cleanup identity and token before making progress, so a restart resumes
   the same operation. A later acquisition uses a fresh nonce.
4. SiteConfig observes pause-value changes as well as addition and removal.
   The current predicate checks only presence, which would miss a new token
   replacing an existing value.
5. SiteConfig invalidates an obsolete acknowledgement and clears it before
   resuming normal processing after unpause. Existing empty-valued/manual
   pauses retain their current behavior; consumers requiring the handshake
   supply a unique token.
6. Acknowledgement does not depend on successful template validation, rendering,
   apply, or `observedGeneration` advancement. It must work when the initial
   render failed and when a reconciliation retries after an error.

This acknowledges SiteConfig's work for one ClusterInstance. It does not stop
BMO, Ironic, IBI-O, or other controllers acting on resources already created.
Their cleanup completion remains a separate requirement. The guarantee also
relies on SiteConfig's normal controller serialization and leader election;
it is not a lock against arbitrary external resource writers.

## Proposed PR Deletion Sequence

1. Enter the PR finalizer and stop normal provisioning work. Identify the exact
   owned ClusterInstance and persist its UID and the deletion pause token. If
   no ClusterInstance has ever been created, proceed with hardware cleanup
   without waiting for a SiteConfig acknowledgement.
2. Acquire the existing pause annotation using a resourceVersion-checked
   metadata patch. Do not replace another actor's pause or mutate the
   ClusterInstance spec to request this pause.
3. Wait for the matching SiteConfig acknowledgement. Until it arrives, retain
   the NAR, AllocatedNodes, hardware and credentials needed for cleanup.
4. Perform cleanup that requires the allocation to remain intact. For automated
   IBI preparation, delete the pinned ImageClusterInstall and wait for IBI-O's
   finalizer to complete. SiteConfig must remain paused so it cannot recreate
   the installer. Preserve other existing cleanup requirements and their
   ordering, including seed-generation cleanup where applicable.
5. Delete the NAR and wait for hardware-manager to complete AllocatedNode
   cleanup. Keep the ClusterInstance paused throughout this step. For multiple
   nodes, wait for all allocations to finish cleanup.
6. Start deletion of the pinned ClusterInstance with identity preconditions.
   After confirming its deletion timestamp, remove only our pause with an
   optimistic patch. SiteConfig then runs its finalizer instead of rendering
   the provisioning manifests again.
7. Wait for SiteConfig finalization, finish namespace cleanup, then remove the
   PR finalizer.

Recheck identity and pause ownership at destructive transitions. A foreign
pause, replacement object, lost acknowledgement or API error must produce an
actionable waiting/error message and retain the resources required for safe
cleanup. A timeout may report a problem; it must not release hardware merely
because the wait expired. Other actors must respect the deletion-owned pause
until its owner releases it.

## Deleting During Day0 Hardware Preparation

A BMH in `preparing` can explain a delayed PR deletion independently of the
SiteConfig race. During normal initial provisioning, O-Cloud Manager waits
for hardware provisioning before applying the ClusterInstance. If the user
deletes the PR during that initial BIOS/firmware work, there may be no
ClusterInstance and therefore no SiteConfig writer to pause.

The current hardware-manager deletion path is:

1. PR deletion waits for NAR deletion; the NAR waits for its child
   AllocatedNodes to disappear.
2. The AllocatedNode finalizer starts BMH deallocation, removing allocation
   metadata and applicable deployment fields. It does not wait for a BIOS or
   firmware completion condition before making those initial changes.
3. On subsequent reconciliations, if cleanup is enabled and the AllocatedNode's
   `Provisioned` condition is `False` with reason `InProgress`, the finalizer
   waits until the BMH provisioning state is `available`.
4. Only after that wait does it perform the final `online=false` update when
   needed and finish AllocatedNode finalization.

Thus it is reasonable for deletion to wait while BMO/Ironic finish preparation
and the BMH returns to `available`. This is a BMH-state check, not a direct
check that every requested firmware version or BIOS setting was applied
successfully. The wait is conditional on the AllocatedNode condition; it must
not be inferred from the BMH state alone or generalized to failed/absent
AllocatedNode conditions and `skip-cleanup` requests.

There is no separate elapsed-time escape in this finalizer wait. A BMH that
remains in `preparing`, including one with an underlying preparation error,
can keep the AllocatedNode, NAR and PR deleting indefinitely. A SiteConfig
pause cannot complete or cancel that hardware operation. This proposal does
not introduce forced cancellation of firmware flashes or automatic finalizer
removal; any change to hardware-operation cancellation needs separate analysis.

The existing hardware-manager log message for this wait is
`BMH not yet Available — waiting before powering off`. The PR can consequently
remain in `deleting` while NAR and AllocatedNode finalizers are still present.

For a report of deletion stuck during `preparing`, collect the PR/NAR/
AllocatedNode deletion timestamps and finalizers, the AllocatedNode provisioning
condition, BMH state/errors and operation history, HostFirmwareSettings and
HostFirmwareComponents status, and BMO/Ironic progress. Establish whether a
ClusterInstance exists and has an outstanding generation before attributing
the problem to SiteConfig. Protect credentials when collecting logs/resources.

## Changes in O-Cloud Manager

| Area | Proposed changes |
| --- | --- |
| `internal/controllers/provisioningrequest_controller.go` | Put pause acquisition and acknowledgement waiting in shared PR finalization, ahead of allocation release. Resume SiteConfig only after CI deletion starts. |
| Shared deletion helpers | Persist the PR/CI identity and token, use guarded metadata writes and UID-checked deletes, and recover the same cleanup operation after restart. Metadata can hold this state without a CRD change; the final storage choice needs review. |
| `internal/controllers/provisioningrequest_setup.go` | Requeue PRs on relevant CI pause/acknowledgement changes. The current CI update predicate considers condition changes only. Retain bounded retry/requeue behavior for missed events. |
| IBI preparation integration | Reuse the shared coordination instead of maintaining a separate pause protocol. Retain the additional installer-finalizer-before-allocation-release ordering. |
| Hardware-manager deletion and PR progress | Preserve safe hardware cleanup and `skip-cleanup` behavior. Distinguish waiting for SiteConfig, installer cleanup and BMH availability in user-visible deletion progress. |
| Controller tests and workflow tests | Cover the race, identity/ownership guards, restart recovery, initial-render failures and deletion during day0 preparation. |

No additional BMO/Ironic API is needed for the pause protocol. Check generated
RBAC before changing permissions: cached CI watches need list/watch, and direct
reads used at cleanup transitions need get. Grant only operations actually
introduced by the implementation. An annotation-only protocol does not itself
require changing either project's CRD schema.

## Changes in SiteConfig

| Area | Proposed changes |
| --- | --- |
| `api/v1alpha1/clusterinstance_info.go` | Define/document the acknowledgement annotation and protocol semantics. |
| `internal/controller/clusterinstance_controller.go` | Acknowledge a current pause before returning from the paused reconciliation path, including after failed initial renders. Observe pause-token changes in the event predicate. Clear stale acknowledgements before normal work resumes. |
| `internal/controller/clusterinstance/pause.go` | Keep manual/error pause behavior and reasons intact. Ensure pause helpers do not claim that in-flight work has finished merely because they wrote an annotation. |
| Controller and API-server tests | Verify serialized acknowledgement, optimistic-write conflicts, token replacement, unpause, restarts and unchanged observed-generation semantics. |
| User/developer documentation | Explain request versus acknowledgement, ownership, recovery and the effect of pausing on finalization. |

SiteConfig should expose a generic contract; it does not need knowledge of
ProvisioningRequests, hardware allocation or IBI. O-Cloud Manager owns the
decision about when its requested pause can be released.

## Compatibility and Recovery

Deploy and qualify SiteConfig acknowledgement support before enabling the
stronger deletion protocol in O-Cloud Manager. A missing acknowledgement can
mean an older SiteConfig, a delayed reconciliation, or an API/controller
failure. A timeout cannot safely distinguish these cases.

Rollout must therefore define explicit enablement/capability information or a
minimum supported SiteConfig version before making the protocol mandatory.
O-Cloud Manager must continue to start and handle unrelated provisioning on
hubs without the new capability. Existing deployments must not unexpectedly
have every deletion blocked by an unadvertised new dependency. If a legacy
deletion mode is retained, its existing race remains a documented limitation;
silently falling back to it after an acknowledgement timeout is not safe.

Persisted identity and tokens must survive controller restarts. Restored or
copied acknowledgement metadata must not authorize cleanup of a replacement
ClusterInstance. When a human or another controller replaces our pause, stop
automatic progression and report the ownership conflict.

A ClusterInstance already being deleted before we acquire the pause needs
explicit recovery handling: an acknowledgement cannot undo manifests already
pruned. Test foreground PR deletion, independent CI deletion and namespace
termination before claiming the stronger ordering covers those paths.

## Validation Plan

| Scenario | Required result |
| --- | --- |
| An apply is blocked while the pause is requested | No acknowledgement and no hardware release until that apply returns. Later reconciliation acknowledges the exact pause. |
| A deliberately late BMH apply overlaps deletion | With the protocol enabled, it completes before deallocation begins; SiteConfig does not restore ownership or fields afterwards. Inventory BMH survives CI finalization. |
| Initial render or partial apply fails | Pause is acknowledged without advancing `observedGeneration`; applicable cleanup can finish safely. |
| Another pause token, generation or CI UID appears | Stale acknowledgement is rejected; no replacement resource is modified or deleted. |
| A metadata patch conflicts or acknowledgement write fails | No successful handshake is inferred; cleanup retries with current identity/state. |
| Either controller restarts around each cleanup boundary | The existing token and cleanup operation resume without premature allocation release or normal-render restart. |
| IBI preparation is cancelled while the installer is active | IBI-O finishes media/power/credential cleanup before allocation release; SiteConfig does not recreate the installer. |
| Non-IBI and ordinary IBI installations are deleted | Shared coordination works without requiring preparation-specific resources or configuration. |
| Day0 BIOS/firmware work completes after deletion starts, with no CI | Hardware cleanup progresses when the required BMH state is reached; no pause acknowledgement is required. |
| Day0 preparation stalls or fails | Report the actual BMH/AllocatedNode wait or error. Exercise `InProgress`, failed and absent provisioning conditions; do not describe all cases as a SiteConfig wait. |
| Existing manual pauses, `skip-cleanup`, and multi-node requests | Preserve ownership and cleanup semantics; release no allocation early. |
| Older SiteConfig, mixed component versions, and restored metadata | Follow the documented compatibility policy; never accept fabricated/stale acknowledgement or infer support from elapsed time. |
| CI/namespace deletion begins independently or through foreground GC | Qualify recovery and inventory preservation explicitly; do not assume an acknowledgement reverses prior pruning. |

Use deterministic unit/API-server tests to control in-flight writes and
conflicts. Qualify actual controller interaction, garbage collection, hardware
cleanup and inventory reuse in the lab. Record which cases were reproduced;
the ConfigMap-only pause test described above covers the acknowledgement
deficiency, not this full matrix.

## Decisions for Discussion

1. Agree on the generic acknowledgement representation: annotations as proposed,
   or a typed status/condition contract with the corresponding API changes.
2. Agree on capability/enablement and version policy for older SiteConfig
   deployments, including adoption of PRs already being provisioned.
3. Agree on durable deletion identity/token storage and recovery when a CI is
   already deleting or a different actor holds the pause.
4. Qualify the day0 wait separately. Decide whether its progress reporting,
   failure handling or cancellation behavior needs a separate work item.

## Source References

The analysis reviewed O-Cloud Manager at `ea7ff563b` and SiteConfig at
`82db16515`. The IBI-specific safeguard described above is development work
and is not part of that O-Cloud Manager baseline.

- [PR deletion ordering and reconciliation](../../internal/controllers/provisioningrequest_controller.go)
- [Automatic upgrade suppression list](../../internal/controllers/utils/constants.go)
- [AllocatedNode finalization and the wait for BMH availability](../../internal/hardwaremanager/controller/allocatednode_controller.go)
- [BMH deallocation and SiteConfig ownership-label removal](../../internal/hardwaremanager/controller/baremetalhost_manager.go)
- [NAR release and the provisioning-in-progress predicate](../../internal/hardwaremanager/controller/helpers.go)
- [Automated IBI preparation proposal](ibi-server-pre-provisioning.md)
- [SiteConfig reconciliation, pause handling and event predicates](https://github.com/stolostron/siteconfig/blob/82db165151357c1642a091f78fcc25df52deb857/internal/controller/clusterinstance_controller.go)
- [SiteConfig pause helpers](https://github.com/stolostron/siteconfig/blob/82db165151357c1642a091f78fcc25df52deb857/internal/controller/clusterinstance/pause.go)
- [SiteConfig rendered-resource deletion and ownership checks](https://github.com/stolostron/siteconfig/blob/82db165151357c1642a091f78fcc25df52deb857/internal/controller/deletion/deletion.go)
