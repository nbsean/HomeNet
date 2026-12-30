# Public rule inventory and candidate review

This is a repository check. There is no promotion, device API, login, controller, or personal input. Every run leaves switching disabled. The deployment compiler and its current remote references remain unchanged.

## Observation input

The core checks the actual compiler tables and the reviewed service lock. The export command writes a new directory containing only the observer modules and `public-v1.json`. The `homenet.public.v1` document carries the public inventory, ordered profiles, DNS and package definitions, service names, gap codes and source digests. Keep the SHA-256 printed by the trusted export step separately. All observer commands require that digest. Run them from the exported directory without a checkout. Keep local selections, provider bytes, receipts and configuration outside the export.

A changed export requires a fresh observation. A partial comparison exits 2 and cannot promote a snapshot. The CI cache retains only public identity and content hashes. Keeper rotation uses independent synthetic wire data checked against the core projection in `test_local_index.py`.

## Reproduce offline

Use the repository Go toolchain and Python 3.11 or later from the repository root. Go needs the existing module cache. No converter is needed for the synthetic tests.

~~~sh
GOPROXY=off go test -count=1 -run '^TestPublic' ./internal/compiler
OBSERVER="$(mktemp -d)/observer"
EXPORT_SHA=$(python3 -B -m scripts.public_rules.export "$OBSERVER")
EXPORT="$OBSERVER/public-v1.json"
(cd "$OBSERVER" && python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" check)
python3 -B -m unittest discover -s tests -p test_public_rules.py -v
python3 -B -m unittest discover -s tests -p test_public_pages.py -v
python3 -B -m unittest discover -s tests -p test_public_partition.py -v
python3 -B -m unittest discover -s tests -p test_public_integration.py -v
python3 -B -m unittest discover -s tests -p test_local_index.py -v
python3 -B -m unittest discover -s tests -p test_public_stage.py -v
python3 -B -m unittest discover -s tests -p test_public_prepare.py -v
~~~

## Complete local change pages

Use the locks from the same observation, including the actual floating source bytes. Compare their IDs with the pair in the summary. A fresh watch can produce a new pair but cannot reproduce missing historical bytes. Only the offline review accepts --pages. It uses the same ordered comparison for the ordinary report and the local detail.

~~~sh
python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" review "$STORE" "$OLD_LOCK" "$NEW_LOCK" \
  --tool "$ABSOLUTE_MIHOMO_PATH" --tool-sha256 "$TRUSTED_BINARY_SHA256" --pages
python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" verify-pages "$STORE" "$DETAILS"
~~~

A paused review still exits 2. Use the details hash from the first output line as DETAILS. Keep that original receipt. With details_unavailable there is no usable index. The verification command checks the index against this trusted hash, the original report, both catalogs, locks, available blobs, ordered pages, row counts, action totals and separate permissions. Its exit 0 confirms file integrity only. It cannot authorize a correction or switch. Replay with the pinned converter to verify matching semantics.

Open details/<DETAILS>.json locally. Read each profile's pages in order from details/<sha256>.jsonl.gz after verification. Each JSON line is a witness with both first hits before and after. Inspect codes, review, after_exact_skip, requires_separate_permission and positive_lines when present. The first matching positive original lines give relative position only. An absent hit in a partial source is unknown. Rows marked covered carry the original proof of same-source coverage. Count them separately from affected regions. The complete change pages do not expand the comparison to unreadable sources. No page is a proposal, an approval or an update package.

Each page holds at most 4,096 rows and 4 MiB expanded. The local index and stored pages together with the ordinary report fit in 16 MiB, at most 1,024 pages. If a scan or budget check fails, keep the earlier report and stop. Only a complete index is published after its content-addressed pages. Do not use unreferenced files left by an interruption. Both views share these limits. Do not upload local details.

The local index separates the main projection in `profiles` from the additional `conditional` comparison. A profile can occur in both. Inspect `included` in the corresponding report to see which observed sources were added. Never sum the two views or use the second one to waive checks on the first. A literal single-label suffix in sk_reject supplies positive evidence at a matching label boundary, even on just one side. This does not add a device index key. A concrete wildcard match can also require a second check. Failure to find a matching line proves nothing about the rest of the range.

Scheduled checks use `watch --check-pages` on a fresh observation. With a pinned converter, the same comparison writes and verifies both views in a private temporary directory before discarding its contents. The new summary fields contain counts and a digest or an explicit unverified result. No second fetch or conversion is needed for verification. Only the existing digest history is cached. An unavailable converter, a missing input, incomplete traversal or a failed budget or integrity check leaves the run paused. The temporary digest cannot recreate floating bytes. Keep your own matching pair if you need local inspection later.

## Maintain the rule packages

Edit packages.json for **all** project literals. The inline: prefix denotes an exact domain, inline:+. includes the suffix root and its descendants. Add these only in domestic-protection or domestic-apps. Those two generated DOMAIN runs in tables.go and the checked inventory must never be edited by hand. Run the generator below and inspect the generated changes. It validates a temporary Go overlay before updating changed files. The router still uses the same static slice, without a new parser or startup work.

~~~sh
python3 -B -m scripts.public_rules.generate
git diff -- internal/compiler/tables.go rules/public
~~~

Every member has exactly one owner. Each after dependency orders the package after the named members when both appear. No new sort is applied at runtime. The compiler remains authoritative for interleaving, URL resolution, profiles, fallback and DNS. The lan, domestic-protection and china packages cannot be turned off by ordinary business switches. game-cn contains only the existing Steam China acceleration source. No game or other service domains are inferred.

The main manifest joins all package records to the compiler sources and one batch receipt. Each purpose package has a definition digest, ordered members, resolver and route binding digests and a content digest. Full comparison includes exact additions, removals, modified hashes, missing evidence and cross-package order changes. The domain comparison rechecks all packages together against the saved former catalog. A changed profile set requires a new review. profiles.json only names groups of test scenarios, never a distribution unit.

## Scope and ownership

The Go fixture uses the real ordered plan, DNS policy runs, inline payloads and provider emitter. The two fixed system entries are separate. The projection concerns ordinary domain traffic after them. QUIC refusal and inner downloads precede it. LAN and protection precede ads, detailed services, acceleration, downloads, selected and other services, China and the final fallback. Each profile stores its own emitted order. A tier label never sorts the data. System DNS runs first. An IP or a traffic-only match cannot supply a resolver. A partial runtime lookup cannot prove ownership.

| Material | Treatment |
| --- | --- |
| 22 inline exact and suffix entries | Project inventory under the repository license. Review changes to Go and the generated list together. |
| 21 MetaCubeX domain MRS and 2 IP MRS | Reference only. Git revision, repository-relative path, object ID check, size and SHA-256 of the captured blob. The reference commit is from the service catalog lock. It does not establish the contents of a floating router cache. |
| 3 Sukka domain and 2 classical files | Reference only. Keep the local observation and hash. No immutable upstream revision is assumed. |
| Six IP ranges and a runtime GEOSITE | Inventory only. The domain projection excludes IPs. Runtime database coverage remains unknown. |
| Optional service index | Check the catalog digest and revision. Index membership and family metadata do not prove provider coverage. |

See [third-party notices](../../THIRD_PARTY_NOTICES.md). No third-party lists, binaries or converted payloads are authorized for redistribution by this check. Keep blobs, reports, locks and converter working files outside Git. Share only the filtered aggregate. No provider data goes into the router executable or Web bundle.

The standard test suite tracks the balanced, dedicated, blank, fixed Telegram, empty sensitive pool, minimal and no-adblock fixtures. The extra_ads test suite adds the optional Sukka ad source to the balanced fixture. The manifest is derived from the actual sources in those profiles. Other combinations, real custom routes, local exceptions, dynamic caches, application and port rules and runtime health require separate assessment. A provider appearing in a fixture is not proof of its installed version.

## Upstream watch

Only the watch subcommand uses the network. Run it on an authorized build host in a fresh private directory. The read-only workflow restricts this step to a schedule or manual dispatch on the default branch. Pull requests only run the offline fixtures. It never publishes artifacts or commits changes.

~~~sh
python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" watch "$STORE" --history "$HISTORY" --summary "$STORE/job.md"
python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" watch "$STORE" --revision "$COMMIT" --baseline "$OLD_LOCK"
python3 -B -m scripts.public_rules.watch --public-input "$EXPORT" "$EXPORT_SHA" review "$STORE" "$OLD_LOCK" "$NEW_LOCK" \
  --tool "$ABSOLUTE_MIHOMO_PATH" --tool-sha256 "$TRUSTED_BINARY_SHA256"
~~~

Each observation allows up to three requests when a gateway returns 502, 503 or 504, DNS reports a temporary failure or TLS ends unexpectedly. Backoff is two and four seconds, extended for a numeric Retry-After up to 30 seconds. For a pinned Meta file only, the last attempt uses the same repository's Git blob API with the exact object ID from the verified tree. Both endpoints require the original length and Git blob digest. Redirects, certificate errors, rate limits, longer or malformed Retry-After values and content failures never trigger fallback. A failed floating observation remains missing for both sides of the run.

After a partial run, keep its receipts. To recheck, use the candidate commit from the summary with watch --revision in a fresh private store. Omit --baseline unless you have a complete, trusted prior lock and its files in that store. Use the verified Linux converter for MRS comparison. Transport success alone cannot resolve unsupported predicates or prove coverage. Do not splice observations from multiple runs or deploy a partial result.

A paused comparison never authorizes a correction. Comparable counts cover witness regions in the common domain projection only. Above 4,096 affected regions the comparison discards the review list, batch and proposals and reports REPORT_LIMIT. It finishes counting under the original work and partition limits. If the traversal itself stops, even the comparable count stays unknown.

For a completed overflow scan, inspect the local report's domain_projection.diagnostics. Reasons can overlap. Overlaps count hidden bindings separately for traffic and DNS. PREDICATE_CHANGED means both owners and targets still match at this witness but at least one matching predicate changed. Check its scope. BOTH_NEW means neither source matched here before. Both cases retain their original review requirements. The first 64 conflict samples preserve the matching predicates. An after_exact_skip pair only shows which hit would follow one eligible exact removal on that source. Another ad or a download can still win. Routes count up to 64 distinct before/after pairs in traffic source, exit, DNS source, resolver order. Check omitted_conflicts and omitted_regions before interpreting either list. Only aggregate results belong in a public summary.

The limit field identifies a per-profile overflow (regions) or an oversized combined report (bytes). If the profiles together exceed 16 MiB, all completed comparisons fall back to bounded diagnostics. No subset is approved. BUSINESS_TAKEN means the old business still matches behind a new leading claim. If that business no longer matches, check BUSINESS_LOST and any separately hidden business. Apply the same distinction independently to DNS.

Inspect formats for counts and up to eight line numbers per issue in each observed or converted file. A failed parse excludes the whole source. SINGLE_LABEL and INDEX_DOMAIN identify terms the local index cannot represent. Such terms can still affect the domain comparison. Do not silently drop, expand or rewrite them. A projected block removal does not prove actual access while another source is unverified. Resolve every format and coverage gap and review both locks again before considering any hand-off.

When malformed Sukka text excludes an entire source, the same review command can still identify positive evidence for individual conflict witnesses. Inspect partial_sources in the local report. Entries bind the side's lock, source hash and profile. Each zero-based sample points into the first 64 conflicts or, on overflow, diagnostics.samples. The exact and most specific covering suffix point to one-based lines in the original file. Each line hash covers bytes before the LF, including any CR. The traffic and DNS positions compare that source to the projected first hit on the same side. Candidate after_exact_skip positions refer only to the hypothetical removal. They do not authorize an exception.

Canonical exact and suffix anchors remain separate from `lines.wildcard`. The latter records only positive, case-sensitive ASCII matches of the supplied spelling, in original order. A star can be empty or cross dots. A question mark can match a dot. Uppercasing a literal anchor can change a result. Unsupported or over-budget patterns prevent simplification of hidden exact edits in affected profiles. An unknown result never proves a miss. Inspect `observed_checks` for the original digest, line evidence and any unresolved syntax. No wildcard represents an entire suffix region.

When a literal observation exceeds the joint partition budget or a complete Sukka ad file contains supported internal underscore suffixes, inspect the separate `conditional` replay. The original comparison and its blockers remain available. The extra traversal includes whole sources only. It merges bounded runs by reversed labels and keeps all matching ancestors across windows. It compares traffic and DNS in their own order, including exclusions, named children and an unlisted sibling. Literal single-label suffixes cover the root and descendants in this replay. Neither those ad suffixes nor the wildcard checks extend HND2 or personal domain syntax. The replay cannot grant approvals. Its samples use `conditional_partial_sources`. A missing file, failed parse, unresolved format and incomplete comparison remain distinct blockers.

### Review a conflict locally

Run the offline `review` command above against the original lock pair. In
`suites.<suite>.<profile>.review_plan`, each `sample` indexes the first 64
conflicts, or `diagnostics.samples` on overflow. Indexes start at zero. Review
items sharing a `case` together within this profile. Both versions' ordered
traffic and DNS hits, selected predicates, recommendations and positive
line proofs must agree. Check every region, including exclusions, roots and
descendants. Equal witnesses do not establish whole-suffix coverage.
`omitted` counts other conflicts. An unfinished comparison has no plan.

If the first claim stays in place, `TAIL_CHANGED` flags a change along
the ordered path to the first hidden service. A later fallback cannot
displace that service. `HIDDEN_BUSINESS_LOST` flags a previous hidden
owner that has left the chain entirely, even when the leading claim also
changed. In the other direction, `SOURCE_HIDDEN` means a business wins
ahead of a claim. Check DNS separately using the `DNS_` codes. A personal
rule ahead of an ad retains its specific `PERSONAL_BEFORE_AD` warning.

Inspect `domain_projection.existing.covered_exact` for exact edits already
covered by the same hidden service's suffix. Both lanes must prove the
same edit and covering suffix. Within each lane, the ordered matching
sources, roles, targets, exclusions and matching suffixes must agree
across generations. Only one hidden service or fixed binding may change
its selected exact term. The claim and the original provider files stay
intact. Check other boundaries separately, including uncovered siblings.
These overlaps still require review.

Before counting such an edit as existing, check both sides for positive
lines from excluded Sukka inputs bound in the profile. A positive hit
keeps the conflict open. An earlier one requires `RECHECK_PARTIAL`.
When more than 4,096 changed exact service names would need probing,
retain the conflicts for those profiles. No positive line means unknown
coverage. It cannot prove a final winner. The 64 sample slots prioritize
conflicts other than pure tail changes, then pure tail changes, then
already covered edits. Each omitted count stays explicit.

| Action | What to check before another review |
| --- | --- |
| `REVIEW_SCOPE` | Owners, order and targets still match on both projected chains. Inspect the changed predicates per lane, including hidden services. At most two are shown per lane with an omitted count. Keep current protections. |
| `KEEP_PROTECTION` | Keep the blocking source. A suffix on either lane precludes a single-name skip, including when an exact row hides the suffix. An accelerator or another ad list cannot use the controlled ad exception. For a download suffix check the local subgroup order separately. |
| `VERIFY_WITHDRAWAL` | The old business fell back to the default. Confirm whether the provider intentionally withdrew coverage. No claim can be skipped to restore it. |
| `VERIFY_OWNERSHIP` | Check both owners and their precedence, including a replacement service or a change on DNS alone. Do not transfer the old permission. |
| `VERIFY_RELAXATION` | Review traffic refusal and DNS blocking independently. Explicit permission is still required even if a different list may block access. |
| `CHECK_EXACT` | Skipping one exact `ads_domain` match returned both projected first hits. Inspect the raw block and `trial.exact_skip_effect` before requesting a local review. |
| `VERIFY_DOWNLOAD` | Confirm the exact download claim, unique owner, both paths, current baseline and sealed inputs on the device. The public projection cannot establish eligibility. |
| `RECHECK_TAIL` | For an exact trial inspect `trial.after` and `trial.remaining`. Otherwise inspect `tail` for the first different binding per lane and any lost hidden owners. A second blocker or a changed DNS owner can prevent restoration. Never chain automatic skips. |
| `RECHECK_PARTIAL` | A positive original line precedes at least one projected hit. Check the same sample under `partial_sources` on both sides, including the order after a trial. |
| `REBUILD_COVERAGE` | Missing or unsupported input prevents relying on an apparent exact match. Obtain complete, supported inputs and compare both locks again. |

When only one side of a floating source is readable, it is excluded from
both projections. `OTHER_SIDE_UNREADABLE` preserves positive evidence on
the readable side. `projected_action` shows the tentative recommendation
before incomplete-source checks. Always check `unproven`, `format_blocks`
and the full original report. No case ID, trial or plan is an approval.
Keep detailed reports local. Only the aggregate belongs in a job summary.

Keep HISTORY separate from STORE. The scheduled workflow restores and saves only floating.json, containing opaque SHA-256 pairs for public source observations, package definitions and cross-package order. No report, source text, host, key name, compiled output or cache directory is shared. Missing sources retain their last observation. A cold or expired history reports first observations. A hash change is a recheck signal only, never proof of a prior hit. The ordinary current-run comparisons use the same floating observation on both sides unless a full prior lock was supplied.

Use the 40-character Meta commit in the summary. Lock arguments are 64-character receipt IDs without extensions. A run without a baseline observes each floating source once and uses that same context on both sides. Only a retained earlier lock enables comparison with an earlier observation. Even then the source stays floating. A fresh runner cannot recover a lost snapshot from a hash. For exact offline replay retain the same source tree, both locks, blobs and trusted converter. Check the observation hashes when rerunning online.

The optional converter must be an independently trusted Linux executable. The workflow uses the repository variable PUBLIC_MIHOMO_11934_AMD64_SHA256 for the uncompressed v1.19.34 binary. Without it the watcher compares Meta blob hashes and other readable sources and labels MRS coverage unknown. Never take an executable or expected digest from the candidate. No network is required during local review.

For GitLab, LINE, Notion, Signal, Slack and WhatsApp, `watch` reports
`optional_sources` from the two public Git trees already read for fixed providers.
It always checks this complete list and never takes a device selection or
requests extra trees or blobs. The local report retains public blob IDs and
sizes when available. The job summary shows only source IDs and statuses.
These hints do not enter locks, package membership, observation history or
the ordered traffic and DNS comparison.

* `changed` and `unchanged` compare Git blob IDs. Neither proves rule coverage.
* `missing` means a name was absent from a complete directory. It does not authorize removal.
* `unknown` covers unavailable, truncated or invalid evidence, including an
  earlier revision supplied by `--baseline` without its tree in this run.

Check both generations privately before enabling a service. Offline `review`
replays the fixed locks only and does not reconstruct optional tree observations.

## How to read the result

Exit 0 is a successful check. Exit 2 means a diagnostic comparison was produced but cannot authorize promotion. Exit 1 indicates an input, integrity or execution failure. The workflow reports 2 as a visible warning. No path writes a current pointer. Partial receipts name missing sources. Previously stored damaged files fail closed. A missing source cannot be counted as a removal.

Reports under reports/ refer to immutable catalogs/, locks/ and blobs/. Summary output is limited to 48 KiB and 12 conflict groups per profile. Inspect the local report for domain-level facts. Counts describe witness regions. Exact names, suffix roots, nested boundaries, exclusions and fresh sibling branches cover the supported domain predicates. Both channels have their own first hit. Unsupported predicates, opaque data, unavailable conversion, limits and missing origins suspend conclusions. A projection can suggest a conflict without proving what was active on a device.

An exact trial skips only that source at that name and rechecks both ordered tails. The original conflict remains in the report. No automatic allow list, suffix bypass or synthetic high priority route is created. Bind any trial to both inventories, profile, converter and receipt IDs. Never apply a partial result. Local user rules are exercised only with synthetic in-memory tests. Runtime reconciliation, approvals, activation and rollback are separate stages.

Existing overlaps are reported separately by channel, winning and hidden source, with at most 24 detail groups and an overflow count. They still require review. Adding a hidden business or changing its binding creates a fresh conflict. Removing an existing traffic refusal or resolver block produces REJECT_LIFTED or DNS_BLOCK_LIFTED and requires separate permission. An exact trial against a new proposal carries its own exact_skip_effect. No approval is implied by either report.

## Local domain review

For a hand-off from two complete local locks, follow the
[offline inspection and packing guide](prepare.md). Compare the two HND2
receipts with independently retained evidence before packing. Keep all
selection files and outputs on the private maintenance host. CI uses synthetic
fixtures only for this step. The device must still check its own baseline,
traffic and DNS conflicts and collect explicit approvals.

The generator also writes the checked catalog fingerprint to
`internal/compiler/public_catalog.go`. This binds membership, fixed literals,
the order profiles and the service catalog to the compiler. A different
catalog needs a new build and review. It cannot be supplied by the browser.

`scripts.public_rules.local_index.project_locked` reopens the immutable
receipt and its blobs with the catalog, size, parser and content checks of
`pack.load`. Its inputs are a trusted local store, lock ID, the same pinned
converter boundary as the public tool, and optionally the separately
verified normalized domain projection of the runtime GeoSite category.
The helper returns bytes and the outstanding gaps, never a deployment verdict.
Keep floating-source caveats even for successfully decoded observations.
Missing evidence stays absent. Never truncate data to fit.

This stage has **no installer or activator**. The offline caller pins two
complete projections under the private HomeNet configuration directory.
The fixed files are `public-current.rules`, `public-candidate.rules` and
`public-review.lock` (the two lowercase `receipt_digest(raw)` values, in that order, one
per LF-terminated line). Use regular private files with mode 0600. This is a
local integrity boundary, not a signature or proof of who staged these data.
The locally trusted producer must attest completeness and the source of the
runtime projection. Do not accept a user-supplied receipt or raw provider files
from an API. No rules, local evidence or reports are uploaded by this helper.

Only HND2 is accepted. Use `project_locked(root, key, tool=tool,
checksum=sha256, geosite=(normalized_bytes, verified_digest))` for each
input lock. Without the local converter or runtime data, expect explicit
gaps. Only the offline producer assembles the full data in memory.

* The receipt hashes the eight-byte hexadecimal directory length and the
  directory itself. The HND2 header binds the original lock ID, Meta
  revision, compiler catalog and converter SHA-256 (or an absent marker).
  Ordered S and I records identify source IDs, paths, original digests and
  statuses. S records also bind predicate counts and normalized digests.
  P records bind the first key, length and SHA-256 of each page.
* Pages contain sorted reversed labels with a trailing dot, followed by
  hexadecimal exact and inclusive suffix masks, one bit per S record.
  Header and payload fields use tabs and lines end with LF. Each projection
  is limited to 16 MiB, a 384 KiB directory, 1,024 pages of up to 16 KiB,
  64 domain sources and 400,000 terms. External keys have at most 48
  labels. Only a verified Meta domain provider may contribute a single-label
  suffix, matching its root and descendants. On such a row the exact mask
  must be zero and every suffix bit must identify a Meta source. A label
  must still contain a letter and pass the ordinary label syntax checks.
  Single-label roots can be reported as boundaries. Use a full domain for
  point lookups and personal rules. A suffix cannot be removed by an exact cut.
* Both tools use `internal/compiler/public_gaps.txt`. Unknown errors
  become UNAVAILABLE at generation and undeclared codes fail on read.
  Failed IP providers remain visible alongside their no-resolve scope.
  IP coverage, running connections and live members are outside this
  domain review. A floating observation is valid only for its captured
  bytes. A missing active domain source or unproven pin stops full review.

The existing administrative `network_review` RPC accepts `query="packages:"`
plus an optional host following the colon. It reads the saved revision only.
For this prefix the optional `draft` is a closed set of **review options**.
No intent, URL, file path, live DNS probe or credential is accepted. The
response supplies `comparison.query` for an individual lookup, ordered traffic
and DNS results, path projections and a bounded page of changes. Change rows
are proof witnesses, including generated siblings, never observations of
browsing. Unknown earlier sources invalidate that lane. Even if one first
hit is proven a missing active source still pauses the batch.

* With `draft={"lookup":true}` and a host, read only the authenticated
  pages for that key and its ancestors. No batch fingerprint, confirmation
  or paging is available. Unread content has not been verified.
* By default the two streams are merged with local predicates. For each
  suffix test its root, named branches and a remaining sibling where one
  exists. Recheck the source counts and digests before accepting a scan.
  Each side holds at most one decoded page. The sweep checks a five-second
  deadline periodically. Only six changed witnesses are returned per page
  and the comparison reply is size-checked at 48 KiB before envelope fields.
  Existing overlaps have a separate count and example and still block.
* In `comparison.evidence` (current, candidate), `pages_read` counts page
  reads including rereads. It can exceed `pages` and is never a completion
  percentage. `verified_domain_stream` describes stream integrity only.
  `controlled=false` even when the domain comparison succeeds.
* Use `offset` with the returned `fingerprint` for additional pages.
  The decision includes all pages. A mismatch requires a fresh review.
* One trial `exception` may specify `domain` (canonical exact name),
  `source` (the new claim) and `owner` (previous winning source).
  Resubmit the trial on every page and confirmation. It skips only this
  source and host, rechecking the next traffic and DNS winners.
* Only `reviewable` may be confirmed. Pass `confirm=true` and the matching
  fingerprint, plus separate `permission=true` for a scope expansion,
  removal of a denial or a trial exception. `verified` means a repeatable
  local comparison only. Nothing is saved or authorized for later use.
  `public_switch=false` and `runtime=unverified` are invariant.
* All other states halt the operation. `blocked` includes changed ownership,
  unresolved overlaps and inconsistent refusals. `incomplete` names missing
  providers and unsupported pins. `invalid_exception` calls for fresh
  attribution. A budget, memory, integrity, format or availability failure
  must never be presented as no changes.

### Optional service evidence on a private offline host

The default batch still contains 21 Meta domain providers. Discord and Docker
are already included. WhatsApp and Signal are separate opt-in sources. The same
local mechanism covers Slack, Notion, LINE and GitLab. None of these six changes
a preset, an exit or a DNS target. Only a local service assignment affects those
settings. Leave the selection empty for the original batch.

Prepare each side in a private store, outside the repository and the public
watch job. Obtain the approved source files and revision independently.
`read_verified_local` below is the operator's offline reader. It must provide
the original bytes for the requested origin, path and approved revision from
local storage. Do not use an upstream client here. Keep the extra source
selection, extended locks, domains, HND2 and receipts local.

```python
from scripts.public_rules.local_index import local_catalog, project_locked, receipt_digest
from scripts.public_rules.pack import capture
from scripts.public_rules.stage import stage_locked

services = ("whatsapp", "signal")  # select independently per generation
model = local_catalog(services)
key = capture(model, approved_revision, read_verified_local, private_store).stem
options = dict(tool=trusted_tool, checksum=trusted_sha256, services=services,
               geosite=(normalized_geo, verified_geo_sha256))
raw, gaps = project_locked(private_store, key, **options)
receipt = receipt_digest(raw)
# Compare the reviewed index and retain its receipt independently before staging.
if receipt != retained_receipt:
    raise ValueError("receipt changed")
stage_locked(private_store, key, scratch, retained_receipt, **options)
```

The HND2 catalog field pins the common compiler tables. Its lock digest
binds the private catalog and source list. The directory receipt covers the
lock, source rows and all page hashes. A change of selection produces a new
lock and receipt even if the upstream revision stays the same. Never replace
a registered receipt with a newly generated one.

To emit the local HNR1 batch, supply the same lower-case service IDs separated
by whitespace on standard input. Use a protected selection file (at most 96
ASCII bytes) and a fresh private output file. The default command reads no
selection. Check the exit status and discard interrupted output.

```sh
python3 -B -m scripts.public_rules.bundle "$scratch" "$receipt" --services-stdin < "$selection" > "$new_bundle"
```

Both review slots must be complete before staging. Each slot uses its own
receipt and list. HNR1 contains no service names or option flags. All MRS
members, including optional ones, follow one global source ID order. Keep
the staging, ownership, retention and space checks below. Extra data,
unknown services, gaps and mismatched payloads must stop the operation.

* Before enabling a service on a registered system, first stage and approve
  a complete candidate containing the extra evidence while that service is
  still inactive. Then review the personal change on the registered index.
  If an edit has already been saved, retain its details privately and
  explicitly return the saved selection to the registered settings before
  changing packages. No operation here cancels or applies that edit.
* For a missing active source, inspect both traffic and DNS and the reported
  source IDs. Rebuild each missing **review slot** from its own approved
  revision and complete local selection, recheck the locks and receipts,
  prepare both batches and restart local review. Recheck family pins and
  broader rules even when both routes use the same exit. Neither a matching
  service name nor a later file proves an earlier version.
* Disabling a service can remove the business dependency. It never permits
  an incomplete batch. To omit its bytes in a later release, apply the
  deactivation first, then prepare a new candidate with that ID omitted.
  A missing or substituted member of an already owned directory stops reuse.
  Preserve that directory and its receipts. Recover the original trusted
  generation with its proof or suspend for local recovery. Do not patch,
  delete or take ownership of files in place. Rebuilding review inputs cannot
  repair a missing registered identity.

## Offline candidate preflight

This is a local check, not an activation command. Use trusted local Linux
directories and approved immutable inputs. The offline producer can prepare
the exact candidate under an isolated OpenClash root:

```python
from scripts.public_rules.local_index import project_locked, receipt_digest
from scripts.public_rules.stage import stage_locked

inputs = dict(tool=trusted_tool, checksum=trusted_sha256,
              geosite=(normalized_geo, verified_geo_sha256))
raw, gaps = project_locked(store, candidate_lock, **inputs)
assert receipt_digest(raw) == retained_candidate_receipt
result = stage_locked(store, candidate_lock, isolated_openclash_root,
                      retained_candidate_receipt, **inputs)
```

The caller retains both HND2 files and their private receipt as described
above. The producer rechecks the locked conversion, preserves the source
bytes and prepares only the catalog's Meta domain providers. Each complete
directory is renamed into `rule_provider/hn5-<receipt>/`. A matching existing
directory is verified without in-place repair. Linux requires a caller-owned
generation and singly linked caller-owned files, neither group nor world
writable. A failed or interrupted preparation cannot select a generation.
Ignore unfinished `.hn5-*` siblings. There is no cleanup of prior generations.
A new directory needs space for all eligible MRS files (16 MiB maximum).
The owner must protect the offline source, staging parents and converter.

Run `network_review` with `query="packages:"` and no draft or trial exception.
Pass its fresh reviewable fingerprint to the **local CLI only**:

```sh
homenet sync --check-public "$fingerprint"
```

The CLI rechecks both streams under the heavy-work lock. It compiles the
saved intent into a private working directory, never the normal pending
generation. The actual Meta rule descriptors use type file, behavior domain,
format mrs and `./rule_provider/hn5-<receipt>/<id>-<sha256>.mrs`. No URL or
refresh interval is emitted for them. An inconsistent IP digest at the same
Meta revision prevents file preflight even when the domain check stands.

* Floating sources and IP providers remain outside control. For this check
  their existing cache bytes must match the observations. Missing dependencies
  fail the check. Inline rules and ordered DNS still use the normal compiler.
* Subscription caches and the required GeoSite.dat are copied privately,
  checked for stability during the invocation only. This does not attest the
  runtime database against the normalized projection. Unsupported private
  references cannot authorize compilation. No personal data goes into a pack.
* The workspace needs the YAML plus up to 16 MiB total for the private copies.
  Check the cached dependencies first. Only run with an isolated offline core.
  The check does not provide network isolation for a third-party executable.
  The core must be present. No cache hit can skip the check. Both trees and
  the YAML are rechecked. On normal exit the private workspace is discarded.
  A forced kill can leave an unreferenced temporary directory. A retry uses
  a new one.
* Success does not grant any permission, register an apply target, prove
  runtime adoption, or switch the active generation.

### Private preflight with one precise correction

Use `network_review` on the saved intent with `query="packages:<host>"`
and the trial `draft.exception` described above. Check the **whole** result.
Point lookups and pages alone do not authorize a check. For this operation
a complete comparison must return `state=reviewable` and
`comparison.correction.form` equal to `text` or `omit_empty`. It must also
require separate permission. A matching owner is the previous winning
source ID. Both traffic and DNS must recover their respective previous
owners without another unresolved conflict.

Only after reviewing the changes and separately consenting to the exception,
run `homenet sync --check-public "$fingerprint" --correct` locally. Supply
one JSON object through standard input (2048 bytes for single-item form). Keep this input
private. It contains exactly `exception` (the unchanged object with `domain`,
`source` and `owner`), `confirm` and `permission` (both explicitly true).
This consent applies only to the requested private check. Repeating a check
requires supplying both again. A previous preview fingerprint or dry RPC
confirmation alone grants nothing. Withdraw the proposal by discarding the
trial and re-running without `exception`. No approval, revocation record,
draft, public source edit, new generation or rollback target is written.

* Only a new exact `ads_domain` claim from a locked Meta domain file can be
  removed. Both lanes must have one unambiguous ad binding. The authenticated
  stream yields the output digest, byte count and term count and is checked
  again while producing the private text file. The original MRS is always
  required and checked separately. The replacement has the same source ID
  and priority, `behavior: domain` and `format: text` with the remaining exact
  names and `+.` suffixes. No broad allow rule is inserted. For a one-term
  source, omit only that empty ad rule and derive DNS again. Never pass
  an index to the core as a provider.
* `blocked` keeps trial evidence. `suffix_coverage` requires a group-level
  resolution. `unsupported_source` includes floating sources.
  `ambiguous_binding` and `unproven_inputs` require binding and provenance
  checks. `budget` stops an oversized derivative (8 MiB maximum inside the
  existing 16 MiB aggregate). Other blockers, owner changes and uncovered
  sibling conflicts still stop the entire operation. A successful trial
  does not prove that staged files or the actual core are available.
* The fingerprint includes saved state, the two receipts, the proposed cut
  and its exact output. Any change requires fresh review. The CLI checks
  both trees and the generated file after the core exits. Scheduling,
  persistent exceptions, activation and rollback are outside this check.

### Preserve a service against a new download suffix

Request a full comparison with `draft.preserve`. Supply `domain` (a concrete
witness), `source` (`sk_download` or `sk_download_extra`) and `owner` (the
previous winning domain provider ID). The operation concerns an entire
existing service binding, not a new domain allow rule. It may be combined
with one independent `exception` as described above. Point-only lookup
cannot certify this proposal.

* The compiler places the unique chosen service domain rule immediately
  before that download rule. It never accepts a rank, changes a source,
  moves a personal subgroup, crosses an IP predicate, or bypasses a higher
  ad rule. Both traffic and DNS are rebuilt in the proposed order. A cached
  floating source must match the receipt for private preflight. It still
  has no guarantee after an upstream refresh.
* `unsupported_order` indicates an ineligible or unsafe position.
  `invalid_order` includes an exact-only claim, missing witness or no
  demonstrated restoration. A personal predicate already before downloads
  cannot be moved again. Review its overlap separately.
* Changed partitions show `before`, `before_reorder` (including any independent
  ad cut) and `after`. `comparison.preserve.restored_witnesses` counts
  boundaries, including unnamed branches. It is not a domain count.
  `ORDER_COLLATERAL` or `DNS_ORDER_COLLATERAL` blocks the whole proposal if a
  reordered lane would change a different winner, lift a refusal, or fail
  to restore the old authority. Other unresolved conflicts still block.
* A newly submitted exact keep in `exception` can be absorbed only when the
  same source suffix, owner and both previous winners are proved again.
  `comparison.preserve.replaced_keep` is returned only after a successful
  batch. Original saved data is not edited. Other proposals are never
  silently removed. Re-review after changing any field.
* The normal confirmation and separate `permission` are still required.
  Additionally require `order_permission=true` for the group move. For
  `--correct`, supply these three explicit booleans, `preserve` and optionally
  the unchanged `exception` via the same bounded private JSON input.
  No durable permission or revocation ledger is created here.

## Local proposal ledger and batch verification

A domain comparison accepts either one `exception` or a nonempty ordered
`exceptions` array (at most eight distinct domains), with one optional
`preserve` as above. Both the read-only RPC and one-time private checker
re-evaluate every item. Array form permits up to 6144 stdin bytes for
`--correct`. Each exact ad term has its own owner. The correction reports
the first entry, any `additional` entries and the single filtered output.
The order witness can retire multiple pending keeps only after proving each
one (`replaced_keep`, then `additional_replaced_keep`). An uncovered sibling,
another blocker or a remaining covering ad suffix prevents approval.

Use the local administrator command `homenet sync --public-plan` with one
private JSON object on stdin (8192 bytes max). Keep requests and replies
local. The normal `network_review` RPC has no write permission. Only the explicit local activation below can change the live configuration.

1. Send `{"action":"read"}`. Use the returned opaque `head` as the
   `head` of every subsequent request. Each mutation changes the head.
   Read reports the last event, separate draft and recorded grant, and
   any revoked sequence. A recorded grant is unverified until rechecked.
2. Use `network_review` with `query="packages:"` and a complete proposed
   `draft` containing only the choices above (or an empty object).
   Send `action=save`, `proposal` equal to this draft, and the full
   comparison `fingerprint`. Only a reviewable proposal can be saved.
   Explicitly set `replace_draft=true` to overwrite a pending proposal.
   Superseded keeps are removed and the reduced plan is checked again.
   The prior grant remains separate. Send `action=cancel` to drop only
   the pending plan, even after its evidence expires.
3. Send `action=review` with optional `domain` and integer `offset`.
   Review rechecks the entire plan and both sets of local files, and
   returns a new approval challenge scoped to the head and all inputs.
   All pages must have the same challenge. Inspect `replacing` separately.
   This inventories inputs without executing the candidate kernel test.
4. Send `action=approve` with the current head, `challenge` and
   `confirm=true`. Affirm `permission` only when the report requires
   widening and `order_permission` only for a group move. Explicit false
   means no authorization. Replacing a grant also needs `replace_grant=true`.
   A successful private preflight records one grant and consumes the draft.
   `precheck=passed` refers solely to this check. Runtime remains unverified.
5. `action=review_grant` checks recorded scope against current files,
   compiled content and the executable reached through any core symlink.
   `inputs_verified=true` and `precheck=not_run` do not replace a new
   preflight before any future activation. `action=revoke` invalidates
   the entire grant without discarding a pending draft. To change a subset
   save a full replacement and authorize it independently.

On E_CONFLICT read again, repeat the comparison and renew the review.
On E_PRECHECK_FAILED inspect the local inputs or failing private core test.
Wait for sufficient memory on E_MEMORY. A partial, corrupt or ambiguous
ledger yields E_RECOVERY_REQUIRED. Preserve the private directory and
resolve the interrupted operation locally. Never choose an older grant
automatically. A single bounded record (16 KiB) in the private
`public-plan` directory contains both slots, a sequence and a random nonce.
During publication there may briefly be two heads. Each is synced before
the previous one is retired. The directory is outside managed rollback
snapshots. A privileged restore of the entire filesystem is outside the
local ledger's protection. There is no automatic application on reboot.

### Explicit local activation (controlled domain files only)

With `sync --public-plan` supply a single request on stdin, with
`action=activate`, the latest `head`, the integer `grant_sequence` from the
approved grant, `confirm=true` and `window_confirmed=true`. These are not
review flags. No path or replacement rules are accepted. There is no
automatic or RPC-triggered switch.

* Initial enrollment needs an ordinary registered generation matching the
  saved configuration and secrets. Review identical current and candidate
  indexes with no corrections. Also set `initialize=true` and
  `accept_unverified_http=true`. The existing HTTP caches have **not** been
  proved equivalent. Enrollment can change matches and requires a restart.
  An empty device must establish its normal generation first.
* For an update set `initialize=false` and omit `accept_unverified_http`. Supply the exact registered
  index as current and a different candidate. Re-approval after any change
  is required. Use the separate saved-edit flow below for personal changes.
  Updating **from** a corrected projection is not supported yet. Ordinary sync and
  staged apply are blocked once a claim exists. Do not delete the ledger
  to override a baseline failure.
* The writer and transaction locks span re-review, private kernel preflight,
  one-shot grant consumption, and application. Failure before consumption
  is not authorization. After consumption, even a failed attempt requires
  new approval. Read the ledger again after an interruption. Keep the
  approved indexes, generation files and rollback snapshots on disk.
  Derived ad lists use at most two owner-only, content-addressed cuts per
  directory. Unexpected or damaged files prevent safe reuse.
* `registered` records the last verified application. `previous` and
  `rolled_back` describe the surviving endpoint, not reusable grants.
  `recovery_required` needs recovery before further activation. Rollback
  verifies the selected archive, matching generation record and controlled
  files. A failed update preserves the previous successful rollback point.
  `runtime=verified_at_apply` is point-in-time evidence. Later reads do not
  probe runtime. Dynamic, IP and unrelated HTTP sources are not taken over.

Offline regression in a disposable network-disabled Linux container with
GNU time and the test dependencies: `python3 -B tests/public_switch_linux.py
/path/to/homenet-amd64`. This runs the product CLI with synthetic providers,
service/controller stubs and isolated working directories.

### Apply saved edits on an ordinary controlled generation

Use `sync --public-plan` locally with a JSON object on stdin. The
`active_index` and `active_generation` returned by `read` identify the
registered endpoint, including after rollback. Current and candidate
fields describe the last attempted transition. Reading does not probe the
live process. An absent active endpoint is never permission to use HTTP.

1. Save the edit through the normal intent review and confirmation,
   including any separate expansion permission. This does not deploy it.
2. Send `action=review_saved` with the latest ledger `head`. Both public
   lanes use the retained index of the registered endpoint. Compare its
   private intent against the saved revision for personal changes, even
   when the public receipt is identical. This step returns the
   saved revision, fingerprint, and a challenge only after verifying the
   inputs. No public approval is issued or consumed.
3. Send `action=apply_saved` with that head, fingerprint, challenge,
   `confirm=true` and `window_confirmed=true`. The CLI rechecks inputs,
   runs the private kernel test and applies a new generation using the
   normal transaction. Pending public proposals are preserved. A grant
   with stale inputs cannot be used. `E_NO_CHANGES` means the intent and
   vault already match. The checks below apply to corrected endpoints too.
   Never remove a correction to bypass a review.
4. Only after a verified rollback to an ordinary, non-controlled
   generation, and with no outstanding grant, `action=resume_http` with
   the latest head, `confirm=true` and `accept_unverified_http=true`
   restores the ordinary sync path. This operation does not put HTTP
   providers into a controlled generation.

The private `public-proofs` directory stores complete HND2 files by
content digest, independently of incoming slots. Identical files are
reused. Personal edits do not allocate copies. New content is admitted
after a verified rollback snapshot and before grant consumption or
service changes. The store permits at most four files totalling 16 MiB. On pressure only,
the transaction writer scans the current, prior and last recovery endpoints,
all retained snapshot companions, the incoming transition, pending recovery,
and both draft and granted proposals. This includes failed transitions.
Oldest eligible copies go first. A complete set must fit before eviction.
The sealed local ledger records a content key, index and file revision for
exclusive copies. Only matching private, single-link, digest-verified
revisions can be unlinked under the writer locks. A matching external
file may be reused but is never adopted for eviction. No access time,
domain, local path or permission is sent upstream.

* `E_INDEX_SPACE` requires free space for the new file plus MIN_FREE_MIB
  (floor 2 MiB), eight filesystem blocks and a ledger record, without
  assuming deleted files immediately release flash space.
* `E_INDEX_PINNED` means too few provably owned and unreferenced bytes or
  slots. `E_INDEX_REFERENCES` means pending or incomplete recovery evidence
  or an incomplete backup scan. Repair or finish recovery first.
* `E_INDEX_LIMIT` indicates an already oversized store. `E_INDEX_STORE`
  indicates a failed copy or unsafe storage. Interrupted reclamation may
  lose an unused cache copy, never an authorization. A retry reconciles
  missing tickets with actual files. Uncommitted copies, including partial
  files from a power loss, have no disposal authority. Inspect those locally
  before moving them aside. Never erase the ledger to make space.

The local Linux stage writer and derived-file publisher lock the same
provider directory. New writes count interrupted directories, cuts and
unrecognised regular files in the reserved hn5- and .hn5- namespaces.
They cannot exceed 16 directories, 64 MiB of file contents, 4,096 parent
entries or 127 entries per generation. Existing verified files can be
reused without adding a slot. The stage tool reads MIN_FREE_MIB (default
8, floor 2). Set it to match the device. It refuses new directories on
GENERATION_LIMIT, GENERATION_BYTES, GENERATION_SPACE or unsafe scans.
The runtime refuses a new cut at these limits before activation. These
are ceilings, not reserved storage. No rule tree deletion is authorized
by this index policy. Retiring old MRS and derived directories requires
separate provenance and reference verification.

Run the Linux CLI regression above again with `personal` or `ordinary`
as its final argument to exercise the two additional scenarios.

### Offline staging and retirement (Linux, local administrator only)

The optional rule keeper runs once. It is not installed by an IPK, started
by cron, or reachable over RPC. It never activates a generation. Use matching,
trusted builds of the core, catalog and helper. On an offline build host
with the pinned Go toolchain and populated module cache, at the source root:

```sh
sh scripts/release/build-rule-keeper.sh /work/keeper
python3 -m scripts.public_rules.bundle "$scratch" "$receipt" > "$bundle"
```

Check both exit statuses. Here `scratch` is the **offline** OpenClash root
produced by stage_locked for the corresponding locked public sources, not
a live rule tree. Use a new private output file. The HNR1 stream carries
only the receipt of the matching HND2 index, sorted file lengths and the
pinned Meta domain MRS bytes. Paths are generated locally. Do not import
the scratch directory or an ownership ticket. Transfer only the needed
architecture and stream, with the normal two verified public review slots
and lock already in place. Verify the executable against the independent
trusted build's keeper.sha256, not a digest supplied by an unknown sender.
If space is tight, run the verified executable from trusted, read-only
executable storage and feed the bundle on stdin from trusted storage. Do
not spool either file into scarce overlay or RAM. With neither option,
stop. No administrator files, ledger, private rules or tickets need to leave
the device. For example on Linux x86_64 with the normal local environment:

```sh
/mnt/trusted/rule-keeper-amd64 --stage < "$bundle"
# Only after E_NEED_ROOM and explicit administrator agreement to retire
# verified, unreferenced trees, run the next command. It rereads the stream.
/mnt/trusted/rule-keeper-amd64 --make-room < "$bundle"
# Only after READY, retry staging. It reacquires locks and checks again.
/mnt/trusted/rule-keeper-amd64 --stage < "$bundle"
```

STAGED and REUSED mean file availability only. REUSED never takes ownership.
No remote input paths. Use trusted finite input while the configuration,
transaction, heavy-operation and rule-provider locks are held. Pause external
writers. Both slots must match their HND2 receipts and this build's catalog.
Files are bounded at 8 MiB each, 16 MiB combined; directories at 16 and
64 MiB combined, including other hn5 trees, scratch and cuts. Keep the
configured MIN_FREE_MIB (floor 2 MiB), including block and ticket overhead
per filesystem, without taking credit for future deletions. No operation
below 24 MiB available RAM or when available memory cannot be established.
Installation has its own unchanged checks.

* E_SPACE / E_MEMORY / E_BUSY: restore the reserve or wait, then retry.
  E_INPUT / E_CONTENT / E_TREE: check the approved slots, stream and files.
* E_REFERENCES: verify the live registration, running copy, intent, proposals
  and backup companions. A registered ordinary HTTP generation can be
  checked only when both copies agree and no controlled rule is in use.
  Unidentified historical backups remain protected until they expire under
  normal successful transactions and retention. Do not erase a backup,
  fabricate a companion, or force changes to get past this check.
* E_PINNED / E_OWNERSHIP / E_SCAN: no proven safe plan or an unverified
  inventory. Restore verified files and metadata or wait for real references
  to expire. No blind adoption. Index ownership alone is not a recovery
  reference. Current claims, retained rollback points, staged, granted,
  draft and review indexes are protected. Every remaining text correction
  must have an independent stamp matching its exclusive creation, parent
  ticket, directory identity, content and file revision. An earlier rotation
  can change directory timestamps. All original MRS revisions and the full
  set of extra files are verified even when there are now zero corrections.
  Foreign, altered, unregistered and pre-keeper trees are retained even if old. Catalog changes
  use the original private creation roster, never the current roster to
  infer which old files to remove.
* E_RECOVERY / E_STORE: resolve outstanding transaction recovery first.
  Interrupted retirement can resume on --make-room with a fresh complete
  reference check and matching private journal. Only a deterministic removed
  prefix is accepted. Raw files go first, followed by at most two stamped
  cuts in digest order. Sync before retiring their stamps, then remove the
  empty directory and finally its journal. A concurrent `.dropping` marker
  blocks directory retirement. Overlapping journals require local inspection.
  A tree left by interrupted staging without a complete
  creation ticket is unowned, counts against limits, and is never auto-deleted.
  Ambiguous journals and unverified history require local administrator review.

For a previously installed, owned review-slot directory use the same complete
HNR1 stream and the reviewed incremental text size when the logical 64 MiB
limit would prevent writing a new cut. With explicit permission to retire
unreferenced generations run, for example, for a 3 MiB projection:

```sh
/mnt/trusted/rule-keeper-amd64 --make-room --cut-bytes 3145728 < "$bundle"
```

The additional size must be 1 through 8388608 bytes. READY means the current
budget fits. No persistent reservation, approval or new file is created.
The target and both review slots stay protected. Review and confirm again.
Installation rechecks capacity. If two cuts already exist, E_DERIVED_LIMIT
requires the separate single-cut flow below. If physical free space is
insufficient, E_SPACE leaves all trees untouched. Plain --stage still only
verifies an existing directory and never assigns a missing ticket.

Offline Linux regressions (synthetic fixtures, no running router required):
`python3 -B tests/public_switch_linux.py "$core" rotate "$keeper"` and
the same command with `http-rotate` or `corrected-rotate`. These tests use a simulated init and
core. Do not supply device paths.

### Saved edits on an already corrected endpoint

For `sync --public-plan` read `head` and issue `review_saved` with that head
and an optional `domain`. The source is the registered generation's retained
receipt plus its materialized exact removals and group ordering. Neither the
incoming pair of indexes nor a pending proposal supplies an approval.
`registered_intent` answers a query without issuing a challenge. A
`saved_intent` review loads the registered private intent and checks its
compiled inventory and overlay before comparing it to the saved document.
`comparison.query.before` and `after` show the two first hits independently
for traffic and DNS. `personal` compares authored settings including
unselected bindings. Inspect `requires_personal_permission` separately
from public corrections. A fresh expansion discovered by the provider
comparison can require consent even when the authored edit did not.
Use `offset` and `personal_offset` independently with the first response's
`fingerprint` for subsequent pages. Both lanes must be provable. Missing
credentials, a mismatched retained document, invalid inputs, blocked
coverage or a stale approval cannot authorize an application. These
previews never report a live measurement or a completed kernel precheck.

For a fresh reviewable edit, `apply_saved` requires the reviewed head,
challenge and fingerprint, `confirm` and `window_confirmed`. Explicitly
acknowledge `permission` for corrections, `order_permission` for reordering
and `accept_scope_change` only when the respective review flags require
them. Pass `personal_permission=true` if and only if the separate personal
confirmation is required. Recompute, privately precheck and publish under
the transaction lock. The registration identity changes even on a round
trip to the same generation. An unused proposal, cancellation or revocation
does not change the active endpoint. Read `activation` and `active_generation`
for registration, not the last proposal operation or a staging ID.
The former grant, replaced temporary keeps and unsaved personal edits are
never reinstated. An unprovable correction requires a new review and cannot
be applied. Cross-package renewal is described below. Withdrawal requires a
separate decision and is not enabled by omitting an adjustment.

A private 64-byte `personal-consent` receipt can suppress a duplicate
permission question after an explicitly approved save from the exact
registered baseline. It binds the event, credential state, and saved file
identity and digest. A missing receipt, replacement, another edit or
rollback cannot confer permission. The receipt alone cannot activate a
configuration. Other writers need fresh review for expansions.

Offline regressions use `python3 -B tests/public_switch_linux.py "$core"`
followed by `corrected`, `restore bind` or `restore carry`.

### Renewing adjustments on the next public receipt

Place the registered receipt and the incoming receipt in the review slots.
Use `network_review` with `packages:<domain>`. The saved configuration must
match the registered generation, including secret bindings. A stale current
slot, edited configuration or changed published file yields `unproven_baseline`
or a conflict. A preview is not proof that a kernel is running.

An empty proposed plan on a corrected generation shows the corrected
`before` and uncorrected candidate for diagnosis only. Read `comparison.continuity`
for the existing exact adjustments and the order witness. Resubmit desired
items explicitly as `exceptions` and `preserve`. `renew` means that one witness
still qualifies. Only a complete `reviewable` response allows the plan to
proceed. `correction_recheck_required` pauses for omitted, obsolete, changed
or unprovable adjustments. A removed witness does not establish that a whole
suffix group has gone away. A removed ad claim does not grant an exemption
on a replacement suffix.

Use `sync --public-plan` with the new fingerprint to save the plan, review
it, then approve with the fresh challenge. In addition to permission and
order_permission, set `accept_scope_change` exactly when
`comparison.corrected_scope_changed` is true. Explicitly confirm activation
and the maintenance window. A spent approval cannot be reused even after a
failed start. The rollback point retains its own execution record only.

The on-disk journal remains one SHA-bound head of at most 16 KiB. When
distinct long-domain records would exceed this limit, a single gzip member
is used with a 32 KiB canonical JSON decode ceiling. No history file or
persistent cache is added. This storage detail is not a wire format.

Offline regression: `python3 -B tests/public_switch_linux.py "$core" continuation`.

### Withdrawing an active correction locally

Use the local administrator's `sync --public-plan` JSON input only. `revoke`
still cancels an unused grant. It does not change a running rule.

1. Read the latest `head` and `active_recipe` with action `read`. The saved
   intent and secret bindings must still match the registered version.
2. Use action `review_withdraw` with that head and a nonempty `remove`
   object. Put a subset of the exact current cuts in `remove.exceptions`
   and/or copy the entire existing order witness into `remove.preserve`.
   Every entry requires its original domain, source and owner. Omitted
   actions stay in effect. Only the retained index is read on both sides.
   Use optional `domain` to compare `before`, `uncorrected` and `after`.
   Read subsequent pages with `offset` and the same `fingerprint`.
3. To proceed, send action `withdraw` with the same head, removal, fingerprint,
   challenge, `confirm` and `window_confirmed`. Explicitly set `restore_ads`
   for reblocking and `restore_download` for group withdrawal. Match
   `permission`, `order_permission` and `accept_scope_change` to the review's
   permission, order and scope requirements respectively. Cancellation
   before submission writes nothing. The transaction verifies the input
   files again and consumes the challenge when recording the attempt.
4. A failed start can restore the previous configuration. Ordinary rollback
   across a successful withdrawal is blocked to prevent silent restoration
   of exceptions. Existing grants and drafts remain separate and may be stale.
   A digest records acknowledged overlaps including both winners and every
   sampled partition. Changes to that proof require review and currently
   pause the switch. The digest grants no routing exemption.
5. Upstream retirement uses the public proposal flow. Omit only the obsolete
   corrections, add `retire_obsolete: true`, then explicitly set
   `confirm_retirement: true` and `accept_scope_change: true` at approval.
   Both raw winners must already match the old corrected result. A missing
   order witness alone is insufficient. Remaining conflicts, changed owners
   and replacement suffixes cannot inherit approval.

Up to two derived text files may coexist per receipt. If another distinct
file is needed, `review_withdraw` reports `derived_limit` without a challenge.
A late slot conflict returns `E_DERIVED_LIMIT`. Choose an action reusing a
verified file or restore the original provider without a new derived file.
Never delete a projection by name.

For a tree originally installed with the matching offline keeper's `--stage`,
run the following on demand after a completed withdrawal or verified automatic
recovery. Use the same roots and locks as staging. No bundle or path is accepted.

```sh
/mnt/trusted/rule-keeper-amd64 --rotate-cut
```

After `CUT_ROTATED` request a fresh `review_withdraw` and confirm the new
challenge. This command never grants an exception or activates a generation.
It verifies the raw installation ticket, the exclusive creation stamp of the
inactive file, both slots, the live and applied generation and the retained
archives. Snapshot metadata stores exact ad ordinals for reconstruction from
the original proof. They convey no authority to restore withdrawn access.
Reconstruction is streamed to digests without writing a third copy.
A journal with suffix `.dropping` supports retrying the same command after
interruption. Resolve any pending transaction first. Missing ownership,
incomplete proof, a selectable rollback reference or a changed file stops
rotation. A reused unmanaged tree cannot acquire ownership by matching bytes.
The keeper is separate from the installed core. This action does not collect
whole directories containing corrections.

For the managed CLI fixtures pass `cut-rotate` or `cut-guards` followed by
the path to the matching keeper binary.
Run the offline CLI fixture with modes `withdrawal`, `withdraw-all`, `withdraw-limit` and `retire`.

### 动态规则与本机纠正

阻止候选只会阻止这次切换。当前配置若仍从 HTTP 缓存加载下载规则，刷新后即使登记版本和配置文件未变，流量与 DNS 的首条也可能改变。总览中的登记索引和更新候选是两份规则推演，不能代替对当前缓存与实际连接的核对。

1. 在「规则更新 → 本机复核」检查候选，展开「规则来源」核对动态来源。对照同一域名在两份索引中的流量、DNS、被遮挡业务和未纠正命中。用本机留存的对应版本和摘要核实实际加载的缓存。
2. 只豁免精确广告时，后面的下载规则仍可能先于业务命中。若任一路未回到预期业务，保留阻断，核对下一条规则。无法证明修正安全时，请准备消除抢占的新候选后重审。不要直接删改缓存或把取消试算当作恢复。
3. 精确下载抢占时，若页面提供「试算单域保留」，可试算保留原归属。后缀抢占按可用的「试算整组调序」核对范围。经本机校验、保存提案、复核批准及确认切换后，核验封存文件和运行配置。下载封存仅覆盖本代受控下载来源，其他动态来源仍需核实。
4. 回退配置不会还原动态缓存。若提示缓存与登记不符，先核对两代所需来源和本机文件，再重新预览。即使自动恢复或回退成功，也须另行核对实际流量和 DNS。

### F03 本机回退分支、预览与重审恢复

`homenet sync --public-plan` 读取一条本机管理员 JSON。以
`{"action":"history"}` 取得 `head`、`history[].generation_id`。
以 `{"action":"preview_history","head":"<读取值>","generation_id":"<历史 ID>","domain":"<可选查询域名>"}`
预览。公共差异 `offset` 和个人差异 `personal_offset` 独立，首屏之后提交同一次预览的
`fingerprint`。切换当前代、更换缓存、改保存稿、改台账均需重新读取。
`comparison` 是两次已登记效果的域名首条和 DNS 对照，`personal` 按业务复核协议分页。
`before/after.inputs_match` 分开核对现场文件，缓存错配时即便历史结果可重放也需要再审。
`record_only` 不能恢复，`needs_review` 需要重新核实，`reviewable` 只表示可进入后续复核。
查询和预览始终 `can_restore=false`，不授权、不切换。仅当 `can_request_restore=true` 且返回
`challenge` 时，允许发起独立的重审恢复。浮动来源须同时符合两个端点的实际缓存，
不回放旧缓存，也不承诺可还原 IP 规则。`unapplied_intent` 表示已保存的修改尚未生效。
请先处理这些修改，恢复不会覆盖它们。`already_restored` 表示当前已是该历史版本的恢复事件。

管理员核对完整差异后，另行提交 `action=restore_history`。使用预览对应的 `head`、
`generation_id`、`fingerprint` 和 `challenge`，确认恢复及重启窗口时分别传入
`confirm=true`、`window_confirmed=true`。下列授权必须逐类明确同意，不适用的省略或传 false。

| 预览要求 | 确认字段 |
|---|---|
| `requires_permission` | `permission` |
| `requires_personal_permission` | `personal_permission` |
| `requires_exception_confirmation` | `exception_permission` |
| `requires_order_confirmation` | `order_permission` |

取消时直接退出，不调用公共草稿的 `cancel`。未通过核对的执行会失败退出。
`E_HISTORY_RECHECK_REQUIRED` 需先处理预览中的差异，`E_CONFLICT` 需重新读取并复核。
执行在锁内复验两端、编译、私有预检并重启，启动失败后必须重审。
成功的 `generation_id` 是新事件，`original_generation_id` 指向本次选择的历史 ID。
`read` 的 `history_attempt` 仅指已发起，核对 `activation`、`active_generation` 与 `applied` 判断登记结果。
确认不会恢复旧授权，也不会消费独立公共申请。个人设置以新修订保存，
回退到前一端点也使用新修订，若后来另存过独立编辑则保留该编辑待复核。

仅保留最近一次明确从受控代手动回退时离开的分支。再次主动回退会替换该条。
待恢复标记持久化后、停服之前保存离开端点。未成功的切换不产生历史分支。
活动、事务回退点、独立分支共用四份、合计 16 MiB 的索引预算及既有规则目录。
历史原始意图按内容去重，私有固定槽只保留配置和引用，密钥只比摘要。
两份 16 KiB 目录交替发布，五个 48 KiB 意图槽包含写入余量，逻辑上限 272 KiB，另须预留临时块。
只读调用不接收路径。旧目录和孤立槽均不能代替台账指向的有效记录。
E_HISTORY_SPACE 表示空间预留不足，E_HISTORY_INCOMPLETE 表示证据不全，E_HISTORY_STORE 表示无法持久化。
若 pending 仍存在，先排除故障再重试原恢复。不可通过手工替换历史槽、清除台账、修改文件权限来认领其他内容。
历史与申请共享的文本投影仅可在撤回后经 keeper 验证可再生再轮换。
`rebuild_required` 表示仅保留原始材料和配方，今后需要重建并重新批准。

手动退回已登记的浮动规则代时，普通 `rollback` 也要在停服前和恢复后核对目标代自己的索引、修正、配置和动态缓存。核对失败时请先检查目标文件，再重试原恢复。运行中途变更导致恢复后无法核实的，保留 `pending`。浮动缓存不随快照还原，封存下载按该代的本地文件和凭据核对。
切换失败后自动恢复旧配置时，若回执为 `runtime=restored_config_only`、`dynamic_rules=unverified`，请另行核对域名的流量和 DNS 归属。即使个人稿未改，`review_saved` 的域名查询未通过输入检查也会报错。

#### 历史恢复中断后的保存保护

`pending` 或 `tx-state.json` 尚未清理时，仍可读取意图、凭据元数据和事务状态。
普通配置保存、凭据增删、批量写入、入口轮换、节点导入及公共提案变更会被拒绝。
当前操作持锁时可能返回 `E_BUSY`，遗留恢复标记返回 `E_RECOVERY_REQUIRED`。
请先排除启动故障并运行原 `rollback` 恢复，勿清除标记。

普通写入先持有 `.cfg.lock`，如已有备份目录再非阻塞获取 `.homenet.lock`，
获取前后均核对事务标记。手动恢复持有事务锁，必要时非阻塞获取配置锁。
自动恢复沿用已持有的锁。发生竞争时释放并重试，不等待对方交锁。

如果历史事件尚未发布，而独立保存稿已占用该修订，只有通过文件、内容及前后修订核对才保留。
回退登记只引用原快照的个人设置，独立稿不随回退生效。请使用 `intent_get` 核对保存稿，
重新执行 `review_saved` 查看待应用内容。已保存的不同设置不会因同号而被覆盖。

### 复核已保存的个人修改

`review_saved` 用当前端的完整受管索引重建两份意图并比较。单次请求内共用一个经过逐页、逐来源校验的有序数据流，边界相同的比较共用后缀分区。两端独立计算首条、来源状态、授权范围和 DNS。切换前重新读取和复核，无跨请求授权缓存。每次翻页仍覆盖完整输入，输出和超时限制不变。

展示中的 `evidence[0]` 对应登记端，`evidence[1]` 对应保存端。两者同一索引时 `pages_read` 表示共同读取的次数，不能相加。`query.before/after` 是实际对照，`uncorrected` 和 `before_reorder` 保留保存端的修正前结果。`configured_paths` 列出涉及的路径，同名目标路径发生变化时 `prior_configured_paths` 单列登记端不同的路径。只有重建得到的端点参与编译校验，展示差异不授予权限。

在一次性断网 Linux 容器中，`python3 -B tests/public_switch_linux.py /tmp/current restore measure large /tmp/previous 20` 交替比较两个已解包程序。可选 `small`（1.2 万条）、`large`（10 万条）和 `edge`（39.8 万条，分散在两个来源）。small 和 edge 另测第 17 条个人差异。测试要求 GNU time。`go test ./internal/compiler -run '^TestPublicSaved' -bench '^BenchmarkPublicSaved$' -benchmem` 可独立比较顺序重放和共享流的分配。仅使用合成输入。

### F05 子组的本机顺序复核

公共更新以已登记生效且可复现的个人意图为基线。另存未应用时先处理保存稿。浏览器未提交编辑不进入公共候选。下面的域名和 ID 仅供临时断网测试，不能上传到公共规则目录。

`__rpcd call network_review` 从标准输入读取下列 JSON。先把 `draft` 换成 `{}` 看未纠正的抢占，再试算以下单项。`owner` 为 `rule:` 加子组稳定 ID，业务归属、目标、DNS、排除和原位置都由本机读取。仅接受指定下载源 `sk_download` 或 `sk_download_extra` 在真实后缀上取代原第 9 层个人子组。不会授权跳过广告、优先保护或改动其他子组。不能证明的跨层排除、仅精确抢占和非下载冲突保持阻断。

```json
{"query":"packages:dl.game.example","draft":{"preserve":{"domain":"dl.game.example","source":"sk_download","owner":"rule:G.download"}}}
```

`comparison.query` 的 `before`、`uncorrected`、`before_reorder` 和 `after` 分别说明原先、原始候选、调序前及最终结果。检查流量和 DNS 两条通道。`comparison.preserve.subgroup` 记录旧位置及绑定，`effective_position` 是投影位置。以下为 `sync --public-plan` 各次独立输入，尖括号字段换成真实回包。每次用最新 `head`，仅在已完成两项独立授权和执行窗口确认时提交。没有初始化或覆盖他人草稿的隐式许可。

```jsonl
{"action":"read"}
{"action":"save","head":"<head>","fingerprint":"<fingerprint>","proposal":{"preserve":{"domain":"dl.game.example","source":"sk_download","owner":"rule:G.download"}}}
{"action":"review","head":"<head>","domain":"dl.game.example"}
{"action":"approve","head":"<head>","confirm":true,"permission":true,"order_permission":true,"challenge":"<challenge>"}
{"action":"activate","head":"<head>","grant_sequence":1,"initialize":false,"confirm":true,"window_confirmed":true}
{"action":"review_saved","head":"<head>","domain":"dl.game.example"}
{"action":"review_withdraw","head":"<head>","remove":{"preserve":{"domain":"dl.game.example","source":"sk_download","owner":"rule:G.download"}},"domain":"dl.game.example"}
```

激活中的 1 代表批准回包的 `grant.sequence`，不能硬编码。`review_saved` 点查已登记端时核对 `scope=registered_intent`。生效位置与业务保存稿分开，示例的 9/20 仍在意图中，有效位置为 6/10。调用 `intent_set` 编辑位置时同时提交 layer、priority，9/25 返回阻断项 `UPSTREAM_TAKEOVER`。可采用 6/10 或另审 6/11。若第 6 层已显式保存并应用，撤回公共调序无法代替个人编辑，会返回 `correction_recheck_required` 和 `personal_order_in_use`。需先单独把个人位置恢复为原值并经复核应用，再重审撤回。未显式固定时，撤回需独立的 `restore_download` 授权，不能用普通回退复活。

复跑用 `python3 -B tests/public_switch_linux.py /tmp/homenet-amd64 subgroup rollback`，末项另选 `renewal`、`withdraw` 或 `personal`。仅在具备本项目合成夹具的隔离 Linux 环境中执行。测试使用实际配置接口、受控文件预检、公开包事务和模拟启动程序，未连接外部服务。

## 管理端后台复核与应用

两种宿主均将 `task_start_public` 和 `public_result` 限定在 admin 写权限组。
只读用户仍只能查询普通任务进度。进程内的 `__rpcd` 用于本地协议测试，
认证和方法授权由宿主执行。`network_review` 保持只读。
本批没有启用新的页面按钮。

先发 `task_start_public`，例如 `{"request":{"action":"read"}}`。
取返回的 `task_id`，用 `task_status` 轮询，终态后由管理员用
`public_result` 传 `{"task_id":"<返回的 ID>"}` 读取 `outcome`。
回执外层 `ok` 表示读取成功，操作本身看 `outcome.ok`、`state` 和 `code`。
一般进度只含任务信息和结果码，不提供申请、日志、许可或具体名称。
出错时不重复提交。断开后先重查原 ID，未拿到 ID 时先查看当前任务和登记状态。

`request` 沿用 `sync --public-plan` 的单个 JSON 对象，编码后最多 8192 字节。
可用 `read`、`preview`、`save`、`review`、`approve`、`review_grant`、`cancel`、
`revoke`、`activate`、`review_saved`、`apply_saved`、`review_withdraw`、`withdraw`、
`history`、`preview_history`、`restore_history`。`resume_http` 仅限本机命令。
`preview` 必须传最新 `head` 与 `proposal`，可传 `domain`、`offset` 和 `fingerprint`。
它只试算公共纠正，不保存。任何动作都不接受个人意图正文、任意路径、URL 或命令。

`read` 中 `activation` 与 `active_generation` 描述登记端，`baseline` 为 `registered`
才有受控登记依据，`uncontrolled` 为未核实的普通来源，`unknown` 表示证据不足。
`recovery_required` 要求先处理未完成事务。`saved_differs` 缺失不能当作已同步。
`active_recipe` 保存原作用，`effective_position` 表示登记端实际位置。
历史对照分别查看 `before` 和 `after`。登记不能证明内核当前仍健康。

个人编辑先由 `intent_set` 保存，再用 `review_saved` 复核，按返回要求逐项确认后发
`apply_saved`。新旧授权、维护窗口、头标识及页指纹仍逐项检查。
不使用普通 `task_start_apply` 替代。公共更新、历史恢复和实际撤回沿用上文各自的授权流程。
审批、保存、实际应用分别判断，取消和撤销未用批准都不代表切换生效代。

后台复用单任务槽，忙碌直接拒绝。输入用匿名管道传递。任务期限 300 秒，
取消后保留最多 90 秒收尾。中断或恢复未确认时先查 pending 和登记，禁止自动重放。
详情限 48 KiB（含换行），存放于临时私有目录，完成后 10 分钟内可重复读取。
下一任务接管后淘汰，过期后请求拒绝并尝试清理，不设常驻清理任务。
`E_RECEIPT_UNAVAILABLE` 仅表示详情不可用。即使记录为成功或已恢复也应重新查登记，
不能发起自动重试。遗失审批详情需重新复核。
