# O2ims_InfrastructurePerformance over ACM Observability

```yaml
title: o2ims-performance
version: "0.1"
authors:
  - @browsell
reviewers:
  - TBD
approvers:
  - TBD
creation-date: 2026-11-05
last-updated: 2026-12-11
change-history: "#appendix-c-document-version-history"
```

**Epic**: CNF-30141
**Specs**:

- O-RAN.WG6.TS.O2IMS-INTERFACE-R005-v13.00, clause 2.1.7 (service definitions)
  and clause 3.7 (`O2ims_InfrastructurePerformance` Service API, version 2.3.0)
- O-RAN.WG6.TS.O-Cloud-IM.0-R005-v08.00 (O-Cloud Information Model, ref [36];
  the R005 model aligned with the v13 interface), clause 4.2.0.4.11–4.2.0.4.24
  (Performance Management information elements, `ORAN.O2ims` namespace)
- O-RAN.WG10.TS.Information Model and Data Models.0-R004 (WG10 IM&DM), clause
  5.2 (`PerformanceMeasureDictionary` / `PerformanceMeasureDefinition`, the
  metric definition; built on 3GPP TS 32.404 and ETSI NFV-IFA027)

---

## Table of Contents

- [1. Executive Summary](#1-executive-summary)
- [Prerequisite](#prerequisite)
- [2. Background](#2-background)
  - [2.1 What the spec requires](#21-what-the-spec-requires)
  - [2.2 What ACM Observability provides](#22-what-acm-observability-provides)
  - [2.3 Hard constraint: do not change ACM Observability](#23-hard-constraint-do-not-change-acm-observability)
- [3. Key Design Decision: Virtual PM Jobs over Thanos](#3-key-design-decision-virtual-pm-jobs-over-thanos)
- [DD-PERF-001: Measured-object identity via objectClass](#dd-perf-001-measured-object-identity-via-objectclass)
- [4. Architecture](#4-architecture)
  - [4.1 Component overview](#41-component-overview)
  - [4.2 Read path (measurement retrieval)](#42-read-path-measurement-retrieval)
  - [4.3 Write path (subscriptions and reporting)](#43-write-path-subscriptions-and-reporting)
- [5. Data Model Mapping](#5-data-model-mapping)
  - [5.1 MeasurementJob](#51-measurementjob)
  - [5.2 The PM Dictionary (metric catalog)](#52-the-pm-dictionary-metric-catalog)
  - [5.3 Resource scope resolution and layered attribution](#53-resource-scope-resolution-and-layered-attribution)
    - [5.3.1 Single source via ACM Thanos](#531-single-source-via-acm-thanos)
  - [5.4 PerformanceServiceConfiguration](#54-performanceserviceconfiguration)
  - [5.5 Subscriptions and PerformanceSubscriptionCriteria](#55-subscriptions-and-performancesubscriptioncriteria)
  - [5.6 State and status model](#56-state-and-status-model)
  - [5.7 Measurement data and report payload (from O-Cloud IM)](#57-measurement-data-and-report-payload-from-o-cloud-im-ref-36)
  - [5.8 Schema reconciliation and the Measurement Mapping Catalog](#58-schema-reconciliation-and-the-measurement-mapping-catalog)
- [6. Semantic Gaps and How We Resolve Them](#6-semantic-gaps-and-how-we-resolve-them)
- [7. Phased Implementation](#7-phased-implementation)
- [8. Verification Plan](#8-verification-plan)
- [9. Spec Coverage and Omissions](#9-spec-coverage-and-omissions)
  - [9.1 Coverage summary](#91-coverage-summary)
    - [9.1.1 MVP scope by clause](#911-mvp-scope-by-clause)
  - [9.2 Material items — design](#92-material-items--design)
  - [9.3 Deferred by explicit choice](#93-deferred-by-explicit-choice)
  - [9.4 Thin / partially covered](#94-thin--partially-covered)
  - [9.5 Not validated by the spike](#95-not-validated-by-the-spike)
  - [9.6 Tier-0 preinstalled PM Jobs (golden set)](#96-tier-0-preinstalled-pm-jobs-golden-set)
- [10. Subscription Implementation (P4)](#10-subscription-implementation-p4)
  - [10.1 Values are delivered only via subscriptions](#101-values-are-delivered-only-via-subscriptions)
  - [10.2 Reuse vs net-new](#102-reuse-vs-net-new)
  - [10.3 The reporter engine](#103-the-reporter-engine)
  - [10.4 Reporting-frequency semantics](#104-reporting-frequency-semantics-the-stateful-part)
  - [10.5 Delivery mechanisms](#105-delivery-mechanisms)
  - [10.6 Persistence and API](#106-persistence-and-api)
  - [10.7 Resilience](#107-resilience)
  - [10.8 Testing](#108-testing)
  - [10.9 Correctness and security](#109-correctness-and-security)
- [Appendix A: REST Resource / Method Coverage](#appendix-a-rest-resource--method-coverage)
- [Appendix B: Files to Create and Modify](#appendix-b-files-to-create-and-modify)
- [Appendix C: Document Version History](#appendix-c-document-version-history)

---

## 1. Executive Summary

This proposal defines how the O-Cloud Manager will implement the
`O2ims_InfrastructurePerformance` Service API (O2IMS v13, clause 3.7, API
version 2.3.0) **using ACM Observability as the sole metrics source, without
changing any ACM Observability fundamentals** (collection, storage, retention,
allowlist, or Thanos topology).

ACM Observability already runs a complete, continuously-running
performance measurement pipeline: managed-cluster collectors scrape Prometheus
and remote-write to a hub-side Thanos stack with long-term object storage,
queryable through a PromQL-compatible endpoint. The O2IMS Performance service
does **not** build a second collection pipeline. Instead it exposes a new
`performance-server` microservice that:

1. Treats every `MeasurementJob` as a **virtual query definition** — persisted
   metadata (scope + measurement selection + interval) that is *evaluated on
   demand* by translating it into PromQL range queries against ACM's Thanos
   Query endpoint. No metrics are copied or re-collected.
2. Publishes a set of **preinstalled PM Jobs** derived from ACM's metrics
   allowlist, so an SMO sees a working inventory of measurements out of the box.
3. Implements **Performance Management Subscriptions** by periodically
   evaluating a subscription's criteria against Thanos and delivering
   `PerformanceMeasurementEventNotification` reports to the subscriber
   callback, reusing the alarms service's existing notifier/subscription
   infrastructure. NOTIFICATION delivery is the first-class mechanism; FILE and
   STREAM are deferred.

This keeps ACM Observability authoritative and untouched while making the
O-Cloud the O2IMS Performance **producer** the SMO talks to.

| Aspect | Decision |
|--------|----------|
| PM Job model | Virtual query definition over Thanos (no re-collection) |
| Metrics source | ACM Observability Thanos Query (PromQL), in-cluster |
| First delivery | NOTIFICATION callback (FILE/STREAM later) |
| Target scope | Full API incl. subscriptions, delivered in phases |
| New service | `performance-server`, modeled on `alarms` |
| API base URL | `/O2ims_infrastructurePerformance/v2` |

---

## Prerequisite

**A healthy, already-configured ACM Observability (MCO) stack is a prerequisite,
and is out of scope for this design.** This includes the custom allowlist
(`observability-metrics-custom-allowlist`) carrying the bare-metal (`baremetal_*`)
and any other non-default metrics the service needs. The Performance service
consumes only the metrics ACM forwards; it does not deploy, configure, or modify
ACM (no allowlist edits), per the do-not-change-ACM constraint
([§2.3](#23-hard-constraint-do-not-change-acm-observability)).

This design also assumes, from the provisioning and attribution model:

- **Only clusters provisioned through O-Cloud Manager** (via `ProvisioningRequest`)
  are in scope — provisioning is what records which physical server each Kubernetes
  node runs on, and without that link the service cannot tie a node's hardware
  metrics back to the right server.
- **The hub's own nodes are not `ClusterResource`s** (local-cluster's NodeCluster
  has no `clusterResourceIds`), so node-level series from `local-cluster` are not
  attributed to a ClusterResource; its `baremetal_*` series still attribute to a
  physical `Resource` through the BMH. The hub's own `NodeCluster`
  (`local-cluster`) is also **out of scope for performance reporting** —
  preinstalled NodeCluster jobs exclude it from their resolved scope (so hub
  aggregates aren't reported, even though an omitted scope otherwise means all of a
  type), while `local-cluster` stays eligible as the *collecting* cluster for the
  physical-server `baremetal_*` measures.
- **`baremetal_*` also requires the ironic-prometheus-exporter enabled**
  (`Provisioning.spec.prometheusExporter.enabled`, off by default) with the BMHs
  still managed by Ironic.

---

## 2. Background

### 2.1 What the spec requires

Clause 3.7 defines a REST API (major version 2) with these resources
(Figure 3.7.3-1):

```text
{apiRoot}/O2ims_infrastructurePerformance/{apiMajorVersion}
  /measurementJobs
    /{measurementJobId}
      /suspend          (POST task)
      /resume           (POST task)
  /performanceServiceConfiguration
  /performanceSubscriptions
    /{performanceSubscriptionId}
```

Operations: query/create/delete/update/suspend/resume Performance Measurement
Jobs; get/set/patch the Performance Service Configuration; and
create/query/delete/update Performance Management Subscriptions. The
`O2ims_InfrastructurePerformance` Service API itself specifies **no
notifications** (clause 3.7.5) — reporting to the SMO is driven entirely
through subscriptions. The full REST/method matrix is in
[Appendix A](#appendix-a-rest-resource--method-coverage).

The core structured types (clause 3.7.6) are `MeasurementJob`,
`MeasurementJobRequest`, `MeasurementJobUpdate`, `MeasurementJobSuspendRequest`,
`PerformanceServiceConfiguration`, `PerformanceSubscriptionData`,
`PerformanceSubscriptionInfo`, `PerformanceSubscriptionCriteria`, and
`PerformanceReportingFrequency`. States are `ACTIVE | SUSPENDED | DEPRECATED`;
statuses are `RUNNING | FAILED | DEGRADED | IDLE | PENDING_DELETE`.

### 2.2 What ACM Observability provides

ACM Observability (the `multicluster-observability-operator`, MCO) deploys into
the `open-cluster-management-observability` namespace and provides exactly the
"Performance Measurement Store" + "preinstalled collection" the spec assumes.

**MVP scope:** this design targets **MCO** (the classic, Thanos-based
`multicluster-observability-operator`) only. The newer **MCOA**
(`multicluster-observability-addon`, the OpenTelemetry-Collector-based path) is
**out of scope** for the MVP — its collection/forwarding model differs and would
need a separate assessment.

MCO provides:

- **Collection** — the observability-endpoint-operator on each managed cluster
  runs a metrics-collector that scrapes OCP Prometheus and remote-writes to the
  hub. Which series are forwarded is governed by the
  `observability-metrics-allowlist` ConfigMap (defaults) and the
  `observability-metrics-custom-allowlist` ConfigMap (operator additions).
- **Storage** — a hub-side Thanos stack (receive / store / compactor / ruler)
  with long-term object storage and its own retention/downsampling policy.
- **Query** — a PromQL-compatible HTTP API. Two access points exist:
  - In-cluster service `observability-thanos-query.open-cluster-management-observability.svc`
    (Thanos Querier, PromQL `/api/v1/query`, `/api/v1/query_range`,
    `/api/v1/series`, `/api/v1/labels`). **This is the endpoint we use.**
  - External RBAC-enforcing route/service `rbac-query-proxy`, which fronts the
    querier and injects per-tenant cluster filtering. **Not used** — see
    [query-access decision](#query-access-in-cluster-thanos-querier) below.

Series carry labels that identify scope — notably `cluster` /
`clusterID` (managed cluster), `node`, `namespace`, `instance`, `pod`, etc. —
which is what lets us resolve an O2IMS resource scope to a Thanos selector.

> The **alarms** service already integrates non-invasively with ACM
> Observability by merging an O-RAN receiver into the existing `alertmanager-config`
> secret in `open-cluster-management-observability`
> (`internal/service/alarms/internal/alertmanager/config.go`, using
> `ctlrutils.OpenClusterManagementObservabilityNamespace`). The Performance
> service follows the same "read/augment, never restructure" philosophy, reading
> metrics from Thanos Query (it does not push to or modify Alertmanager).

### 2.3 Hard constraint: do not change ACM Observability

The design must not alter ACM Observability fundamentals. Concretely, the
Performance service **must not**:

- change the metrics-collector scrape/collection interval,
- add to or require edits of the metrics allowlist for correctness,
- change Thanos retention, downsampling, or storage topology,
- deploy a parallel Prometheus/Thanos, or remote-write/duplicate ACM's TSDB.

Everything the Performance service needs is obtained **read-only** from Thanos
Query plus read-only reads of ACM ConfigMaps (allowlist) and the
`MultiClusterObservability` CR (for the effective collection interval);
availability is polled via the Thanos Service. The consequences of
this constraint are called out explicitly in
[Section 6](#6-semantic-gaps-and-how-we-resolve-them).

---

## 3. Key Design Decision: Virtual PM Jobs over Thanos

A spec `MeasurementJob` is a long-lived entity that "collects measurements at a
collection interval and stores them in the Performance Measurement Store." ACM
already does the collecting and storing. Rebuilding that inside the O-Cloud
Manager would mean copying/downsampling ACM's metrics into our own Postgres —
duplicating the TSDB, re-implementing a collection pipeline, and owning
retention we promised not to change.

**Decision: a `MeasurementJob` is a *virtual* query definition.** We persist
only the job's *definition and lifecycle metadata* in the `performance`
Postgres database; the measurements themselves are never stored by us. When a
job's measurements are needed (a report tick, or a future direct read), we
translate the job definition into PromQL and evaluate it against ACM Thanos
Query at that moment.

This reinterprets two spec fields, which we document as behavioral contracts:

- **`collectionInterval`** — with virtual jobs there is no collection we
  control; ACM's collection interval is set by MCO
  (`observabilityAddonSpec.interval`, default 300s) and is **configurable**, so
  the service **reads the effective value** (read-only, from the
  `MultiClusterObservability` CR) rather than assuming a fixed one — a hub
  configured with a non-default interval is handled. We treat `collectionInterval`
  as the **evaluation/report resolution** (the PromQL `step` and the reporting
  cadence floor), validated against a **floor equal to ACM's effective (read)
  collection interval**; requests below the floor are rejected (400) with a
  `ProblemDetails` explaining the minimum, mirroring the spec's
  "reportInterval lower than the service can provide → error" rule
  (clause 3.7.6.2.8). The floor is re-applied at **evaluation time**, not only at
  create/patch: the reporter reads the current effective ACM interval before each
  evaluation, and if a stored job's `collectionInterval` (or a subscription's
  `reportInterval`) is now **below a raised** floor, the query `step` is clamped up
  to the current floor and the job is marked **DEGRADED** — never left with a
  sub-floor step that silently yields sparse/no data.
- **`measuredResources` / `collectedMeasurements` / `qualifiedResourceTypes`**
  — these are *derived* read-only outputs (the spec already says so for
  `qualifiedResourceTypes` and `measuredResources`). `measuredResources` is
  computed by resolving `resourceScopeCriteria` against the inventory at query
  time; `collectedMeasurements` is projected from the Thanos result set rather
  than read from a local store.

Trade-off accepted: We rely on ACM/Thanos availability for every read, and we
cannot serve measurements for windows ACM did not retain. Both are acceptable
because ACM *is* the Performance Measurement Store by design. See
[Section 6](#6-semantic-gaps-and-how-we-resolve-them).

---

## DD-PERF-001: Measured-object identity via objectClass

A `MeasuredResource` in the spec is identified by `resourceId` / `resourceTypeId`,
which name an **inventory `Resource`** (`O2ims_InfrastructureInventory`, interface
clause 3.7.6.2 / O-Cloud IM 4.2.0.4). But a performance measure's owning object is
often a **`ClusterResource`** or **`NodeCluster`**, which live in the
**`O2ims_InfrastructureCluster`** namespace — `resourceId` cannot name them. The
alarms service already solved the identical cross-namespace problem for
`AlarmEventRecord` with a namespace-agnostic triple
(`objectClass` + `objectId` + `objectTypeId`), where `objectClass` is the
fully-qualified class (e.g. `oran.o2ims.cluster.NodeCluster`,
`oran.o2ims.resource.Resource`); this was also raised in review (PR 5313,
alegacy — "a generic `objectId` like we suggested for the alarms").

**Decision:** the Performance service identifies the measured object the same way.
Every `MeasuredResource` / `PerformanceMeasurementRecord` carries, and the service
populates, **`objectClass` + `objectId` + `objectTypeId`**, with `objectClass` ∈
{`oran.o2ims.resource.Resource`, `oran.o2ims.cluster.ClusterResource`,
`oran.o2ims.cluster.NodeCluster`}. The spec's `resourceId` / `resourceTypeId` are
**retained in the schema** (defined optional/nullable in our `openapi.yaml`) for
shape-compatibility but **left unset** — `objectClass`/`objectId`/`objectTypeId`
are authoritative, and consumers must read `objectClass` to resolve the id against
the correct server. This is a deliberate deviation from the spec's `resources`
binding, consistent with the alarms precedent, and is catalogued in
[§9.3](#93-deferred-by-explicit-choice).

---

## 4. Architecture

### 4.1 Component overview

A new `performance-server` microservice (one more subcommand of the existing
multi-service binary), deployed on the hub by the inventory controller exactly
like `alarms-server`:

```text
                SMO / API consumer
                        │  O2 (HTTPS, OAuth)
                        ▼
        ┌───────────────────────────────────────┐
        │          performance-server            │
        │  (generated OpenAPI strict handlers)   │
        │                                        │
        │  ├─ Job registry  ── Postgres          │   job defs, state,
        │  │   (performance DB)                   │   subscriptions, outbox
        │  ├─ Measurement Mapping Catalog ────────┼──► ACM allowlist + Thanos
        │  │   (dictionary generator + policy)    │      metadata (read-only, §5.8)
        │  ├─ Thanos query client ───────────────┼──► observability-thanos-query
        │  │   (PromQL translate + evaluate)      │      .open-cluster-management-
        │  ├─ Resource-scope resolver ───────────┼──► resource-server (inventory)
        │  └─ Reporter (notifier) ───────────────┼──► subscriber callbacks
        └───────────────────────────────────────┘
                        ▲
                        │ read-only
          ACM Observability (unchanged):
          allowlist ConfigMaps, Thanos stack, object storage
```

Reused wholesale from `internal/service/common` and the alarms template: cobra
cmd wiring, OpenAPI codegen, the Postgres pool/migration framework, the
service-config retention-cleanup pattern, the generic notifier engine, the PG
LISTEN/NOTIFY listener, OAuth auth middleware, and the metrics endpoint. The
net-new pieces are the **Measurement Mapping Catalog** (dictionary generator +
mapping-policy file, [5.8](#58-schema-reconciliation-and-the-measurement-mapping-catalog)) —
the largest new component — the **Thanos query client + PromQL translation**,
the **resource-scope resolver**, and the **subscription reporter** loop.

### 4.2 Read path (measurement retrieval)

1. Resolve `resourceScopeCriteria` (key/value pairs) to a set of O2IMS
   inventory Resources via the resource-server, then to Thanos label matchers
   (e.g. `{cluster="...", node="..."}`). See [5.3](#53-resource-scope-resolution-and-layered-attribution).
2. Resolve `measurementSelectionCriteria` to PromQL metric name(s) via the PM
   Dictionary ([5.2](#52-the-pm-dictionary-metric-catalog)).
3. Partition the resolved scope by collecting cluster and verified source
   binding. Issue a separate Thanos `query_range` with `step = collectionInterval`
   for each partition over its verified time coverage; map each validated
   series+sample into the spec's measurement representation
   (`collectedMeasurements`). The fixed-calculation CPU definitions instead
   require marker-preserving StoreAPI reads as described in
   [5.8.4](#584-translation), so provenance and stale-boundary checks use one
   consistent source history.
4. Health of the evaluation feeds `status`
   (`RUNNING`/`DEGRADED`/`FAILED`, [5.6](#56-state-and-status-model)).

#### Query access: in-cluster Thanos Querier

**Decision: The Performance service queries the in-cluster
`observability-thanos-query.open-cluster-management-observability.svc` Thanos
Querier directly, and does not route through `rbac-query-proxy`.** Rationale:

- **Authorization is already enforced at our own API boundary.** The O-Cloud
  Manager authenticates the SMO via OAuth and authorizes it via the shared
  authenticator/authorizer (OIDC groups → Kubernetes RBAC via
  `SubjectAccessReview`, per **DD-003**). The performance-server is a single
  trusted O2IMS producer applying O2IMS-level authz — it does not need Thanos
  to re-filter per tenant. `rbac-query-proxy`'s per-user cluster filtering
  targets a different consumer model (individual OCP users via the console).
- **Simplicity and performance** — one in-cluster hop over the service network,
  no extra proxy, no mTLS/route dependency, no duplicated authz layer.
- **No ACM change** — we only *read* an existing service; nothing in ACM
  Observability is reconfigured.

Scope narrowing that a tenant proxy would otherwise do is instead applied by
**our** resource-scope resolver ([5.3](#53-resource-scope-resolution-and-layered-attribution)): a job
or subscription only ever queries the Thanos label matchers derived from its
resolved inventory scope, so results are bounded by the request, not by the
querier's global visibility. The server obtains the in-cluster k8s client and
any audience-scoped tokens via `internal/service/common/clients`.

### 4.3 Write path (subscriptions and reporting)

Subscriptions reuse the alarms notifier architecture (`common/notifier` +
per-service `notifier_provider` adapters + `listener` + outbox table):

1. `POST /performanceSubscriptions` persists a `PerformanceSubscriptionInfo`
   (criteria + `reportDeliveryMechanism` + `measurementReportingFrequency`).
2. A **reporter** goroutine schedules per-subscription ticks from
   `measurementReportingFrequency` (`subscriptionMode` TARGET_DEFINED /
   ON_CHANGE / SAMPLE, `reportInterval`, `suppressRedundant`,
   `heartbeatInterval`).
3. On each tick the reporter evaluates the subscription's
   `PerformanceSubscriptionCriteria` against Thanos (read path above), assembles
   a nested `PerformanceMeasurementReport`
   (Report → JobReport → ResourceReport → MeasurementValue, see
   [5.7](#57-measurement-data-and-report-payload-from-o-cloud-im-ref-36)), and
   enqueues it to the outbox; the notifier POSTs it to the subscriber
   `callback`.
4. `suppressRedundant`/ON_CHANGE are implemented by comparing against the last
   reported sample per series and honoring `heartbeatInterval`.

`reportDeliveryMechanism = NOTIFICATION` is implemented first. `FILE`
(generate file + FileReady notification + `remoteFileLocation` push) and
`STREAM` (persistent GPB session) are deferred; the server advertises only the
mechanisms it supports and rejects others with a clear `ProblemDetails`.

---

## 5. Data Model Mapping

### 5.1 MeasurementJob

| Spec attribute | Source / mapping |
|----------------|------------------|
| `performanceMeasurementJobId` | IMS-assigned UUID (our DB primary key) |
| `consumerPerformanceJobId` | stored verbatim from request |
| `state` | lifecycle field in DB (`ACTIVE`/`SUSPENDED`/`DEPRECATED`) |
| `status` | derived from last Thanos evaluation + ACM health |
| `collectionInterval` | stored; reinterpreted as eval/report resolution with floor (Section 3) |
| `resourceScopeCriteria` | stored; resolved to Thanos matchers at eval time |
| `measurementSelectionCriteria` | stored; resolved via PM Dictionary |
| `preinstalledJob` | `true` for allowlist-derived jobs, `false` for SMO-created |
| `qualifiedResourceTypes` | derived from resolved scope (inventory ResourceTypes) |
| `measuredResources` | derived: inventory Resources matching scope |
| `collectedMeasurements` | derived: projected from Thanos result set |
| `extensions` | stored key/value map |

### 5.2 The PM Dictionary (metric catalog)

Per the O-Cloud Information Model (ref [36], clause 4.2.0.4), the "PM
Dictionary" is formally the WG10 `PerformanceMeasureDictionary`, **linked per
`ResourceType`** through `ResourceType.performanceDictionaryId` (a UUID, or
`null` if that resource type exposes no measurements). Each dictionary entry is
a `MeasurementDefinition` identified by a `performanceMeasureName` (string) and
`performanceMeasurementId` (unsigned integer). A `MeasurementJob`'s
`measurementSelectionCriteria` selects definitions (the IM example uses keys
`measurementGroup` + `measurementName`); `resourceScopeCriteria` selects
resources (example key `resourceTypeId`).

In the ACM-backed realization we reconcile this with ACM's available series:

- The dictionary **ships with the operator as versioned data** (not code): a
  curated `MeasurementDefinition` set per `ResourceType` — units, collection
  methods, descriptions, PromQL templates, and **stable `performanceMeasureId`s** —
  authored offline by the generator plus a mapping-policy file
  ([5.8.5](#585-building-the-catalog-at-scale)). It is **not** synthesized from the
  running cluster at runtime (ACM's `observability-thanos-query` returns an empty
  `/api/v1/metadata`, and most Tier-0 sources are recording rules with no metadata
  anyway).
- At **startup** the service reads ACM's allowlist ConfigMaps
  (`observability-metrics-allowlist` + `observability-metrics-custom-allowlist`)
  read-only and **filters** the shipped dictionary against them. A definition whose
  source metric is **absent from the allowlist** is **not advertised** (dropped). A
  definition that **is** allowlisted — so it stays advertised — but returns no data
  from Thanos at evaluation is reported **DATA_UNAVAILABLE** for that evaluation
  (advertised does not guarantee data). A definition whose **only read path is the
  deferred raw-read path** (`availability: REQUIRES_VERIFIED_SOURCE_CALCULATION` —
  the `recordingRuleRequirement.sourceBinding` container-CPU measures,
  [§5.8.4](#584-translation) / [§9.3](#93-deferred-by-explicit-choice)) is
  **excluded from the MVP advertised set** even if its source is allowlisted, since
  the MVP cannot evaluate it; it is re-included once that path ships. Each qualified
  `ResourceType` exposes its
  dictionary (with a stable `performanceDictionaryId`) through the per-type
  **`performanceDictionary` discovery endpoints**
  ([Appendix A](#appendix-a-rest-resource--method-coverage)), so an SMO can resolve
  the measure names/IDs it needs for `measurementSelectionCriteria`. Where a
  `ResourceType` is already linked to a WG10 dictionary, the shipped names align to
  it rather than inventing new ones.

This catalog backs `measurementSelectionCriteria` validation and PromQL
translation, defines the **preinstalled PM Jobs** published at boot, and its
**advertised subset is re-filtered** by watching the ConfigMaps (no writes — we
never edit the allowlist; the shipped dictionary data itself is versioned).
How the catalog is structured, generated at scale, and kept compliant is
detailed in [5.8](#58-schema-reconciliation-and-the-measurement-mapping-catalog).

**The allowlist governs coverage** (spike-confirmed,
[perf-spike-findings.md](perf-spike-findings.md)). ACM's
allowlist is a curated subset of node-exporter, not the full set, and it often
forwards **recording rules instead of raw counters**. Observed consequences:

- Core node metrics are present out of the box (CPU, memory, filesystem) plus
  `kube_node_*` and the `instance:node_*:rate1m` recording rules.
- **Network** is covered via the `instance:node_network_*:rate1m` recording
  rules; the raw `node_network_*_bytes_total` counters are intentionally not
  forwarded — so network measures map to the rules, no allowlist change needed.
- **Disk I/O** is covered via the default-forwarded
  `instance_device:node_disk_io_time_seconds:rate1m` recording rule (only the raw
  `node_disk_*` counters are absent — as with network), so no allowlist change is
  needed.
- **Hardware** (`baremetal_*`) is **not** in the default allowlist; enabling it is
  a prerequisite ([Prerequisite](#prerequisite)). We serve what ACM forwards.

### 5.3 Resource scope resolution and layered attribution

`resourceScopeCriteria` keys reference the owning object across namespaces (see
the **Scope contract** below), not inventory attributes alone. Resolving them to
Thanos series is more than a label lookup, because a performance measurement
attaches to a **layered stack of distinct entities**, not a single resource:

- **`Resource`** (resource-server, `O2ims_InfrastructureInventory`) — the
  **physical server** (bare-metal host, from the BMH; `resourceClass=COMPUTE`,
  `resourceKind=PHYSICAL`).
- **`ClusterResource`** (cluster-server, `O2ims_InfrastructureCluster`) — the
  **Kubernetes node** (the OS/kubelet running on that server, from the Agent).
  It carries `Name = hostname` and `NodeClusterName = cluster`, and links to its
  host via **`ClusterResource.ResourceID → Resource`** (the hosting edge).

A bare-metal server maps **1:1** to a Kubernetes node (`ClusterResource`); there
is no virtualized/VM-node case. Each metric belongs to **exactly one** owning
layer, chosen by **what it measures, not who scraped it** — all series arrive
through a **single query source, ACM Observability Thanos** (see
[5.3.1](#531-single-source-via-acm-thanos)):

| Metric class | Producer → how it reaches ACM Thanos | Owner (`objectClass`) | Join label(s) |
|---|---|---|---|
| Server hardware — `baremetal_*` (thermal/fan/power/drive) + node-exporter sensors (`node_hwmon_*`, `node_edac_*`, RAPL, DMI) | ironic + node-exporter | `oran.o2ims.resource.Resource` | `node_name`→BMH, or `(cluster,instance)`→hosting edge |
| Node / OS view — CPU, memory, logical FS, network, load, page faults, kubelet | node-exporter / kube-state / kubelet → spoke collector → Thanos | `ClusterResource` (`oran.o2ims.cluster.ClusterResource`) | `(cluster, instance)` |
| Cluster aggregate — `cluster:*` recording rules | spoke collector → Thanos | `NodeCluster` (`oran.o2ims.cluster.NodeCluster`) | `cluster` |

**Single owner, not dual attribution.** node-exporter is a *producer*, not an
owning layer: it runs in the node's OS but reports two kinds of thing. OS/node
measurements (CPU, memory, logical filesystems, network, load) belong to the
**`ClusterResource`**. Hardware measurements it happens to read through the OS
(`node_hwmon_temp_celsius`, EDAC ECC errors, RAPL power) are properties of the
**physical `Resource`** — the same physical thing as the Redfish `baremetal_*`
series, just a second source — so they are owned by `Resource`, not the node. The
mapping-policy ([5.8.5](#585-building-the-catalog-at-scale)) assigns each metric
to its single owning layer; there is no dual attachment.

**Resolver.** The resolver queries the inventory upstreams (resource-server and
cluster-server) via the shared
`internal/service/common/clients/{clusterserver,resourceserver}` clients — the
same way §4.2 obtains its clients, since the alarms `internal/infrastructure`
wrapper is alarms-internal and not importable from another service. It resolves
entities and walks the `ClusterResource.ResourceID` hosting edge (used to resolve
a Resource-owned node-exporter metric to its physical `Resource`, not for dual
attribution). Given a job's `resourceScopeCriteria`, it (1) selects the target
ResourceType(s), (2) resolves matching entities, (3) maps each to its Thanos
identity labels, and (4) emits records identifying the **single owning object** by
**`objectClass` + `objectId` + `objectTypeId`** (the spec's `resourceId` /
`resourceTypeId` are retained in the schema but left unset — see
[5.7](#57-measurement-data-and-report-payload-from-o-cloud-im-ref-36)). An
empty/match-nothing scope yields an empty result, not an error.

**Scope contract.** `resourceScopeCriteria` is a set of key/value filters.
Selection is **namespace-aware**, mirroring the output identity of
[DD-PERF-001](#dd-perf-001-measured-object-identity-via-objectclass) on the input
side: **`objectClass`** (the FQN — `oran.o2ims.resource.Resource`,
`oran.o2ims.cluster.ClusterResource`, or `oran.o2ims.cluster.NodeCluster`) selects
the owning layer, and the scope is narrowed by the **namespace-appropriate UUID**
(all are UUIDs, not names):

| `objectClass` | type-level key | instance-level key |
|---|---|---|
| `oran.o2ims.resource.Resource` | `resourceTypeId` | `resourceId` (or `resourcePoolId` for a pool) |
| `oran.o2ims.cluster.ClusterResource` | `clusterResourceTypeId` | `clusterResourceId` |
| `oran.o2ims.cluster.NodeCluster` | `nodeClusterTypeId` | `nodeClusterId` |

Keys combine with AND; an omitted id means **all instances of that
`objectClass`** (the common case for the preinstalled jobs,
[9.6](#96-tier-0-preinstalled-pm-jobs-golden-set)). Using `objectClass`-keyed
selection (rather than the spec's inventory-only `resources` keys) is the same
deliberate deviation as DD-PERF-001. The selection is bounded, not unbounded: the
resolver always expands a scope to an **explicit set of Thanos label matchers** by
enumerating the matched entities, so a query is never issued without concrete
matchers. Scope stays flexible (one cluster, several, or all); a report is sized by
its result, so small all-cluster queries return one normal report. Only a
*per-node* measure scoped across the whole fleet can produce an oversized report —
an automatic cap/split for that is deferred post-MVP
([§9.3](#93-deferred-by-explicit-choice)).

Identity labels, as confirmed by the feasibility spike
([perf-spike-findings.md](perf-spike-findings.md)):

- **Node / overlap layer:** node-exporter series carry **`instance` = node FQDN**
  and a **`cluster`** label, but **no `node` label** (and `kube_node_info` is not
  forwarded). The FQDN equals the Agent `hostname` = `ClusterResource.Name`, so
  the join key is **`(cluster, instance)`** — direct string match, no
  correspondence table. (Consequently PromQL recipes and aggregations group by
  **`instance`, not `node`**.)
- **Server / hardware layer:** `metal3-ironic-prometheus-exporter` series
  (`baremetal_*` — `temp_cpu_celsius`, `temp_systemboard_celsius`, `fan_status`,
  `power_status`, `drive_status`, …; all GAUGE/status) carry
  `node_name` = `<bmh-namespace>~<bmh-name>` plus `redfish_system_uuid` /
  `node_uuid` / `managed_cluster` (the `instance` label is just the exporter
  endpoint). The join is **`node_name` → BareMetalHost → `bmh.UID` → physical
  `Resource`** (or via `redfish_system_uuid`). Spike-confirmed; the `ironic_*`
  provisioning-operational metrics are excluded.

**Cross-layer bridging (spike-confirmed).** The hardware layer and the OS/node
layer share **no common label** — a server's BMH name (e.g. `xr8720txdg60`)
differs from its OS hostname (e.g. `cnfdg60`). Node↔server can therefore only be
correlated **through the inventory** (`ClusterResource.ResourceID` hosting edge),
never by matching Prometheus labels across layers — which is exactly why the
resolver routes through the inventory rather than joining series directly.

#### 5.3.1 Single source via ACM Thanos

All layers are queried from the **one** ACM endpoint
(`observability-thanos-query`), because ACM Observability already aggregates the
hub itself as the `local-cluster` managed cluster. Hardware telemetry from the
`metal3-ironic-prometheus-exporter` (a **sidecar in the metal3 pod**,
`openshift-machine-api`, scraped into the hub's Prometheus via its ServiceMonitor)
is federated by the hub's `local-cluster` collector and, once added to the
`observability-metrics-custom-allowlist`, lands in ACM Thanos tagged
`cluster=local-cluster` — exactly like node metrics. So the Performance service
keeps a single query client, one auth model, and one identity model for all
layers.

A dual-source variant — querying the hub's `thanos-querier.openshift-monitoring`
directly for hardware (bearer token + `cluster-monitoring-view`) — is kept only
as a **fallback** for deployments that deliberately keep hardware telemetry out
of ACM to avoid the added data volume.

### 5.4 PerformanceServiceConfiguration

`PerformanceServiceConfiguration.retentionPeriod` is the sharp edge of the
"don't change ACM" constraint: real retention is owned by Thanos and we will
not change it. We will:

- persist `retentionPeriod` using the **same serviceconfig pattern as alarms**
  (`internal/service/alarms/internal/serviceconfig`, a single config row +
  periodic cleanup), and
- **clamp its effective meaning to ACM's actual Thanos retention**: GET returns
  the configured value but the service never serves/claims data beyond what ACM
  retains, and PUT/PATCH validate against a minimum (as alarms does with
  `minRetentionPeriod`). The `extensions` map carries any implementation
  tailoring.

This is documented as a behavioral note in the OpenAPI `description` so
consumers understand retention is bounded by the underlying store.

### 5.5 Subscriptions and PerformanceSubscriptionCriteria

`PerformanceSubscriptionCriteria` (`jobCriteria`, `resourceTypeCriteria`,
`resourceCriteria`, `measurementCriteria`; AND-combined when multiple present)
is stored and evaluated by the reporter. `jobCriteria` references existing
(virtual) jobs; `resource*Criteria` reuse the scope resolver; `measurementCriteria`
reuse the PM Dictionary. `PerformanceReportingFrequency` drives the reporter
cadence as in [4.3](#43-write-path-subscriptions-and-reporting).

### 5.6 State and status model

- **State** (`ACTIVE`/`SUSPENDED`/`DEPRECATED`): owned by us.
  - `suspend` → stop evaluating/reporting the job and mark `SUSPENDED`
    (`status: IDLE`). Note: ACM keeps collecting underneath — suspend only
    pauses *our* reporting, which we document.
  - `resume` → back to `ACTIVE` (only from `SUSPENDED`).
  - `delete` → `DEPRECATED` until retention elapses, then purged
    (`status: PENDING_DELETE`), matching the spec's deprecation semantics.
    Preinstalled jobs cannot be deleted/updated/suspended (403).
- **Status** (`RUNNING`/`FAILED`/`DEGRADED`/`IDLE`/`PENDING_DELETE`): derived
  from the most recent Thanos evaluation — `RUNNING` when queries succeed and
  return data, `DEGRADED` on partial series/partial cluster coverage, `FAILED`
  when Thanos is unreachable or the managed-cluster collector is reporting no
  data, `IDLE` when `SUSPENDED`, `PENDING_DELETE` when `DEPRECATED`. The IM ties
  status to state as a constraint (status ∈ {RUNNING,FAILED,DEGRADED} ⟺ ACTIVE;
  IDLE ⟺ SUSPENDED; PENDING_DELETE ⟺ DEPRECATED), which we enforce.

### 5.7 Measurement data and report payload (from O-Cloud IM, ref [36])

The interface spec (clause 3.7) defers the measurement-value schemas to the
O-Cloud Information Model. The relevant types and their mapping to Thanos:

- **`PerformanceMeasurementRecord`** (IM 4.2.0.4.12) — a single collected
  sample: `performanceMeasurementJobId`, the measured-object identity,
  `performanceMeasurementDefinitionId`, `timeStamp`, `measurementValue` (Any),
  and **`isSuspect`** (boolean; "anomalous behaviour detected on the resource
  during the last collection interval"). **Measured-object identity:** we identify
  the owning object with **`objectClass` + `objectId` + `objectTypeId`** (the
  namespace-agnostic model the alarms service already uses,
  [DD-PERF-001](#dd-perf-001-measured-object-identity-via-objectclass));
  the spec's `resourceId` / `resourceTypeId` are retained in the schema but left
  unset, because they can only name inventory `Resource`s and most measures own a
  cluster-server `ClusterResource`/`NodeCluster` ([5.3](#53-resource-scope-resolution-and-layered-attribution)).
  We **project each Thanos sample** into this shape at query time: `timeStamp` ←
  sample time, `measurementValue` ← sample value, `objectClass`/`objectId`/
  `objectTypeId` ← reverse-mapped from series labels, and
  `performanceMeasurementDefinitionId` ← dictionary lookup. `isSuspect` is set
  `true` when Thanos marks the point stale/partial, and (per interface NOTE on
  resume) `true` on the first sample after a job resumes. For per-sub-resource
  measures the record carries the sub-resource labels in
  `extensions.measurementDimensions` (see the report payload below).
- **`CollectedMeasurement`** (IM 4.2.0.4.15) — per-`resourceTypeId` catalog
  entry: `performanceMeasurementDefinitionId`, `timeAdded[]`, `timeDeleted[]`,
  `isCurrentlyMeasured`. This is derived bookkeeping (what the job measures over
  its life), tracked in our DB, not read from Thanos.
- **`PerformanceMeasurementStore`** (IM 4.2.0.4.11) — `retentionPeriod` (days,
  minimum 0; the IM explicitly says "the exact timing of when measurements are
  deleted is implementation dependent"), plus `measurements[]` and `extensions`.
  The "implementation dependent" clause is what makes our clamp-to-Thanos-
  retention approach ([5.4](#54-performanceserviceconfiguration)) spec-compliant.

**NOTIFICATION report payload** — the subscription callback body is
`PerformanceMeasurementReport` (IM 4.2.0.4.21), a nested aggregation the
reporter builds from Thanos results:

```text
PerformanceMeasurementReport
  globalCloudId, notificationTime,
  performanceSubscriptionId, consumerPerformanceSubscriptionId
  jobReports[]  ── JobReport (one per subscribed job)
     performanceJobId, consumerJobId
     measuredResources[]  ── ResourceReport (one per measured object)
        objectClass, objectId, objectTypeId    # owning object — used
        resourceId, resourceTypeId             # spec fields — retained, left unset
        measurementValues[]  ── MeasurementValue
           performanceMeasureName | performanceMeasurementId,
           measurementCollectionTime, value, isSuspect,
           extensions.measurementDimensions{}   # e.g. {device: sda} — see below
```

**Per-sub-resource dimensions.** Some measures are per sub-resource — filesystem
per `mountpoint`, disk/network per `device`/`interface` — so one resource and
definition can yield several values at the same timestamp (e.g. two disks on one
node). The base `MeasurementValue` has no field to tell them apart, so we carry
the kept sub-resource labels (the keep-list,
[5.8.5](#585-building-the-catalog-at-scale)) in the IM's **`extensions`** as a
`measurementDimensions` map on each value (e.g. `{device: sda}`). This preserves
every value and keeps them distinguishable without inventing non-standard
top-level fields or exploding the dictionary into one definition per
device/mountpoint. Measures intended as a node-level total aggregate the
sub-resource away in the recipe instead.

This structure drives both the OpenAPI schema for the callback and the
reporter's result assembly in [4.3](#43-write-path-subscriptions-and-reporting).

### 5.8 Schema reconciliation and the Measurement Mapping Catalog

The O-RAN performance schema and the Prometheus/Thanos schema are structurally
different; bridging them is the central engineering task of this service and a
net-new component (bigger than [5.2](#52-the-pm-dictionary-metric-catalog)
alone implies).

#### 5.8.1 Spec layering and the compliance boundary

The schemas come from three layers, and only the first is the O2 wire contract:

| Layer | Spec | Defines |
|---|---|---|
| Management API | WG6 interface, clause 3.7.6 | job / config / subscription JSON schemas |
| Measurement value model | O-Cloud IM R005-v08.00 (id 1184), 4.2.0.4.12–.24 | `PerformanceMeasurementRecord`, `CollectedMeasurement`, `MeasuredResource`, the report payload |
| Metric definition | WG10 IM&DM (id 980), 5.2 → 3GPP TS 32.404 / ETSI NFV-IFA027 | `PerformanceMeasureDictionary`, `PerformanceMeasureDefinition` (incl. `collectionMethod`, `measurementUnit`, `measureObjectClass`) |

The WG6 interface spec itself defines **no metric/measurement-value schema**
(clause 3.7.5: *"does not specify any notifications"*); it only names the
value/record types and defers them to the O-Cloud IM.

**Compliance boundary.** Prometheus/Thanos is a permitted *source* but is not a
compliant *wire format*. Delivering raw Prometheus (exposition text or raw
PromQL JSON) over O2 fails on media type (clause 3.1 mandates JSON), on
structure (must match the IM `PerformanceMeasurementReport`), and on identity
(O-RAN requires `objectId` / `objectTypeId` / `performanceMeasurementDefinitionId`
UUIDs, which Prometheus has no concept of). **Translation into the O-RAN JSON schema is
therefore mandatory** — it is what makes the implementation compliant, not an
optimization. The SMO never sees Prometheus format; a Prom-native endpoint may
only exist as a non-standard extra, outside O2 conformance.

#### 5.8.2 The mismatch

| Axis | Prometheus/Thanos | O-RAN | Resolution |
|---|---|---|---|
| Identity | metric name + label set | `(resourceId, performanceMeasurementDefinitionId)` UUIDs | catalog + reverse label→resource resolution |
| Granularity / layer | one series per label combo | measure attaches to a layered stack (physical server / k8s node / cluster / pool) | owning-layer assignment + hosting edge + aggregation ([5.3](#53-resource-scope-resolution-and-layered-attribution)) |
| Value semantics | counter/gauge/histogram (float64) | one scalar per definition | `collectionMethod`-driven transform |
| Definition | none (name only) | `PerformanceMeasureDefinition` (unit, method, objectClass) | synthesized dictionary |
| Time/resolution | scrape-aligned, downsampled | `timeStamp` at `collectionInterval` | `step` + `isSuspect` on resolution mismatch |

Prometheus source type and O-RAN `collectionMethod` must be modeled separately.
The method describes how the reported measurement is obtained; it cannot be
assigned automatically from Prometheus `TYPE`. In particular,
[3GPP TS 32.401, clause 4.2.2](https://www.etsi.org/deliver/etsi_ts/132400_132499/132401/19.00.00_60/ts_132401v190000p.pdf#page=14)
defines CC with a reset at each granularity period. A raw Prometheus lifetime
counter or its rate is not that measurement. The target WG10 dictionary schema
and each measurement's collection behavior must be validated before publication.

| Source/result | Mapping requirement |
|---|---|
| Raw lifetime-counter snapshot | Collection method unresolved; do not label it CC solely because Prometheus calls the source a counter |
| Counter-derived rate | `rate(...[counterWindow])` yields a rate with corresponding units; GAUGE is a proposed result classification requiring standards validation |
| Instantaneous gauge | A proposed GAUGE result; validate the target definition and units |
| CC result | Requires defined per-granularity accumulation/reset semantics, not a raw lifetime snapshot or an arbitrary rate window |
| SI result | Requires the specified sampling and per-granularity processing; a boolean status gauge alone does not establish SI |
| DER result | Requires the specified event-registration behavior; `increase()` of a scalar counter alone does not establish DER |
| Histogram-derived scalar | Requires a reviewed quantile/aggregation recipe, dimensions, units and collection method |

The [generated draft dictionaries](performance-dictionaries/README.md) retain
unresolved collection methods explicitly; they are not publishable O-RAN
dictionaries. Likewise, per-metric `measurementDimensionLabels` are
generator-emitted from live series and mostly unpopulated in the draft
(`liveSeriesIncluded: false`) — empty reflects pending generation, not a decision
to drop a metric's sub-resource dimensions; entries whose selector statically
fixes a distinguishing label (e.g. `process_resident_memory_bytes`
`job=~"apiserver|etcd"`) are populated.

#### 5.8.3 Catalog entry schema

The catalog is a populated `PerformanceMeasureDictionary` **per ResourceType**.
Each metric is assigned to its **single owning layer** ([5.3](#53-resource-scope-resolution-and-layered-attribution)):
one definition in that owning type's dictionary (OS/node → `ClusterResource`,
hardware → `Resource`, aggregates → `NodeCluster`); there is no dual attachment.
Cluster/pool aggregates are **separate** definitions with their own PromQL (not
reuse of the base series). Each entry is a
real `PerformanceMeasureDefinition` **plus** the two facts Prometheus carries
that O-RAN has no field for — the PromQL recipe and the resource-identity labels:

```yaml
# --- the O-RAN PerformanceMeasureDefinition (standardized fields) ---
performanceMeasureDefinitionId: 31040dec-…   # synthesized, stable
performanceMeasureId: 1001                    # synthesized, stable
measurementName: cpuUtilization
collectionMethod: GAUGE                       # drives the transform
measurementUnit: percent
measureObjectClass: oran.o2ims.cluster.ClusterResource   # single owning objectClass (FQN)
description: CPU utilization from the forwarded instance:node_cpu_utilisation:rate1m recording rule (a 1-minute rate, sampled at each forward)
# --- the Prometheus bridge (our additions, not O-RAN fields) ---
promql: '100 * instance:node_cpu_utilisation:rate1m{${scope}${sourceScope}}'
resourceIdentityLabels: [cluster, instance]   # instance = node FQDN = ClusterResource.Name (spike-confirmed)
sourceMetrics: [instance:node_cpu_utilisation:rate1m]
measurementDimensionLabels: []                # concrete per-metric keep-list — the field that drives projection and extensions.measurementDimensions; [] here (one series per node), e.g. [job] for process_resident_memory_bytes, [device] for disk, [mountpoint] for filesystem
# counterWindow applies only to counter-derived recipes (rate(...[${counterWindow}])); omitted here — the source is a recording rule
# emitted identity: objectClass = measureObjectClass; objectId/objectTypeId resolved from resourceIdentityLabels (spec resourceId/resourceTypeId left unset, DD-PERF-001)
```

Each metric has a **single** `measureObjectClass` (no `alsoAttachesTo`). Server
hardware metrics carry `measureObjectClass: oran.o2ims.resource.Resource`:
`baremetal_*` resolve directly on the BMH-keyed `Resource` (via
`cluster=local-cluster`, [5.3.1](#531-single-source-via-acm-thanos)), while
hardware metrics read by node-exporter resolve to the physical `Resource` through
the `(cluster,instance)` → `ClusterResource` → hosting-edge path. All recipes
group by **`instance`, not `node`** — node-exporter carries no `node` label in ACM
(spike-confirmed).

The query **`step`** is the job's `collectionInterval`; **`counterWindow`** is a
*separate* `rate()`/`increase()` window for counter-backed recipes, set long
enough to retain two samples through one missed forward on a regular cadence
(default `max(5m, 3 * effective ACM forwarding interval)`, where the forwarding
interval is the MCO interval the service reads — not a fixed assumption). Increase the window
for forwarding delay or jitter, and require at least two actual forwarded
samples; longer gaps yield data unavailable. Keeping it independent of the
step matters: at the interval floor the step alone could contain a single
forwarded sample, and `rate()` over a single-sample window returns no series —
so counter-backed definitions could otherwise yield no data at a valid interval.

#### 5.8.4 Translation

- **Forward (query):** `resourceScopeCriteria` → target ResourceType(s) → the
  resolver ([5.3](#53-resource-scope-resolution-and-layered-attribution)) yields
  the matching entities and their identity-label matchers (walking the
  `ClusterResource.ResourceID` hosting edge when the scope is the physical layer);
  `measurementSelectionCriteria` → catalog entries → partition by collecting
  cluster and verified source binding → render `promql` with the
  `${scope}`/`${sourceScope}` matchers (and `${counterWindow}` for counter-derived
  recipes) → one Thanos `query_range` per binding, with the `query_range` `step` =
  `collectionInterval` (a request parameter, not a PromQL substitution). Each selector intersects the resource
  scope with one exact cluster and that cluster's verified source matchers;
  never combine independent cluster and source regex alternatives. Unresolved
  bindings block execution of their partition. Merge only validated results,
  deduplicate equivalent forwarded series, and reject conflicting overlaps.

  **Post-MVP — exact-sample raw-read path (deferred).** The raw-read path described
  in the rest of this subsection is deferred past the MVP: only the two
  `recordingRuleRequirement.sourceBinding` container-CPU mappings use it (neither in
  the Tier-0 set, [9.6](#96-tier-0-preinstalled-pm-jobs-golden-set)); ACM's
  `thanos-query` StoreAPI port is not reachable from the O-Cloud Manager namespace
  without an ACM NetworkPolicy change (barred by
  [§2.3](#23-hard-constraint-do-not-change-acm-observability)); and the legacy
  `/federate` collector drops the stale markers the path relies on. For the MVP
  those two mappings are deferred and **every measure uses the ordinary
  `query_range` path** (collection time = evaluation instant, below).

  For CPU mappings that require recording-rule provenance, select the forwarded
  name by the verified calculation and split reads at finite provenance validity
  boundaries. For these definitions, compile the candidate's `sourceSelector`
  into a raw gRPC `thanos.Store/Series` read through the existing Querier. Request
  raw chunks with `max_resolution_window=0`, `aggregates=[RAW]`,
  `skip_chunks=false` and `partial_response_strategy=ABORT`. Read the requested
  interval plus lookback, preserving every stale marker and all source/replica
  labels. Buffer split chunks and reject partial or conflicting results. The
  deployed path must provide a verified consistent per-series read view; stream
  completion alone is insufficient. If that capability is unavailable or
  unverified, report DATA UNAVAILABLE without changing ACM. An HTTP range vector
  cannot supply this proof because it omits stale markers.

  Decode raw events before non-finite filtering. Select the latest event at or
  before each evaluation; if it is stale, emit no value. For a retained pair at
  `s` and evaluation `t`, explicitly reject any stale boundary in `(s, t]` from
  that same complete read view. A resumed series requires selecting its newer
  complete pair. For example, events `90: value`, `100: stale`, `130: new value`
  reject the retained sample at 90 for evaluation 150, even if a later presence
  query returns `1`. Check the selected pair and evaluation against provenance
  and lookback limits. Retries replace the entire history and selected pair.

  The separate instant-selector `seriesPresencePromql` query remains a veto on
  the original job grid, with raw resolution and replica deduplication disabled.
  Missing, stale, partial or unmatched presence suppresses output; it cannot
  prove boundary-free history, supply a timestamp or validate an older pair.
  The catalog documents the read and rejection rules in
  `recordingRuleRequirement.sourceBinding.sampleRead`, with an executable
  reference in `performance-dictionaries/cpu_sample_projection.py`. Publication
  reflects the verified read view; later ingestion may revise historical data.

- **Reverse (project):** each returned series → read its `resourceIdentityLabels`
  → resolve to the entity at the **owning layer** (ClusterResource directly, or
  the physical `Resource` through the hosting edge) → emit a
  `PerformanceMeasurementRecord` identifying that object by `objectClass` /
  `objectId` / `objectTypeId` (DD-PERF-001; spec `resourceId` / `resourceTypeId`
  left unset), `performanceMeasurementDefinitionId` from the entry, value after
  transform, `timeStamp` from the sample, `isSuspect` from staleness/resolution.

- **Collection time (MVP).** Every measure uses the ordinary `query_range` path
  with `step = collectionInterval`; `measurementCollectionTime` is the **evaluation
  instant** (the collection-period "as-of" time), **not** the exact sub-interval
  sample time — the stateless `query_range` path cannot atomically pair a value with
  a separate `timestamp()` read, so no exact sample time is claimed. **Post-MVP:**
  measures that need an exact source-sample time use the deferred raw-read path
  above (atomic `(timestamp, value)`), dispatched per measure via the
  `recordingRuleRequirement.sourceBinding` flag.

- **Multi-input recipes.** A recipe that combines several series (e.g.
  `filesystemUtilization = 100*(1 - node_filesystem_avail_bytes /
  node_filesystem_size_bytes)`) is an **ordinary** measure: it is evaluated as a
  single `query_range` expression, where PromQL vector matching aligns the inputs
  at each step (each input's latest sample within the shared lookback). If any
  required input has no sample within lookback the expression yields no result and
  the series/mount is reported **DATA UNAVAILABLE**. Following the ordinary-measure
  rule above, `measurementCollectionTime` is the **evaluation instant**; the
  composite result does not expose per-input sample times, so no per-input skew or
  oldest-sample timestamp is claimed. (A measure that genuinely needs per-input
  sample-time reconciliation would be modelled as an exact-time measure with a
  `sourceBinding` and read per input via the raw-read path — none are today.)

#### 5.8.5 Building the catalog at scale

We do **not** hand-author a recipe per metric. The catalog is mostly generated;
the hand-written part is small and per-*pattern*:

1. **Assign the resource layer.** Every allow-listed metric is associated with
   its owning cluster, node or physical server. Workload/sub-resource labels
   (pod, container, namespace, service, volume) remain dimensions **when they
   identify the measured resource** — the per-metric keep-list decides (step 2);
   they do not require additional dictionary ResourceTypes. Cluster-associated
   series are not automatically cluster totals. Attribution, unit/type review,
   collection method and any aggregation recipe are separate decisions.
2. **Auto-generate the long tail offline** (an authoring-time step, not runtime):
   `TYPE` (→ source metric kind, not an automatic O-RAN `collectionMethod`) and
   `HELP` (→ `description`) come from **curated upstream sources** (node-exporter /
   kube-state-metrics docs, 3GPP/ETSI) — **not** from the running Thanos:
   `observability-thanos-query`'s `/api/v1/metadata` is empty on ACM, and most
   Tier-0 sources are recording rules with no metadata. The name-suffix convention
   provides a unit hint requiring producer validation; `/api/v1/labels` + series
   sampling (when available) give candidate identity labels. IDs are
   stable within the resource class. Default source templates read the forwarded
   value and keep **only genuine sub-resource / measured-identity labels** as
   dimensions — a **per-metric keep-list** (`device`, `mountpoint`, `interface`,
   `cpu`, `mode`, `fstype`, …) derived by the generator. **Always dropped:**
   `__name__`, `cluster`, the resolution identity labels, and pure
   collector/provenance labels (`tenant_id`, `receive`, `clusterID`).
   **`pod`/`job` are role-dependent, decided per metric:** kept when the label
   *identifies the measured resource or component* (a per-pod workload metric; or
   `process_resident_memory_bytes{job=~"apiserver|etcd"}`, where `job` separates
   the two series), dropped when it only names the collector/pipeline. A keep-list
   (not a drop-list) is used so an unanticipated provenance label cannot silently
   become a dimension. **Collision handling has two stages:** (a) at **catalog
   generation**, if the kept-dimension set still leaves more than one series per
   identity it is a validation error (a missing sub-resource label), not a silent
   aggregation; (b) at **runtime report projection**, if an (identity + kept
   dimensions) tuple still matches more than one live series — e.g. the old and new
   `pod` overlapping in the lookback after a restart — the point is reported
   `DATA_UNAVAILABLE`/`isSuspect`, never an arbitrary pick. Counter rates
   are separate explicit derived definitions using `rate(...[counterWindow])`,
   where the window is independent of the query step and defaults to
   `max(5m, 3 * effective ACM forwarding interval)` to tolerate one missed
   forward on a regular cadence. Increase it for forwarding delay or jitter;
   require at least two actual samples or report data unavailable. Unknown
   metadata does not prevent assigning a resource class.
3. **Hand-write only a compact mapping-policy file** (per-pattern, not
   per-metric): owning-layer rules that map a metric source/label-set to its
   ResourceType (`node-exporter {cluster,instance}` → KubernetesNode; BMC/Redfish →
   PhysicalServer); overlap metrics attach to the physical server directly via the
   1:1 hosting edge; unit/type overrides for exceptions; and
   ~20–40 composite/derived KPI recipes (utilization %, saturation, percentiles,
   cluster/pool aggregates) that need bespoke PromQL.
4. **Validate at startup** against the live allowlist; drop entries whose source
   metrics are absent (→ not advertised).

```text
curated upstream docs (TYPE/HELP/unit) ─┐
ACM allowlist + Thanos /labels,/series ─┤→ generator (offline) → draft dictionary
hand-written mapping-policy file ───────┘   (/api/v1/metadata is empty on ACM)
            ↓ ship as versioned data (stable IDs); then at startup
   filter vs live allowlist → advertised dictionary (data, not code)
```

**Coverage degrades gracefully:** Tier 0 = ~30 curated KPIs per ResourceType
(ship with MVP); Tier 1 = auto-generated pass-through definitions for the rest;
Tier 2 = composites on demand. Every candidate receives a resource attribution.
Publication separately requires schema and measurement-semantic validation;
generated coverage alone does not establish compliance.

#### 5.8.6 Edge cases

Unmappable series (labels resolve to no Resource) are dropped and logged.
Resources with no series produce no value, feeding DATA UNAVAILABLE /
`status=DEGRADED`. Returned values served from 5m downsampled data are marked
`isSuspect=true`, with the source resolution and evaluation step noted.
Counter-derived `rate(...[counterWindow])` still requires at least two actual
samples in its window. With a 5m forwarding interval, the default window is
15m: if only 1h-spaced samples are available, the rate returns no series and is
reported as DATA UNAVAILABLE, rather than as a suspect value or zero. The same
sample-count rule applies to other resolutions; returned values at a coarser
resolution remain suspect. The source resolution and query step are separate
from `counterWindow`; changing the step cannot supply missing source samples.

---

## 6. Semantic Gaps and How We Resolve Them

| Spec expectation | Reality with ACM (unchanged) | Resolution |
|------------------|------------------------------|------------|
| PM Job defines its own collection interval | ACM interval is set by MCO (`observabilityAddonSpec.interval`, default 300s), configurable and shared | Service **reads** the effective interval; `collectionInterval` = eval/report resolution, floored at it; sub-floor requests → 400 |
| PM Job *collects and stores* measurements | ACM collects & stores; we must not duplicate | Virtual jobs; measurements read on-demand from Thanos (Section 3) |
| Service controls retention (`retentionPeriod`) | Thanos owns retention | Store the value (alarms pattern) but bound effective behavior to Thanos retention (5.4) |
| Suspend stops collection | We cannot stop ACM collection | Suspend stops *our* reporting/evaluation only; documented |
| Measurements always available when expected | Bounded by Thanos availability/retention; gaps possible | `status` reflects DEGRADED/FAILED; subscription DATA UNAVAILABLE path per clause 2.1.7.2.6 |
| Measured values queried per PM Dictionary | ACM exposes PromQL series + allowlist | PM Dictionary built read-only from allowlist; selection → PromQL (5.2) |

---

## 7. Phased Implementation

The chosen scope is the **full API including subscriptions**, delivered as
reviewable PRs. Each phase is independently mergeable; the API advertises only
implemented capability until complete. A **feasibility spike (P-1) gates the
build** — the design rests on empirical assumptions about ACM (the identity join,
allowlist coverage, hardware telemetry) that must be validated against a live
cluster before committing to P1+. The **MVP is P1–P4** (the full API with
NOTIFICATION delivery, [§9.1.1](#911-mvp-scope-by-clause)); **P5 (FILE/STREAM) is
post-MVP**. **P0 (this proposal) is complete, and P-1 passed on SNO.** The spike
validated the identity join, allowlist coverage, and hardware telemetry on
single-node (SNO) clusters only. Two items stay open: **multi-node per-node
attribution ([§9.5](#95-not-validated-by-the-spike)) is unvalidated
and gates per-node work from P2a (triggering the k8s-node-only rescope if weak);
the single-source `baremetal_*` round-trip into ACM Thanos
([Prerequisite](#prerequisite)) gates P2d.** The P0 `openapi.yaml`
contract file is committed with the P1 scaffolding PR — it is not part of this
docs-only PR.

| Phase | PR theme | Scope |
|-------|----------|-------|
| **P-1** | Feasibility spike (gate) — SNO pass | Validate three risks on a live ACM hub via [perf-spike.sh](perf-spike.sh) — identity join, coverage, hardware telemetry ([findings](perf-spike-findings.md)). **Passed on SNO**, which gates P1+; rescope (e.g. k8s-node only) if the join or coverage is weak. **Still open:** multi-node per-node attribution (unvalidated — affects per-node work from P2a) and the `baremetal_*` round-trip into ACM Thanos (**gates P2d**) — §9.5, Prerequisite. |
| **P0** | Proposal — done | This document, which specifies the hand-authored `openapi.yaml` for `/O2ims_infrastructurePerformance/v2` (all clause-3.7 resources/types). The contract **file** is committed with the P1 scaffolding PR — not this docs-only PR. No handlers yet. |
| **P1** | Service scaffolding | New `internal/service/performance` tree (cmd, `serve.go`, generated handlers, Postgres `performance` DB + baseline migrations, serviceconfig stub). Inventory-controller deploy wiring, RBAC, SA, bundle. Health/`apiVersions` only. See [Appendix B](#appendix-b-files-to-create-and-modify). |
| **P2a** | Walking skeleton | Thanos client; PromQL for one measure (cpuUtilization/KubernetesNode); `(cluster,instance)`→`ClusterResource`→`Resource` resolver; preinstalled job via `GET /measurementJobs/{id}` (metadata only, §10.1). Proof: integration test asserting translated value+attribution. |
| **P2b** | Mapping catalog | Offline dictionary generator (ACM allowlist + curated docs + Thanos `/labels`; `/metadata` is empty on ACM); mapping-policy file (owning-layer rules, `collectionMethod`/unit, `counterWindow`); Tier-0 golden set (KubernetesNode + NodeCluster); ships as versioned data, filtered vs the live allowlist at startup ([5.8](#58-schema-reconciliation-and-the-measurement-mapping-catalog)). |
| **P2c** | Read API surface | Preinstalled PM Jobs; `GET /measurementJobs` (list) + `GET /measurementJobs/{id}` with filter/field-selection/paging (ETSI SOL 013); `GET /performanceServiceConfiguration`; cluster/pool aggregate resolution. |
| **P2d** | Hardware layer | `node_name`→BMH→physical `Resource` join; `baremetal_*` golden set (metrics available via the Prerequisite). |
| **P3** | Job lifecycle | `POST`/`PATCH`/`DELETE /measurementJobs/{id}`; `suspend`/`resume` task resources; state machine (ACTIVE/SUSPENDED/DEPRECATED) + deprecation purge; `PUT`/`PATCH /performanceServiceConfiguration`; `collectionInterval` floor validation. |
| **P4** | Subscriptions + NOTIFICATION | Subscription CRUD (`performanceSubscriptions`); the reporter loop; `PerformanceMeasurementReport` delivery via the notifier (NOTIFICATION); `suppressRedundant`/ON_CHANGE/heartbeat; + correctness/security (§10.9). |
| **P5** (future) | FILE / STREAM | File generation + FileReady notification + `remoteFileLocation` push; STREAM (GPB) session. Deferred. |
| **P6** | FT + docs | Augment the existing functional-test suite to run against live ACM (MCO hub + `ProvisioningRequest`-provisioned multi-node spoke + attached BMHs), covering the §9.5 items (multi-node attribution, `baremetal_*` round-trip); user/operator documentation ([§8](#8-verification-plan)). |

**Dependencies & phase notes.** All of P2 needs **P1** plus the resource-server and
cluster-server (inventory) deployed with data — the resolver joins through them.
The resolver uses the shared `common/clients/{clusterserver,resourceserver}`
clients, which land with **PR #5494** (still open) — P1/P2 depend on it merging.
Within P2: **P2b**→P2a, **P2c**→P2b, **P2d**→P2b. **P4** depends on **P2 and P3**,
and includes the [§10.9](#109-correctness-and-security) items: single active
reporter + best-effort state, the empty-match/no-data contract, shared callback
validation, and subscription quotas.

Cross-cutting, every phase: `make go-generate` + `make generate` + `make
bundle`; RBAC reviewed against `config/rbac/role.yaml`; reader/deployer role
coverage and `openapi.yaml` `security` annotations updated per **DD-004**;
tests added with each behavior.

**CI note (external dependency).** The service reads the Thanos Service and the
allowlist ConfigMaps, and reads the `MultiClusterObservability` CR for the
effective collection interval. It **watches the allowlist
ConfigMaps** to refresh the catalog ([5.2](#52-the-pm-dictionary-metric-catalog))
— ConfigMaps are core objects, so this needs no extra CRD. It **does not watch the
MCO CR**: that read is **read-only and uncached** (no informer, so no cache-sync
dependency on the MCO CRD), and availability is polled via the Thanos Service. The
Thanos Service, ConfigMaps, and the MCO CRD are all provided by ACM — which the
TLS-scan CI environment installs — so no prereq stub is needed. (A cached read or
`Watch` of the MCO CR would start an informer and, were the CRD ever absent, cause
a cache-sync timeout/crash-loop — which we avoid; see
`docs/dev/external-dependencies.md`.)

**must-gather.** Add a `gather_resource` call for the new performance resources
in `must-gather/gather`.

---

## 8. Verification Plan

- **Unit** — PromQL translation (scope + selection → query_range), PM
  Dictionary parsing from sample allowlist ConfigMaps, `collectionInterval`
  floor validation, state-machine transitions (incl. preinstalled-job
  immutability → 403, non-suspended delete → 409, deprecation purge),
  `suppressRedundant`/ON_CHANGE/heartbeat reporter logic, filter/field-selector
  handling per ETSI SOL 013.
- **Deletion-handling regression** — per AGENTS.md, verify a deleting resource
  doesn't trigger normal reconciliation side effects where reconcilers are
  involved.
- **envtest** — Postgres repo layer (job defs, subscriptions, outbox, service
  config) against the baseline migrations.
- **Integration (mock Thanos)** — a stub PromQL endpoint exercising read path,
  DEGRADED/FAILED status derivation, and the subscription reporter → callback
  flow end to end.
- **Functional test (FT) — live ACM, separate from `make test-e2e`.** `make
  test-e2e` is **envtest-only** (fake control plane; no ACM/Thanos), so it cannot
  exercise the real read/report path. The **existing FT suite will need to be
  augmented** as part of this feature; it runs against a live environment — an
  **MCO hub**, a managed **spoke provisioned via a `ProvisioningRequest`**,
  **attached BMHs**, **multi-node** — and validates: preinstalled jobs appear;
  `query_range` returns real series; the identity join / per-node attribution on
  multi-node and the `baremetal_*` round-trip
  ([§9.5](#95-not-validated-by-the-spike)); and a NOTIFICATION subscription
  delivers to a test callback.
- **CI** — `make ci-job` (includes `bundle-check`); confirm the new
  `performance` DB provisions via `internal/service/postgres/files/init.sh`
  from the added password env var.

---

## 9. Spec Coverage and Omissions

### 9.1 Coverage summary

Covered by the OpenAPI contract and §§4–5 (spike-validated where noted); see
[9.1.1](#911-mvp-scope-by-clause) for the clause-by-clause MVP breakdown:

- All **clause-2.1.7** service operations (12) and all **clause-3.7** REST
  resources, methods, and management data types.
- The **measurement/report data model** (O-Cloud IM 4.2.0.4) — §5.7.
- **Metric-definition reconciliation** to Prometheus (WG10 + §5.8), with real
  metric names confirmed by the spike.
- Identity/attribution (§5.3), states/statuses (§5.6), retention (§5.4),
  NOTIFICATION reporting + the OpenAPI `callback` declaration.
- The ACM-constraint semantic gaps (collection interval, retention, suspend) —
  §6.

### 9.1.1 MVP scope by clause

The MVP implements the **full clause-3.7 REST surface** with **NOTIFICATION**
delivery; FILE/STREAM and a few sub-items are deferred.

**Interface spec (clause 3.7) REST resources — in MVP:**

| Clause | Resource — methods | MVP |
|---|---|---|
| 3.1.8 | `api_versions` — GET | ✅ |
| 3.7.4.2 | `measurementJobs` — GET (list), POST | ✅ |
| 3.7.4.3 | `measurementJobs/{id}` — GET, PATCH, DELETE | ✅ |
| 3.7.4.7 | `measurementJobs/{id}/suspend` — POST | ✅ |
| 3.7.4.8 | `measurementJobs/{id}/resume` — POST | ✅ |
| 3.7.4.4 | `performanceServiceConfiguration` — GET, PUT, PATCH | ✅ |
| 3.7.4.5 | `performanceSubscriptions` — GET (list), POST | ✅ |
| 3.7.4.6 | `performanceSubscriptions/{id}` — GET, PATCH, DELETE | ✅ |
| 3.7.6 | data model (management types + report payload) | ✅ |

**Service operations (clause 2.1.7.2) — all in MVP:** .1 Job Query, .2 Management
Configure, .3 Job Create, .4 Subscription Create, .5 Job Delete, .6 Event
Notification Reporting (NOTIFICATION only), .7 Job Update, .8 Subscription Query,
.9 Job Suspend, .10 Job Resume, .11 Subscription Delete, .12 Subscription Update.

**Deferred within those clauses:**

| Clause / item | Deferred | To |
|---|---|---|
| 3.7.6.2 `reportDeliveryMechanism` | FILE and STREAM (MVP = NOTIFICATION only; others → 400 `ProblemDetails`) | post-MVP ([§10.5](#105-delivery-mechanisms)) |
| 3.7.4.2 / 3.7.4.5 list GET | Response-too-big (ETSI SOL 013 alternative-1) error; MVP supports paging only | post-MVP |
| Reporter delivery | Gapless / exact-once; MVP is best-effort | post-MVP ([§10.9.1](#1091-single-active-reporter-best-effort-mvp)) |

### 9.2 Material items — design

#### 9.2.1 PM-job failure reporting (clause 2.1.7.2.6)

When a job's status becomes `FAILED`/`DEGRADED` (Thanos unreachable, the
managed-cluster collector reporting no data, or evaluation errors — §5.6), the
failure is surfaced through mechanisms the API already provides. **The spec does
not require an alarm** — clause 2.1.7.2.6 requires *notification* of the
data-unavailable exception, and neither the Performance service definition
(clause 2.1.7) nor the API (clause 3.7) mentions alarms:

- **Job `status`** — `GET /measurementJobs/{id}` reports `FAILED`/`DEGRADED`
  ([§5.6](#56-state-and-status-model)).
- **Subscription `DATA_UNAVAILABLE`** — subscribers are notified that the expected
  data is missing, per the clause 2.1.7.2.6 exception handling
  ([§9.2.3](#923-delivery-resilience-connection-loss-data-unavailable-storm-control-clause-21726)).

Infrastructure-level data-source outages (collector/Thanos down) may also already
surface through ACM's own alarms.

**Out of scope (optional, post-MVP).** A *dedicated* O-Cloud alarm for PM-job
failure is **not** part of the MVP: the spec does not require it, and routing a
synthetic alert through the alarms converter (built for ACM hardware/CaaS alerts)
would need label shaping, new `AlarmDefinition`s, and Alertmanager-accessor RBAC.
If added later, the simplest path is a **direct call to the alarms server** that
constructs the `AlarmEventRecord` (`objectClass`/`objectId`) itself, rather than an
Alertmanager push.

#### 9.2.2 Reporting processes: single structure, multiple via subscriptions

The service description (2.1.7.2.4) speaks of an *array* of monitoring processes,
but the normative interface data model (3.7.6.2.6) types
`measurementReportingFrequency` as a **single** `PerformanceReportingFrequency`.
We follow the data model (the wire contract) and realize "multiple monitoring
processes" by **creating multiple subscriptions** (one per cadence/mode) rather
than an array within one subscription. Documented so the discrepancy is explicit;
revisit if the IM stage-3 OpenAPI adopts an array.

#### 9.2.3 Delivery resilience: connection loss, data unavailable, storm control (clause 2.1.7.2.6)

- **Undelivered reports** persist in the outbox with retry + backoff, bounded by
  a retention limit; the subscription cursor advances only on success (reuses the
  alarms notifier/outbox).
- **Storm control on reconnect:** after a subscriber outage, stale reports beyond
  a max age are coalesced/dropped rather than replayed en masse; for
  `SAMPLE` + `suppressRedundant`, only the latest value matters, which naturally
  bounds the burst.
- **Data unavailable** (Thanos/collector down): empty/failed queries →
  `DEGRADED`/`FAILED`; the **heartbeat report carries a subscription/job-level
  `DATA_UNAVAILABLE` indicator** so subscribers are notified of the gap without an
  empty-values report ([§10.9.2](#1092-no-data-this-interval-has-a-defined-contract)).

These land in **P4** (subscriptions), alongside the NOTIFICATION reporter.

### 9.3 Deferred by explicit choice

- **FILE and STREAM** report delivery — only NOTIFICATION is implemented (P5). The
  data model includes them; delivery is deferred. Design options (FILE via
  XML/pull, STREAM via Kafka) are detailed in
  [§10.5](#105-delivery-mechanisms).
- **Measured-object identity via `objectClass`** (deviation, not deferral) — the
  measured object is identified by `objectClass`/`objectId`/`objectTypeId`; the
  spec's `resourceId`/`resourceTypeId` are retained but left unset, because they
  can only name inventory `Resource`s while most measures own a cluster-server
  `ClusterResource`/`NodeCluster`. Deliberate deviation from the spec's `resources`
  binding, matching the alarms model — see
  [DD-PERF-001](#dd-perf-001-measured-object-identity-via-objectclass).
- **Exact source-sample collection time (raw-read path)** and the two
  `recordingRuleRequirement.sourceBinding` container-CPU mappings — deferred
  post-MVP. ACM's `thanos-query` StoreAPI is not reachable from the O-Cloud Manager
  namespace without an ACM NetworkPolicy change (barred by
  [§2.3](#23-hard-constraint-do-not-change-acm-observability)), and the legacy
  `/federate` collector drops the stale markers the path needs. For the MVP every
  measure uses `query_range` and `measurementCollectionTime` is the evaluation
  instant ([§5.8.4](#584-translation)).
- **Oversized subscription reports** — scope stays flexible: a job/subscription may
  target one cluster, several, or **all clusters**, and a report is sized by its
  **result**, so small all-cluster queries (e.g. per-cluster aggregate measures)
  return one normal report. Only the genuinely large case — a **per-node** measure
  scoped across the whole fleet in a single tick — is a concern, and an automatic
  **cap/split** for it is deferred post-MVP. Until then a client needing that can
  scope per cluster; small all-cluster queries are unaffected.

### 9.4 Thin / partially covered

- `isSuspect` — approximated from Thanos staleness, not true anomaly detection.
- `measurementValue` "Any type" — modeled untyped; ValueType variety not elaborated.
- Response-too-big (ETSI SOL 013 alternative-1 error) — only paging covered.
- Preinstalled-job read-only `extensions` — subsumed under 403-on-preinstalled.
- The concrete preinstalled PM Job set — now enumerated in
  [9.6](#96-tier-0-preinstalled-pm-jobs-golden-set).

### 9.5 Not validated by the spike

The spike validated the core design on SNO. Two items were not exercised and
remain to be validated during implementation:

- **Multi-node per-node attribution** — the identity join/grouping was validated
  only on single-node (SNO) clusters; multi-node is untested.
- **Single-source hardware round-trip** — the `baremetal_*` path into ACM Thanos
  is not yet confirmed end-to-end.

### 9.6 Tier-0 preinstalled PM Jobs (golden set)

The O-Cloud publishes these preinstalled jobs at boot (`preinstalledJob=true`,
state `ACTIVE`), one per ResourceType (optionally split by domain). Every measure
below is backed by a metric the spike confirmed present. Availability: ✅ default
allowlist; ⚠️ requires a `observability-metrics-custom-allowlist` entry.

**KubernetesNode (`ClusterResource`) — per node** — join `(cluster, instance)`

| measureName | method | unit | source (PromQL) | avail |
|---|---|---|---|---|
| cpuUtilization | GAUGE | percent | `instance:node_cpu_utilisation:rate1m` | ✅ |
| numCpu | GAUGE | count | `instance:node_num_cpu:sum` | ✅ |
| load1PerCpu | GAUGE | ratio | `instance:node_load1_per_cpu:ratio` | ✅ |
| memoryUtilization | GAUGE | ratio | `instance:node_memory_utilisation:ratio` | ✅ |
| memoryAvailableBytes | GAUGE | bytes | `node_memory_MemAvailable_bytes` | ✅ |
| memoryTotalBytes | GAUGE | bytes | `node_memory_MemTotal_bytes` | ✅ |
| filesystemUtilization | GAUGE | percent | `100*(1-node_filesystem_avail_bytes/node_filesystem_size_bytes)` | ✅ |
| filesystemAvailBytes | GAUGE | bytes | `node_filesystem_avail_bytes` | ✅ |
| networkReceiveThroughput | GAUGE | bytes/s | `instance:node_network_receive_bytes_excluding_lo:rate1m` | ✅ |
| networkTransmitThroughput | GAUGE | bytes/s | `instance:node_network_transmit_bytes_excluding_lo:rate1m` | ✅ |
| networkReceiveDrops | GAUGE | pkt/s | `instance:node_network_receive_drop_excluding_lo:rate1m` | ✅ |
| networkTransmitDrops | GAUGE | pkt/s | `instance:node_network_transmit_drop_excluding_lo:rate1m` | ✅ |
| majorPageFaults | GAUGE | faults/s | `instance:node_vmstat_pgmajfault:rate1m` | ✅ |
| diskIoUtilization | GAUGE | ratio | `instance_device:node_disk_io_time_seconds:rate1m` | ✅ |

**NodeCluster — per cluster** — aggregate scope

| measureName | method | unit | source (PromQL) | avail |
|---|---|---|---|---|
| clusterCpuUtilization | GAUGE | ratio | `cluster:node_cpu:ratio` | ✅ |
| clusterCpuUsageCores | GAUGE | cores | `cluster:cpu_usage_cores:sum` | ✅ |
| clusterCpuCapacityCores | GAUGE | cores | `cluster:capacity_cpu_cores:sum` | ✅ |
| clusterMemoryUtilization | GAUGE | ratio | `cluster:memory_usage:ratio` | ✅ |
| clusterMemoryUsageBytes | GAUGE | bytes | `cluster:memory_usage_bytes:sum` | ✅ |
| clusterMemoryCapacityBytes | GAUGE | bytes | `cluster:capacity_memory_bytes:sum` | ✅ |

**PhysicalServer (`Resource`) — per bare-metal host** — join `node_name` → BMH

| measureName | method | unit | source (PromQL) | avail |
|---|---|---|---|---|
| cpuTemperature | GAUGE | celsius | `baremetal_temp_cpu_celsius` | ⚠️ |
| systemBoardTemperature | GAUGE | celsius | `baremetal_temp_systemboard_celsius` | ⚠️ |
| temperatureStatus | SI | status | `baremetal_temperature_status` | ⚠️ |
| fanStatus | SI | status | `baremetal_fan_status` | ⚠️ |
| powerStatus | SI | status | `baremetal_power_status` | ⚠️ |
| driveStatus | SI | status | `baremetal_drive_status` | ⚠️ |
| nvmPowerBudgetWatts | GAUGE | watts | `machine_nvm_avg_power_budget_watts` (cAdvisor; NVM = non-volatile/persistent memory, not NVMe; joins `instance`→`ClusterResource`→`Resource`, not `node_name`→BMH) | ⚠️ |

The ✅ KubernetesNode + NodeCluster measures ship with no ACM change
(`diskIoUtilization` included — the default allowlist forwards the
`instance_device:node_disk_io_time_seconds:rate1m` recording rule, only the raw
counter is missing); the PhysicalServer set activates once its metrics are added
to the custom allowlist ([5.2](#52-the-pm-dictionary-metric-catalog)). IDs
(`performanceMeasureDefinitionId`/`performanceMeasureId`) are synthesized and
stable per [5.8.3](#583-catalog-entry-schema).

---

## 10. Subscription Implementation (P4)

Subscriptions are the Performance API's **delivery** half (a PM Job only
*collects/defines* — [§5](#5-data-model-mapping)). This section details how they
are built.

### 10.1 Values are delivered only via subscriptions

There is **no REST endpoint that returns measurement values**. `GET
/measurementJobs/{id}` returns job *metadata* — definition, `state`/`status`,
`measuredResources` (which resources), and `collectedMeasurements` (a
`CollectedMeasurement` **catalog**: which measures/resource-types, with
`timeAdded`/`timeDeleted`/`isCurrentlyMeasured`) — but **no sample values**. The
actual `PerformanceMeasurementRecord` values live in the Store and reach a
consumer **only** through a subscription report. (In our design the data is
PromQL-queryable in Thanos, so a direct "query measurements" endpoint is trivial
to add, but it is **not** in clause 3.7 — a non-standard extension, outside O2
conformance.)

### 10.2 Reuse vs net-new

The delivery machinery is largely reused from the alarms service; the net-new
work is the **reporter**.

| Reused | Path |
|---|---|
| Generic notifier engine (worker, provider interfaces, retry) | `internal/service/common/notifier/` |
| Outbox + cursor + subscription models | `internal/service/common/db/models/` |
| Subscription + notification repo helpers | `internal/service/common/repo/` |
| Provider-adapter + listener + migration templates | `internal/service/alarms/internal/{notifier_provider,listener,db/migrations}/` |

**Key difference from alarms:** alarms is event-driven (DB change → PG NOTIFY →
notifier). Performance has no DB-change trigger (data is in Thanos), so a
**reporter** polls on a schedule, writes reports to the **same outbox**, and the
existing notifier delivers them. Net-new: the reporter, the reporting-frequency
state machine, and FILE/STREAM delivery.

### 10.3 The reporter engine

Per subscription, driven by `measurementReportingFrequency`:

1. tick on `reportInterval`;
2. evaluate `subscriptionCriteria` (AND-combined, [§5.5](#55-subscriptions-and-performancesubscriptioncriteria)) — `jobCriteria` → jobs, `resource*Criteria` → the resolver, `measurementCriteria` → catalog definitions;
3. query Thanos (`step`, `counterWindow` — [§5.8](#58-schema-reconciliation-and-the-measurement-mapping-catalog));
4. assemble the nested `PerformanceMeasurementReport → JobReport → ResourceReport → MeasurementValue`;
5. enqueue to the outbox → the notifier delivers it.

### 10.4 Reporting-frequency semantics (the stateful part)

`PerformanceReportingFrequency` drives behaviour:

- `subscriptionMode`: `SAMPLE` (emit every interval), `ON_CHANGE` (emit only on
  change), `TARGET_DEFINED` (producer picks).
- `suppressRedundant` + `heartbeatInterval`: suppress unchanged values but emit
  at least once per heartbeat.

This needs **per-(subscription, series) last-sent state** under a single active
reporter — in-memory and best-effort for the MVP (see
[§10.9.1](#1091-single-active-reporter-best-effort-mvp)). The interface models a
**single** `PerformanceReportingFrequency`; multiple cadences are achieved with
**multiple subscriptions** ([§9.2.2](#92-material-items--design)).

### 10.5 Delivery mechanisms

**The MVP delivers reports via NOTIFICATION only.** The service advertises only
NOTIFICATION and rejects a subscription that requests any other mechanism with a
`400 ProblemDetails` until that mechanism is implemented.

**NOTIFICATION (MVP, P4).** The reporter POSTs each `PerformanceMeasurementReport`
to the subscription `callback` (declared in `openapi.yaml`) via the shared
outbox + notifier, reusing the alarms delivery path.

**FILE and STREAM — deferred (P5, post-MVP).** Out of scope for this design and
not implemented. The reporter is shared, so only the last-mile delivery differs
when they are added later: FILE would serialize reports (3GPP TS 32.435 XML) to
storage with a FileReadyNotification plus a pull endpoint; STREAM would produce
reports to a broker (e.g. Kafka). Their protocols and contracts are defined when
demand is concrete.

### 10.6 Persistence and API

- A `performance_subscription` table + reuse of the outbox/cursor tables; repo
  CRUD + `WithTransaction` (migrations/models copied from alarms).
- Five generated handlers: `POST`/`GET`(list)/`GET`/`PATCH`/`DELETE`
  `performanceSubscriptions` over the P0 OpenAPI contract.
- Subscriber RBAC scope + `security` annotations per **DD-004**; callback
  validation reuses the shared O2 policy ([§10.9.3](#1093-callback-safety)).

### 10.7 Resilience

Reuses the outbox retry/backoff/cursor; adds bounded retention and storm control
on reconnect, and reports delivery/data-unavailable failures via the job `status`
and the subscription `DATA_UNAVAILABLE` contract — detailed in
[§9.2.3](#923-delivery-resilience-connection-loss-data-unavailable-storm-control-clause-21726)
and [§9.2.1](#921-pm-job-failure-reporting-clause-21726).

### 10.8 Testing

- **Unit:** criteria matching; the frequency state machine
  (`ON_CHANGE`/`suppressRedundant`/heartbeat); report assembly.
- **Integration:** mock Thanos → reporter → outbox → notifier → test callback.
- **envtest:** subscription repo; **e2e:** a real subscription delivering to a
  test callback.

### 10.9 Correctness and security

Three design decisions that the reporter must honour (resolving the
correctness/security gaps in the subscription design).

#### 10.9.1 Single active reporter (best-effort MVP)

The reporter is **stateful** (last-sent value per series for `suppressRedundant`
/ `ON_CHANGE`). For the **MVP it is best-effort** — it tolerates brief gaps and
occasional redundant reports around restart/failover, which keeps the design
simple.

- **One active reporter.** Run the reporter as a **single-replica Deployment**
  (or, for lower failover downtime, leader-elected via a Kubernetes `Lease`) so
  there is normally one active instance — avoiding steady-state duplicate reports
  from multiple replicas.
- **In-memory state.** `suppressRedundant`/`ON_CHANGE` state is held in memory.
  On restart the reporter starts fresh and its next tick emits a **full snapshot**
  (treated as a first report); `heartbeatInterval` then re-establishes the
  baseline. No state table, no transactional coupling.
- **Best-effort contract.** On restart/failover expect (a) a brief **gap** for the
  downtime window (no backfill), (b) one **redundant** snapshot, and (c) possibly
  a few **duplicate** reports during leader overlap. Duplicates are already within
  the at-least-once delivery contract (outbox + retry), and gaps are consistent
  with the spec's CONNECTION LOST / DATA UNAVAILABLE handling (clause 2.1.7.2.6).

**Post-MVP (gapless / exact-once).** If an SMO needs no-gap, no-duplicate
reporting (e.g. billing/SLA), persist per-`(subscriptionId, series)` last-sent
state + `lastReportTime` and make the state-write + outbox-enqueue a single
transaction **fenced against a stale leader** — either a Lease fencing token
checked in that transaction, or a unique `(subscriptionId, window)` report key
enforced by a constraint (so a duplicate/stale commit fails). Deferred beyond the
MVP.

#### 10.9.2 "No data this interval" has a defined contract

The `PerformanceMeasurementReport` schema cannot be empty (`jobReports` ≥1 →
`measuredResources` ≥1 → `measurementValues` ≥1), so a tick with no values emits
**no report**. Three distinct cases, each with an explicit contract so a consumer
never has to infer a fault from raw silence:

- **Unchanged values** (the subscription resolves to ≥1 series, but nothing
  changed under `suppressRedundant`/`ON_CHANGE`): `heartbeatInterval` guarantees a
  report at least that often, so for these subscriptions silence beyond the
  heartbeat **is** a detectable fault.
- **Empty match** (the criteria currently resolve to **zero** series/resources):
  the reporter legitimately emits nothing and this is **not** a fault — the
  heartbeat/liveness contract does **not** apply (there is nothing to heartbeat).
  The empty-match condition is surfaced in the subscription representation (an
  `extensions` indicator, and derivable from the referenced jobs'
  `measuredResources`), not via silence. Liveness is therefore anchored to "the
  subscription has matching series", not to raw absence.
- **Data unavailable** (the subscription *should* have data — it resolves to ≥1
  resource — but Thanos is unreachable or a collector reports no data, so a complete
  outage returns zero series): the **heartbeat report still fires on schedule** and
  carries the outage signal at whatever level is actually known. Inventory
  (DD-PERF-001 `objectClass` identity) always yields the matched **resources** — even
  on a cold start, when the reporter has no prior series state and therefore cannot
  enumerate per-series dimensions (e.g. a node's disk `device` labels). So the signal
  is anchored at the **resource/job level**: each affected resource carries a
  **`DATA_UNAVAILABLE` indicator**, realized as a single dimension-less
  `measurementValue` flagged `DATA_UNAVAILABLE` (which satisfies the schema's ≥1-value
  rule without needing per-series labels). Each flagged value states its scope
  explicitly — an **`unavailableScope`** of `RESOURCE` (the whole resource is down,
  e.g. a cold start) versus `MEASURE` (a single measure), plus the affected
  `measurementTypeId` for the `MEASURE` case — so a subscriber can distinguish a
  resource-wide outage from a `suppressRedundant` report that flags one unavailable
  measure and suppresses its unchanged siblings. When the sub-resource dimensions
  *are* known (e.g. from prior in-memory series state), the report instead lists one
  flagged
  entry **per known dimension** (e.g. per disk `device`). Either way the subscriber is
  actively notified rather than inferring the outage from silence; the signal does
  **not** depend on an empty-values report or on polling job `status` (`status` =
  `DEGRADED`/`FAILED` still reflects it for job readers). Partial data that *is*
  returned is flagged `isSuspect`.

#### 10.9.3 Callback safety

Subscriptions **reuse the existing shared O2 callback validation**
(`commonapi.ValidateCallbackURL`) wired into the `POST`/`PATCH` handlers exactly
as the alarms and cluster subscription services do — there is **no
Performance-specific callback policy**. Any hardening of that shared validation
applies to all O2 subscription services and is tracked in the common layer, not
here.

Separately, enforce a per-tenant subscription quota + global cap so subscriptions
cannot DoS the reporter or shared ACM Thanos.

---

## Appendix A: REST Resource / Method Coverage

| Resource | Method | Cat | Notes |
|----------|--------|-----|-------|
| `/measurementJobs` | POST | M | Create job (virtual); 201 `MeasurementJob` |
| `/measurementJobs` | GET | M | List; filter / all_fields / fields / exclude_fields / exclude_default / nextpage_opaque_marker |
| `/measurementJobs/{id}` | GET | M | Get one |
| `/measurementJobs/{id}` | PATCH | M | merge-patch; 403 preinstalled, 404, 412 etag |
| `/measurementJobs/{id}` | DELETE | M | 204; 409 if not suspended; 403 preinstalled; 404 |
| `/measurementJobs/{id}/suspend` | POST | M | 202; `MeasurementJobSuspendRequest` (time window); 409 deprecated; 404 |
| `/measurementJobs/{id}/resume` | POST | M | 202; 409 deprecated; 404 |
| `/performanceServiceConfiguration` | GET | M | `retentionPeriod` (+ extensions) |
| `/performanceServiceConfiguration` | PUT | M | whole replace; 412 etag |
| `/performanceServiceConfiguration` | PATCH | M | merge-patch; 412 etag |
| `/performanceSubscriptions` | POST | M | `PerformanceSubscriptionData` → 201 `PerformanceSubscriptionInfo` |
| `/performanceSubscriptions` | GET | M | List; filter / field selectors / paging |
| `/performanceSubscriptions/{id}` | GET | M | Get one |
| `/performanceSubscriptions/{id}` | PATCH | M | merge-patch; 412 etag |
| `/performanceSubscriptions/{id}` | DELETE | M | 204; 404 |

Unsupported methods return 405 per ETSI GS NFV-SOL 013 clause 6.4. Errors use
`ProblemDetails` (RFC 7807) per clause 3.1.5.

**Measure discovery (cross-service).** Clause 3.7.4 defines no dictionary resource
on the performance API; the O-Cloud IM links the PM Dictionary from the
inventory/cluster `ResourceType`s (as alarm dictionaries are). These GET endpoints
let an SMO discover the measure names/IDs for `measurementSelectionCriteria`,
served from the performance service's generated catalog. A measure owns exactly one
layer ([DD-PERF-001](#dd-perf-001-measured-object-identity-via-objectclass)), so its
definition appears in that layer's dictionary only:

| Resource (service) | Method | Cat | Notes |
|--------------------|--------|-----|-------|
| `/resourceTypes/{id}/performanceDictionary` (resource-server) | GET | M | PM Dictionary for a physical `Resource` type |
| `/nodeClusterTypes/{id}/performanceDictionary` (cluster-server) | GET | M | PM Dictionary for a `NodeCluster` type |
| `/clusterResourceTypes/{id}/performanceDictionary` (cluster-server) | GET | M | PM Dictionary for a `ClusterResource` type (net-new — no alarm analog) |
| `/performanceDictionaries/{id}` (resource- & cluster-server) | GET | M | Fetch a dictionary by `performanceDictionaryId` |

The subresource style is used uniformly across all three owning types (not the
field-plus-subresource mix the alarm dictionaries carry). These endpoints live on
the **inventory and cluster servers**, mirroring where `alarmDictionary` is served;
their content is the performance service's catalog ([5.2](#52-the-pm-dictionary-metric-catalog)).

## Appendix B: Files to Create and Modify

**Create — `internal/service/performance/`** (mirroring `internal/service/alarms`):
`api/openapi.yaml` (+ `api/tools/{generate.go,oapi-codegen.yaml}` →
`api/generated/performance.generated.go`), `api/server.go`
(`PerformanceServer`/`PerformanceServerConfig`, `baseURL =
constants.O2IMSPerformanceBaseURL`, `DefaultRetentionPeriod`), `cmd/{root.go,
serve.go,migrate.go}`, `serve.go`, `migration.go`,
`internal/db/{migrations,models,repo}` (outbox + subscription-info +
performance-job + performance-service-configuration tables; repo interface +
mock), `internal/serviceconfig/serviceconfig.go`,
`internal/notifier_provider/{subscription.go,notification.go}`,
`internal/listener/pg_listener.go`, and net-new `internal/thanos` (query
client + PromQL translation), `internal/pmdictionary` (allowlist catalog),
`internal/resolver` (resource-scope; uses the shared `common/clients`
cluster-server/resource-server clients), `internal/reporter` (subscription ticks).

**Modify — central wiring:**

- `main.go` — register `GetPerformanceRootCmd`.
- `internal/constants/constants.go` — `O2IMSPerformanceAPIPath`,
  `O2IMSPerformanceBaseURL = O2IMSPerformanceAPIPath + APIVersionV2`, endpoint
  segments, `PerformanceServerCmd`.
- `internal/controllers/utils/constants.go` — `InventoryPerformance` /
  `InventoryPerformanceServerName`, `PerformanceServerArgs`,
  `PerformancePasswordEnvName`.
- `internal/controllers/utils/{utils.go,types.go}` — `HasDatabase`,
  `NeedsOAuthAccess`, `GetServerDatabasePasswordName`, `GetServerArgs`;
  condition types + Available/Error name→type maps.
- `internal/controllers/inventory_controller.go` —
  `setupPerformanceServerConfig` + call site; pod-ready list; deployment-status
  list; ingress path rule; used-config status.
- `internal/controllers/inventory_controller_postgres.go` — add
  `PerformancePasswordEnvName` to `createPasswords`.
- `api/inventory/v1alpha1/inventory_types.go` — `PerformanceServerUsedConfig`
  (+ `make generate` deepcopy).
- `config/rbac/` — `clusterrole_performance_server.yaml` (hand-maintained; must
  grant `get` on
  `multiclusterobservabilities.observability.open-cluster-management.io` for the
  effective collection interval, plus read on the allowlist ConfigMaps in
  `open-cluster-management-observability` and on the Thanos Service) (+
  role/rolebinding if needed), `performance-server` SA in
  `service_accounts_services.yaml`,
  bindings in `clusterrolebindings_services.yaml`, register in
  `kustomization.yaml`; update `oran_o2ims_user_roles.yaml` /
  `oran_o2ims_oauth_role_bindings.yaml` per **DD-004**.
- `config/prometheus/services-monitor.yaml`, CSV
  `config/manifests/bases/oran-o2ims.clusterserviceversion.yaml`, regenerate
  `bundle/`.
- `must-gather/gather` — `gather_resource` for performance resources.

**Modify — cross-service (measure discovery, [Appendix A](#appendix-a-rest-resource--method-coverage)):**

- `internal/service/resources/api/openapi.yaml` (+ handlers) — add
  `/resourceTypes/{id}/performanceDictionary` and `/performanceDictionaries/{id}`
  GET, mirroring the existing `alarmDictionary` endpoints.
- `internal/service/cluster/api/openapi.yaml` (+ handlers) — add
  `/nodeClusterTypes/{id}/performanceDictionary`,
  `/clusterResourceTypes/{id}/performanceDictionary` (net-new — no alarm analog),
  and `/performanceDictionaries/{id}` GET.
- The performance service's `internal/pmdictionary` catalog is the source of
  truth; the inventory and cluster servers serve the dictionary content it
  generates (cross-service read, analogous to how alarm dictionaries are
  populated). Update RBAC/role coverage and `security` annotations on those
  services per **DD-004**.

## Appendix C: Document Version History

| Version | Date | Author | Change |
|---------|------|--------|--------|
| 0.1 | 2026-11-05 | @browsell | Initial proposal (in review): `O2ims_InfrastructurePerformance` over ACM Observability — virtual PM jobs over Thanos, single-owner attribution (DD-PERF-001), Measurement Mapping Catalog, NOTIFICATION-first subscriptions, feasibility-spike gate, Tier-0 golden set |
