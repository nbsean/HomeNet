<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# contracts/: the client-facing contract (single source of truth)

This directory defines the data shared by the clients (`luci-app-homenet`, `homenet-web`) and the `homenet` backend. Router packages do not install these source documents. Client implementations may share contracts. Build entry points may also use the registered packaging helpers.

| File | What it pins |
|---|---|
| `rpc-success.schema.json` | Select `#/$defs/<method>` for each of the 40 successful replies. Five named models and thirteen task receipts are reused alongside 22 method-specific bodies. |
| `rpc-samples.json` | Synthetic successes and missing-key mutations per method, shared application failure and ubus denial, and VPS terminal variants. No live credentials or captures. |
| `compatibility.json` | Inclusive read and write intervals, intent schema and envelope version. |
| `status.schema.json` | `status` reply: envelope, runtime / memory / oom / tx blocks (every `state` an ASCII code), `contract` 4, `contract_max` 4, `capabilities` |
| `intent_get.schema.json` | `intent_get` reply: envelope, `secrets_meta`, the static `capabilities` tables plus the feature keys. The intent document itself is validated by the backend and is only typed here. |
| `audit_v4.schema.json` | `audit_v4` reply (`mode`: `v4` / `unmanaged` / `invalid`) and the shared finding shape `{code, severity, path}` |
| `render_report.schema.json` | `render_report` summary fields (`generation_id`, `can_apply`, `findings`, `diff`, hashes) |
| `task_status.schema.json` | `task_status` result (state set, result / warn_codes / attribution). For VPS node listing, optional `list_stage_ms` gives elapsed milliseconds for each started stage in order: preflight, upload and hash check, execution, result retrieval. The last entry is provisional while running. |
| `result.rollback_issue` | Optional on apply, recovery and rollback. `snapshot` indicates a rollback point could not be registered. `cleanup` indicates incomplete transaction marker cleanup. May coexist with `persistence_issue`. A completed operation with a warning keeps its successful exit code. |
| `task_accepted.schema.json` | the immediate `task_start_*` acceptance (`state: queued`) |
| `sub_status` (read) | `subs` lists providers with readable node arrays, including explicit empty arrays. Optional `incomplete` lists only the subscription IDs whose arrays were missing or malformed. Valid rows remain available. With no usable rows or an invalid response, `available` is false and `reason` is `invalid_provider`. A transport failure instead reports `controller_unreachable`. Partial data is for display only. |
| `nezha_status` (read) | During a targeted action, another server's `status` follows the latest inventory. Its cached export has `export_fresh: false`, and `last_pull_at` and `last_ok_at` retain the previous export timestamps. Cached management actions are withheld when the server is unconfirmed and its export is stale. |
| `capabilities.schema.json` | the feature map, including `service_routes` for per-service exits |
| `service_rules` (read ACL) | Without arguments, reports availability, built-in provider timestamps and domain coverage. With `plan: {profile, target, parent, pools, routes}`, previews conflicts and proposed transfers using IDs only. Neither call changes the intent. |
| `envelope.schema.json` | the mandatory result envelope (top-level `envelope` on every rpcd reply and CLI JSON document that carries `ok`): `{v: 1, ok, code: "ok" \| E_*, detail_code?, path?}`. Strict (`additionalProperties: false`), closed code sets; also the `state` code set used inside bodies. |
| `error.schema.json` | the failure reply: `ok:false`, `code`, `envelope`, optional `detail_code`, optional `errors[]{path, code}` |
| `path_groups` (capability) | Optional `front_groups` and `exit_groups` are ordered lists of up to eight groups each. Front candidates are `node:<direct-id>` or `sub:<id>[:region]`. The required fallback is `reject`, `standard` or `direct`. A node's `via.front_group` or a pool's `front_group` selects a single first hop. A pool override replaces the original transport. Exit candidates are pools or subscriptions and require an explicit `fail_closed`. Services and custom rules reference `exit:<id>`. Service previews accept draft exit IDs in `plan.exits`. Auto pools store empty `members` plus `auto` with optional region, mode and excluded node IDs (`exclude`). Only validated member references may appear in `health.paths`. |
| `exit_recovery` (capability) | An exit group can opt in with `fast_recovery: true`. Omission keeps the existing behavior. The optional health key is `exit:<id>`. Manual pins and the configured fallback or refusal remain authoritative. |
| `service_trace` (capability) | A manual `network_review` query of `service:connectivity` or `service:telegram` sends a request through the active proxy to a fixed public target. The other allowed keys are `youtube`, `netflix` and `stream`. No user-provided URLs, drafts or DNS probe flags are accepted. `connect` is the proxy status, `http` the endpoint status (zero if unavailable). `tcp_ms` and `tls_ms` are cumulative. The optional local DNS check is separate. For the two diagnostic targets, only an observed connection can supply `match`. Selection snapshots alone are inconclusive. |
| `recovery_traffic` (capability) | A manual `recovery:` query may also include `health.datagrams` by switched group. `reply` reports a returning UDP flow or, when false, repeated sends without a reply. Optional `v4` and `v6` indicate observed address families. Silent flows and client UDP/443 are excluded. The observation does not initiate traffic or change policy. |
| `network_review` (admin) | On a recovery query, `health.observation_limit` may report `memory`, `table` or `unavailable`. It describes the current sample only. With `recovery_traffic`, the explicit `recovery:` query may include per-group `health.traffic` values `old`, `new` or `both`. The same optional response can include `health.observed_after` with `dns` and `tcp` seconds from an observed switch to the earliest visible bidirectional connection start. This does not measure application success. `sub_cache` reports logical `verified_bytes`, `parked_bytes`, `legacy_bytes`, `other_bytes`, `total_bytes` and `partial` without file or source names. A manual DNS check may identify `observed_member` and `current_member` on an independently verified named exit. That hint does not authorize reconnecting. Missing evidence is inconclusive. No traffic identifiers are returned. Local inspection by default. Empty query reports pool health and, with `media_exits`, redacted streaming group paths and the last detected exit changes in `health.switches` for the applied generation. The optional `sub_status` field `subs[].regions` maps each compiler region code to [online, total] counts from the current provider snapshot. An ordinary lookup never requests DNS. Only a matching, complete, active ordinary route with verified runtime evidence can return `dns_proof`. An explicit `dns_probe=true` requires that proof on the same domain and rechecks it before dispatch. A draft, sealed registration, denial or unknown target cannot issue it. A service HTTPS test does not request a secondary DNS lookup. The probe accepts a public domain only, sends an A lookup to the running core (use the query prefix `aaaa:` for an explicit AAAA lookup when `dns_aaaa` is advertised) and compares encrypted resolver counters. A cache hit or simultaneous activity may preclude attribution. A snapshot: prefix accepts a validated rollback snapshot basename for a read-only comparison. A domain or IP returns a bounded local prediction (preview), the estimate from the running controller's ordered rules (active), and returning connections (live). Missing data stays unknown. Partial estimates can differ from observed traffic. state (applied, pending, drift, unknown) checks saved inputs and the published file against the last applied manifest. stage (ready, stale, none) checks the pending generation. Neither flag implies that a running connection uses that generation. The health response includes recovery_state and, for applied inputs, a limited summary of retry eligibility and observed rejection times. These values do not prove client connectivity. No controller payloads or destinations returned. |
| `media_unpin` (admin) | Requires confirm=true and one media group. Only removes a stale pin absent from the verified active candidates. Rechecks the controller before and after removal. |
| `dns_reconnect` (admin) | Requires confirm=true. AI and HQ_IP allow closing fallback DoH transports after a verified return to a known landing pool. With `media_exits`, YOUTUBE, NETFLIX and STREAM also allow closing stale DoH transports when their fallback group has switched to another known exit or REJECT. The backend checks the selection twice and limits each operation to four connections. The local media monitor also checks configured streaming fallback groups independently of this RPC. It never automates AI or HQ_IP reconnection. No arbitrary connection IDs, application sessions, persistent changes or global cache flush. |
| `access_status` (read) | No parameters. See the read-only Tailscale status contract below. |
| `access_manage` (admin) | Optional Tailscale control. Actions are status, inspect, install, diagnose, enable_exit, disable_exit and finish_exit. When absent, a matching official build returns an install revision. Install accepts only action, confirmation and revision. It installs the pinned companion without advertising an exit. Writes require confirm=true and the current revision. Approval is separate from advertisement. Diagnostics use an opaque device selection and return redacted results. |
| `secret_batch` (admin) | Validate 1–64 items in one request. Optional `initial` and `rotate` are mutually exclusive. Enforce the 64 KiB request limit. On recovery failure, stop with `E_RECOVERY_REQUIRED`. |
| `acl-groups.json` | read, diag and admin membership, group names, descriptions and extra grants for each package |
| `rpc-methods.json` | dispatch, closed parameter types and required fields, including nested objects and public request variants |
| `uci-homenet_web.json` | `/etc/config/homenet_web` `main`: `port` (default 8090, 1024–65535, reserved 80 / 443 / 9090) and `enabled` (default 1). The file is not called `config.json` because the repository's sensitive-filename guard refuses that name. |

## Regenerating the RPC contract

Run these commands at the repository root with Python 3.9 or later. The generator uses only the standard library.

```sh
python3 scripts/tools/generate-rpc.py --write
python3 scripts/tools/generate-rpc.py --check
python3 -B -m unittest discover -s tests -p test_rpc_codegen.py
```

Declare each method once in `rpc-methods.json` and assign it to one group in `acl-groups.json`.
Each parameter has a type (`string`, `int`, `bool`, `array` or `object`) and a boolean `required`.
The `cfg` handler's `write` flag describes its side effects. An admin grant may protect a read.
A `binding` names a Go table shared with another validator. The `objects` section covers nested
inputs and `public_request` groups actions that accept the same fields. Keep value checks,
task admission order, session stripping and secret handling in Go. In particular, probe
`groups` advertises a string and also accepts a string array. The two legacy reads
`status` and `snapshots` continue to drain stdin.

The `contract` and `contract_max` constants come from `status.schema.json`. Boolean properties of
`capabilities.schema.json` are advertised as true in declaration order. The two protocol arrays
come from `vault.CAPinProtocols()` and `nezha.DeployProtocols()`. The intent payload remains
owned by `intent.Capabilities()`.

Commit the generated `internal/surface/rpcd_contract_gen.go`, both packages' `root/usr/share/rpcd/acl.d/*.json`
and `cmd/homenet-serve/acl-groups.json`. The package ACLs contain only grants because rpcd interprets
every top-level key as a group. The embedded copy must be byte-identical to the source. CI checks
all four files without writing them. Separate regression tests pin the reviewed permission split,
the list response and the ordered capability bytes. Review compatibility before updating those checks.
No contract documents are added to the Web payload. Select `--target core`, `serve`, `homenet-web` or `luci-app-homenet` for a single output. `--contracts DIR` and `--output-root DIR` select the input and destination explicitly. See [standalone builds and local interop](../frontend/README.md) for the pinned export.

## Layered routing

Schema 5 uses layered routing for `balanced`, `dedicated` and `blank`. The preset controls default services. Selecting `blank` omits them and preserves personal services, custom rules, priorities and independent DNS settings. Category settings in `general.business_parts` remain in the document. The console has no order switch.

The `layered_rules` capability advertises priority and DNS controls. Omitting `general.layered_rules` or setting it to false still produces layered rules. The input constraint `general.business_rules=true` requires `general.layered_rules=true`. Custom rules accept `priority` values `force`, `normal` and `extra`, preserving list order within a tier. An omitted priority defaults to `normal` unless `late=true` selects `extra`. A true `late` flag and an explicit priority cannot be combined. Non-rejecting `DOMAIN` and `DOMAIN-SUFFIX` rules can specify a separate `dns_target` under all three presets.

The read-only `service_rules` inspection plan accepts `layered` and `compare` booleans. With `compare=true`, the server validates both the requested plan and the baseline, supplied in `previous` or derived by toggling the input flag. Both plans use schema 5 ordering. The response includes before/after positions in `moves`, `dns_changed`, findings and a partial flag. Positions start at one, omit personal domains and use zero for an absent rule. A reordered overlap describes a pair of competing rules. A separate earlier rule may still win.

## Read-only Tailscale status

The `access_status` capability allows clients to request `access_status {}`
with read permission. The usual `ok` and `method` envelope carries only
`source` (`tailscale_local`), `observed_at` (UTC RFC3339 completion time of
the local read attempt), `state` and two optional booleans. The timestamp
does not indicate when the control plane last synchronized.

* `state` is `running` for an online local node, `offline`, `login`, `stopped`
  (including startup), `missing` for an absent Tailscale executable, or
  `unknown` for inconclusive local status. An ACL refusal is an RPC error.
* Only an online node with a complete route snapshot may report `advertised`.
  Both default routes mean true, neither means false. Only an advertised
  node with an explicit self exit flag may report `approved`. Missing,
  inconsistent and single-stack evidence stays inconclusive. These fields
  do not verify forwarding or a client's actual route.

The request reads local Tailscale status and, for an online node only,
local preferences. It starts no diagnostics or background work, does not
inspect installation records and does not require the optional helper.
`access_manage` remains admin-only, including its status action.

## Optional access helper

The optional `homenet-access` executable accepts `manage` with up to 1024 bytes of
JSON on stdin. The `tailscale_exit` capability indicates support for this RPC.
The helper checks the current node, advertised routes, forwarding and firewall
plan under a local lock. Exit advertisement is independent of listener drafts,
client profiles and landing-pool policy. The router uses its existing Tailscale
service. No authentication materials are accepted or returned by this API.
An `external` advertisement has no active HomeNet boot guard. The optional
`split` flag distinguishes separate IPv4 and IPv6 uplink zones. `edits` counts
only the forwarding sections in the confirmed plan. Rollback checks the same
zone pair and leaves existing manual forwarding intact. Quality reports use
device-specific `web_retries` and system-wide counter deltas (`tunnel_in`,
`tunnel_out`, `in_drops`, `out_drops`). Missing measurements are omitted.
The `guard` field reports `available`, `armed`, `conflict` or `unsupported`.
While boot protection is armed and the daemon is unavailable, status reports
`waiting`. A successful withdrawal restores the original Tailscale startup.
Startup and publication require two consecutive OpenClash and DNS checks.
Use `action=inspect` to request the additional local-only readiness checks.
The optional `protection` field records a local routing or DNS pause or an
incomplete guard. A confirmed change writes a private recovery intent before
editing startup or forwarding. When `pending` is `cancel` or `withdraw`,
submit `finish_exit` with explicit confirmation and the current revision
to finish withdrawing. A blocked operation requires local review. No
recovery action automatically re-advertises a withdrawn exit.
For one-off diagnostics, select an online entry from `clients` in a fresh
status reply. Send `action=diagnose`, `confirm=true` and that entry's
boot-scoped token as `revision`. Arbitrary network targets are not accepted.
The `quality` reply contains only observations and fixed result codes.
`data_path` reports `direct`, `relay` or `unconfirmed` based on bidirectional
traffic, independent of the discovery response. The diagnostic lock is
separate from the lock for changes and recovery.
Timing values are milliseconds, with -1 for a timeout and -2 for unavailable.
`retry_ms` is present only after two tunnel timeouts and a discovery reply.
`new_relay` and `relay_send_only` describe router-wide relay activity during
the initial two probes, before discovery can change the path.
DNS and DERP deltas cover the router, not a single peer. A missing delta
means unavailable or reset. This action never advertises or withdraws an exit.

While a managed exit is published, a procd shell worker observes local TCP
retransmissions. The local-only `recover` subcommand accepts no network
target. It rechecks the socket after six seconds, allows up to twelve more
seconds for local retransmission backoff, then validates the active peer
under the management lock. The daemon-wide DERP reconnect is reserved
for a single active peer, a single relay and confirmed silent traffic.
Status may include the most recent volatile `recovery` code (`answered`,
`resumed`, `reconnected`, or `unconfirmed`). A successful tunnel retry
does not prove that the original application request completed.

The same worker checks a local TUN receive counter. New traffic permits a
local-only `roam` inspection at most once per 12 seconds. It checks recent
address replacements on up to four active mobile peers. A relayed peer may
receive one discovery ping and one TSMP check per detected change. An
already direct peer is observed passively. Missing or ambiguous counters
cannot confirm direct traffic. Roaming never resets the relay.

Optional status fields `incident` and `roam` hold the latest abnormal
retransmission check and the latest mobile change separately in RAM. Each
contains `at` (Unix seconds), `elapsed_ms` since detection, `before`,
optional `after` (paths at observation time), `action` and `result`.
Incident results use the recovery codes above. Roaming results are
`direct`, `relay` or `unconfirmed`. Successful routine checks preserve
the last incident. Neither entry contains identity or endpoint data.

Run `go test ./cmd/homenet-access` and `sh tests/test-access-boot.sh`.
See [offline packaging](../scripts/README.md#离线构建与签名) for the complete build.
The core binds the final companion package by backend, canonical and native versions,
revision, architecture, filename, archive size, installed size, archive SHA-256,
program SHA-256 and init script SHA-256. An unbound build cannot install the companion automatically.

## Schema dialect

The schemas are JSON Schema draft 2020-12, written in a small subset that the test validators implement by hand (no dependency in any language):

- `type`;
- `const` and `enum`;
- `required` and `properties`;
- `additionalProperties`: `true`, or a schema;
- `items`, `maxItems`, `minimum`, `maxLength` and `anyOf` for alternatives;
- `$ref`, either local (`#/$defs/...`) or to a sibling file (`other.schema.json` or `other.schema.json#/$defs/...`).

Any other keyword in a schema fails the tests, so a schema can never claim more than the tests actually check.

The reply schemas are **permissive for additive fields**: their objects keep `additionalProperties: true`. The envelope schema is the exception: it is fully strict, because it is the closed machine-code surface. They are **strict** on what clients depend on: required keys, types, the task state set, the finding severity set, the error code set, the state code set and `contract: 4`.

## Versioning (contract 4)

- The active generation is `contract`. The advertised ceiling `contract_max` must cover it and provides no lower bound. Both read and write intervals currently span [4, 4]. A higher ceiling with active generation 4 is valid. The configuration schema remains 5 and the envelope version remains 1.
- Web verifies `status` and `intent_get` before allowing subsequent operations. A missing or unknown active generation blocks writes. LuCI 1 checks status and capability under session ACL before offering or submitting changes. A missing capability hides its control.
- Contract 4 removes the one-click cleanup method and requires explicit generation IDs for apply.
- Contract 4 requires a structured response. Bodies carry no free-text `error` / `detail` / `reason`, state values are ASCII codes, and the envelope is mandatory.
- An additive change (a new optional key, capability, error code, detail code or method) updates the schema in the same PR that changes the backend output.
- A breaking change needs a new contract generation; the three packages then move together (`Depends: homenet (>= …)` on both frontends).

## How clients use the contract

```js
// a reply without a valid envelope is malformed (never read as data)
if (!r.envelope || r.envelope.v !== 1 || r.envelope.ok !== (r.ok !== false)) throw malformed();
// features are detected through capabilities
if (st.capabilities && st.capabilities.vps_nodes === true) showNodes();
```

Rules:

- **Envelope:** mandatory. `code` is `"ok"` or the reply's `E_*` code; `detail_code` (failures only) is the ASCII reason or the first field-error code; `path` is the first field-error path.
- **Features:** a control is shown only when its capability key says so. A missing key means the control is hidden and the page still works.
- **Forbidden comparisons:** `contract ==` / `contract ===` (and the reversed form) are forbidden in shipped JavaScript; check both inclusive bounds. A static guard over `homenet-web/www/*.js` and `luci-app-homenet/htdocs/**/*.js` fails on them.
- **Unknown values:**
  - Unknown keys and values are ignored.
  - An unknown finding severity counts as a failure (fail closed).
  - An unknown task state is shown as failed; an unknown runtime state is shown as unknown.
- **Errors:** `code` and `detail_code` are the stable keys. Display text is chosen by the client.

## Error boundaries

The RPC error enum applies to the **outer** failed reply. Its `code` must
equal `envelope.code`, including errors returned through helpers such as
`E_UNAVAILABLE` from the snapshot reader. A successful read has
`envelope.code` set to `ok` even when the task it describes failed.
The RPC contract stays at 4 and the intent schema stays at 5.

- `task_status.result_code` describes task execution. For public tasks the
  read ACL exposes a restricted set of results such as `PUBLIC_FAILED`.
  `E_RECEIPT_UNAVAILABLE` reports missing details and does not authorize a retry.
- Only administrators can start public work or read `public_result`.
  A successful receipt read can contain `outcome.ok=false` with
  `outcome.code=E_BASELINE_REQUIRED`. Check that nested result separately.
- The local plan, storage helpers, maintenance tool and other CLI commands
  have operation-specific errors. Route B HTTP also has transport errors
  such as `E_AUTH`. None of these sets defines the outer RPC enum.
- `E_TIMEOUT` remains declared for RPC clients. Its current producers report
  deadlines through task results and the nested plan. A shared spelling
  such as `E_BUSY` must be checked independently at each boundary.

`tests/test_contracts.py` checks the exact sets of literal codes by output
site. Update the corresponding set and exercise the actual reply when
adding a producer. Linux envelope tests cover dynamically forwarded errors
and distinguish receipt retrieval from task completion.

## Where the contract is checked

- **Go:** `internal/surface/contracts_linux_test.go` and `rpcd_ro_envelope_linux_test.go` (test-only; the router binary is unchanged). They validate live `__rpcd call` outputs and CLI JSON against the schemas, check that no body carries a removed key, and check the ACL table against the method list the backend registers.
- **homenet-web:** `homenet-web/tests/contracts.test.js` and `homenet-web/tests/test_homenet_web_pkg.py`. They validate the mock transport, the QA stub and the `api.js` adapter fixtures against the schemas, and check the ACL file, the UCI default and the init-script port checks.
- **Repository:** `tests/test_contracts.py`. It runs the luci ACL parity against `acl-groups.json`, the luci launcher's port checks against `uci-homenet_web.json`, the no-version-equality guard and the one-way dependency guard.

## Subscription, rollback and verification states

- For subscription URL writes, `secret_set` accepts `fields` with the saved revision as a decimal string in `base` and either `add` (new ID) or `replace` (existing ID) plus `match` (current fingerprint). A stale binding or an unguarded write to a bound subscription returns `E_CONFLICT`. Refresh the page and reload the saved intent. Do not automatically repeat a write.
- `task_start_adopt` accepts the preview code and optional `confirm_window` with string value `1`. The window gate still applies when already required.
- While either transaction marker is present, treat previous application records as historical. The local audit keeps its findings, reports `recovery_pending`, withholds the active generation and cannot pass. Ordinary live lookups are unavailable. `status.tx.retry` is empty unless the transaction can be classified. It identifies a single observation of the local target and does not grant permission or prove service health.
- An administrator retry sends only `retry` to `task_start_adopt_restore` for `adopt_restore:` or `task_start_rollback` for `rollback:`, followed in either case by the 64 lowercase hex digits from status. The engine checks the binding again under lock and retains the normal backup and health checks. A stale view must refresh and confirm again. When pending, even a direct empty request for the matching recovery action is pinned on admission. A named snapshot cannot override a pending target.
- The VPS export holds at most 16 importable entries. A process can be running while its export is limited. An ACME task may return `verification` as `pending`, `verified` or `rolled_back`. No value means no explicit handshake outcome. Completion alone does not establish that the service loaded a certificate.

## Intent storage boundary

The configuration document requires the integer literal `5` in `schema_version`. This does not change the RPC contract, response envelope, vault or capability versions. A new installation returns `present=false`, `valid=true`, `revision=0` and `intent=null`. A failed or incompatible read cannot initialize or replace a configuration. A successful `intent_get` provides `sha256_prefix` for an existing file. The Web console passes it back in `intent_set.base_sha256_prefix` alongside `base_revision`. If supplied, both must match inside the write lock. A successful save returns the current `revision` and `sha256_prefix`. The prefix detects accidental concurrent changes and grants no authority.

Managed OpenClash backups carry `format=homenet-managed-snapshot-v2`, numeric `schema_version=2` and `intent_schema_version=5`. Restoration validates the archive on its own merits as well as checking the live configuration. Unknown and prior formats remain on disk.

## Local generation 5 business policy

A validated configuration has one `business` object with `preset` and `rules`. Omission selects `balanced` with an empty authored list and the built-in business sources enabled. `dedicated` prefers dedicated resources. `blank` omits preset providers and rejects conflicting `service_routes`. Explicit service assignments take precedence over preset targets. An empty sensitive pool with no authorized fallback rejects traffic and routes its DNS to a rejection-only group.

Each declaration has `id`, `owner`, `kind`, `domain`, `match`, `enabled`, `exit` and `dns`. Match kinds are `exact` and `suffix`. `follow` uses the traffic choice. An independent `dns` or exact `standalone` override cannot target a rejection exit. `template` requires confirmation and a real target to enable. The service and subgroup identifiers are independent of display labels. Plans retain disabled templates and inactive preset bindings. Fixed landing, front and exit group fallbacks are validated against real configured resources. An extra per-rule non-reject fallback is refused when the compiler cannot express it.

Personal rules refer to `business.groups[].id` by `owner`. A group may set the boolean `disabled` to suspend all its personal rules while preserving their individual switches, explicit bindings, inheritance and DNS settings. An exact DNS override remains active when another active service still covers that name. Remove the paused rules' own exact exceptions in the same draft. Withdraw any registered public corrections for those rules separately before saving. Re-enabling the group does not restore withdrawn grants. If the change invalidates a previously acknowledged public overlap, application still stops at `overlap_recheck_required` and the running policy remains in force.

`intent_set` and first-install `secret_batch` accept the optional `business_review` object through their existing admin ACL. No new method or management permission is granted. Send the complete normal request with `{"mode":"preview"}` to obtain a saved-to-proposed configuration comparison. The preview operates on private in-memory inputs without creating the configuration. It returns the saved revision, effective provider targets in `defaults_before` / `defaults_after` (including enabled `part:` bindings), enabled catalog targets before empty-pool refusal in `defaults_assigned` (candidate, for display only), and `business_review` with a fingerprint, concrete differences, issues, blocking and permission flags. Page both lists using the same nonnegative `offset`, `page_size`, `issue_count` and `change_count`. A probe may represent a sibling domain in a suffix family. It indicates rule coverage only.

For an unblocked edit, repeat the exact input with `{"mode":"confirm","fingerprint":"…","changes":true}` and add `"permission":true` only following separate explicit approval of a broader exit or bypass. The server recomputes the comparison under the configuration lock. The saved configuration, credential store and full candidate bind the review. A stale fingerprint returns `E_CONFLICT`. A blocked proposal or missing approval returns `E_VALIDATION`. Nothing in the approval object is saved. A normal default first installation and edits that do not change business decisions retain their existing entry points.

`network_review.preview.business` is available for a proven first match. It reports the configured owner, rule, traffic and DNS choices. A dynamic pool can return a selection strategy without a specific landing. A configured path is not a live measurement. Incomplete provider evidence cannot establish a first match. The preview does not echo the submitted lookup domain. Public package switching is unavailable in this phase (`public_switch=false`, `provider_coverage=unverified`). Changes to active public declarations require coverage evidence beyond the local plan and remain blocked.

### Path projection for local draft review

On page zero of an `intent_set` business preview, an optional `path_target` asks for the validated scope of an exit, landing pool or built-in destination. An optional `path_previous` names the saved reference when comparing a replacement. Unknown references, subsequent pages, first-install batches and confirmation requests do not accept this option. The reply adds `path_review` with `previous`, `target`, `saved`, `draft` and `expanded`. Each side has a `state` of `paths`, `direct`, `reject` or `unknown`, full `count` and at most 16 configured paths. The comparison uses all paths. Absence of a saved counterpart is unknown. There are no health probes. A local projection cannot establish which relay the running core uses or prove DNS blocking during an outage.

A newly permitted direct fallback for a first-hop group emits `PERMISSION_EXPANDED` with `scope=front` even for an unbound group in an initial document. An identifier prefix alone does not identify this event. The local editing choice, general review and permission to expand paths remain separate. Existing issue and page limits apply.

### Controlled settings in the administrator console

The status capability `public_tasks` indicates support only. Require admin access
to both private methods and access to `task_status`. No public task starts on
page load. A passive `audit_v4.plan_mode` of `ordinary` is the only hint for
ordinary sync. `controlled` requires the private flow. `uncontrolled` denotes
an HTTP endpoint under a claim. Missing or `unknown` must pause. Pending
recovery takes precedence. This hint never proves runtime or authorizes writes.

An explicit check runs `read`, then `review_saved` against the registered head
if there is drift. Match each top-level saved_revision and saved_prefix to
the intent_get revision and sha256_prefix. personal.saved_revision refers to
the comparison base. Compare registered and saved subgroup declarations
separately from effective positions. The read result and each preview_history
endpoint expose declared_position for a projected subgroup. For review_saved
use personal.subgroup_id, active_declared_position, saved_declared_position,
active_effective_position and comparison.preserve.effective_position.
changed_sections is a hint, not a complete diff. Page changes carry configured
paths including prior_configured_paths for differing paths to one target.
Neither these summaries nor a user's local draft select the active recipe.

Use the same head, fingerprint and challenge across all reviewed pages.
Only after explicit consent call `apply_saved` with the required flags and
window confirmation. Query task_status and public_result by the original
task_id only. Never automatically repeat a write. The single-slot receipt
expires after ten minutes or replacement by a later task. If lost, check
registration. A successful status alone is not proof of application.
