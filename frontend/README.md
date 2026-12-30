<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
# Offline client build

HomeNet owns `contracts/`, the service snapshot and package assembly. Client
sources contain no Go registry or fallback contract directory. Run the export in
a clean checkout at a reviewed commit containing the compatibility declaration.

```sh
commit=$(git rev-parse HEAD)
pin=$(python3 -B scripts/tools/export-contracts.py --commit "$commit" /tmp/input.zip)
sdk=$(python3 scripts/packages/catalog.py sdk legacy)
git archive "$commit" frontend homenet-web luci-app-homenet tests/js tests/ui \
  tests/test_luci1_views_lua.py tests/test_luci1_controller_lua.py \
  scripts/ci/check-luci-strip.js > /tmp/ui.tar
```

Keep the expected SHA-256 and SDK tuple with the approved build inputs. The
archive contains VERSION, services.json, contracts and a manifest with commit,
compatibility and file hashes. Older exports without a policy remain historical
fixtures. Use `--candidate` instead of `--commit ID` only for a local rehearsal
with current sources. This records a null commit. An archive digest verifies
the pinned input and does not authenticate who chose it.

In a network-disabled Linux environment, provide just the archive, the frontend
tar, the expected values and an npm cache populated for the asset lockfile.
Use Python 3.11+, Node 22, npm, GNU make, awk, a POSIX shell and Lua 5.1.
The isolated CI example is in `.github/workflows/validate-ui.yml`.

```sh
mkdir /ui
tar xf /inputs/ui.tar -C /ui
python3 -B /ui/frontend/build.py --source /ui --output /out \
  --archive /inputs/input.zip --sha256 "$pin" --sdk-version "$sdk"
```

The output must be new. The builder verifies the member list and hashes before
compilation, checks the service snapshot, stages both SDK Makefile recipes
with local install macros, checks both ACLs including package-specific rights,
and runs JS, Web Python and LuCI 1 tests. Official IPK and APK creation stays
in the assembly. Direct SDK builds take the three-word `HN_VERSION` from
`catalog.py sdk legacy` or `modern` and an absolute `HN_GENERATED_ROOT`.
The two IPK wrappers require `HN_IPK_DRIVER` pointing at the assembly driver.

`static.json` enumerates the 19 installed Web files. Only the 14 typed entries
are served. Review paths, modes, MIME types and installed SHA-256 values when
changing any asset. The assembly checks this list against the package spec,
the Go presence check and the Go server. Keep the Go allowlists closed.
Release assembly also checks the generated tree pin in `assets/web.sha256`.

For individual suites set `HN_GENERATED_ROOT=/out`,
`HN_CONTRACTS=/out/inputs/contracts`, `HN_VERSION_FILE=/out/inputs/VERSION`,
`HN_FRONTEND_STATIC=/ui/frontend/static.json` and
`HN_STRIP_CHECKER=/ui/scripts/ci/check-luci-strip.js`. Run Playwright separately
in `homenet-web/tests/ui` and `tests/ui` with their locked dependencies and
Chromium. The second suite requires
`HN_LUCI_RESOURCES=/out/luci-app-homenet/installed/www/luci-static/resources`.
In assembly CI the prepare action sets the equivalent paths. Go server tests
require the absolute generated root. Packaging parity and the one-byte overflow
test live in `tests/test_frontend_boundary.py`.

## Local compatibility rehearsal

Keep N and the previous reviewed combination in separate directories. Use
synthetic accounts on a disposable host. No credentials, request bodies,
browser traces or production configuration belong in test artifacts.

**Route A** requires the IPK backend and its OpenWrt test scripts. Use an
offline OpenWrt x86_64 image with an IPK package manager, uhttpd-mod-ubus,
rpcd and LuCI Bootstrap. Mount current IPKs at `/packages`, the old Web and
LuCI IPKs at `/prev` and `tests/interop` at `/qa`, all read-only. Start with
`--network none -e HN_ISOLATED=1 --entrypoint sh` and `/qa/openwrt.sh`.
Use only a disposable container. The script sets a temporary root password,
creates six local accounts and serves two loopback listeners. In a rootfs
without procd the only simulated system call is `system.board` for Bootstrap.
Wait for `/tmp/ready`. With a Playwright image containing Node and Chromium,
run from the checkout with `$ow` set to the test container name.

```sh
card=$(mktemp -d)
docker exec "$ow" cat /tmp/qa-password | docker run --rm -i \
  --network "container:$ow" -v "$PWD/tests:/qa/tests:ro" \
  -v "$PWD/contracts:/qa/contracts:ro" -v "$card:/card" \
  -e CARD=/card/replies.json "$playwright" node /qa/tests/interop/route-a.cjs
docker cp "$ow:/usr/lib/lua/luci/view/homenet/overview.htm" "$card/overview.htm"
python3 -B tests/interop/luci1.py "$card/overview.htm" "$card/replies.json"
```

The runner checks both sets of three roles against all RPC grants, allowed
and denied calls, expired sessions, standalone login, native LuCI 2 login
and an additional role-scoped frame using a small host shim. LuCI 1 uses
Lua 5.1 with the installed template and projected authorized replies.
Use `docker exec "$ow" sh /qa/restore.sh rollback` to interrupt the Web
installation and reinstall both previous clients, then `upgrade` to restore
the candidate. Repeat the session checks after each step. Remove the
disposable container when finished.

**Route B** uses the actual Linux core and serve executable. Prepare each
reviewed snapshot separately with the following command.

```sh
python3 tests/interop/snapshot.py --label "$label" --core "$core" --serve "$serve" \
  --contracts "$contracts" --services "$services" --www "$www" --output "$snapshot"
```

Record the printed digest for each combination. In a network-disabled
Playwright container, mount the snapshots read-only at `/n` and `/old`, and
supply the runner and `homenet-web/tests/schema-lite.js` at their relative
paths. Run `node tests/interop/route-b.cjs /n "$new_digest" /old "$old_digest"`.
It verifies both locks before running the four combinations on 127.0.0.1
with a fresh random token per server. It also swaps digests and simulates an
unknown active generation for the current client. A successful Route B run
does not exercise role separation. Before a repository split, repeat against
two distinct committed client revisions and retain their verified inputs.
