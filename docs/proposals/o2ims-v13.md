# O2IMS Interface v13 Alignment

```yaml
title: o2ims-v13
version: "3.18"
authors:
  - @rauherna
reviewers:
  - TBD
approvers:
  - TBD
creation-date: 2026-09-21
last-updated: 2026-12-30
change-history: "#appendix-b-document-version-history"
```

**Epic**: [CNF-26925](https://redhat.atlassian.net/browse/CNF-26925)
**Spec**: O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v13.00

---

## Table of Contents

- [1. Executive Summary](#1-executive-summary)
- [2. Previous v11 Implementation Reference](#2-previous-v11-implementation-reference)
- [3. Inventory Interface Analysis](#3-inventory-interface-analysis-o2ims_infrastructureinventory)
  - [3.1 API Version History](#31-api-version-history)
  - [3.2 Gap Assessment](#32-gap-assessment)
- [4. Provisioning Interface Analysis](#4-provisioning-interface-analysis-o2ims_infrastructureprovisioning)
  - [4.1 API Version History](#41-api-version-history)
  - [4.2 Gap Assessment](#42-gap-assessment)
- [5. Monitoring/Alarms Interface Analysis](#5-monitoringalarms-interface-analysis-o2ims_infrastructuremonitoring)
  - [5.1 API Version History](#51-api-version-history)
  - [5.2 Gap Assessment](#52-gap-assessment)
    - [5.2.1 probableCauseId Population (M-14)](#521-probablecauseid-population-m-14)
      - [5.2.1.1 Implementation changes for one ConfigMap](#5211-implementation-changes-for-one-configmap)
      - [5.2.1.2 ConfigMap loading and validation](#5212-configmap-loading-and-validation)
      - [5.2.1.3 ConfigMap watches and reconciliation](#5213-configmap-watches-and-reconciliation)
        - [5.2.1.3.1 Cluster service](#52131-cluster-service)
        - [5.2.1.3.2 Inventory service](#52132-inventory-service)
        - [5.2.1.3.3 Applying a ConfigMap revision](#52133-applying-a-configmap-revision)
        - [5.2.1.3.4 Retries and invalid configuration](#52134-retries-and-invalid-configuration)
      - [5.2.1.4 ConfigMap change propagation](#5214-configmap-change-propagation)
      - [5.2.1.5 Dictionary REST contract](#5215-dictionary-rest-contract)
      - [5.2.1.6 Event identity, storage, and coverage](#5216-event-identity-storage-and-coverage)
    - [5.2.2 Purge Alarms + Task Operations (M-11, M-12, M-13)](#522-purge-alarms--task-operations-m-11-m-12-m-13)
      - [5.2.2.1 Purge request forms](#5221-purge-request-forms)
      - [5.2.2.2 Firing alarms when IDs and a time window are combined](#5222-firing-alarms-when-ids-and-a-time-window-are-combined)
      - [5.2.2.3 Async task model](#5223-async-task-model)
      - [5.2.2.4 DB Schema additions: purge + task operations (M-11, M-12, M-13)](#5224-db-schema-additions-purge--task-operations-m-11-m-12-m-13)
- [6. Phased Implementation](#6-phased-implementation)
- [7. Verification Plan](#7-verification-plan)
- [Appendix A: Spec Reference Mapping](#appendix-a-spec-reference-mapping)
- [Appendix B: Document Version History](#appendix-b-document-version-history)
- [Appendix C: PR 4 OpenAPI Draft (Purge + Task Operations)](#appendix-c-pr-4-openapi-draft-purge--task-operations)
- [Appendix D: Alarm probable-cause mapping review](#appendix-d-alarm-probable-cause-mapping-review)

---

## 1. Executive Summary

This document analyzes the changes required to align the O-Cloud Manager's O2 APIs
with v13 of the O-RAN O2IMS Interface specification. Three interfaces are in scope:
Inventory, Provisioning, and Monitoring (alarms).

**Key finding**: Inventory and Provisioning are already ~95–100% aligned with v13
thanks to the v11 PRs (#2187, #2322, #2369), which implemented draft CRs later
ratified in v13. **Monitoring/Alarms was the main work area** — its non-breaking
additions and the v1 → v2 breaking cutover have since merged
([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179)), reaching API
v2.2.0. The remaining monitoring work is Purge Alarms + Task Operations
(M-11–M-13) and `probableCauseId` population (M-14); see [§5.2](#52-gap-assessment).

| Interface | Current API | v13 API |
|-----------|-------------|---------|
| Inventory | 2.0.0 | 2.0.0 |
| Provisioning | 1.2.0 | 1.2.0 |
| Monitoring | 2.2.0 | 2.2.0 |

---

## 2. Previous v11 Implementation Reference

Our last spec alignment was to v11, implemented across three PRs:

| PR | Description |
|----|-------------|
| [#2187](https://github.com/openshift-kni/oran-o2ims/pull/2187) | Inventory phase 1 (non-breaking): new Location, OCloudSite, ResourcePool CRDs and controllers |
| [#2322](https://github.com/openshift-kni/oran-o2ims/pull/2322) | Inventory phase 2 (breaking): full service layer — DB, REST endpoints, collectors, HW plugin, new BMH labels |
| [#2369](https://github.com/openshift-kni/oran-o2ims/pull/2369) | Provisioning (non-breaking): status fields, response code changes, field renames |

---

## 3. Inventory Interface Analysis (O2ims_InfrastructureInventory)

### 3.1 API Version History

| API Version | Changes |
|-------------|---------|
| 1.0.0 | Initial — O-Cloud, ResourceType, ResourcePool, Resource, DeploymentManager, Subscriptions |
| 1.1.0 | Modified: InventorySubscriptionDescription; New: Performance/Alarm Dictionaries |
| 1.2.0 | Modified: ResourceTypeInfo (resourceKind, resourceClass) |
| **2.0.0** | **New: Location, O-Cloud Site endpoints. Modified: ResourcePoolInfo, CloudInfo** |

### 3.2 Gap Assessment

Functionally aligned. The v11 PRs implemented all v2.0.0 features ahead of
v13 ratification (Location, OCloudSite, ResourcePool endpoints, globalCloudId,
oCloudSiteId, notification support).

| # | v13 Requirement | Current | Action |
|---|-----------------|---------|--------|
| I-1 | OpenAPI spec references v13 | References v11 | Update `info` block |
| I-2 | Deprecated fields on ResourcePoolInfo | Absent | See below |
| I-3 | `probableCauses` list in AlarmDictionary (mandatory, §3.2.6.2.8) | Absent | Generated from the alert-name mapping table. See [probableCauseId Population](#521-probablecauseid-population-m-14) (M-14) |

**I-2: Deprecated fields — leave absent (decided).**

The v11 and v13 specs both mark `oCloudId` and `globalLocationId` on
ResourcePoolInfo as mandatory but deprecated. Our implementation never
introduced these fields — we went directly to `oCloudSiteId` as the
replacement. The team agreed to leave them absent and document the deviation.
No consumer expects them.

---

## 4. Provisioning Interface Analysis (O2ims_InfrastructureProvisioning)

### 4.1 API Version History

| API Version | Changes |
|-------------|---------|
| 1.0.0 | Initial: ProvisioningRequest List + Description |
| 1.1.0 | Modified: ProvisioningRequestInfo |
| **1.2.0** | **Modified: ProvisionedResourceSet, ProvisioningStatus. New: ResourceProvisioningStatus** |

### 4.2 Gap Assessment

Functionally aligned. PR #2369 implemented all v1.2.0 changes
(ProvisionedResourceSet, ProvisioningStatus, ResourceProvisioningStatus type
and ResourceProvisioningPhase enum). Only documentation-level update remains.

| # | v13 Requirement | Current | Action |
|---|-----------------|---------|--------|
| P-1 | OpenAPI spec references v13 | References v11 | Update `info` block |

**Total provisioning changes: 1 item, documentation-level only.**

---

## 5. Monitoring/Alarms Interface Analysis (O2ims_InfrastructureMonitoring)

### 5.1 API Version History

| API Version | Changes |
|-------------|---------|
| 1.0.0 | Initial: Alarm Query, Subscription, Notification |
| 1.1.0 | New: Acknowledge, Clear, Service Config. Updated: Subscription |
| 1.2.0 | New: Purge Alarms Task, Task Operations. Updated: Notification, AlarmSubscription, AlarmEventRecord |
| 2.0.0 | Updated: Alarm Change Notification |
| 2.1.0 | Incremental updates |
| **2.2.0** | **New: Alarm Subscription Update (PATCH). Updated: AlarmSubscriptionInfo** |

Our implementation now references v13 and is at API v2.2.0: the non-breaking
additions (M-1, M-2, M-4, M-6–M-10) and the v1 → v2 breaking cutover (M-7)
merged in [#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179). M-3
(PATCH) landed without ETag support, and M-5 emits a root-relative `objectRef`
(documented interoperability limitation). The still-open items are M-11–M-14.

### 5.2 Gap Assessment

> **Note — Out of scope for this proposal:**
>
> - **Alarm dictionary taxonomy (Section 4)**: The standardized alarm *definition*
>   IDs (e.g., `CLUSTER_WARNING`) are alarm-producer taxonomy concerns, not API
>   contract changes, and remain out of scope. Note: `probableCauseId` population
>   is **no longer deferred** — it is addressed by [M-14](#521-probablecauseid-population-m-14)
>   via a maintained alert-name mapping table, which also closes the mandatory
>   dictionary `probableCauses` gap.
> - **Performance dictionaries**: Our implementation derives everything from
>   Prometheus — alarms from PrometheusRules/AlertManager, and metrics go
>   directly through the Prometheus/Thanos stack without passing through the
>   O-Cloud Manager. The O-RAN spec envisions the O-Cloud exposing a performance
>   monitoring interface, but we don't implement
>   `O2ims_InfrastructurePerformanceMonitoring` at all. The performance dictionary
>   endpoints in the inventory API are just the catalog of "what can be measured,"
>   independent of the actual measurement delivery.

> **Status (post-[#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179)):**
> M-1, M-2, M-4, M-6–M-10 are implemented and merged; the alarms spec is now at
> v2.2.0 under the `/v2/` path. M-3 (PATCH) is implemented **without ETag
> support**, and M-5 emits a **root-relative `objectRef`** (a documented
> interoperability limitation). Only M-11–M-14 remain open. The design subsections
> referenced below are retained for historical context on the merged work.

| # | Requirement | Since | Status | Notes | Breaking? |
|---|-------------|-------|--------|-------|-----------|
| M-1 | `objectClass` on AlarmEventRecord | 2.0.0 | ✅ Done (#5179) | See [AlarmEventRecord](#alarmeventrecord), [DB: alarm_event_record](#db-schema-alarm_event_record-m-1-m-9) | Yes (when mandatory) |
| M-2 | `eventFilter` on AlarmSubscriptionInfo | 2.2.0 (v13) | ✅ Done (#5179) | See [AlarmSubscriptionInfo](#alarmsubscriptioninfo), [DB: alarm_subscription_info](#db-schema-alarm_subscription_info-m-2-m-10) | No |
| M-3 | PATCH `/alarmSubscriptions/{id}` | 2.2.0 (v13) | ✅ Done (#5179), **no ETag** | Conditional updates (ETag / If-Match / 412) not supported. See [AlarmSubscriptionUpdate](#alarmsubscriptionupdate-new-type) | No |
| M-4 | `objectClass` on Alarm Change Notification | 2.0.0 | ✅ Done (#5179) | See [Alarm Change Notification](#alarm-change-notification) | No |
| M-5 | `objectRef` on Alarm Change Notification | 2.0.0 | ✅ Done (#5179), **root-relative** | Emitted as a root-relative path; absolute URL requires a public base URL — documented interoperability limitation. See [Alarm Change Notification](#alarm-change-notification) | No |
| M-6 | `consumerSubscriptionId` in notification | 2.0.0 | ✅ Done (#5179) | See [Alarm Change Notification](#alarm-change-notification) | No |
| M-7 | API URL path v1 → v2 | 2.0.0 | ✅ Done (#5179) | Now `/v2/`. See [Version Management](#version-management-m-7) | **Yes** |
| M-8 | OpenAPI spec references v13 | v13 | ✅ Done (#5179) | `info` block at v2.2.0 | No |
| M-9 | JSON field naming (5 fields) | 2.0.0 | ✅ Done (#5179) | See [AlarmEventRecord](#alarmeventrecord), [Alarm Change Notification](#alarm-change-notification), [DB: alarm_event_record](#db-schema-alarm_event_record-m-1-m-9) | Yes (v2 wire format) |
| M-10 | `consumerSubscriptionId` UUID→String | Inherited | ✅ Done (#5179) | See [AlarmSubscriptionInfo](#alarmsubscriptioninfo), [DB: alarm_subscription_info](#db-schema-alarm_subscription_info-m-2-m-10) | No |
| M-11 | `POST /alarms/purge` (Purge Alarms Task) | 1.2.0 | ⬜ Open | New async endpoint. See [Purge Alarms + Task Operations](#522-purge-alarms--task-operations-m-11-m-12-m-13) | No (additive) |
| M-12 | `GET /taskOperations`, `GET /taskOperations/{id}` | 1.2.0 | ⬜ Open | New endpoints backing async purge. See [Purge Alarms + Task Operations](#522-purge-alarms--task-operations-m-11-m-12-m-13) | No (additive) |
| M-13 | Purge suppression (no resurrection of acked-active alarms) | impl | ⬜ Open | New DB state + sync-path guard. See [Purge Alarms + Task Operations](#522-purge-alarms--task-operations-m-11-m-12-m-13) | No |
| M-14 | `probableCauseId` populated on AlarmEventRecord | 1.0.0 | ⬜ Open (unpopulated) | One authoritative ConfigMap (cause registry and alert-name mapping) → code `"0"` fallback; also builds dictionary `probableCauses`. See [probableCauseId Population](#521-probablecauseid-population-m-14) | No (additive) |

#### Missing Endpoints

| Resource | URI | Method | Since | Action |
|----------|-----|--------|-------|--------|
| Purge Alarms Task | `/alarms/purge` | POST | 1.2.0 | New async endpoint: `202` + `Location`, `409` on conflict. All other methods `405`. |
| Task Operation List | `/taskOperations` | GET | 1.2.0 | New endpoint: `200` `TaskOperationInfo[]`. All other methods `405`. |
| Task Operation Occurrence | `/taskOperations/{operationOccurrenceId}` | GET | 1.2.0 | New endpoint: `200` `TaskOperationInfo`. All other methods `405`. |

#### AlarmEventRecord

> **Spec reference (Table 3.3.6.2.2-1):** `objectClass` is type String,
> mandatory, cardinality 1. Described as: "The fully qualified name of the
> class of the object being referenced by the objectId attribute." The value
> is **free-form** — no controlled vocabulary or enumeration. Examples from
> the spec: `oran.o2ims.cluster.ClusterResource`,
> `oran.o2ims.cluster.NodeCluster`.

| Field | Change | Since |
|-------|--------|-------|
| `objectClass` | Add new mandatory field. Free-form string derived from resource type via infrastructure clients. | 2.0.0 |
| `objectTypeId` | Rename JSON key from `resourceTypeID` to `objectTypeId` | 2.0.0 |
| `objectId` | Rename JSON key from `resourceID` to `objectId` | 2.0.0 |
| `alarmDefinitionId` | Fix casing: `alarmDefinitionID` → `alarmDefinitionId` | 2.0.0 |
| `probableCauseId` | Fix casing: `probableCauseID` → `probableCauseId` | 2.0.0 |
| `alarmAcknowledgeTime` | Fix name: `alarmAcknowledgedTime` → `alarmAcknowledgeTime` | 2.0.0 |

#### AlarmSubscriptionInfo

> **`filter` is removed in v2, not deprecated:**
>
> The spec marks `filter` as deprecated (NOTE on Table 3.3.6.2.3-1) and
> introduces `eventFilter` as a typed enum replacement. Our current `filter`
> implementation already uses a string enum `[NEW, CHANGE, CLEAR, ACKNOWLEDGE]`
> — we accidentally implemented `eventFilter` semantics under the `filter`
> name, and never implemented the ETSI attribute-based filtering that `filter`
> was originally intended for. Since there is nothing to preserve and the
> v1 → v2 bump is already breaking, `filter` is removed entirely in v2.
> In v1 (PR 2), `eventFilter` is added alongside `filter` to keep the
> change non-breaking; in v2 (PR 3), `filter` is removed.

| Field | Change | Since |
|-------|--------|-------|
| `eventFilter` | Add new typed enum field (NEW, CHANGE, CLEAR, ACKNOWLEDGE). In v1 (PR 2): added alongside `filter`. In v2 (PR 3): `filter` removed entirely. | 2.2.0 (v13) |
| `consumerSubscriptionId` | Change type from UUID to String (spec allows arbitrary strings) | Inherited |

#### AlarmSubscriptionUpdate (new type)

> **Spec reference (Section 3.3.4.5.3.4, Table 3.3.4.5.3.4-2):** The PATCH
> method uses `Content-Type: application/merge-patch+json` (IETF RFC 7396).
> Fields not included in the request remain unmodified.
>
> | Response Code | Body | Description |
> |---------------|------|-------------|
> | 200 OK | AlarmSubscriptionInfo | Request accepted and completed. Response contains the updated subscription. |
> | 412 Precondition Failed | ProblemDetails | ETag mismatch — resource was modified by another entity. |
> | 4xx/5xx | ProblemDetails | Common error codes per ETSI GS NFV-SOL 013 clause 6.4. |

| Field | Type | Card. | Since |
|-------|------|-------|-------|
| `consumerSubscriptionId` | String | 0..1 | 2.2.0 (v13) |
| `eventFilter` | EventFilter | 0..1 | 2.2.0 (v13) |
| `callback` | Uri | 0..1 | 2.2.0 (v13) |

> **Current implementation:** Subscription PATCH supports JSON Merge Patch and
> returns `200` on success. The spec lists `412 Precondition Failed` for an ETag
> mismatch, but this endpoint does not support ETag/`If-Match` or declare a
> `412` response in OpenAPI. Conditional updates remain an interoperability
> limitation, not a missing endpoint.

#### Alarm Change Notification

> **Spec reference (Table 3.3.5.1.2-1):** Complete v13 notification type
> sent via POST to the subscriber's callback URL:
>
> | Attribute | Type | P | Card. | Description |
> |-----------|------|---|-------|-------------|
> | `globalCloudId` | Identifier | M | 1 | Global cloud ID assigned by SMO |
> | `consumerSubscriptionId` | String | M | 0..1 | Consumer-provided subscription ID |
> | `notificationEventType` | Integer | M | 1 | 0=NEW, 1=CHANGE, 2=CLEAR, 3=ACKNOWLEDGE |
> | `objectRef` | String | M | 0..1 | URL to the AlarmEventRecord |
> | `alarmEventRecordId` | Identifier | M | 1 | Alarm record ID |
> | `objectTypeId` | Identifier | M | 1 | Type of object causing alarm |
> | `objectId` | Identifier | M | 1 | Instance of object causing alarm |
> | `objectClass` | String | M | 1 | Fully qualified class name (e.g., `oran.o2ims.cluster.ClusterResource`) |
> | `alarmDefinitionId` | Identifier | M | 1 | Alarm definition reference |
> | `probableCauseId` | Identifier | M | 1 | Probable cause reference |
> | `alarmRaisedTime` | DateTime | M | 1 | When raised |
> | `alarmChangedTime` | DateTime | M | 0..1 | When changed |
> | `alarmClearedTime` | DateTime | M | 0..1 | When cleared |
> | `alarmAcknowledgeTime` | DateTime | M | 0..1 | When acknowledged |
> | `alarmAcknowledged` | Boolean | M | 1 | Whether acknowledged |
> | `perceivedSeverity` | Integer | M | 1 | 0=CRITICAL, 1=MAJOR, 2=MINOR, 3=WARNING, 4=INDETERMINATE, 5=CLEARED |
> | `extensions` | KeyValue | M | 0..N | Vendor/operator extension properties |

> **Implementation note:** Several fields are marked `P=M` (mandatory) with
> cardinality `0..1`. This is standard O-RAN convention: `P=M` means the JSON
> key must always be present in the serialized response; cardinality `0..1`
> means the value may be null (e.g., `alarmAcknowledgeTime` before
> acknowledgement). Serialize these fields as `null` when the value is absent,
> not by omitting the key.

Changes required from our current implementation:

| Field | Change | Since |
|-------|--------|-------|
| `objectClass` | Add new mandatory field | 2.0.0 |
| `objectRef` | Add URL to AlarmEventRecord | 2.0.0 |
| `consumerSubscriptionId` | Include from subscription record in notification payload | 2.0.0 |
| `objectTypeId` | Rename from `resourceTypeID` | 2.0.0 |
| `objectId` | Rename from `resourceID` | 2.0.0 |
| `alarmDefinitionId` | Fix casing from `alarmDefinitionID` | 2.0.0 |
| `probableCauseId` | Fix casing from `probableCauseID` | 2.0.0 |

#### 5.2.1 probableCauseId Population (M-14)

> **Scope:** closes two coupled v13 gaps with one mechanism — the mandatory
> `probableCauses` list on `AlarmDictionary` (§3.2.6.2.8, cardinality 1..N,
> currently absent) and the unpopulated `AlarmEventRecord.probableCauseId`
> (§3.3.6.2.2). The broader standardized *alarm-definition* taxonomy (spec §4)
> stays out of scope. This work is cross-cutting: dictionary generation is on the
> Inventory side (resources/cluster collectors), consumption is on the Monitoring
> side (alarms server). See also Inventory [I-3](#32-gap-assessment).

**Problem.** `AlarmDefinition` (§3.2.6.2.9) has no mandatory probable-cause field;
the dictionary carries `probableCauses` as a separate list, and Prometheus rules
— our only alarm source, authored outside our control — carry no probable-cause
concept. A meaningful probable cause is therefore domain classification we must
own, not something derivable from the alert itself (echoing the alert name is not
a cause).

**Mechanism — one authoritative ConfigMap:**

1. The operator supplies `oran-o2ims/oran-o2ims-probable-cause-mapping`
   with `data.probable-causes.yaml`. Its `standard` section declares one 3GPP
   TS 28.111 Annex B reference and a code-to-description map. Its `mapping`
   section declares `defaultProbableCauseCode: "0"` (Indeterminate) and assigns
   **one code per alert name**. Severity does not select a different cause.
   The entire document is required and authoritative. See the
   [proposed manifest](o2ims-v13-assets/probable-cause-mapping-review.yaml) and
   [mapping review](#appendix-d-alarm-probable-cause-mapping-review). There is
   no embedded mapping or extension/merge precedence.
2. The resources and cluster services validate the document before generating
   definitions. For each collected alerting rule, they select the code by
   alert name and use `mapping.defaultProbableCauseCode` when the name is
   absent. The schema requires that default to be `"0"`. They store the
   selected code in the definition's proposed
   `alarmAdditionalFields.probableCauseCode`. Each dictionary's required
   `probableCauses` list contains the distinct codes used by its definitions
   **plus `"0"`, always included**. The `standard` section supplies the cause
   descriptions and shared reference in the v13 REST fields.
3. The alarms server reads the code beside the definition ID through the
   existing cluster and inventory dictionary REST responses. Initialize each
   event's `probableCauseId` with the UUID for `"0"`; replace it only after a
   successful definition-and-code lookup. An unknown alert, missing
   `ObjectTypeID`, dictionary fetch failure, or absent definition therefore
   leaves the nonzero Indeterminate UUID. Echoing the alert name is never used.
   `converter.go` currently permits a nil `ProbableCauseID` on lookup failure
   and must change. The alarms pod does not load the ConfigMap. Its fixed code
   `"0"` fallback covers failed definition resolution; collectors use
   `mapping.defaultProbableCauseCode` for discovered names absent from the map.

##### 5.2.1.1 Implementation changes for one ConfigMap

| Area | Changes |
|------|---------|
| Packaging | Maintain one source manifest under `config/`, include it in `config/default`, and generate it in the OLM bundle. OLM owns the complete payload. |
| Validation | Use one shared loader and one embedded schema for the YAML document. Cross-check mapping codes against its cause registry. |
| Loading and permissions | Cluster and resources maintain a validated snapshot from a named ConfigMap LIST/WATCH. Add namespaced `list` and `watch` Roles and bindings under `config/rbac/`; verify the generated CSV permissions. |
| Catalog and REST refresh | Serialize catalog writers. Apply ConfigMap code edits in one transaction per service; keep per-type writes for rule changes. After commit, publish metadata and invalidate REST caches. Retry failed revisions. |
| Alarms pod and database | The alarms pod reads codes through dictionary REST, caches them with definition IDs, derives event UUIDs, and refreshes its maps when signaled after catalog changes. |
| Developer tests | Use unit tests for strict YAML parsing, code references within the document, missing and empty mappings, last-valid-snapshot retention, transaction rollback, and stale-write prevention; use envtest for ConfigMap LIST/WATCH semantics. |

Keep one source manifest under `config/alarms/` named
`probable-cause-mapping`. Include it through
`config/default/kustomization.yaml`; its `oran-o2ims-` prefix produces the
installed name above without doubling the prefix. Run
`make manifests && make bundle` and verify that `bundle/manifests/` contains
the ConfigMap. The bundle target removes its temporary `env-config`
ConfigMap, not this manifest. The complete payload is OLM-owned.

For least-privilege ConfigMap access in `oran-o2ims`, add a namespaced `Role`
and `RoleBinding` for each of the cluster and resources service accounts under
`config/rbac/`, restricted to this ConfigMap name. `config/default` includes
that RBAC directory. Name each source Role and binding `cluster-server` or
`resource-server` to match the service-account names used by the bundle
cleanup. After `make bundle`, verify each service account's rules
under `install.spec.permissions` in
`bundle/manifests/oran-o2ims.clusterserviceversion.yaml`. The bundle target
folds service RBAC into the CSV and removes its standalone service RBAC
manifests; do not maintain a second copy of those permissions under `bundle/`.

##### 5.2.1.2 ConfigMap loading and validation

The [single payload schema](o2ims-v13-assets/probable-cause-mapping.schema.yaml)
is a review draft. Move its maintained copy into a shared Go package used by
cluster and resources, for example `internal/service/common/probablecause`,
and embed it in each service binary. Compile it once per pod at startup with
the vendored `jsonschema/v6` Draft 2020-12 validator and format assertions
enabled. Reuse the compiled validator for startup reconciliation, watch
events, and periodic rereads; do not recompile on each ConfigMap change. A
packaged schema that cannot compile is a binary defect and fails service
startup. The schema is an application asset, not another ConfigMap.

The shared loader validates the document in this order:

1. Require the named ConfigMap and its `data.probable-causes.yaml` key.
2. Parse exactly one YAML document. Reject duplicate keys at every depth,
   non-string keys, aliases, and merge keys before conversion to data for
   JSON Schema validation.
3. Apply the schema, including unexpected-field and supported `schemaVersion`
   checks. Version `1` covers both the `standard` and `mapping` sections.
4. Require every `mapping.alertMappings` code and
   `mapping.defaultProbableCauseCode` to exist in
   `standard.probableCauses`. Report the alert name and code for an unknown
   mapping reference; never substitute `"0"` for an invalid reference.

`mapping.alertMappings` is required, but `{}` is an intentional
all-Indeterminate mode. In that mode, collectors write code `"0"` to every
discovered definition, every affected dictionary lists Indeterminate, and
new events use its stable UUID after the alarms pod refreshes its maps. In a
nonempty map, a missing alert name also uses
`mapping.defaultProbableCauseCode`, currently required to be `"0"`.
Omitting `alertMappings` is invalid. There is no separate mapping content
version or severity qualifier. Invalid runtime payloads follow the retention
and retry policy below; they do not rewrite catalogs with fallback codes.

Use unit tests for schema compilation and rejection of duplicate or non-string
YAML keys, aliases, merge keys, multiple documents, unknown fields, unsupported
schema versions, and codes absent from the registry. Distinguish an omitted
`alertMappings` key from `{}`. In collector unit tests, verify that a valid
empty map writes code `"0"` to definitions. Separately, pass those definitions
and the validated registry to the dictionary converter and assert that its
`probableCauses` list contains Indeterminate once. This converter test does not
require a REST request; a handler test with a mocked repository can verify the
GET response.

##### 5.2.1.3 ConfigMap watches and reconciliation

The watch is proposed M-14 behavior; neither service currently watches this
ConfigMap. Each service uses a named ConfigMap LIST/WATCH and a Reflector. The
WATCH starts at the LIST resource version, including edits made between the
two calls
([Kubernetes API concepts](https://kubernetes.io/docs/reference/using-api/api-concepts/)).
On disconnect or an expired resource version, relist and resume watching.
With `resourceNames`-restricted RBAC, both calls need a `metadata.name` field
selector
([Kubernetes RBAC guidance](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#referring-to-resources)).
The alarms pod does not watch this ConfigMap.

Both services validate the complete document and mapping-code references on
each changed resource version. A valid document becomes an immutable desired
snapshot; an invalid or missing one leaves the last applied snapshot in use.
Without a valid startup snapshot, neither service writes cause-coded
definitions. Use the valid ConfigMap's resource version to identify the desired
update and report errors; it does not change `alarmDictionaryVersion`. Normal
rule collection uses the applied snapshot without another Kubernetes GET. Both
services use the same alert-name-to-code resolver for
rule collection and ConfigMap reconciliation.

###### 5.2.1.3.1 Cluster service

`ConfigMap Reflector → handler → configChanged channel → Collector.Run →
alarm-catalog reconciliation`.

The handler validates the ConfigMap and signals a dedicated, coalescing
`configChanged` channel. The existing `asyncChangeEvents` payload requires a
database model and data-source UUID, so it must not carry the ConfigMap. The
collector's main loop handles the signal alongside rule polling, Thanos sync,
and new-NodeClusterType events. A ConfigMap edit that changes definition codes
updates all affected rows in one cluster-database transaction; normal rule
collection retains per-type writes.
The loop finishes a pass before handling another event. An edit during a pass
queues another reconciliation. Load and apply the initial ConfigMap before the
collector's first catalog sync; the Reflector handles subsequent edits.

###### 5.2.1.3.2 Inventory service

`ConfigMap Reflector → handler → shared alarm-catalog reconciler (mutex)`.

The handler requests reconciliation directly rather than sending a ConfigMap
through the hardware collector's `AsyncChangeEvents` channel. The existing
PostgreSQL listener still handles only `resource_type_changed`; its startup
sync, notification callback, and 15-minute catch-up remain separate goroutines.
Each of those paths and the ConfigMap handler enters the same catalog-write
boundary. Normal collection retains per-type transactions; a ConfigMap edit
that changes definition codes updates all affected rows in one
resources-database transaction. Under
the one-pod-per-service assumption, one process-local mutex covers mapping
selection, catalog writes, database commit, and REST cache invalidation. Load
and apply the initial ConfigMap before the listener's startup sync. No
additional catalog worker is required.

These boundaries prevent a later normal collection from restoring an older
code. Multiple writer pods would need cross-pod serialization or a database
revision check.

###### 5.2.1.3.3 Applying a ConfigMap revision

The latest valid ConfigMap resource version identifies the desired update.
Each service tracks one applied resource version and its immutable mapping and
`standard` snapshot in memory. No per-type progress map, database column, or
content digest is required. On restart, reconcile the current ConfigMap with
stored definitions before treating its revision as applied.

For a mapping edit or startup reconciliation, resolve the desired code for
each stored definition from the new mapping. A name absent from
`mapping.alertMappings` resolves to the schema's fixed default, `"0"`; thus
removing an entry changes its existing definitions to `"0"`. Compare each
desired code with the stored code and update only rows that differ. Existing
definitions supply their alert names, so no PrometheusRule fetch is needed.
Under the service's catalog lock, update all differing `alarm_definition` rows
in one transaction in that service's database. Include shared Thanos
definitions in the cluster transaction and preserve every
`alarm_definition_id`. Commit only if every update succeeds; otherwise roll
back the entire revision. Normal rule collection keeps its per-type writes.

For example, suppose a ConfigMap edit removes the `BaremetalFanHealth` mapping
that supplied code `"321"`, and two resource types have that alert in their
dictionaries. The new mapping resolves both to the default code `"0"`. Both
rows change to `"0"` in the resources transaction, or both retain `"321"`
if it rolls back. The cluster service applies the same rule in its own
database. The transaction is atomic within one service, not across both
services or the alarms pod's cache.

After commit, publish the matching `standard` snapshot, invalidate the REST
dictionary cache, and record the applied resource version while holding the
same lock. A standard-only edit publishes the new snapshot and invalidates the
cache under that lock without updating definition rows. Normal rule collection
fetches rules outside the lock, then selects codes from the applied snapshot
and writes under the lock; it cannot restore a code from an older revision.

The previous REST cache is not an input to the new dictionary. Invalidation
does not eagerly rebuild it: the next dictionary GET loads committed rows and
the applied `standard` metadata. The alarms pod's later GET triggers this load
if no other client has done so.

A cold or expired cache can also reload while catalog reconciliation runs.
Coordinate all dictionary GET handlers with catalog writes using a
service-level lock: acquire it before `AlarmDicts.Get`, and hold it through the
ConfigMap transaction, applied-snapshot publication, and
`AlarmDicts.Invalidate`. Acquire the service lock before the cache entry's
internal lock in both paths. The cluster collector loop still serializes its
writes; this lock also coordinates them with REST reads. Resources uses its
proposed catalog mutex for both purposes. A GET therefore uses committed codes
and matching applied metadata, never a pending `standard` section.

###### 5.2.1.3.4 Retries and invalid configuration

Both services retry a failed ConfigMap revision as a whole with backoff,
without waiting for another ConfigMap event. A failed transaction rolls back;
the service retains its last applied snapshot and REST cache and does not
signal the alarms pod. Each retry enters the same serialization boundary and
uses the latest valid desired snapshot, so a newer valid edit supersedes
pending work.

- If the service exits after commit but before cache invalidation, startup
  reconciliation reapplies the current document idempotently and invalidates
  the REST cache.
- If the service exits before sending or completing the alarms refresh signal,
  its next successful startup reconciliation sends a new one even when no
  definition row changes. A failed post-commit signal is retried separately
  while the service runs; it does not roll back the database. No pending signal
  needs to be persisted: startup reissues the idempotent refresh, and the
  alarms pod's hourly fetch remains a fallback.

The Reflector handles watch restarts and relisting. Catalog retries handle
failed writes.

A single ConfigMap update makes its `standard` and `mapping` sections visible
together. On an invalid edit or deletion, a running pod keeps its last applied
snapshot and persisted catalog. It logs the ConfigMap name, available resource
version, and error at a bounded rate, then waits for a corrected watch event.
The invalid document does not regenerate definitions, invalidate REST caches,
or signal the alarms pod. Independent rule collection may continue with the
retained applied snapshot.

At startup, if the ConfigMap or data key is missing or invalid, there is no
last valid in-memory snapshot. The service logs the error; the Reflector
retries failed LIST/WATCH calls and observes later creation or correction
events. It retains its persisted catalog, does not assign fallback codes from
invalid configuration, and keeps unrelated REST operations available. Once a
valid document is read, it reconciles existing definitions in one transaction
if codes need updating, publishes the applied snapshot, and invalidates the
REST cache. It requests an alarms refresh after every successful startup
reconciliation, even if no definition rows changed. An invalid document alone
does not change Pod readiness; M-14 adds no readiness
probe. Without an applied snapshot, a dictionary GET cannot construct the
required cause descriptions and reference; it returns a temporary error until
a valid document is applied.

##### 5.2.1.4 ConfigMap change propagation

**Why propagation is needed.** Today the alarms pod's
[cluster client](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/alarms/internal/infrastructure/clusterserver.go#L220-L249) and
[inventory client](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/alarms/internal/infrastructure/resourceserver.go#L217-L247)
build their lookup maps by fetching the corresponding services' REST APIs at
startup and every
[hour](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/alarms/internal/infrastructure/infrastructure.go#L20).
The alarms pod does not read the probable-cause ConfigMap, and the current
collectors do not push catalog changes to it. Editing the ConfigMap therefore
does not immediately change the alarms pod's maps. Even after cluster or
resources regenerates its catalog, its REST dictionary cache and the alarms
pod's cache can still hold the earlier data. Their existing refresh timers
run independently, so completing one step does not refresh the next.

Hot reload requires four propagation stages: detect and validate the new
ConfigMap document, reconcile the canonical catalogs, invalidate the REST
dictionary cache, and refresh the alarms pod's maps. The refresh signal follows
invalidation; the alarms pod's dictionary GET loads the REST cache if still
stale before the alarms pod installs its new lookup maps. The table summarizes
the proposed M-14 changes; the preceding sections detail the ConfigMap watch
and failure behavior.

| Stage | Proposed changes |
|-------|------------------|
| 1. Detect the change | Cluster and resources LIST at startup and WATCH subsequent edits. The Reflector restarts a closed watch and relists when needed. Publish only a validated document; an invalid edit does not proceed to stages 2–4. |
| 2. Reconcile catalogs | Serialize writers. Apply all code changes from a ConfigMap revision in one transaction per service; retain per-type rule writes. A standard-only edit needs no definition write. Retry a failed revision as a whole. |
| 3. Invalidate REST cache | After stage 2, invalidate the cluster or inventory REST dictionary cache. This marks it stale; the next dictionary GET loads the updated data. |
| 4. Refresh the alarms pod | Request a source-specific refresh after every successful startup reconciliation, even with no row changes, and after later dictionary changes. The source's `Sync` loop serializes refreshes and hourly fetches and retries failures. |

After a service applies a ConfigMap revision and invalidates its REST
dictionary cache, send one private refresh POST identifying `cluster` or
`inventory` if dictionary responses changed. Also send one after every
successful startup reconciliation, regardless of row changes: a previous
process may have committed the catalog but exited before signaling. Do not
send the POST after a rolled-back transaction. Cluster and inventory may apply
the revision at
different times because their transactions are independent. The POST carries
only the source, not a ConfigMap revision; no order across the two sources is
required.

The alarms pod already runs a `Sync` goroutine for each infrastructure client:
one for `cluster` and one for `inventory`. Extend each loop to wait for either
its hourly timer or a request to refetch. The private HTTP handler records
that request for the named source and returns `202 Accepted`. Represent the
pending request with a buffered Go `chan struct{}` of capacity one: its empty
value carries no HTTP body, revision, or dictionary data. The handler sends
without blocking; if a request is already pending, another POST can share it.
A POST received during `FetchAll` leaves another pass pending. That pass reads
current REST data when it starts. For example, if a fetch read the old catalog
and another POST arrives after a new revision is applied, the pending fetch
then reads and publishes the new catalog. Retry failed refreshes with backoff
without losing pending work. The hourly timer remains a recovery path. No
additional goroutine is needed. Resources releases its
catalog mutex before making the HTTP refresh call, so a slow call does not
delay later catalog reconciliations.

After the startup `FetchAll`, which completes before the alarms HTTP server
starts, each source's `Sync` loop performs its full fetches one at a time:
REST reads, map construction, and publication finish before it handles another
hourly tick or refresh request. This prevents an older hourly fetch from
publishing after a completed refresh without a separate fetch mutex. Keep the
existing map mutex for map access; do not hold it over the whole REST fetch.
Cluster and inventory loops remain independent. Both clients must bound their
REST requests and publish replacement maps only after a complete, successful
fetch; a failure leaves the previous maps intact. Cluster's full-fetch list
calls already have timeouts and return errors before map replacement.
Inventory's resource-type list has a timeout, but its per-type dictionary GETs
need one. Inventory `FetchAll` must also return an error on a required
dictionary fetch failure instead of skipping that type and publishing a
partial map. Timeouts prevent a stalled fetch from blocking later refreshes
indefinitely.

Implementation note: Use the project's existing logging conventions to record
when each stage succeeds or fails, so a ConfigMap edit can be traced through
the services.

A mapping-only edit changes `mapping.alertMappings` inside
`data.probable-causes.yaml` while `standard` and the collected PrometheusRule
and Thanos rules remain unchanged. The persisted definitions already have the
alert names needed for the lookup, so stage 2 does not need another rule fetch.
A mapping to a code absent from `standard.probableCauses` fails document
validation before stage 2.

Severity still distinguishes definitions and live alerts, but no longer
selects a cause code. Update affected rows by `alarm_definition_id` so their
IDs remain stable, including shared Thanos rows. The ConfigMap reconciliation
must return write failures for retry; the current cluster collector logs and
swallows some per-dictionary errors and cannot be reused unchanged for this
step.

A standard-only edit changes `standard` inside `data.probable-causes.yaml`
while `mapping` and the collected PrometheusRule and Thanos rules remain
unchanged. If the document validates, changing a used cause's description or
shared standard reference, while preserving its meaning, changes the affected
dictionaries' `probableCauses` responses without changing definition codes or
requiring definition-row writes. A newly added code that no definition uses
does not enter a dictionary. A change to the shared standard reference affects
every dictionary because each includes code `"0"`; a description change
affects dictionaries that list that code. Build each dictionary's
`probableCauses` from its effective definition codes plus `"0"` and the
validated `standard` section. Invalidate the service's REST dictionary cache
if any dictionary response changes; the proposal also uses the same stage-4
alarms refresh path, even if its definition-code lookup is unchanged. Normal
collection continues to handle changes to the alerting rules themselves.

Invalidation does not rebuild a REST cache immediately. The shared cache
[`Invalidate`](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/common/cache/cache.go#L73-L79)
method marks it stale, and the next
[`Get`](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/common/cache/cache.go#L40-L70)
runs its database-backed loader. Stage 4's
[cluster dictionary GET](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/alarms/internal/infrastructure/clusterserver.go#L359-L375) and
[inventory per-type dictionary GETs](https://github.com/openshift-kni/oran-o2ims/blob/c89f7adbfa09927a304a461bb01ddf612ccacf6e/internal/service/alarms/internal/infrastructure/resourceserver.go#L95-L117)
normally trigger that load unless another API client makes a GET first. If
loading fails, the proposed refresh must retry rather than publish a partial
map.

Stage 4 proposes an asynchronous private
`POST /internal/v1/alarm-catalog/refresh` in the alarms service's internal API
overlay. The request identifies whether to refetch
`cluster` or `inventory` dictionaries. Cluster and resources use one shared
lightweight HTTP sender with the existing service URL, TLS transport, and
audience-scoped token helpers; authorize only their service accounts on this
route. The endpoint records a pending refresh and returns `202 Accepted` when
that source has work queued; the response does not mean a mapping was applied.
The source's existing `Sync` loop uses the REST client and treats the
refresh as successful only after the serialized `FetchAll` publishes the full
map. It retries failed fetches. Startup and hourly fetches remain recovery
paths. The refresh itself does not rewrite existing
`alarm_event_record` rows.

##### 5.2.1.5 Dictionary REST contract

V13 defines the `AlarmDictionary` type in §3.2.6.2.8, Table 3.2.6.2.8-1,
where `probableCauses` is mandatory with cardinality 1..N. In this repo,
all six GET `200` responses reference the same shared OpenAPI
`AlarmDictionary` schema, directly or as array items:

| Service | GET endpoint | V13 status | `200` body |
|---------|--------------|------------|------------|
| Inventory | `/O2ims_infrastructureInventory/v2/resourceTypes/{resourceTypeId}/alarmDictionary` | §3.2.4.13.2.2 and §3.2.4.13.3.2 | `AlarmDictionary` |
| Inventory | `/O2ims_infrastructureInventory/v2/alarmDictionaries/{alarmDictionaryId}` | §3.2.4.13.2.1 and §3.2.4.13.3.2 | `AlarmDictionary` |
| Inventory | `/O2ims_infrastructureInventory/v2/alarmDictionaries` | §3.2.4.14.3.2 | `AlarmDictionary[]` |
| Cluster | `/O2ims_infrastructureCluster/v1/nodeClusterTypes/{nodeClusterTypeId}/alarmDictionary` | Project-defined | `AlarmDictionary` |
| Cluster | `/O2ims_infrastructureCluster/v1/alarmDictionaries/{alarmDictionaryId}` | Project-defined | `AlarmDictionary` |
| Cluster | `/O2ims_infrastructureCluster/v1/alarmDictionaries` | Project-defined | `AlarmDictionary[]` |

Adding `probableCauses` to the shared schema changes all six declared
response contracts. V13 specifies the Inventory routes; the Cluster routes
are project-defined public APIs.

The current Inventory list GET returns complete dictionaries, including their
`alarmDefinition` entries. With M-14, each list entry will also include its
`probableCauses`, and each definition will carry the proposed
`alarmAdditionalFields.probableCauseCode`. A list client can therefore see
both the causes available in a dictionary and the code assigned to each
alarm definition in the same response.

The proposed `alarmAdditionalFields.probableCauseCode` associates each
definition with a code. V13 §3.2.6.2.9 permits key-value
`alarmAdditionalFields`, but does not prescribe this key. It is our visible
extension to the public dictionary response and the existing REST channel by
which the alarms pod obtains the code; the alarms pod does not read the
ConfigMap.
It matches the definition by `(alarmName, severity)` and derives the event's
`probableCauseId` from the returned code.

Separately, v13 §3.2.6.2.8 requires a `probableCauses` list in each
dictionary; §3.2.6.2.10 defines each cause's code and description. Our
one-code-per-alert-name design returns one entry for each **distinct** code
used by that dictionary's effective definitions, plus reserved code `"0"`.
Multiple definitions using one code share one entry. The response does not
copy the entire cause registry into every dictionary. Every definition code
must have a matching entry in its dictionary's list. The list describes the
causes this implementation may assign to alarm events for that dictionary;
the per-definition extension links an alarm kind to one of those causes.
A client can derive the UUID for any listed code using the
[published cause-ID rule](#5216-event-identity-storage-and-coverage) and match
it to an event's `probableCauseId`.

| Example dictionary | Codes on its definitions | Codes in `probableCauses` |
|--------------------|--------------------------|---------------------------|
| Inventory: `BaremetalFanHealth`, `BaremetalPowerHealth` | `321`, `58` | `0`, `58`, `321` |
| Cluster: `KubePersistentVolumeFillingUp`, `ACMMetricsCollectorFederationError` | `343`, `203` | `0`, `203`, `343` |

Each list entry carries a `probableCauseCode` string and
`probableCauseDescription`. V13 §3.2.6.2.10 permits an optional
`standardReference`; this design supplies one for every code from the shared
3GPP registry. When cluster or resources builds a dictionary response, it
uses the validated `standard` section of the single ConfigMap's
`data.probable-causes.yaml`. The selected `standard.probableCauses` key and
value become the code and description. The three shared `standard` fields
become each entry's `standardReference`; the `mapping` section supplies the
alert-name-to-code association. The current configuration therefore produces
this reference for every entry:

```json
{
  "standardReference": {
    "standardDefinitionOrganization": "3GPP",
    "standardSpecification": "TS 28.111, Annex B",
    "versionOrRelease": "18.8.0"
  }
}
```

V13 §3.2.6.2.11 requires those three fields when `standardReference` is
present. The ConfigMap's `standard.sourceUrl` is a review link; it is not a
field in the v13 REST `StandardReference` type.

Add the required `probableCauses` array and `ProbableCause` and
`StandardReference` component schemas to the shared OpenAPI definition.
The existing `alarmAdditionalFields` object can carry the new code without
a dedicated top-level field. Regenerate the Inventory and Cluster API types
and their clients from the changed schema.

##### 5.2.1.6 Event identity, storage, and coverage

**`probableCauseId` identity — derived from the code alone.** `ProbableCause`
uses a String `probableCauseCode`, while this implementation exposes a UUID
for the event's `probableCauseId`. Derive the project namespace `N` from the
fixed name `"oran-o2ims-cause-codes"` and the
[RFC 9562 DNS namespace](https://www.rfc-editor.org/rfc/rfc9562.html#section-6.6),
then derive the cause ID from `N`:

```text
N = UUIDv5(6ba7b810-9dad-11d1-80b4-00c04fd430c8,
           UTF-8("oran-o2ims-cause-codes"))
probableCauseId = UUIDv5(N, UTF-8(probableCauseCode))
```

Both calculations follow
[RFC 9562 §5.5](https://www.rfc-editor.org/rfc/rfc9562.html#section-5.5).
In Go, use `uuid.NewSHA1(uuid.NameSpaceDNS, []byte("oran-o2ims-cause-codes"))`
to calculate `N`, then `uuid.NewSHA1(N, []byte(probableCauseCode))` for the ID.
The resulting `N` is `e947da66-67cb-57ac-899f-356c61359ada`; this value is
published for clients to verify their implementation, not hardcoded as an
independent input. The name is a fixed project-wide identifier, independent of
the Kubernetes namespace where the operator runs.
The input is the canonical decimal code string validated by the
[ConfigMap schema](o2ims-v13-assets/probable-cause-mapping.schema.yaml): `"0"`
or a nonzero decimal number without leading zeros. No dictionary, cluster,
O-Cloud, alert name, severity, or ConfigMap revision enters the calculation.
For interoperability, these are test vectors:

| `probableCauseCode` | `probableCauseId` |
|---------------------|-------------------|
| `"0"` | `072258c1-4f89-591e-a802-0dde206ea106` |
| `"321"` | `96416283-1bf5-51ea-92c1-3e05c01692b7` |

Code `"0"` yields a stable, nonzero fallback UUID that the alarms pod can
calculate without a dictionary lookup. The namespace name and derivation
rule are fixed public contract values; clients can calculate the ID from a
dictionary's `probableCauseCode` without an additional REST field. V13 does
not prescribe this UUIDv5 derivation.

**Effect of a valid ConfigMap change.** Cluster and resources reconcile the
catalog from the document's `mapping` and `standard` sections. After those
changes reach REST, [stage 4 refreshes](#5214-configmap-change-propagation) the
alarms pod's in-memory lookup maps.
The effect on events depends on when the alarms pod processes an alert:

1. **New events.** An alert first stored after the relevant catalog and alarms
   cache refresh uses the updated cause code and derived UUID. An alert
   processed while the change is still propagating may use the earlier mapping.
2. **Existing records at refresh time.** Refreshing the maps does not rewrite
   `alarm_event_record` rows. They retain their stored `probableCauseId` until
   an alert is processed again. M-14 does not backfill rows or replay earlier
   notifications.
3. **Existing still-firing events.** A later Alertmanager webhook or successful
   hourly active-alert sync makes the alarms pod resolve the alert again. If
   the resolved code changed, the existing upsert can replace the stored
   `probable_cause_id`. An already-resolved event is not revisited by the
   active-alert sync and normally retains its previous ID.
4. **Historical interpretation.** The previous ID remains a valid UUID, but
   a current dictionary may no longer list its code. If the code is removed
   from the ConfigMap's `standard.probableCauses`, its description is absent
   from the current configuration too.M-14 provides no historical cause lookup.
5. **Description corrections.** Correcting a retained code's description
   without changing its meaning leaves the code-derived UUID unchanged. The
   existing dictionary upsert and `alarmDictionaryVersion` behavior also
   remain unchanged.

**Database schema.** The existing cluster and resources
`alarm_definition.alarm_additional_fields` JSONB columns can store the code;
no new column is needed there. The alarms database already has
`alarm_event_record.probable_cause_id`, but currently permits NULL. If the
nonzero guarantee applies to every writer, tighten its existing pre-GA
baseline to `NOT NULL` plus a check rejecting the all-zero UUID. No new
incremental migration is needed under the repository's pre-GA convention.

**Coverage observability.** Alert names change across OCP/ACM releases. Log
and count names missing from `mapping.alertMappings`, as well as event
lookups that fall back to `"0"`; explicit reviewed `"0"` mappings should be
distinguishable from misses. Review the alert-name conversion table when
platform alert rules change or the selected probable-cause standard is updated.

**Not implemented in M-14.** This proposal will not implement an
`expr`/metric-based classifier. Alert-name mapping and the Indeterminate
fallback are the complete proposed classification mechanism.

**Compliance note.** v13 requires a `probableCauseId` on the event and a
`probableCauses` list in each dictionary; it does not mandate this 3GPP
classification. The proposed code `"0"` fallback provides a nonzero event ID
on every lookup miss, while the quality of a specific cause depends on the
reviewed mapping.

#### 5.2.2 Purge Alarms + Task Operations (M-11, M-12, M-13)

> **Scope note:** Purge and task operations were removed in doc v2.0 and are
> re-introduced here per re-scoping. They are O2IMS API v1.2.0 features and are
> **mandatory** in the v13 monitoring resource table (§3.3.3). They are delivered
> together because purge is an *asynchronous task*: `POST /alarms/purge` returns
> `202 Accepted` with a `Location` header pointing at a Task Operation Occurrence
> that the consumer then polls via `GET /taskOperations/{id}`.

**Alarm lifecycle at a glance.** The service tracks the source alert's
condition, consumer acknowledgement, and clearing as follows:

| Concept | Meaning | What updates it in this implementation | V13 client view |
|---------|---------|----------------------------------------|-----------------|
| Status | Whether the source alert is active: internal `alarm_event_record.alarm_status` is `firing` or `resolved`. | Copy each Alertmanager alert's `status`. A nonempty full sync can mark a missing alert `resolved`. | No v13 `alarmStatus` field. |
| Acknowledge | A consumer acknowledges the alarm record; the source alert can still be firing. | A consumer PATCH sets `alarm_event_record.alarm_acknowledged` and its acknowledgement time. | `alarmAcknowledged`, `alarmAcknowledgeTime`, and an `ACKNOWLEDGE` notification. |
| Clear | Monitoring no longer reports the alert as active; the record remains. | Alertmanager sends `resolved`, or a nonempty full sync finds the alert absent. The service sets clear time and severity `CLEARED`. | `alarmClearedTime`, `perceivedSeverity = CLEARED` (5), and a `CLEAR` notification. |

The configured webhook sets `send_resolved: true`. The alarms service uses each
`alerts[]` entry's `status`; it does not use the webhook's top-level `status`
for the individual alarm record.

A typical alarm occurrence follows these steps:

1. **Fire (`NEW`).** The alarms service receives a firing alert and creates an
   `alarm_event_record` with `alarm_event_record.alarm_status = 'firing'`,
   `alarm_event_record.alarm_acknowledged = false`, and `alarmRaisedTime` set.
2. **Change (`CHANGE`, optional).** While the alert is firing, a change to a
   tracked attribute of an unacknowledged record can update it and produce a
   `CHANGE` notification. The alert remains `firing`.
3. **Acknowledge (`ACKNOWLEDGE`, optional).** A consumer may acknowledge the
   record. This sets `alarm_event_record.alarm_acknowledged` and its
   acknowledgement time, but neither stops the source alert nor sets
   `alarmClearedTime`. Acknowledgement is not required before clearing.
4. **Clear (`CLEAR`).** When the source alert resolves, the alarms service sets
   `alarm_event_record.alarm_status = 'resolved'` and `alarmClearedTime`, and
   produces a `CLEAR` notification. This happens whether or not the alarm was
   acknowledged. The resolved record remains until retention or purge removes
   it; clearing and purging are separate actions.

The `NEW`, `CHANGE`, `ACKNOWLEDGE`, and `CLEAR` are v13 notification event types
(§3.3.5.1.2), not values of `alarm_event_record.alarm_status` available via subscriptions. V13 defines
consumer acknowledgement and manual clearing as distinct service operations
(§2.1.3.1.2.2–3). Both use `PATCH` on an individual Alarm Record, with each
request limited to one modification type (§3.3.4.3.3.4). The public
`AlarmEventRecord` fields are specified in §3.3.6.2.2,
Table 3.3.6.2.2-1.

> **Clear and purge are separate.** Current catalog definitions use
> `AUTOMATIC` clearing: the alarms service clears their event records when the
> source alert resolves, and the records remain until retention or purge. The
> existing `PATCH /alarms/{id}` route accepts acknowledgement but returns `409`
> for a client request to clear an alarm (`perceivedSeverity: 5`).
> `POST /alarms/purge` is proposed in PR 4 and is not available yet. Once
> implemented, it will delete eligible resolved records or hide acknowledged
> firing records; purge does not clear the source alert.

This is new M-13 behavior: PR 4 adds `purged` and `purged_at` columns to
`alarm_event_record`. For an acknowledged firing alarm, the purge worker sets
them instead of deleting the row. Alarm GETs hide the row, the outbox trigger
prevents new outbox entries for it, and Alertmanager sync preserves the flag. Normal
retention removes the row after the alert resolves. `purged` is not another
`alarm_status` value.

**V13 data-type contract (spec §3.3.6.2.6, Table 3.3.6.2.6-1, and
§3.3.6.2.7, Table 3.3.6.2.7-1).** The spec marks each attribute below `P=M`;
its cardinality and conditional rules determine when it appears in a request
or response.

| Type and attribute | V13 type | Card. | PR 4 behavior |
|--------------------|----------|-------|---------------|
| `PurgeRequest.alarmRecordId` | String | 0..N | Optional list of alarm record IDs; the OpenAPI draft uses UUID-formatted strings. |
| `PurgeRequest.purgeConditions` | Structure | 0..1 | Optional time window; intersects `alarmRecordId` when both are supplied. |
| `purgeConditions.startWindowTime` | DateTime | 0..1 | Optional lower bound on `alarmClearedTime`. |
| `purgeConditions.endWindowTime` | DateTime | 1 within `purgeConditions` | Required upper bound on `alarmClearedTime` when a window is supplied. |
| `TaskOperationInfo.id` | Identifier | 1 | Task ID contained in the `Location` URI. |
| `TaskOperationInfo.operationState` | Enum | 1 | `PROCESSING`, `COMPLETED`, or `FAILED`; v13 also permits `ROLLED_BACK`, which this workflow does not produce. |
| `TaskOperationInfo.stateEnteredTime` | DateTime | 1 | Update when the task enters each state. |
| `TaskOperationInfo.startTime` | DateTime | 1 | Set when the task is accepted and enters `PROCESSING`. |
| `TaskOperationInfo.operation` | Enum | 1 | `PURGE`. |
| `TaskOperationInfo.operationParams` | Object | 0..1 | Original `PurgeRequest`; required on individual GET, selectable on list GET. |
| `TaskOperationInfo.error` | ProblemDetails | 0..1 | Required when `FAILED` unless excluded by a field selector; an individual GET includes it. |

V13 requires at least one of `alarmRecordId` or `purgeConditions`; when both
are present, the selectors intersect. Both window bounds refer to
`alarmClearedTime`. For an end-only window, v13 considers alarms cleared
"older than" `endWindowTime`. This proposal uses the half-open interval
**`[startWindowTime, endWindowTime)`**:
`startWindowTime <= alarmClearedTime < endWindowTime`. If the start is omitted,
use `alarmClearedTime < endWindowTime`. V13 does not specify the inclusivity
of a two-sided window. The half-open interval, resolved-status filter, global
`409` serialization, and soft-purge storage are implementation policies
detailed below. See [Purge request forms](#5221-purge-request-forms) for the
selector cases.

**Window example.** For a 10:00–11:00 window,
`10:00 <= alarmClearedTime < 11:00` includes an alarm cleared at 10:00 but
excludes one cleared at 11:00.

**Invalid window.** If `startWindowTime` is later than `endWindowTime` (for
example, 11:00 followed by 10:00 on the same day), reject the POST with
`400 Bad Request` and `ProblemDetails` before creating a task; no alarm is
purged, even if the request also lists alarm IDs. V13 §3.3.4.7.3.1,
Table 3.3.4.7.3.1-2 does not prescribe a response for reversed bounds but
permits common 4xx/5xx errors. Its referenced
[ETSI GS NFV-SOL 013 v3.3.1 §6.4](https://www.etsi.org/deliver/etsi_gs/NFV-SOL/001_099/013/03.03.01_60/gs_NFV-SOL013v030301p.pdf#page=18)
defines `400` with `ProblemDetails` for invalid client input. Using `400` for
this case is this proposal's validation choice.

##### 5.2.2.1 Purge request forms

**Eligibility — authoritative source: O-RAN.WG6.ORCH-USE-CASES R003-v10.00,
clause 3.7.13** ([download id=672](https://specifications.o-ran.org/download?id=672)):

> "Only inactive alarms or acknowledged active alarms can be purged."

Mapped to our schema:

- **Eligible:** `alarm_status = 'resolved'` **OR** (`alarm_status = 'firing'` AND
  `alarm_acknowledged = true`)
- **Never eligible:** `alarm_status = 'firing'` AND `alarm_acknowledged = false`
- A request naming only non-existent/ineligible records is a **no-op success**
  (3.7.13 "no alarms matching the request" exception), not an error.

| Request | Current proposal |
|---------|------------------|
| IDs only | Delete resolved alarms; mark acknowledged firing alarms as purged and hide them; leave unacknowledged firing alarms untouched. Missing or ineligible IDs yield a successful no-op. |
| Time window only | Require `endWindowTime` (start optional). Select resolved alarms whose `alarmClearedTime` is in `[startWindowTime, endWindowTime)`; without a start, require `alarmClearedTime < endWindowTime`. |
| IDs and time window | Select listed IDs that are resolved and whose `alarmClearedTime` matches the window. See [Firing alarms when IDs and a time window are combined](#5222-firing-alarms-when-ids-and-a-time-window-are-combined). |
| Neither selector, or a window without an end | Reject the request with `400 Bad Request` before creating a task. |
| Start later than end | Reject the request with `400 Bad Request` before creating a task, even when IDs are supplied. |

##### 5.2.2.2 Firing alarms when IDs and a time window are combined

An ID and time-window purge selects only records with:

1. An ID listed in `alarmRecordId`.
2. `alarm_status = 'resolved'`.
3. `alarmClearedTime` within the requested window.

V13 §3.3.6.2.6 measures the window against the time the alarm was cleared; it
does not explicitly require a `resolved` status check. This proposal adds the
check so a provisional `endsAt` copied from a firing webhook cannot count as a
clear time. An acknowledged firing alarm can be soft-purged by an IDs-only
request, but a combined request cannot select it: its ID satisfies condition 1
while its firing status fails condition 2. A valid combined request still
processes any other eligible alarms in the intersection. If none match, the
task completes successfully without changing any alarm. The `202` response
body is empty and `TaskOperationInfo` has no per-alarm result field;
`COMPLETED` means the request was processed, not that every listed ID was
purged.

V13 §3.3.6.2.2 describes `alarmClearedTime` as the time the alarm was cleared
and requires it when the record has been cleared; it does not explicitly
require null while firing. The webhook converter currently copies any nonzero
Alertmanager `endsAt` into `alarm_cleared_time`, even for a firing alert. The
periodic API sync converter omits `EndsAt` for firing alerts, so a firing row
may have a provisional timestamp or null. Purge does not change either
converter. The `resolved` filter above excludes firing alarms from time-window
purges in both cases.

Example:

> Suppose a firing webhook for alert A arrives
> at 10:00 with `endsAt = 10:30`; the converter stores 10:30 in
> `alarm_cleared_time`. A resolves at 10:10, but its resolved webhook is missed.
> At 10:12, a full Alertmanager API sync returns another alert but not A, so
> `ResolveStaleAlarmEventCaaSRecord` marks A `resolved`. Its current
> `CASE WHEN alarm_cleared_time IS NULL` logic preserves 10:30. A purge window
> of `[10:00, 10:15)` would then miss A, although the service detected its
> resolution at 10:12.

To fix that scenario:

Change the stale resolver to set `alarm_cleared_time` to the detection time
whenever it transitions a firing record to resolved, even if the column already
contains a timestamp. Without a resolved alert, the exact source clear time is
unavailable. Add a repository unit test that asserts the generated `UPDATE`
assigns the detection time unconditionally, so a nonnull provisional timestamp
cannot be retained. Checking only the bound time would miss the current `CASE
WHEN alarm_cleared_time IS NULL` behavior. A resolved webhook or API alert that
supplies `endsAt` still uses that value through the normal upsert.

**Resurrection problem and suppression (M-13).**
`alarm_event_record` is a projection continuously reconciled from Alertmanager
(`UpsertAlarmEventCaaSRecord` / `ResolveStaleAlarmEventCaaSRecord`), with upsert
conflict key `(fingerprint, alarm_raised_time)`. Hard-deleting an alarm whose
underlying alert is **still firing** (the *acknowledged-active* case) removes the
conflict target, so the next sync re-INSERTs it as a brand-new `NEW` alarm,
losing the acknowledgement and emitting a spurious notification. To honor 3.7.13
without resurrection, purge is split by state:

- **Inactive (resolved) alarms → hard `DELETE`.** Identical to the existing
  retention cleanup (`DeleteResolvedAlarmEventsBefore`), which already deletes
  resolved rows safely: the upstream alert is gone, so a later re-fire is a
  genuinely new alarm (new `alarm_raised_time`). This frees DB storage, matching
  the capacity motivation in 3.7.13 NOTE 1.
- **Acknowledged-active (firing) alarms → soft-purge (the suppression).** Set a
  new `purged` flag instead of deleting. The persisted row *is* the suppression:
  because the row still exists, the next sync's upsert takes the `ON CONFLICT
  DoUpdate` branch (not INSERT), so no spurious `NEW` is emitted and the
  acknowledgement is preserved. The row is excluded from the Alarm List
  (`GET /alarms`; `GET /alarms/{id}` → `404`). The `manage_alarm_event` BEFORE
  trigger sets `should_create_data_change_event := FALSE` when `NEW.purged`,
  preventing new outbox entries; snapshots queued before the purge may still
  be delivered. Normal retention reclaims the row after the alert clears and
  the retention period expires.

> **Alternative considered — tombstone table.** A separate
> `alarm_purge_tombstone (fingerprint, alarm_raised_time)` with a `NOT EXISTS`
> guard on the upsert insert and TTL-based reaping. Rejected for the initial
> implementation: it adds hot-path complexity and a TTL heuristic, and a live
> firing alert cannot have its storage reclaimed anyway (it would be resent), so
> soft-purge is both simpler and more honest about what is reclaimable.

##### 5.2.2.3 Async task model

The task model follows v13 §§3.3.4.7–3.3.4.9:

1. `PurgeAlarms` handler validates the body (at least one selector present;
   `endWindowTime` required when `purgeConditions` is set; start cannot be later
   than end).
   Invalid requests return `400` before task creation. For valid requests, it
   atomically creates a `task_operation` row in state `PROCESSING`, starts a
   background worker, and returns `202` with
   `Location: {baseURL}/taskOperations/{id}`.
2. **Worker** runs under `AlarmsServer.Wg` (graceful-shutdown drain) holding a
   **session-scoped advisory lock** `pg_advisory_lock(hash(task_id))` so only one
   replica executes a given task; on success → `COMPLETED`, on error → `FAILED`
   with populated `error`.
3. **Concurrency / 409:** only one purge task may be `PROCESSING` at a time.
   The `UNIQUE` partial index on `(operation) WHERE operation_state =
   'PROCESSING'` enforces this service-wide limit. While a purge is processing,
   every new purge request returns `409 Conflict`, even if it selects unrelated
   alarms. This proposal uses a global serialization policy; spec §3.3.4.7.3.1
   describes an ongoing task on the affected resources as a typical conflict.
4. **Restart recovery:** on startup — and periodically via the retention ticker —
   scan `PROCESSING` tasks and, for each, `pg_try_advisory_lock(hash(task_id))`.
   If acquired, no replica is running it, so **resume** it (purge is idempotent:
   re-deleting/re-flagging by the same criteria is a no-op) then mark
   `COMPLETED`; if the lock is held, a peer owns it, so skip. This avoids marking
   a task `FAILED` while another replica is still running it.
5. **Terminal-state reaping:** remove `task_operation` rows some time after they
   reach a terminal state (permitted by spec §3.3.4.9.1), folded into the
   retention ticker.

**Field selection on `GET /taskOperations` (spec §3.3.4.8.3.2).**
The list endpoint mirrors `GET /alarms` exactly: it reuses the shared
`allFields` / `fields` / `excludeFields` / `filter` query parameters
(`../../common/api/openapi.yaml#/components/parameters/*`) and validates them
with `commonapi.NewFieldOptions(...)` against `TaskOperationInfo{}`. The complex
attribute subject to selection is `operationParams` (the embedded `PurgeRequest`).
Consistent with the current `GET /alarms` implementation, **paging**
(`nextpage_opaque_marker`) and **`exclude_default`** are not implemented — the
spec marks them "should"/conditional, and no existing monitoring list endpoint
supports them. `GET /taskOperations/{id}` returns the full object, including
`error` when the state is `FAILED` (per §3.3.6.2.7, `error` is always present on
individual reads).

**RBAC (DD-004).**
The monitoring `reader-role` already grants `get` on
`/O2ims_infrastructureMonitoring/*` (a wildcard, unlike the enumerated inventory
paths), so both **`GET /taskOperations`** and **`GET /taskOperations/{id}`** are
already covered for readers. A caller with only the `o2ims-maintainer` group
cannot use that reader grant to poll a purge task it created. Grant those two
GET paths to `maintainer-role` as well.
**`POST /alarms/purge`** is *not* covered today: `reader-role`'s wildcard is
`get`-only and `maintainer-role`'s `/alarms/*` rule grants only `patch`. HTTP
`POST` maps to the `create` verb (as `CreateSubscription` does), so a new,
path-specific rule must be added to **`maintainer-role`** (the role that already
owns alarm mutations via `PatchAlarm`):

```yaml
# config/rbac/oran_o2ims_user_roles.yaml — maintainer-role
- nonResourceURLs:
  - /O2ims_infrastructureMonitoring/v2/alarms/purge
  verbs:
  - create
- nonResourceURLs:
  - /O2ims_infrastructureMonitoring/v2/taskOperations
  - /O2ims_infrastructureMonitoring/v2/taskOperations/*
  verbs:
  - get
```

`admin-role` inherits this through role aggregation. No change is needed in
`oran_o2ims_oauth_role_bindings.yaml` (maintainer-role is already bound). In
`openapi.yaml`, annotate `security` as `role:o2ims-admin` and
`role:o2ims-maintainer` for purge (matching `PatchAlarm`). For task-operation
GETs, list `role:o2ims-admin`, `role:o2ims-reader`, and
`role:o2ims-maintainer` so the creator can poll.

##### 5.2.2.4 DB Schema additions: purge + task operations (M-11, M-12, M-13)

**`alarm_event_record`** — add soft-purge state (modify the existing
`000002_create_alarm_event_record_table` baseline in place, per AGENTS.md):

| Column | Type | Nullable | Change |
|--------|------|----------|--------|
| `purged` | BOOLEAN NOT NULL DEFAULT FALSE | NO | **Add** — soft-purge flag for acknowledged-active alarms; hidden from Alarm GETs and suppresses new outbox entries |
| `purged_at` | TIMESTAMPTZ | YES | **Add** — when the row was soft-purged (observability) |

Associated changes: `GET /alarms` and `GET /alarms/{id}` filter `purged = false`;
the upsert `DoUpdate` SET list must **not** reset `purged` or `purged_at`. In the
`manage_alarm_event` BEFORE trigger, set `should_create_data_change_event` to
`FALSE` for `NEW.purged` after the existing event-type logic, before returning
`NEW`, so a later `CLEAR` cannot queue another notification. This prevents new
outbox entries for purged rows.

**`task_operation`** — add to the existing
`000002_create_alarm_event_record_table` baseline in place, alongside the
soft-purge columns above (per AGENTS.md: modify existing baselines, do not add a
new numbered migration file). Put the `CREATE TABLE` and its index in the
`000002` up file and the matching `DROP TABLE` in the `000002` down file. In the
down file, drop both alarm-event triggers before `alarm_event_record`; the
current file drops one afterward. Leave `data_change_event` to the `000001`
down migration, which owns that table.

```sql
CREATE TABLE IF NOT EXISTS task_operation (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    operation          VARCHAR(20) NOT NULL CHECK (operation IN ('PURGE')),
    operation_state    VARCHAR(20) NOT NULL DEFAULT 'PROCESSING'
                         CHECK (operation_state IN ('PROCESSING','COMPLETED','FAILED','ROLLED_BACK')),
    operation_params   JSONB NOT NULL,       -- the originating PurgeRequest
    error              JSONB,                -- ProblemDetails when FAILED
    start_time         TIMESTAMPTZ NOT NULL DEFAULT now(),
    state_entered_time TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- At most one active purge at a time (atomic 409 on concurrent accept)
CREATE UNIQUE INDEX one_active_purge
    ON task_operation ((operation)) WHERE operation_state = 'PROCESSING';
```

Creating a task sets `start_time` and `state_entered_time` as it enters
`PROCESSING`. Each later state transition updates `state_entered_time`; a
transition to `FAILED` writes the `error` object in the same database update.

#### DB Schema: alarm_event_record (M-1, M-9)

Add `object_class` column. Existing columns for reference:

| Column | Type | Nullable | Change |
|--------|------|----------|--------|
| `object_class` | VARCHAR | NO | **Add** — fully qualified class name |

Existing columns `resource_type_id`, `resource_id`, `alarm_definition_id`,
`probable_cause_id` remain unchanged in the DB — the JSON key renames (M-9)
are handled in the OpenAPI spec and serialization layer, not the schema.

#### DB Schema: alarm_subscription_info (M-2, M-10)

| Column | Type | Change |
|--------|------|--------|
| `event_filter` | VARCHAR | **Add** — enum (NEW, CHANGE, CLEAR, ACKNOWLEDGE) |
| `consumer_subscription_id` | UUID → TEXT | **Change column type** from UUID to TEXT in migration. Update Go model (`*uuid.UUID` → `*string`) and OpenAPI schema (remove `format: uuid`). |

#### Version Management (M-7)

> **Spec reference (Section 3.1.8, Table 3.1.6.1.6-1):** The API producer
> SHALL support dedicated URIs for version information. The
> `ApiVersionInformation` type contains:
>
> | Attribute | Type | Card. | Description |
> |-----------|------|-------|-------------|
> | `uriPrefix` | String | 1 | URI prefix in the form `{apiRoot}/{apiName}/{apiMajorVersion}/` |
> | `apiVersions` | Structure | 1..N | Supported versions for this API |
> | `>version` | String | 1 | Version identifier (e.g., `2.2.0`) |
> | `>isDeprecated` | Boolean | 0..1 | Whether the version is deprecated |
> | `>retirementDate` | DateTime | 0..1 | When the deprecated version will be removed (required if isDeprecated=true) |
>
> A deprecated version is still supported but recommended not to be used.
> When a version is no longer supported, it does not appear in the response.
> The `Version` HTTP header field conveys the API version in responses.

> **Implementation note:** The existing alarms service already returns
> `apiVersions` and `uriPrefix` from the discovery URIs. The `Version`
> response header must also be added to all v2 responses. Verify both
> the discovery endpoints and the header in PR 3.

#### Impacted Files

| File | Change | Req |
|------|--------|-----|
| `internal/service/alarms/api/openapi.yaml` | Add `objectClass`, `eventFilter`, PATCH method, v2 paths, field renames | [M-1](#52-gap-assessment), [M-2](#52-gap-assessment), [M-3](#52-gap-assessment), [M-7](#52-gap-assessment), [M-9](#52-gap-assessment) |
| `internal/service/alarms/api/generated/alarms.generated.go` | Regenerated from OpenAPI | All |
| `internal/service/alarms/api/server.go` | New handler: PatchSubscription; update field handling | [M-1](#52-gap-assessment), [M-3](#52-gap-assessment) |
| `internal/service/alarms/internal/db/migrations/000002_*` | Add `object_class` column | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/db/migrations/000003_*` | Add `event_filter` column | [M-2](#52-gap-assessment) |
| `internal/service/alarms/internal/db/models/alarm_event_record.go` | Add ObjectClass field | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/db/models/alarm_subscription.go` | Add EventFilter field | [M-2](#52-gap-assessment) |
| `internal/service/alarms/internal/db/models/converters.go` | Update converters for new fields and v2 naming | [M-1](#52-gap-assessment), [M-9](#52-gap-assessment) |
| `internal/service/alarms/internal/db/repo/` | Subscription update and queries | [M-2](#52-gap-assessment), [M-3](#52-gap-assessment) |
| `internal/service/alarms/internal/alertmanager/converter.go` | Populate objectClass when creating records | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/infrastructure/infrastructure.go` | Expose objectClass in client interface | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/infrastructure/clusterserver.go` | Derive objectClass from resource type | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/infrastructure/resourceserver.go` | Derive objectClass from resource type | [M-1](#52-gap-assessment) |
| `internal/service/alarms/internal/notifier_provider/` | Add objectClass, objectRef, consumerSubscriptionId to notification payload | [M-4](#52-gap-assessment), [M-5](#52-gap-assessment), [M-6](#52-gap-assessment) |
| `config/rbac/oran_o2ims_user_roles.yaml` | Update monitoring endpoint paths for v2 | [M-7](#52-gap-assessment) |
| `config/rbac/oran_o2ims_oauth_role_bindings.yaml` | Update monitoring bindings for v2 | [M-7](#52-gap-assessment) |
| `internal/service/alarms/cmd/serve.go` | Update base path if hardcoded | [M-7](#52-gap-assessment) |
| `internal/service/alarms/api/openapi.yaml` | Add purge and task routes and schemas; allow maintainer to poll tasks; router returns `405` for unsupported methods | [M-11](#52-gap-assessment), [M-12](#52-gap-assessment) |
| `internal/service/alarms/internal/db/migrations/000002_*` | Add `purged`, `purged_at`; suppress new outbox entries for purged rows; correct down-file trigger order | [M-13](#52-gap-assessment) |
| `internal/service/alarms/internal/db/migrations/000002_*` | Add `task_operation` and `one_active_purge` in up; drop the task table in down and leave `data_change_event` to `000001` | [M-11](#52-gap-assessment), [M-12](#52-gap-assessment) |
| `internal/service/alarms/internal/db/models/` | New `TaskOperation` model; `Purged`/`PurgedAt` on `AlarmEventRecord` | [M-11](#52-gap-assessment), [M-13](#52-gap-assessment) |
| `internal/service/alarms/internal/db/repo/` | `PurgeAlarmEventRecords` (hybrid delete/soft-purge, eligibility predicate); task CRUD + state transitions; regenerate mock | [M-11](#52-gap-assessment), [M-12](#52-gap-assessment), [M-13](#52-gap-assessment) |
| `internal/service/alarms/internal/db/repo/alarms_repository.go` | Hide `purged` in both alarm GETs; preserve `purged`/`purged_at` on upsert; replace provisional clear time on stale resolution | [M-11](#52-gap-assessment), [M-13](#52-gap-assessment) |
| `internal/service/alarms/api/server.go` | New handlers: `PurgeAlarms`, `GetTaskOperations`, `GetTaskOperation`; async worker + advisory lock | [M-11](#52-gap-assessment), [M-12](#52-gap-assessment) |
| `internal/service/alarms/serve.go` | Startup restart-recovery + terminal-state reaping of task operations | [M-11](#52-gap-assessment) |
| `config/rbac/oran_o2ims_user_roles.yaml` | Grant maintainer `create` on `/alarms/purge` and `get` on both task routes; reader task GETs use its existing wildcard | [M-11](#52-gap-assessment) |
| `internal/service/alarms/internal/db/repo/alarms_repository_test.go`, `internal/service/alarms/api/server_test.go`, `internal/service/alarms/serve_test.go` | Extend focused unit tests for repository, handler, worker, and recovery behavior | [M-11](#52-gap-assessment), [M-12](#52-gap-assessment), [M-13](#52-gap-assessment) |
| `docs/proposals/o2ims-v13-assets/probable-cause-mapping-review.yaml` (proposed manifest), one payload schema, and deployment configuration | Validate and install the single probable-cause ConfigMap in `oran-o2ims` | [M-14](#52-gap-assessment) |
| Cluster collector and resources alarm listener | Validate the ConfigMap document, map each alert name to one code, write it to the existing definition JSONB field, and build dictionary `probableCauses` (always including `"0"`) | [M-14](#52-gap-assessment) |
| Cluster and resources ConfigMap watchers / REST dictionary caches | Validate watched changes, serialize cluster writes in its collector loop and resources writes with one mutex, retry failures, and invalidate REST caches after successful updates | [M-14](#52-gap-assessment) |
| `internal/service/common/api/openapi.yaml` | Add required `probableCauses` to the shared `AlarmDictionary` schema and define `ProbableCause` and `StandardReference` for Inventory and Cluster responses | [I-3](#32-gap-assessment), [M-14](#52-gap-assessment) |
| `internal/service/alarms/internal/infrastructure/{resourceserver,clusterserver}.go` | Carry the definition's probable-cause code through the existing dictionary lookup | [M-14](#52-gap-assessment) |
| `internal/service/alarms/internal/alertmanager/converter.go` | Set code-derived `probableCauseId`; assign the UUID for `"0"` on any lookup miss (including missing `objectTypeId`) | [M-14](#52-gap-assessment) |
| Alarms cache refresh path + `alarm_event_record` baseline | Refresh lookup maps after catalog changes; reject NULL and zero `probable_cause_id` for every writer | [M-14](#52-gap-assessment) |

---

## 6. Phased Implementation

### Overview

This feature is delivered as a sequence of self-contained pull requests to
minimize disruption, each containing only the logic for that phase. PRs 1–3
(Inventory/Provisioning alignment and the Monitoring non-breaking + v2 breaking
changes) have merged; PR 4 (Purge + Task Operations) and PR 5 (`probableCauseId`
population) remain open.

No v13 changes are **GitOps-breaking** — there are no new CRDs or user-facing
configuration changes. All breaking changes are **REST API consumer-facing**
(SMO-side), affecting the monitoring interface URL path.

### PR Summary

| PR | Title | Type | Interface | Status |
|----|-------|------|-----------|--------|
| PR 1 | Inventory + Provisioning spec alignment | Non-breaking | Inventory, Provisioning | ✅ Merged |
| PR 2 | Monitoring non-breaking additions | Non-breaking | Monitoring | ✅ Merged ([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179)) |
| PR 3 | Monitoring v2 breaking changes | Breaking (API consumers) | Monitoring | ✅ Merged ([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179)) |
| PR 4 | Purge Alarms + Task Operations | Non-breaking (additive endpoints) | Monitoring | ⬜ Open (M-11–M-13) |
| PR 5 | `probableCauseId` population | Non-breaking (additive) | Monitoring, Inventory, Cluster | ⬜ Open (M-14, I-3) |

### PR 1: Inventory + Provisioning Spec Alignment ✅ Merged

| Item | Change |
|------|--------|
| OpenAPI spec info blocks | Update to reference v13 in resources and provisioning specs |
| Deprecated-field deviation | Document in inventory docs that legacy 1.x fields are absent |
| User-guide docs | Update `inventory-api.md` and `cluster-provisioning.md` |

### PR 2: Monitoring Non-Breaking Additions ✅ Merged ([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179))

Added new fields and endpoints while keeping the v1 API path:

| Item | Change |
|------|--------|
| `objectClass` on AlarmEventRecord | Add as optional initially (verify population logic before making mandatory) |
| `eventFilter` on AlarmSubscriptionInfo | Add `eventFilter` alongside existing `filter` (non-breaking) |
| `consumerSubscriptionId` type | Change from UUID to String |
| PATCH `/alarmSubscriptions/{id}` | New method + `AlarmSubscriptionUpdate` type (shipped without ETag / 412 conditional-update support) |
| Alarm Change Notification | Add `objectRef` (root-relative), `objectClass`, `consumerSubscriptionId` |
| DB migrations | New columns (`object_class`, `event_filter`) |
| Test coverage | Unit, envtest, server tests for all new endpoints and fields |

> **Note:** `probableCauseId` population (M-14, I-3) was originally scoped here
> but did **not** ship with the merged PR 2; it is now tracked as its own PR 5.

### PR 3: Monitoring v2 Breaking Changes ✅ Merged ([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179))

| Item | Change |
|------|--------|
| API URL path | Bump from `/v1/` to `/v2/` |
| `objectClass` | Make mandatory on AlarmEventRecord |
| `eventFilter` | Optional on CREATE (spec cardinality M/0..1); always supported but client may omit. Remove `filter` entirely. |
| `filter` removal | Drop `filter` field from schema, model, and DB. |
| RBAC roles | Update monitoring endpoint paths in `oran_o2ims_user_roles.yaml` |
| OAuth bindings | Update monitoring bindings in `oran_o2ims_oauth_role_bindings.yaml` |
| OpenAPI spec version | Update to reference v13 |
| Docs | Update monitoring-related documentation |

### PR 4: Purge Alarms + Task Operations

Self-contained PR adding the async purge capability and its backing task
resources under the current (v2) monitoring path:

| Item | Change |
|------|--------|
| OpenAPI | Add `/alarms/purge` (POST), `/taskOperations` (GET), `/taskOperations/{id}` (GET); `PurgeRequest` + `TaskOperationInfo` schemas; `405` for all other methods. See [Appendix C](#appendix-c-pr-4-openapi-draft-purge--task-operations). |
| DB migrations | `purged`/`purged_at` on `alarm_event_record` plus the new `task_operation` table + `one_active_purge` index, all folded into the existing `000002` baseline (up + down), per AGENTS.md |
| Repo | `PurgeAlarmEventRecords` (hybrid hard-delete inactive / soft-purge acked-active; eligibility predicate per 3.7.13); task CRUD + state transitions |
| Server | `PurgeAlarms` (202 + Location, 409 conflict, validation), `GetTaskOperations`, `GetTaskOperation`; background worker under advisory lock |
| Sync path | Exclude `purged` rows from Alarm List; preserve `purged` across upsert; suppress new outbox entries for purged rows; set detection time when a stale firing alert resolves |
| Lifecycle | Startup restart-recovery (resume orphaned PROCESSING tasks) + terminal-state reaping, folded into the retention ticker |
| RBAC | Grant maintainer POST purge and GET task status; keep reader GET through its existing Monitoring wildcard |
| Unit tests | Follow the existing Ginkgo/Gomega style with `pgxmock` for repository SQL, mocked repositories for server and worker behavior, and `httptest` for HTTP handlers. |
| Envtest | Run `make test-envtest` as a regression check. PR 4 adds no Kubernetes API watches or reconciliation behavior requiring new envtest cases. |

Unit cases cover ID and window eligibility, including the firing ID + window
intersection and `[start, end)` boundaries; invalid windows; hard deletion
versus soft purge; suppression preserved across Alertmanager upsert; and the
stale resolver's unconditional clear-time update. Server cases cover `202`,
`400`, global `409`, and `404` responses. Worker cases cover `COMPLETED` and
`FAILED` states, advisory-lock contention, and restart recovery. These
development checks do not require a deployed operator.

### PR 5: probableCauseId Population

Self-contained M-14 and I-3 work across the Cluster, Inventory, and Monitoring
services. Cluster and resources assign cause codes to catalog definitions; the
alarms service reads those codes from dictionary REST responses and derives
event UUIDs.

| Item | Change |
|------|--------|
| ConfigMap and RBAC | Bundle the one OLM-owned probable-cause ConfigMap. Grant cluster and resources named ConfigMap `list` and `watch` access. |
| Validation and loading | Embed one payload schema, validate the whole document and its code references, and retain the last applied snapshot until an invalid update is corrected. |
| Catalog reconciliation | Reuse the cluster collector loop and share one resources mutex across catalog write paths. Apply ConfigMap code changes in one transaction per service, preserve definition IDs, and retry a failed revision as a whole. Normal rule collection retains per-type writes. See [ConfigMap watches and reconciliation](#5213-configmap-watches-and-reconciliation). |
| Dictionary REST | Extend the shared OpenAPI schema with `probableCauses`, `ProbableCause`, and `StandardReference`; regenerate clients. Build all six dictionary GET responses from persisted codes and the registry, without new Cluster or Inventory columns. |
| Event conversion and database | Cache the code beside each definition ID, derive `probableCauseId` with the fixed code-only UUIDv5 namespace, and use the nonzero Indeterminate UUID on every lookup miss. Tighten the existing alarms database baseline to reject NULL and zero cause IDs. |
| Cache propagation | After REST cache invalidation, request an alarms refresh. Route it into the source's existing `Sync` loop alongside the hourly timer; retain prior maps on failure and retry. See [ConfigMap change propagation](#5214-configmap-change-propagation). |
| Unit tests | Use fake clients, mocked repositories, and `httptest` for validation, conversion, UUID fallback, and transaction rollback. |
| Envtest | Verify ConfigMap LIST/WATCH and reconciliation behavior where fake clients cannot establish API-server event semantics. |

### Ordering Rationale

| Order | Reason |
|-------|--------|
| Inventory/Provisioning first | Trivial changes; clears the backlog early |
| Monitoring non-breaking before breaking | New fields/endpoints available before the URL path changes. `objectClass` verified before making it mandatory. `eventFilter` added alongside `filter` in v1; `filter` removed in PR 3 with the v2 bump. |
| Monitoring v2 cutover (PR 3) | Complete the breaking path and field changes before adding the remaining features to the stable v2 API. |
| Purge/tasks (PR 4) after the v2 bump | Additive endpoints land cleanly on the stabilized v2 path; the suppression touches the Alertmanager sync path, so isolating it in its own PR limits blast radius. Could ship earlier under v1 if prioritized — the endpoints are v1.2.0 features. |
| Probable cause (PR 5) after the v2 bump | Builds on the current Monitoring event API and shared dictionary schema. It is independent of PR 4 and can be implemented separately. |

---

## 7. Verification Plan

### Per-PR Build Verification

| Check | Command | When to Run |
|-------|---------|-------------|
| Code generation | `make generate && make manifests && make bundle` | After API/CRD changes |
| Full CI pipeline | `make ci-job` | Every PR (format, vet, lint, test, envtest, coverage, bundle-check) |
| Envtest | `make test-envtest` | PR 5 ConfigMap LIST/WATCH and reconciliation changes; also run by `make ci-job` |
| Repository end-to-end tests | `make test-e2e` | Controller logic, hardware manager, or provisioning workflow changes |
| Go lint | `make golangci-lint` | Go file changes |
| YAML lint | `make yamllint` | OpenAPI spec changes |
| Markdown lint | `make markdownlint` | Documentation changes |

### Functional Verification (Monitoring)

The checks below describe the already merged Monitoring API work in PRs 2–3.
PR 5's unit and envtest scope is listed above.

| Test | Description |
|------|-------------|
| PATCH subscription | Update callback, eventFilter, consumerSubscriptionId via PATCH |
| objectClass in records | Verify objectClass appears in alarm event records after creation |
| objectClass in notifications | Verify objectClass in Alarm Change Notification payload |
| eventFilter subscription | Create subscription with eventFilter, verify filtering works |
| filter removed in v2 | Verify `filter` field is absent from v2 schema and rejected by the server |
| consumerSubscriptionId | Verify non-UUID strings are accepted |
| v2 URL path | All endpoints accessible under `/v2/` after bump |
| v2 field names | Verify JSON keys use v13 names (objectTypeId, objectId, etc.) |
| Version header | Verify `Version` response header is present on v2 responses |
| Version discovery | Verify `apiVersions` and `uriPrefix` in discovery endpoints reflect v2 after the URL bump |
| Existing flows | Alarm create, acknowledge, clear unaffected by changes |
| RBAC | Verify monitoring roles grant access to v2 paths |

---

## Appendix A: Spec Reference Mapping

| Spec Section | Content | Relevance |
|--------------|---------|-----------|
| 3.1.7 | Security (OAuth scope verification) | RBAC changes when paths move to v2 (M-7) |
| 3.1.8 | Version management | v1/v2 coexistence and API version discovery (M-7) |
| 3.2 | Inventory API definition | Endpoints, data model, notifications |
| 3.2.2 (Table 3.2.2-1) | Inventory API version history | v1.0.0 → v2.0.0 changes |
| 3.2.3 (Table 3.2.3-1) | Inventory REST resources and methods | Mandatory endpoints including performance dictionaries (I-2, out-of-scope note) |
| 3.2.6.2.3 | ResourcePoolInfo type | Deprecated fields: oCloudId, globalLocationId (I-2) |
| 3.3 | Monitoring API definition | Endpoints, data model, notifications |
| 3.3.2 (Table 3.3.2-1) | Monitoring API version history | v1.0.0 → v2.2.0 changes |
| 3.3.3 (Table 3.3.3-1) | Monitoring REST resources and methods | Mandatory endpoints table (M-3) |
| 3.3.4.5 | Alarm Subscription Description | PATCH method (M-3, p106-107) |
| 3.3.6.2.8 | AlarmSubscriptionUpdate type | PATCH body (M-3) |
| 3.3.5 | Alarm Change Notification | objectClass, objectRef, consumerSubscriptionId in notification (M-3, M-5, M-6) |
| 3.3.6.2.2 | AlarmEventRecord type | objectClass field (M-1) |
| 3.3.6.2.3 | AlarmSubscriptionInfo type | eventFilter field (M-2) |
| 3.3.6.3.3.1 | EventFilter enumeration | NEW, CHANGE, CLEAR, ACKNOWLEDGE (M-2) |
| 2.1.3.1.2.5 | Infrastructure Alarm Purge (service model) | Purge operation flow (M-11) |
| 3.3.4.7 | Purge Alarms Task resource | POST `/alarms/purge`, 202 + Location, 409 (M-11) |
| 3.3.4.8 / 3.3.4.9 | Task Operation List / Occurrence | GET `/taskOperations[/{id}]` (M-12) |
| 3.3.6.2.6 | PurgeRequest type | Purge body: alarmRecordId / purgeConditions on alarmClearedTime (M-11) |
| 3.3.6.2.7 | TaskOperationInfo type | Task occurrence representation + operationState (M-12) |
| ORCH-USE-CASES 3.7.13 | Alarm Purge Use Case (id=672, R003-v10.00) | Eligibility: inactive OR acknowledged-active only (M-11, M-13) |
| 3.2.6.2.8 | AlarmDictionary type | Mandatory `probableCauses` list (I-3, M-14) |
| 3.2.6.2.10 | ProbableCause type | probableCauseCode / description / standardReference (M-14) |
| 3.3.6.2.2 | AlarmEventRecord type | `probableCauseId` field population (M-14) |
| [42] 3GPP TS 28.111 / ITU-T X.733 | Fault Management / probable-cause taxonomy | Source enumeration for mapping-table values (M-14) |
| 3.4 | Provisioning API definition | Endpoints, data model |
| 3.4.2 (Table 3.4.2-1) | Provisioning API version history | v1.0.0 → v1.2.0 changes |
| 4 | O-Cloud Alarms dictionary | Out of scope for this feature |
| Annex (Change History) | CR list v11→v13 | Traceability |

---

## Appendix B: Document Version History

| Version | Item | Comment |
|---------|------|---------|
| 1.0 | Initial proposal | Gap analysis across inventory, provisioning, and monitoring interfaces. Included purge/task operations, scope decisions, spec extracts, and impacted files with requirement traceability. |
| 2.0 | Remove purge/tasks | Purge alarms and task operations removed from scope per Brent's decision. |
|     | Close I-2 | Deprecated fields on ResourcePoolInfo: leave absent per team consensus. |
|     | filter vs eventFilter | Added semantic clarification: `filter` is ETSI attribute-based (deprecated), `eventFilter` is typed enum (new). |
| 3.0 | Re-add purge/tasks (PR 4) | Purge Alarms + Task Operations re-scoped in (M-11, M-12, M-13). Eligibility per ORCH-USE-CASES 3.7.13 (inactive OR acknowledged-active). Full compliance via soft-purge suppression to prevent Alertmanager re-sync resurrection; tombstone alternative deferred. |
| 3.1 | Add probableCauseId (M-14, I-3) | Populate `probableCauseId` via an embedded alert-name → probable-cause mapping table (X.733 / 3GPP TS 28.111 values) → `indeterminate` fallback; deterministic UUIDv5 ids; also builds the mandatory dictionary `probableCauses`. expr-classifier deferred. |
| 3.2 | Address CodeRabbit (PR 5196) | Harden M-14: always include `indeterminate` per dictionary; total fallback on any lookup miss incl. missing `objectTypeId`; explicit UUIDv5 contract exposed at both ends; fold mapping version into `AlarmDictionaryVersion` so history stays resolvable. |
| 3.3 | CodeRabbit re-review (PR 5196) | Resolve 2nd-order M-14 findings: global `indeterminate` id (fallback needs no dictionary); append-only dictionary revisions (deterministic id, drop `resource_type_id` constraint, prune) + ConfigMap content-hash version; backfill nil `probable_cause_id`. |
| 3.4 | CodeRabbit 3rd review (PR 5196) | M-14 in the append-only model: records store `alarm_dictionary_id` (resolution + prune of the non-invertible id); reserved fallback dictionary holds `indeterminate`; backfill moved to a new migration that seeds it first. |
| 3.5 | Pivot M-14 to code-only id (PR 5196) | Code-only `probableCauseId = UUIDv5(ns, code)`; `indeterminate` a reserved code in every dictionary. Retires the (impossible, resource-scoped) reserved fallback dictionary, the record dict-id column, revisions, pruning, and backfill. |
| 3.6 | M-14 resolution contract (PR 5196) | Clarify resolution: append-only probable-cause catalog is the authoritative source (codes never removed/repurposed) so historical ids stay resolvable; `indeterminate` is a documented global built-in resolvable without a dictionary. No new machinery. |
| 3.7 | Sync status with merged v13 work (PR 5196) | Address @rauherna review: (1) refresh §5.2 — M-1/M-2/M-4/M-6–M-10 merged in [#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179) (API now v2.2.0, `/v2/` path), M-3 shipped without ETag, M-5 emits root-relative `objectRef`, only M-11–M-14 open; mark PRs 1–3 merged and split M-14 into PR 5. (2) Appendix C targets `/v2/` directly (PR 3 cutover merged). (3) Fold the `task_operation` table + `one_active_purge` index into the existing `000002` baseline per AGENTS.md (drop the `000005` migration). |
| 3.8 | Use one operator-managed ConfigMap for M-14 | Replace the embedded mapping and optional extension with one complete cause registry and one code per alert name. Use code `"0"` as the Indeterminate fallback; describe validation, reload, and cache propagation requirements. |
| 3.9 | Split M-14 configuration into two ConfigMaps | Place the shared cause registry and alert-name mapping in separate operator-supplied ConfigMaps; validate and apply them as a pair, with retry after partial edits and unready startup until a valid pair is available. |
| 3.10 | Version M-14 payloads independently | Give the cause registry and alert mapping separate schemas and independent `schemaVersion` values; retain cross-ConfigMap code validation before applying the pair. |
| 3.11 | Keep services available during an invalid ConfigMap pair | Replace the unready startup policy from 3.9: log the error, retain the persisted catalog, and retry without applying fallback codes or changing Pod readiness. |
| 3.12 | Detail M-14 packaging and reconciliation contract | Document two OLM-owned ConfigMaps, namespaced RBAC in the generated CSV, two embedded schemas, strict validation, empty-map behavior, and per-type reconciliation. |
| 3.13 | Describe M-14 change propagation | Explain why independent refresh timers prevent immediate hot reload, then add the four-stage path from ConfigMap watches to a proposed private alarms refresh endpoint. |
| 3.14 | Clarify M-14 dictionary REST contract | Identify the implementation-defined code field, the required deduplicated per-dictionary cause list, both exposed routes, and the shared OpenAPI types. |
| 3.15 | Accept M-14 historical-resolution limit | Refresh caches without backfilling stored events or replaying notifications; document that older cause IDs may no longer resolve through current dictionaries after mapping changes. |
| 3.16 | Return M-14 to one ConfigMap | Supersede the two-object design in 3.9–3.12: combine the cause registry and alert mappings under one YAML payload and one schema; retain per-type reconciliation and cache propagation. |
| 3.17 | Apply ConfigMap revisions atomically per service | Keep per-type writes for normal rule collection; apply all definition-code changes from one ConfigMap revision in one transaction per service. Replace per-type progress tracking with one applied revision per service. |
| 3.18 | Serialize alarms map publishers | Reuse each source's existing `Sync` goroutine for queued refreshes and hourly fetches so an older result cannot replace a completed refresh. |

---

## Appendix C: PR 4 OpenAPI Draft (Purge + Task Operations)

Draft additions for `internal/service/alarms/api/openapi.yaml`, to be applied
when PR 4 is implemented (followed by `make go-generate`). Conventions match the
existing file: shared parameter `$ref`s, `ProblemDetails` error bodies, and
role-based `security`. The paths use the `/v2/` prefix: PR 3's `v1`→`v2` cutover
([#5179](https://github.com/openshift-kni/oran-o2ims/pull/5179)) has merged, so
`/v2/` is the current monitoring path.

**Design notes:**

- `405` for unsupported methods is not declared explicitly — the router returns
  `405` for undefined methods on a defined path, matching the rest of the file.
- `anyOf` is the closest OpenAPI 3.0 expression of "at least one of
  `alarmRecordId`/`purgeConditions`"; intersection semantics and the
  `endWindowTime`-required and window-ordering rules are enforced in the
  handler. A reversed window returns `400` before task creation.
- `202` carries no body, only the `Location` header (spec §3.3.4.7.3.1).
- `operationParams`/`error` use sibling `$ref` + `description`; if oapi-codegen
  rejects `$ref` siblings, wrap each in `allOf`.

**Paths** (add under `paths:`):

```yaml
  /O2ims_infrastructureMonitoring/v2/alarms/purge:
    post:
      operationId: PurgeAlarms
      summary: Request an asynchronous purge of alarm records
      description: >-
        Purges eligible alarm records from the Alarm List irrespective of the
        retention period. Per O-RAN.WG6.ORCH-USE-CASES clause 3.7.13, only
        inactive (resolved) alarms or acknowledged active alarms are eligible;
        a request naming only ineligible/non-existent records is a no-op success.
        Returns 202 with a Location header to the Task Operation Occurrence to poll.
      security:
      - oauth2:
        - role:o2ims-admin
        - role:o2ims-maintainer
      tags:
      - alarms
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/PurgeRequest'
      responses:
        '202':
          description: Purge request accepted for processing.
          headers:
            Location:
              required: true
              description: URI of the created Task Operation Occurrence resource.
              schema:
                type: string
                format: uri
        '400':
          description: Invalid purge request, including a reversed time window.
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '401':
          description: Unauthorized
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '403':
          description: Forbidden
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '409':
          description: Conflict — a purge task is already processing; only one purge may process at a time, regardless of the alarms selected.
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '500':
          description: Internal server error
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'

  /O2ims_infrastructureMonitoring/v2/taskOperations:
    get:
      operationId: GetTaskOperations
      summary: Retrieve the list of task operation occurrences
      security:
      - oauth2:
        - role:o2ims-admin
        - role:o2ims-reader
        - role:o2ims-maintainer
      tags:
      - taskOperations
      parameters:
      - $ref: '../../common/api/openapi.yaml#/components/parameters/allFields'
      - $ref: '../../common/api/openapi.yaml#/components/parameters/excludeFields'
      - $ref: '../../common/api/openapi.yaml#/components/parameters/fields'
      - $ref: '../../common/api/openapi.yaml#/components/parameters/filter'
      responses:
        '200':
          description: Successful response
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/TaskOperationInfo'
        '400':
          description: Bad request
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '401':
          description: Unauthorized
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '403':
          description: Forbidden
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '500':
          description: Internal server error
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'

  /O2ims_infrastructureMonitoring/v2/taskOperations/{operationOccurrenceId}:
    get:
      operationId: GetTaskOperation
      summary: Retrieve exactly one task operation occurrence
      security:
      - oauth2:
        - role:o2ims-admin
        - role:o2ims-reader
        - role:o2ims-maintainer
      tags:
      - taskOperations
      parameters:
      - in: path
        name: operationOccurrenceId
        required: true
        schema:
          type: string
          format: uuid
        example: 78081d85-5736-4215-afab-772461544e60
      responses:
        '200':
          description: Successful response
          content:
            application/json:
              schema:
                # V13 §3.3.6.2.7 requires operationParams on individual reads;
                # list field selection may omit it.
                allOf:
                - $ref: '#/components/schemas/TaskOperationInfo'
                - type: object
                  required: [operationParams]
        '400':
          description: Bad request
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '401':
          description: Unauthorized
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '403':
          description: Forbidden
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '404':
          description: Task operation occurrence not found
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
        '500':
          description: Internal server error
          content:
            application/problem+json:
              schema:
                $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
```

**Schemas** (add under `components.schemas:`):

```yaml
    PurgeRequest:
      type: object
      description: >-
        Identifies the AlarmEventRecord(s) to purge. At least one of
        alarmRecordId or purgeConditions must be provided; if both are provided,
        the purge conditions are applied only to the listed records
        (intersection). A time window selects only resolved alarms, so it
        excludes an acknowledged firing alarm even if its ID is listed.
      anyOf:
      - required: [alarmRecordId]
      - required: [purgeConditions]
      properties:
        alarmRecordId:
          type: array
          description: AlarmEventRecord IDs to be purged.
          items:
            type: string
            format: uuid
        purgeConditions:
          type: object
          description: >-
            Time window over the alarmClearedTime of the AlarmEventRecord.
            Only resolved alarms match this selector. This implementation uses
            [startWindowTime,
            endWindowTime): the start is inclusive and the end is exclusive.
            A start later than the end is rejected with 400 Bad Request before
            a task is created.
          required:
          - endWindowTime
          properties:
            startWindowTime:
              type: string
              format: date-time
              description: >-
                Inclusive start of the window. If omitted, all cleared alarms
                older than endWindowTime are considered.
            endWindowTime:
              type: string
              format: date-time
              description: >-
                Exclusive end of the window. An alarm cleared exactly at this
                time does not match. If only this is provided, all cleared
                alarms older than this time are considered.

    TaskOperationInfo:
      type: object
      description: Represents a task operation occurrence (e.g., an alarm purge).
      required:
      - id
      - operationState
      - stateEnteredTime
      - startTime
      - operation
      properties:
        id:
          type: string
          format: uuid
          description: Identifier of this task operation occurrence.
        operationState:
          type: string
          description: State of the task operation.
          enum: [PROCESSING, COMPLETED, FAILED, ROLLED_BACK]
        stateEnteredTime:
          type: string
          format: date-time
          description: When the current state was entered.
        startTime:
          type: string
          format: date-time
          description: When the operation started.
        operation:
          type: string
          description: Type of operation represented by this occurrence.
          enum: [PURGE]
        operationParams:
          description: >-
            Input parameters of the triggered operation. For PURGE this is the
            originating PurgeRequest.
          $ref: '#/components/schemas/PurgeRequest'
        error:
          description: Error information; present when operationState is FAILED.
          $ref: '../../common/api/openapi.yaml#/components/schemas/ProblemDetails'
```

**New tag** (add under `tags:`):

```yaml
- name: taskOperations
  description: Asynchronous task operations (alarm purge)
```

---

## Appendix D: Alarm probable-cause mapping review

The [review manifest](o2ims-v13-assets/probable-cause-mapping-review.yaml) proposes one
ConfigMap with `standard` cause-registry and `mapping` alert-name sections.
It replaces the embedded candidate and optional ConfigMap extension. The
current services do not load this ConfigMap yet.

The [CSV evidence ledger](o2ims-v13-assets/probable-cause-mapping-review.csv) records each
observed `(alertName, severity)` pair, its rule expression, and the rationale
for the proposed cause. It is review evidence, not a runtime mapping input.
The [M-14 section](#521-probablecauseid-population-m-14) defines
the ConfigMap format, validation, dictionary REST contract, and change
propagation. The [single payload schema](o2ims-v13-assets/probable-cause-mapping.schema.yaml)
validates the parsed YAML in the review manifest.

### Coverage and review status

The 2026-11-30 collector-input snapshot contains **500 rule rows, 290 distinct
alert/severity pairs, and 268 alert names**. No alert name was assigned
different cause codes across its observed severities, so the ConfigMap's
`mapping` section has one code per alert name. Its `standard` section has
**37 cause codes**, including `"0"`.

Across the 290 observed pairs, the CSV's `mappingAssessment` column marks
**108** as `direct`, **181** as `closest-match`, and **1** as `indeterminate`.
The closest-match pairs cover 174 alert names. Their rationales explain where
the selected nonzero code is a plausible fit but the rule does not establish
that cause directly. The only explicit `"0"` mapping is `Watchdog`. The
ConfigMap retains proposed codes for all 268 names. Other OpenShift versions,
operator updates, and custom rules may introduce more names.

All **290** CSV rows, including `Watchdog`, now have
`reviewStatus=reviewed-rauherna`. This records human review separately from how
directly the rule supports the cause.

### Review workflow

The CSV records evidence classification and human review separately:

| Column and value | Meaning |
| --- | --- |
| `mappingAssessment=direct` | The rule directly supports the proposed nonzero cause. |
| `mappingAssessment=closest-match` | The proposed nonzero code is the closest assessed fit; the rule does not prove that cause directly. |
| `mappingAssessment=indeterminate` | The proposed code is `"0"`; the rule does not establish a more specific cause. |
| `reviewStatus=reviewed-rauherna` | Raúl reviewed the proposed code and rationale; this does not make a closest match direct. |

Before deploying the ConfigMap, assess the closest-match rows against their
rule expressions, summaries, and the cited standard. If a proposed cause
changes, update the CSV's code, description, rationale, and assessment, then
regenerate the ConfigMap. Because the runtime ConfigMap maps by alert name
rather than severity, all observed rows for one alert name must agree on its
code. The same name also uses that code across Cluster and Inventory; distinct
causes require distinct alert names. Editing the evidence CSV alone does not
change runtime behavior.

### Selected mapping assessments

The [3GPP TS 28.111 V18.8.0 Annex B](https://www.etsi.org/deliver/etsi_ts/128100_128199/128111/18.08.00_60/ts_128111v180800p.pdf#page=44)
defines probable causes, but does not assign them to Prometheus alert names.
The CSV records those proposed assignments and their rationale. These examples
show why some nonzero mappings are closest matches:

| Alert name | Proposed code | Review point |
| --- | --- | --- |
| `BaremetalDriveHealth`, `NodeRAIDDiskFailure` | `508` Disk problem | Confirm that a code from the wireless-systems table applies to O-Cloud disks. |
| `BaremetalTemperatureHealth` | `350` Temperature Unacceptable | Sensor health does not prove that the measured temperature is unacceptable. |
| `NodeBondingDegraded`, `NodeRAIDDegraded` | `519` Lost redundancy | Confirm that this code's original taxonomy scope fits these alerts. |
| `DiskBufferUsage` | `343` Resource at or Nearing Capacity | Confirm that its buffer threshold means the resource is nearing capacity. |
| `SimpleContentAccessNotAvailable` | `356` Underlying Resource Unavailable | Verify that the rule establishes an unavailable dependency. |
| `BaremetalStaleMetrics` | `704` Delayed Information | Confirm that a security-alarm cause is suitable for late hardware metrics. |

`Watchdog` uses Indeterminate `"0"` because it is a monitoring heartbeat,
not a fault.
`CollectorHigh403ForbiddenResponseRate` uses `"203"` for its measured error
rate; an HTTP 403 alone does not establish an authentication failure.
