<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Generated performance dictionaries

**These files are not publishable O-RAN dictionaries.** Review found three
incorrect `CC` assignments for raw lifetime counters and two unsupported `SI`
assignments for instantaneous status gauges. Those five `collectionMethod`
values have been withdrawn and are now `null` in this local draft format.
New source definitions also leave the O-RAN collection method unresolved when
the allow list supplies no measurement contract. All three dictionaries
explicitly record incomplete standards validation. Resource attribution is
assigned independently of that review.

Draft dictionaries generated from the default ACM allow-list contents supplied
on 2026-11-26 and the custom allowlist containing the seven Ironic metric names
supplied by the user, using the mapping model in
[the performance proposal](../o2ims-performance.md#583-catalog-entry-schema).
The captured default snapshot contains `observability-metrics-allowlist` at
resource version `27155623`. The custom ConfigMap is a separate generation
input, [observability-metrics-custom-allowlist.yaml](observability-metrics-custom-allowlist.yaml);
the captured default ConfigMap data remains unchanged.

| Dictionary | Definitions | Scope |
|------------|------------:|-------|
| [ClusterResource (Kubernetes node)](cluster-resource.json) | 52 | Node capacity, operations, OS measurements, devices, volumes and metadata |
| [NodeCluster](node-cluster.json) | 236 | Cluster measurements and cluster-associated workload, virtualization, storage, control-plane, health, policy and recommendation series |
| [PhysicalServer](physical-server.json) | 7 | Seven direct Ironic/BMC measurements |

The 295 definitions account for all 291 `(data section, metric name)` candidates
(a candidate may be covered under more than one owner — e.g. a metric measured at
both the cluster and node layers).
There are 287 canonical source candidates and four compatibility aliases.
Several definitions can share a source: capacity and allocatable gauges are
split by resource/unit; raw counters and rates have separate meanings;
physical-host definitions reuse node measurements through the inventory hosting
edge. Existing names and identifiers are preserved. New platform definitions
use their source metric names; user-workload definitions prefix those names with
`uwl.` to keep configuration provenance distinct.

These are reviewable data artifacts. `format`, `status`, `source`,
`inventoryResourceTypeId`, `standardsValidation`, `contentSha256` and the array/envelope names are local
draft-format fields. Definition fields follow the proposal's section 5.8.3
example. The files have not been validated against the WG10 dictionary schema
and are not ready-to-serve O-RAN API responses. Resource classes are templates:
no live inventory ResourceType UUIDs were supplied, so
`inventoryResourceTypeId` remains `null` until each dictionary is bound to an
actual supported ResourceType.

## Supporting files

- [allowlists.yaml](allowlists.yaml) preserves both supplied default ConfigMap data
  sections, `metrics_list.yaml` and `uwl_metrics_list.yaml`, in a YAML List.
  Metadata is reduced to source identity and resource version; insignificant
  trailing whitespace is removed. Recording and collection expressions retain
  the escaped quotes present in the supplied data.
- [observability-metrics-custom-allowlist.yaml](observability-metrics-custom-allowlist.yaml)
  supplies seven additional platform metric names for this generation. The
  effective platform `names` list contains the 214 default names plus these
  seven additions; user-workload configuration is unchanged.
- [prometheus-mappings.json](prometheus-mappings.json) maps each definition UUID
  to a PromQL template, source metrics, required identity labels, dimensions and
  validation requirements. These implementation mappings are separate from the
  dictionary definitions.
- [coverage.json](coverage.json) accounts for all 291 distinct
  `(data section, metric name)` candidates, including selector-only metrics,
  recording-rule outputs, rename endpoints and dynamic collection entries.
  It assigns every candidate to a resource class and dictionary definition:
  287 are `MAPPED_TO_DRAFT` and four are `MAPPED_COMPATIBILITY_ALIAS`, referring
  to their canonical-name definitions. None is deferred. Original selectors,
  recording expressions, renames and SNO conditions are preserved.
- [cpu_sample_projection.py](cpu_sample_projection.py) is an executable reference
  for selecting a CPU pair from verified raw events, rejecting intervening stale
  markers, incomplete history and conflicting samples. It has no storage client.
- [test_metric_semantics.py](test_metric_semantics.py) checks that instantaneous
  and five-minute CPU rates keep distinct definitions, coverage references and
  mapping UUIDs, and require source-rule verification, explicit forwarded-source
  bindings and provenance validity intervals before evaluation/publication.
- [test_query_contracts.py](test_query_contracts.py) checks empty and nonempty
  source-matcher rendering, rate-window recovery after one missed forward and
  insufficient samples at an hourly resolution.

The input combination here is the supplied name-only custom allowlist: its
positive metric names extend the default platform list. This regeneration does
not implement arbitrary ACM override, removal or custom recording-rule merging.

## Ironic hardware metrics custom allow list

[observability-metrics-custom-allowlist.yaml](observability-metrics-custom-allowlist.yaml)
is an ACM ConfigMap for the six Ironic `baremetal_*` temperature and health
families identified in the feasibility spike, plus
`baremetal_last_payload_timestamp_seconds` for per-node payload freshness.
The timestamp metric is documented in the
[Ironic exporter release notes](https://docs.openstack.org/releasenotes/ironic-prometheus-exporter/2024.1.html).
The ConfigMap uses the hub namespace and platform-metric key described in
[ACM's custom metrics documentation](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.14/html/observability/observing-environments-intro#observability-adding-custom-metrics).

The exporter and its Prometheus scraping must already be enabled. This file
allows ACM forwarding of metrics that are present; it does not enable BMC
collection or guarantee that every sensor family is available on every host.
It contains explicit metric names rather than the internal `ironic_*`
provisioning-operation metrics.

`machine_nvm_avg_power_budget_watts`, listed alongside the hardware metrics in
the earlier spike, is a
[cAdvisor NVM power-budget metric](https://github.com/google/cadvisor/blob/master/docs/storage/prometheus.md),
not an Ironic sensor metric, and is not included here.

If the custom ConfigMap already exists, merge these names into its existing
`data.metrics_list.yaml` content to retain other additions, exclusions and
rules. From `docs/proposals/o2-ims-performance`, apply the prepared
configuration with:

```bash
oc apply -f performance-dictionaries/observability-metrics-custom-allowlist.yaml
```

Verify the hub's `local-cluster` forwarding in ACM Thanos by listing the metric
families returned by this query:

```promql
count by (__name__) (
  {__name__=~"baremetal_(temp_cpu_celsius|temp_systemboard_celsius|temperature_status|fan_status|power_status|drive_status|last_payload_timestamp_seconds)",cluster="local-cluster"}
)
```

Compare the returned `__name__` labels with all seven names in
[the custom allowlist](observability-metrics-custom-allowlist.yaml). Mark each
family present only if its name appears; mark every missing family **UNVERIFIED**.
The check passes only when all seven families are present from `local-cluster`.
A missing family needs investigation: the exporter may not expose every sensor
on every host. This checks family presence, not per-host coverage or payload
freshness; metrics from other clusters cannot satisfy it.

This configuration is included as a local dictionary-generation input.
`source.customAllowlistIncluded` is `true` and source metadata identifies both
input files. The captured `allowlists.yaml` still preserves the original
default-only snapshot. These artifacts do not establish whether the custom
ConfigMap has been applied or whether the metrics are already forwarded to ACM.

## Resource attribution

The target classes are cluster, node and physical server. Pod, container, VM,
namespace, service and volume labels describe the subject of a series within
one of those resource layers; they do not require additional dictionary
ResourceTypes. Missing unit/type metadata is recorded separately and does not
prevent assigning the resource class.

Cluster-wide and workload/service series are associated with the observed
owning/origin `cluster` and keep only their genuine sub-resource / measured-identity
labels as dimensions (a per-metric keep-list; `__name__`, `cluster`, resolution
identity labels, and pure collector/provenance labels such as `tenant_id`,
`receive`, `clusterID` are always dropped; `pod`/`job` are kept per metric only
when they identify the measured workload/component, else dropped). This
includes recommendation, health, policy, storage and user-workload series.
A VM or hosted-control-plane label does not automatically change that cluster
identity: attribution to a different represented cluster requires a verified
inventory relationship. A cluster-associated per-pod or per-service value is
not presented as a cluster total.

Node-local kubelet, machine-capacity, node-specific descheduler, accelerator and
node-metadata series are assigned to KubernetesNode. Where the supplied data
does not establish an identity label, the mapping specifies a node-label or
exporter-target-to-inventory join and records the required validation. It does
not equate an arbitrary exporter `instance` with a node hostname. Node OS
measurements are owned **solely by KubernetesNode (ClusterResource)** — they are
no longer also published as PhysicalServer definitions (single owner per metric).
The seven direct Ironic/BMC definitions resolve to the physical inventory Resource
without requiring a Kubernetes node or a one-to-one hosting relationship. Genuine
server-hardware sensors read by node-exporter (e.g. `node_hwmon_*`, EDAC, RAPL)
would instead be owned by PhysicalServer and resolve through
`ClusterResource.ResourceID`; none are in the current draft allowlist.

For direct hardware measurements, resolve `node_name` through the named
BareMetalHost, `node_uuid` through the Ironic node identifier held in
`BareMetalHost.status.provisioning.ID`, or `redfish_system_uuid` through a
verified BMC/system UUID association. The Ironic UUID is not assumed to equal a
Kubernetes UID. The `cluster` label identifies the collecting cluster, while
`instance` identifies the exporter endpoint; neither alone identifies the
physical server. The mapping records these alternative joins and omits
unresolved or ambiguous series.

Hardware status definitions use the unit hint `status` and preserve the
producer's codes and sensor labels. They are not declared boolean or assigned
SI automatically. Temperature definitions use `celsius`; payload freshness uses
`seconds` for the Unix timestamp value. The observation time remains the
Prometheus sample timestamp. All seven collection methods remain unresolved
draft fields, independently of their completed resource-class assignments.

New source mappings use no implicit aggregation and preserve all remaining
labels. Cluster totals, weighted ratios and latency percentiles require
separate named recipes with an appropriate aggregation; simply summing every
source value would change its meaning. Info/label families are retained as
`CONTEXT_INDICATOR` entries so their labels remain available without treating a
constant info-series value as a utilization KPI.

The former blanket deferrals by metric family have been removed. Resource
attribution is now assigned for every candidate; unresolved producer units,
runtime identity bindings and collection methods have their own review fields.
Unit values on newly added definitions are either policy hints requiring
producer validation, or `null` when the unit cannot be determined (including
mixed-resource gauges). A null unit is a local draft placeholder.

## Query and value semantics

`node_namespace_pod_container:container_cpu_usage_seconds_total:sum_irate`
and the corresponding `:sum_rate5m` have independent measurement definitions.
[Prometheus `irate()`](https://prometheus.io/docs/prometheus/latest/querying/functions/#irate)
uses the latest two samples;
[`rate()`](https://prometheus.io/docs/prometheus/latest/querying/functions/#rate)
averages over its range, here five minutes. Equal units of cores do not make
the two calculations interchangeable. These two fixed-calculation definitions
select a verified output for their required calculation, with no fallback to
the other calculation.

The supplied ACM snapshot contains a rename from `:sum_irate` to `:sum_rate5m`.
It is preserved as source evidence, with a catalog annotation in
`allowlists.yaml`; the snapshot is not a proposed replacement ACM configuration.
That rename is explicitly excluded from semantic aliasing. Each mapping's
`recordingRuleRequirement.sourceBinding` lists candidate forwarded names and
queries. The instantaneous definition can read `:sum_irate`, or a forwarded
`:sum_rate5m` only when provenance proves that it is the renamed instantaneous
output. This does not assign the instantaneous calculation to the five-minute
definition. The latter separately requires a verified `rate(...[5m])` output.
For these two definitions, top-level `promql` illustrates the nominal name;
publication uses the candidate's `sourceSelector` with the marker-preserving
StoreAPI `sampleRead` contract, plus a per-evaluation `seriesPresencePromql` veto.
Select candidates by verified binding, never by trying
queries in order or joining them with `or`.
An unverified or conflicting binding yields data unavailable. Both names remain
in the captured SNO collection policy.

Each runtime binding must identify its exact cluster, source channel, source
matchers, forwarded name, source-rule and forwarding-configuration hashes, and
a finite UTC validity interval `[validFrom, validUntil)`. Verification of the
current configuration does not establish historical validity. Split range
reads at binding boundaries; values outside verified intervals are unavailable.
A raw HTTP range vector discards stale markers. A later presence check can
also miss a stale interval followed by a resumed series, so neither proves
that an older retained sample remained current through the evaluation.
The publication path therefore requires a complete raw event history from
one verified consistent read view of the exact physical series.

Use the existing Querier's gRPC
[StoreAPI `Series` RPC](https://github.com/thanos-io/thanos/blob/main/pkg/store/storepb/rpc.proto),
compiling `sourceSelector` into metric-name and label matchers. Request
`max_resolution_window=0`, `aggregates=[RAW]`, `skip_chunks=false` and
`partial_response_strategy=ABORT`. Read from the first evaluation minus the
verified effective lookback through the final evaluation. Buffer all split
chunks until the stream succeeds. Clip decoded events to the inclusive requested
read bounds (`read_start_ms` and `read_end_ms` in the reference), then validate
conflicts across that entire interval before selecting a value for any tick.
A conflict invalidates every tick in the read, including ticks before the
conflicting timestamp; conflicting chunk overhang outside the requested bounds
is discarded. Only after validation may projection exclude events after its
evaluation tick. Keep source and replica labels intact; never
combine a value from one replica with stale boundaries from another.

Decode the raw chunks before filtering non-finite values, preserving the
[Prometheus stale-marker bit pattern](https://github.com/prometheus/prometheus/blob/main/model/value/value.go)
`0x7ff0000000000002` as a boundary event. For a selected pair at `s` and evaluation
`t`, reject it if any stale boundary lies in `(s, t]`. Apply provenance validity
and lookback checks to the same pair. Select the latest event at or before
`t`; a stale latest event yields no value. A resumed series can contribute only
its newer complete pair, never a new timestamp attached to an older value.
Retries replace the whole event history and repeat every check.

For example, with events `90: 0.2`, `100: stale`, `130: 0.8`, a presence check at
120 must return no value while the series is stale. At 150 it can return `1`,
but the retained `[90, 0.2]` pair must still be rejected
because the boundary at 100 follows it. The new `[130, 0.8]` pair can be selected
and independently checked. A marker exactly at evaluation time rejects the
earlier pair; a marker after evaluation time does not.

Verify the deployed source path preserves markers and offers consistent
per-series read semantics over the full interval. A successful StoreAPI stream
alone does not prove this property. These artifacts do not establish whether
the existing ACM deployment exposes that capability. Until it is verified,
report data unavailable for these fixed-calculation definitions; keep ACM
unchanged. HTTP range-vector, downsampled or partial responses are not fallback
proof. Publication is as of the verified read view, not a claim that later
ingestion cannot revise historical data. The executable
[reference projection](cpu_sample_projection.py) demonstrates the event scan;
it does not implement or validate a storage adapter.

The subsequent `seriesPresencePromql` request remains a veto. Run it through
`/api/v1/query_range` on the original job grid clipped to the binding, with
`max_source_resolution=0`, `dedup=false` and `partial_response=false`. It uses
`group without (__name__)` around the instant selector and matches the exact
non-name label set, including replica labels. Missing or stale presence, a
failed/partial response, or unmatched labels yields data unavailable. Never
carry presence forward. Presence cannot prove there was no intervening stale
boundary, supply a source timestamp, validate provenance or revive a rejected
pair. Both fixed-calculation definitions and every forwarded-name candidate
use these same rules.

A rule or forwarding change ends the old binding and requires a new
verification. `sourceWindow` describes the calculation window, separately from
the raw read window and provenance validity.
These artifacts provide binding contracts and candidates; they contain no
verified live bindings.

The separate `node_namespace_pod_container:container_cpu_usage_seconds_total:sum`
definition represents the captured namespace aggregate. At each evaluation its
source rule prefers the namespace sum of `:sum_irate` where present, otherwise
the namespace sum of `:sum_rate5m`. A namespace can switch calculations between
evaluations, and different namespaces can use different branches concurrently.
The aggregate does not encode the chosen branch. Its input calculations need
producer verification; it is a mixed-calculation measurement under its own
definition ID, separate from both fixed-calculation definitions.

Recording-rule outputs are queried directly. Existing rates, ratios and sums
receive no additional `rate()` operation. The CPU utilization percentage
explicitly multiplies the source ratio by 100; its source rule's scale must be
confirmed before publication. Raw CPU-time and memory-pressure queries still
return lifetime-counter snapshots in seconds, but their O-RAN collection method
is unresolved. The 58 `GAUGE` values are proposals for the returned
measurements, not verified WG10 assignments. Prometheus source kinds remain
separate in `sourceMetricKinds`; a source type alone does not determine an
O-RAN collection method.

[3GPP TS 32.404, clause 3.3(b)](https://www.etsi.org/deliver/etsi_ts/132400_132499/132404/18.03.00_60/ts_132404v180300p.pdf#page=11)
lists collection methods.
[3GPP TS 32.401, clause 4.2.2](https://www.etsi.org/deliver/etsi_ts/132400_132499/132401/19.00.00_60/ts_132401v190000p.pdf#page=14)
defines CC with a reset at each granularity period. A Prometheus lifetime
counter is not equivalent to that result. Likewise, SI requires collection
behavior beyond reading a boolean gauge. No interval conversion or SI sampling
has been implemented by these templates.

| Dictionary | Measurement | Withdrawn assignment |
|------------|-------------|----------------------|
| KubernetesNode | `cpuTimeSeconds` | `CC` |
| KubernetesNode | `memoryPressureWaitingTimeSeconds` | `CC` |
| KubernetesNode | `nodeCondition` | `SI` |
| KubernetesNode | `nodeUnschedulable` | `SI` |

`prometheus-mappings.json` records each withdrawal and its reason under
`collectionMethodReview`. New source definitions record their method as
`UNSPECIFIED`, separately from resource attribution. Every mapping requires
`standardsCollectionMethod` validation. `null` is an unresolved draft placeholder,
not a claim that the actual O-RAN schema accepts a null collection method.
Query templates, source references and identifiers are retained; resource-class
coverage does not establish standards conformance for the other fields.

The supplied snapshot changes three assumptions in the proposal's golden set:

- `instance_device:node_disk_io_time_seconds:rate1m` and
  `instance_device:node_disk_io_time_weighted_seconds:rate1m` are already
  allow-listed. Disk busy-time and weighted-time rates can use those outputs
  without forwarding the raw disk counters. This establishes configured
  coverage, not observed series availability. Both retain the `device`
  dimension; weighted time is not a bounded utilization percentage.
- The listed cluster memory ratio is `cluster:memory_usage:ratio`, rather than
  `cluster:memory_utilized:ratio` in the proposal's table.
- The default snapshot contains no `baremetal_*` metrics. The supplied custom
  list now adds seven hardware definitions: two temperatures, four status
  families and one payload timestamp. No power-draw or NVM power-budget
  definition is added; `baremetal_power_status` is a status code, not watts.

Node-exporter mappings use `(cluster, instance)` according to the earlier
[feasibility findings](../perf-spike-findings.md#risk-1--identity-join-make-or-break--green).
Node-specific kube-state-metrics mappings use `(cluster, node)`, because its `instance` label
identifies the exporter. Cluster mappings require `cluster`. Each join needs
verification against the current series and inventory. Direct hardware (BMC)
mappings resolve BMC/BareMetalHost identity as described above. Server-hardware
sensors read by node-exporter (owned by PhysicalServer) would walk
`ClusterResource.ResourceID` and must be omitted for virtualized, one-to-many,
missing or ambiguous hosting relationships; none are in the current draft.

`${scope}` is a template placeholder for nonempty, inventory-derived, escaped
label matchers appropriate to each mapping's identity labels. An empty resolved
scope returns no records. `${counterWindow}` is independent of the query step:
default to `max(5m, 3 * effective ACM forwarding interval)` to retain two samples
through one missed forward on a regular cadence. Increase the window to account
for forwarding delay or jitter. Require at least two actual forwarded samples;
longer gaps still yield data unavailable, never zero. For a 180-second forwarding
interval the default is 540 seconds: if the sample at 360 is missed, the samples
at 180 and 540 remain available at evaluation time 541. PromQL ranges are
[left-open and right-closed](https://prometheus.io/docs/prometheus/latest/querying/basics/#range-vector-selectors).
Templates are not executable until these variables are resolved. Recording
rules are evaluated by ACM; raw metrics referenced only inside their expressions
need not themselves be forwarded to Thanos.

New source templates use `${scope}${sourceScope}`. `${sourceScope}` is an optional
suffix for verified runtime matchers that distinguish platform and user-workload
sources: a verified empty matcher list renders as `""`; a nonempty list renders
as `"," + ",".join(escapedMatchers)`, with no trailing comma. For example,
`go_goroutines{${scope}${sourceScope},service="kubernetes"}` renders as
`go_goroutines{cluster="example",service="kubernetes"}` when no source matcher
is needed. The required resource scope and fixed matchers remain present.
A ConfigMap data-key name is not itself a series label. If two configurations
resolve to the same forwarded series, resolve their equivalence and avoid
duplicate counting. An unresolved source selection still blocks execution;
it must not be treated as a verified empty matcher list.
The catalog's `sourceBindingPolicy` requires a separate selector and
`query_range` per collecting cluster and verified source binding. Intersect the
resource scope with that exact cluster and its own source matchers before
rendering. For example, bindings for A/platform and B/ocp yield two queries:

```promql
up{cluster="A",source="platform"}
up{cluster="B",source="ocp"}
```

Do not combine them as `cluster=~"A|B",source=~"platform|ocp"`, which also admits
the unverified A/ocp and B/platform pairs. Merge results after binding and
inventory validation, deduplicate equivalent forwarded series, and treat
conflicting overlaps as unavailable. CPU provenance intervals further partition
the queries by verified time coverage.

For selector-only allow-list entries, the original matcher restrictions are
included in the template; alternative selectors remain alternatives joined by
PromQL `or`.

Keep semantic dimensions such as `cpu`, `mode`, `device`, `mountpoint`, `fstype`,
`condition` and `status` — a per-metric keep-list, so any label not on it
(resolution identity, `cluster`, and pure collector/provenance labels such as
`tenant_id`, `receive`, `clusterID`) is dropped by default rather than silently
kept. `pod`/`job` are kept per metric only when they identify the measured
workload/component (e.g. `job=apiserver|etcd`), else dropped. Validate any
additional retained labels and their representation in the final report schema.
Do not discard dimensions, sum
legacy gauges with their replacement gauges, or arbitrarily select among
multiple series for the same resource and dimensions. Missing series yield
data unavailable; non-finite samples are omitted.

## Identifiers and publication

Dictionary and definition UUIDs are deterministic UUIDv5 values. Their namespace
is UUIDv5 of `uuid.NAMESPACE_URL` and
`https://github.com/openshift-kni/oran-o2ims/performance-dictionaries/draft/v1`.
Dictionary names are the resource class; definition names are
`<resource class>/<measurementName>`. Measurement integers use the final four
UUID bytes as an unsigned big-endian integer, replacing zero with one. The
generated set has no UUID or integer collisions. Sorting or removing unrelated
entries does not renumber surviving definitions. These identifiers are local
draft allocations, not standardized measurement IDs.

`source.parsedDataSha256` hashes the input map from each ConfigMap's name to its
parsed data sections, serialized by Python `json.dumps(..., sort_keys=True)`.
`source.effectiveDataSha256` hashes the effective sections after adding the
custom names to the default platform list. Each dictionary's `contentSha256`
similarly hashes its ordered definition array. No generation timestamp
participates in identity or content hashes. Existing dictionary and definition
identifiers remain stable. Adding the independent instantaneous CPU definition
does not renumber the five-minute definition.

Dictionary and query regression checks can be run from the repository root with:

```bash
python3 -B -m unittest discover -s docs/proposals/o2-ims-performance/performance-dictionaries -p 'test_*.py'
```

All dictionaries remain `DRAFT_REQUIRES_VALIDATION`. The allow list establishes
collection configuration, not current data availability or a complete metric
contract. Publication requires live series/label validation, deployed rule or
metric metadata validation for types and units, unambiguous inventory joins,
and reconciliation with the actual WG10 dictionary schema. Conditional SNO
collection, compatibility renames and legacy metric names are retained in the
coverage report. No Thanos data or live metadata was supplied for this
generation.

Producer references for interpreting the draft mappings:
[kube-state-metrics node metrics](https://github.com/kubernetes/kube-state-metrics/blob/main/docs/metrics/cluster/node-metrics.md),
[OpenShift cluster recording rules](https://github.com/openshift/cluster-monitoring-operator/blob/main/assets/cluster-monitoring-operator/prometheus-rule.yaml).
These describe upstream behavior; the deployed versions still need validation.
