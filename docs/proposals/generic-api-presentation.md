<!--
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
-->

# Proposal: Generic (De-O-RAN-ified) API Presentation Layer

```yaml
title: generic-api-presentation
authors:
  - Brent Rowsell
reviewers:
  - TBD
approvers:
  - TBD
creation-date: 2026-12-02
last-updated: 2026-12-02
```

## Summary

Add a second, product-neutral REST presentation for the **provisioning**,
**inventory**, **artifacts**, and **cluster** APIs that runs in parallel to the
existing O-RAN O2 IMS APIs. The generic APIs drop O-RAN-specific vocabulary,
path prefixes, and schema naming (`O2ims_infrastructure*`, `nodeCluster`,
`oCloudSite`, `deploymentManager`, `managedInfrastructureTemplate`, …) in favour
of a generic infrastructure-management vocabulary.

The generic APIs are implemented **purely as a presentation / translation
layer**. They reuse — unchanged — the existing database schemas, migrations,
collectors, repository layer, Kubernetes hub client, and shared HTTP
middleware (auth, field selection, filtering, metrics). No new persistence, no
new data collection, no new business logic. The only new code is: a generic
OpenAPI spec per domain, its generated types, a set of translation functions
(DB model / CR ⇄ generic DTO), and thin handlers that call the existing data
layer.

The O-RAN APIs remain fully supported and spec-compliant. The two surfaces are
two renderings of the same data.

## Motivation

The current REST APIs are intentionally O-RAN O2 IMS compliant. That compliance
is a requirement for SMO integration, but it also couples the public API surface
to O-RAN terminology and structure that is awkward for consumers who are not
building to the O2 IMS spec:

- Path prefixes like `/O2ims_infrastructureInventory/v2/...` encode the standard
  and its version into every URL.
- Resource names (`nodeCluster`, `nodeClusterType`, `clusterResource`,
  `deploymentManager`, `oCloudSite`, `managedInfrastructureTemplate`) and field
  names (`nodeClusterId`, `oCloudSiteId`, `oCloudId`) carry O-RAN semantics.
- Descriptions reference O-Cloud, SMO, and other O-RAN roles.

We want to offer the same capabilities under a clean, generic surface **without
forking the implementation** and without maintaining a second copy of the data
model. The existing layering makes this cheap: the data layer and the
presentation layer are already cleanly separated.

### Why this is cheap today (the reuse seam)

Every handler already follows the same shape, and the only O-RAN-specific step
is a single conversion call. For example, the inventory read path:

```go
// internal/service/resources/api/server.go
func (r *ResourceServer) GetResourcePools(ctx, request) (..., error) {
    options := commonapi.NewFieldOptions(...)          // shared middleware input
    if err := options.Validate(api.ResourcePool{}); ...// field selection
    records, err := r.Repo.GetResourcePools(ctx)       // <-- data layer (reuse)
    objects := make([]api.ResourcePool, len(records))
    for i, record := range records {
        objects[i] = models.ResourcePoolToModel(&record, options) // <-- ONLY O-RAN bit
    }
    return api.GetResourcePools200JSONResponse(objects), nil
}
```

`r.Repo.GetResourcePools(ctx)` returns presentation-neutral DB models.
`models.ResourcePoolToModel(...)` is the **only** place the O-RAN DTO shape and
naming appears:

```go
// internal/service/resources/db/models/converters.go
func ResourcePoolToModel(record *ResourcePool, options *commonapi.FieldOptions) generated.ResourcePool {
    return generated.ResourcePool{
        Description:    record.Description,
        Name:           record.Name,
        OCloudSiteId:   record.OCloudSiteID,   // O-RAN field name
        ResourcePoolId: record.ResourcePoolID,
        // ...
    }
}
```

The write path is symmetric. `CreateProvisioningRequest` translates the request
DTO into a CR (`convertProvisioningRequestApiToCR`), calls
`HubClient.Create`, re-reads, and translates back
(`convertProvisioningRequestCRToApi`). The HubClient interaction and error
mapping are generic; only the two converters are O-RAN-shaped.

**The generic API is therefore just a second converter set plus thin handlers
over the same data layer.** Everything below the converter — repositories,
DB schemas, collectors, hub reads, auth, filtering — is reused verbatim.

## Goals

- A generic REST surface for provisioning, inventory, artifacts, and cluster,
  with no O-RAN vocabulary in paths, schemas, or field names.
- Zero changes to database schemas, migrations, collectors, or repository
  interfaces.
- No duplication of data-access or business logic between the O-RAN and generic
  surfaces — both render from the same source.
- Reuse of all shared HTTP infrastructure (auth/authz, field selection,
  filtering, problem-details errors, metrics, API-versioning endpoints).
- The generic API is independently versioned (starts at `v1`) and decoupled from
  O-RAN spec versions.

## Non-Goals

- Changing, deprecating, or removing the O-RAN APIs. They stay as-is.
- Changing the persistence model or the collectors that populate it.
- Adding new capabilities or resources that the O-RAN APIs do not already
  expose. (Generic-only extensions can come later; this proposal is a renaming/
  re-presentation of existing capability.)
- Alarms/monitoring — out of scope for this effort.
- Hardware-manager — no public REST API exists to re-present (it is CR-driven
  via `NodeAllocationRequest` / `AllocatedNode`, and its internal REST API is
  being removed per the NAR API removal proposal), so it is out of scope.

## Proposal

### Architecture: translation layer only

```text
                         ┌─────────────────────────────────────────┐
                         │   Data layer (UNCHANGED, shared)         │
   PostgreSQL  ◄──────── │   repo.*RepositoryInterface              │
   (resources,           │   HubClient (K8s CRs: PR, ClusterTemplate)│
    cluster)             └───────────────┬─────────────────────────┘
                                         │ DB models / CRs
                 ┌───────────────────────┴────────────────────────┐
                 │                                                 │
        ┌────────▼─────────┐                            ┌──────────▼─────────┐
        │ O-RAN converters │                            │ GENERIC converters │  ← new
        │ (existing)       │                            │ (translation layer)│
        └────────┬─────────┘                            └──────────┬─────────┘
                 │ O-RAN DTOs                                       │ generic DTOs
        ┌────────▼─────────┐                            ┌──────────▼─────────┐
        │ O-RAN handlers   │                            │ generic handlers   │  ← new (thin)
        │ /O2ims_infra...  │                            │ /<domain>/v1/...   │
        └────────┬─────────┘                            └──────────┬─────────┘
                 │                                                 │
                 └──────────────► shared middleware ◄──────────────┘
                     (auth/authz, field select, filter, metrics)
```

Each affected service keeps its single process. We add a second set of routes to
the **same** `serve.go` router, so the generic surface is co-served from the same
binary, DB pool, hub client, and auth stack. No new deployments, no new
containers.

### Package layout

For each domain, add a sibling `genericapi` package next to the existing `api`
package, mirroring its structure but containing only presentation code:

```text
internal/service/resources/
├── api/                      # existing O-RAN surface (unchanged)
│   ├── openapi.yaml
│   ├── server.go
│   └── generated/
├── genericapi/               # NEW — generic surface, presentation only
│   ├── openapi.yaml          # generic paths/schemas, reuses common/ $refs
│   ├── server.go             # thin handlers calling the SAME r.Repo
│   ├── translate.go          # DB model ⇄ generic DTO (the translation layer)
│   ├── generated/
│   └── tools/                # oapi-codegen config (same toolchain)
├── db/                       # UNCHANGED (schema, models, repo, migrations)
└── collector/               # UNCHANGED
```

The generic `server.go` reuses the existing server struct's dependencies. In the
read-heavy services it holds the same `repo.*RepositoryInterface`; in
provisioning/artifacts it holds the same `HubClient`. Handlers are mechanical:

```go
// internal/service/resources/genericapi/server.go
func (s *GenericResourceServer) ListResourcePools(ctx, request) (..., error) {
    options := commonapi.NewFieldOptions(...)
    if err := options.Validate(generated.ResourcePool{}); ...
    records, err := s.Repo.GetResourcePools(ctx)        // SAME repo call
    objects := make([]generated.ResourcePool, len(records))
    for i, record := range records {
        objects[i] = translate.ResourcePoolToGeneric(&record, options) // generic names
    }
    return generated.ListResourcePools200JSONResponse(objects), nil
}
```

To avoid even the small duplication of the fetch/validate/error flow, we can
optionally extract the handful of shared "fetch" steps into helpers that both
`api` and `genericapi` call. The converters must stay separate (they emit
different field names), but the data access can be a single shared call site.

### Spec reuse

The generic OpenAPI specs reuse the shared components already referenced by the
O-RAN specs via `$ref` to `common/api/openapi.yaml`:

- `ProblemDetails`, `APIVersion`, `APIVersions`
- `allFields` / `fields` / `excludeFields` / `filter` query parameters

Only the domain schemas and paths are redefined with generic names. Structural
error models, the field-selection/`filter` query params, and the version
endpoints are not duplicated.

#### Generating the generic specs from the O-RAN specs

The generic specs are **not** hand-authored, and the existing overlay mechanism
is **not** the right tool for producing them. `resources` and `alarms` use
oapi-codegen's `overlay` option (OpenAPI Overlay 1.0.0 files applied at codegen
time), but an overlay is a *patch* facility — it can `update` or `remove` nodes
by JSONPath, not rename keys in place. De-O-RAN-ification is systematic renaming
(path keys, schema names, property names, descriptions, scopes), so an overlay
would have to `remove` and re-`add` nearly every node — as large as a rewritten
spec, and worse to maintain. Overlay stays reserved for targeted additions
(e.g. the internal endpoint it injects today).

Instead, add a small **mapping-driven transform** that derives each generic
`openapi.yaml` from its O-RAN counterpart using the rename table in this
proposal: rewrite path keys, `$ref`s, schema and property names, strip O-RAN
descriptions/vocabulary, and swap the OAuth scopes. Benefits:

- The bulk of generic-spec authoring becomes mechanical and repeatable rather
  than hand-copied.
- The two specs stay **in sync by construction** — re-run the transform when an
  O-RAN spec changes, which directly mitigates the drift risk the cross-surface
  equivalence tests guard against.

The transform is built once (in the artifacts pilot) and reused for the other
three domains. The rename table is its configuration; anything it cannot express
mechanically (a handful of structural tweaks) is a small, reviewed patch on top.

Code generation uses the existing `oapi-codegen` toolchain unchanged
(`std-http-server`, `strict-server`, `models`, `embedded-spec`), driven by a
`//go:generate` directive in each `genericapi/tools/generate.go`. Each generic
`oapi-codegen.yaml` replicates the existing `import-mapping` that points the
common `$ref`s at `internal/service/common/api/generated`, so the shared
`ProblemDetails`/`APIVersions` types are reused rather than regenerated. The
generic spec sits at the same directory depth as the O-RAN spec
(`internal/service/<svc>/{api,genericapi}/openapi.yaml`), so the
`../../common/api/openapi.yaml` relative `$ref` resolves identically.

### Serving and wiring

In each service's `serve.go`, after constructing the existing handler and
middleware, construct the generic handler over the same dependencies and mount
it on the same `baseRouter` under its generic base path. The authenticator,
authorizer, filter adapter (built per-spec from its swagger), and metrics are
the same instances / same construction path. Authorization is purely path-based
(the `Authorizer` passes `req.URL.Path` straight to the Kubernetes authorizer),
so the generic routes are authorized correctly provided the roles enumerate their
paths (see RBAC below). Co-serving does add a parallel set of metric path-series
for the generic routes; this is expected and bounded (the generic paths are
normalized the same way as the O-RAN ones).

### Subscriptions and notifications

Subscription **CRUD** (inventory and cluster) is in scope. Create / read /
delete follow the same translation-layer pattern: thin generic handlers
translate the generic subscription DTO ⇄ the existing subscription DB model and
call the **same** repository methods (`CreateSubscription`,
`GetSubscription(s)`, `DeleteSubscription`). Persistence is unchanged.

**Outbound notification payloads are explicitly a known limitation of this
scope.** The constraints, verified against the code, are:

- The subscription table (`common/db/models/subscription.go`) stores no field
  identifying which API surface created a subscription — only `subscriptionId`,
  `consumerSubscriptionId`, `filter`, `callback`, `eventCursor`, `createdAt`.
  Generic and O-RAN subscriptions share the same table via the same repository.
- `DataChangeEvent.beforeState` / `afterState` are persisted as **O-RAN-shaped
  JSON** in `data_change_events`, and the shared `notifier` delivers that stored
  state to the subscription's `callback`.

Rendering generic-shaped notifications would therefore require both (a) a stored
discriminator to know a subscription is generic, and (b) delivery-time
translation of the stored O-RAN JSON — (a) implies a schema change, which this
proposal excludes.

**Decision (see Decisions):** for the first delivery, generic subscription CRUD
is supported and notifications are delivered in the existing (O-RAN-shaped)
payload; renamed generic notification payloads are deferred to a follow-up. The
follow-up can add a single additive discriminator column (permitted pre-GA via
in-place baseline migration) plus a delivery-time payload translation, without
touching the collectors or the event-generation path. No new subscription
storage or delivery machinery is introduced now.

### Naming and path mapping (recommended default)

Final names are a product decision; the proposal fixes the *mechanism* and
proposes a sensible default. JSON fields stay `camelCase` (consistent with the
codebase); only O-RAN-semantic tokens are renamed.

| Domain | O-RAN path | Proposed generic path |
|---|---|---|
| Provisioning | `/O2ims_infrastructureProvisioning/v1/provisioningRequests` | `/provisioning/v1/requests` |
| Provisioning | `.../provisioningRequests/{provisioningRequestId}` | `/provisioning/v1/requests/{requestId}` |
| Inventory | `/O2ims_infrastructureInventory/v2/resourcePools` | `/inventory/v1/resourcePools` |
| Inventory | `/O2ims_infrastructureInventory/v2/resourceTypes` | `/inventory/v1/resourceTypes` |
| Inventory | `.../resourcePools/{id}/resources` | `/inventory/v1/resourcePools/{id}/resources` |
| Inventory | `.../deploymentManagers` | `/inventory/v1/deploymentManagers` (kept) |
| Inventory | `.../oCloudSites` | `/inventory/v1/sites` |
| Inventory | `.../locations` | `/inventory/v1/locations` |
| Inventory | `.../alarmDictionaries` | `/inventory/v1/alarmDictionaries` |
| Artifacts | `/O2ims_infrastructureArtifacts/v1/managedInfrastructureTemplates` | `/artifacts/v1/templates` |
| Artifacts | `.../managedInfrastructureTemplates/{id}` | `/artifacts/v1/templates/{templateId}` |
| Artifacts | `.../managedInfrastructureTemplates/{id}/defaults` | `/artifacts/v1/templates/{templateId}/defaults` |
| Cluster | `/O2ims_infrastructureCluster/v1/nodeClusters` | `/clusters/v1/clusters` |
| Cluster | `.../nodeClusterTypes` | `/clusters/v1/clusterTypes` |
| Cluster | `.../clusterResources` | `/clusters/v1/resources` |
| Cluster | `.../clusterResourceTypes` | `/clusters/v1/resourceTypes` |
| Cluster | `.../subscriptions` | `/clusters/v1/subscriptions` |

Representative field renames handled in the translation layer:

| O-RAN field | Generic field |
|---|---|
| `nodeClusterId` | `clusterId` |
| `nodeClusterTypeId` | `clusterTypeId` |
| `oCloudSiteId` | `siteId` |
| `oCloudId` | `cloudId` |
| `managedInfrastructureTemplateId` (path param) | `templateId` |
| `artifactResourceId` (template body field) | `templateId` |
| `provisioningRequestId` (client-assigned key; path param) | `requestId` |
| `provisioningRequestReference` (server-assigned UID) | `requestUid` |

Note on the two provisioning identifiers: the O-RAN provisioning API carries two
distinct IDs that the generic surface must keep distinct. `provisioningRequestId`
is **client-assigned** (the SMO supplies it; it is the CR name and the value used
in the resource URL), so it maps to `requestId` and remains the path key.
`provisioningRequestReference` is **server-assigned, read-only** (the
`ProvisioningRequest` CR's `metadata.uid`), so it maps to `requestUid`. They must
not collapse to the same name.

Add the generic base-path constants alongside the existing ones in
`internal/constants/constants.go` (e.g. `GenericProvisioningBaseURL`), so the
`Location` headers and version endpoints for the generic surface are built the
same way.

### Auth, RBAC, and field selection

**AuthN/AuthZ mechanism is unchanged.** The OIDC authenticator and the
groups→RBAC `SubjectAccessReview` authorizer (DD-003) apply to the generic
routes exactly as they do to the O-RAN routes. Authorization enforcement is
path-based: the `Authorizer` passes `req.URL.Path` straight to the Kubernetes
authorizer, which matches it against the `nonResourceURLs` of the ClusterRoles
bound to the caller's groups. The OpenAPI `security` annotations are
declarative and must be kept in sync with the ClusterRole path lists (DD-004).

#### OAuth role modeling

The end-to-end authorization chain has five hops (per DD-003):

1. The OpenAPI `security` block and `securitySchemes.oauth2` scopes declare
   scopes (e.g. `role:o2ims-reader`). These are **declarative** — the token
   `scope` claim is not verified directly.
2. The OAuth server translates each granted scope into a **group** membership
   (e.g. scope `role:o2ims-reader` → group `o2ims-reader`), surfaced in the
   token's `groups` claim.
3. The OIDC authenticator extracts the `groups` claim.
4. A `ClusterRoleBinding` binds the group to a ClusterRole.
5. The `Authorizer` runs a `SubjectAccessReview` with
   `nonResourceURLs = req.URL.Path` against that ClusterRole. **This is the
   enforcement point.**

There are thus three independent axes: the **role taxonomy** (reader /
subscriber / provisioner / deployer / maintainer / admin — the policy, which is
surface-independent), the **path lists** inside each role (surface-specific),
and the **client-facing scope/group names** (`role:o2ims-*` / `o2ims-*`).

**Both surfaces are co-served in one process, but a given client is always a
single flavor** — no O-Cloud Manager instance serves both an O2 client and a
generic client; a caller is either an O2 client or a generic client, never
both. Because no single token ever needs both scope sets, the generic surface
uses a **parallel, de-branded role taxonomy** rather than reusing the
`o2ims-*` scopes:

- Generic roles keep the **same semantics** as the O2 roles but use de-branded
  names: scopes `role:reader` / `role:subscriber` / `role:provisioner` /
  `role:deployer` / `role:maintainer` / `role:admin`, mapped to correspondingly
  named groups, bound to generic ClusterRoles whose `nonResourceURLs` enumerate
  the **generic** paths, with an aggregated generic `admin` role.
- Both taxonomies are present in the cluster (both surfaces are live), but an
  O2 client authenticates with `role:o2ims-*` and a generic client with
  `role:*`; there is no dual-grant requirement.
- The `deployer` restriction carries over: `deploymentManagers` is granted only
  to the generic `deployer` role, mirroring the O2 `deployer-role`.
- The generic `openapi.yaml` `security` blocks and `securitySchemes` reference
  the de-branded `role:*` scopes.

**Avoiding definition duplication.** The role *policy* (who gets read vs.
create vs. delete, and the deployer restriction) is identical across surfaces;
only the path lists and names differ. Single-source the taxonomy and render the
two ClusterRole sets (O2 paths vs. generic paths) from it — e.g. via kustomize
overlays — so the authorization policy is defined once and emitted per surface.
Maintaining the generic path lists is the same DD-004 discipline already
required for the O2 roles.

**Field selection / filtering** is reused: the generic handlers reuse
`commonapi.FieldOptions` and the `FilterAdapter`. A separate `FilterAdapter`
instance is built from the generic swagger (same constructor), since it is
spec-driven.

## Implementation Plan

Phased, one domain at a time; **artifacts** first (smallest, 405-line spec,
HubClient-only, read-mostly) to validate the pattern end to end.

Prerequisite (needed from the pilot onward, configured once): the OAuth issuer
must be configured to emit the de-branded generic scopes (`role:reader`,
`role:provisioner`, …) and translate them into their matching group names, just
as it does today for the `o2ims-*` scopes. Without this, generic clients receive
no group and every request is denied at `SubjectAccessReview`.

1. **Artifacts** (pilot): build the mapping-driven spec transform (see
   "Generating the generic specs"), use it to produce `genericapi/openapi.yaml`,
   generate, add `translate.go` + thin handlers over the existing `HubClient`,
   wire into `serve.go`, add RBAC + security annotations, configure/verify the
   OAuth issuer mapping for the generic scopes, tests. The transform is reused
   for the remaining domains.
2. **Inventory (resources)**: repo-backed reads, subscriptions write path,
   nested `resources` paths.
3. **Cluster**: repo-backed reads, subscriptions, alarm dictionaries.
4. **Provisioning**: CR read/write translation (`…GenericToCR` /
   `…CRToGeneric`) reusing the existing create/update/delete HubClient flow and
   error mapping.
5. **Docs**: user-guide section describing the generic surface and the O-RAN ↔
   generic mapping, including the deployment prerequisite that the OAuth issuer
   must emit the generic scopes and their group mappings.

Each phase: `make generate && make manifests && make bundle` where applicable,
`make ci-job`, and new tests. Because there are no schema changes, there are no
migrations to touch (per the in-place baseline migration policy).

## Testing

- Translation unit tests: DB model/CR → generic DTO and back, including field
  selection (`fields`/`excludeFields`/`allFields`) and `extensions`.
- Handler tests mirroring the existing `server_test.go` suites, asserting the
  generic shape and that the same repo/HubClient calls are made.
- A cross-surface equivalence test per domain: fetch the same object via the
  O-RAN and generic endpoints and assert the payloads are field-wise equivalent
  under the documented name mapping — this guards against the two renderings
  drifting.
- Envtest/e2e coverage for the provisioning write path (generic create → CR →
  generic read-back).

## Alternatives Considered

- **Refactor to a shared domain/service layer first (then two thin adapters).**
  Extract a presentation-neutral application layer that both surfaces call. This
  is the "purest" de-duplication, but it requires reworking the existing O-RAN
  handlers and risks regressing a spec-compliant, shipping API. The translation-
  layer approach reaches the same reuse of data/business logic with far less
  churn, because the converter seam already exists. We can still extract shared
  fetch helpers opportunistically.
- **Edge response-rewriting proxy** (rename fields/paths at the HTTP boundary).
  Minimal new Go code, but no honest OpenAPI spec or generated client for the
  generic surface, fragile request-body handling, and leaky abstractions. Rejected.
- **Separate generic service/deployment.** Duplicates the process, DB pool, hub
  client, and auth wiring for no benefit. Co-serving from the same binary is
  strictly less to operate. Rejected.
- **Second database / materialized generic model.** Explicitly out of scope and
  contrary to the goal; the generic surface renders the existing schema.
