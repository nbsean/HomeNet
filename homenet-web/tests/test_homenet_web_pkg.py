# SPDX-License-Identifier: GPL-3.0-or-later
"""homenet-web package contract.

Pins the package layout (paths, modes, deps, conffiles, reproducibility), the
Makefile <-> the common staging helper parity, the init-script guarantees (no -a / -X,
no wildcard bind, procd respawn, reload trigger), the ACL split and the UCI /
port rules against contracts/ (the only path read outside the package), the
shipped SPA hygiene
(SPDX, no storage / cookie / eval / external URL / mock transport / banned
wording, contract never compared to 3, size cap) and runs the sh init
harness plus the Node API client and diagnostic tests.
"""

from __future__ import annotations

import io
import json
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

HERE = os.path.dirname(os.path.abspath(__file__))  # homenet-web/tests
PKG = os.path.dirname(HERE)  # the homenet-web package root


def _contracts_dir() -> str:
    """The repository's contracts/ directory: the only path outside the
    package these tests read (found by walking up, no ../ chains)."""
    d = PKG
    while True:
        if os.path.isfile(os.path.join(d, "contracts", "README.md")):
            return os.path.join(d, "contracts")
        up = os.path.dirname(d)
        if up == d:
            raise RuntimeError("contracts/ not found above " + PKG)
        d = up


CONTRACTS = _contracts_dir()
WWW = os.path.join(PKG, "www")
ROOT = os.path.join(PKG, "root")
import sys
sys.path.insert(0, os.path.dirname(PKG))
from packaging.common import files
BUILD = files.__file__
MAKEFILE = os.path.join(PKG, "Makefile")
INIT = os.path.join(ROOT, "etc", "init.d", "homenet-web")
HOTPLUG = os.path.join(ROOT, "etc", "hotplug.d", "iface", "90-homenet-web")
UCI = os.path.join(ROOT, "etc", "config", "homenet_web")
ACL = os.path.join(ROOT, "usr", "share", "rpcd", "acl.d", "homenet-web.json")
TEST_DIR = HERE

SPA_TEXT = ["index.html", "app.css", "app.js", "page-overview.js", "page-routes.js", "page-inbound.js", "page-vps.js", "page-maintenance.js", "api.js", "qr.js", "lang.js", "lang-en.js"]
SPA_FILES = SPA_TEXT + ["static.bin", "asset.txt"]
EXPECTED_PAYLOAD = {
    "etc/config/homenet_web": "0600",
    "etc/init.d/homenet-web": "0755",
    "etc/hotplug.d/iface/90-homenet-web": "0644",
    "usr/share/rpcd/acl.d/homenet-web.json": "0644",
    "usr/share/doc/homenet-web/NOTICE.md": "0644",
    **{"usr/share/homenet/www/" + f: "0644" for f in SPA_FILES},
}
# Source files include comments. test_strip_www.py and the common staging helper
# independently enforce the smaller limit on the stripped payload.
SIZE_TARGET = 400 * 1024
SIZE_CAP = 480 * 1024

REQUIRE_NODE = os.environ.get("REQUIRE_NODE") == "1"
SVG_NS = "http://www.w3.org/2000/svg"

FORBIDDEN = [
    ("localStorage", re.compile(r"localStorage")),
    ("sessionStorage", re.compile(r"sessionStorage")),
    ("indexedDB", re.compile(r"indexedDB", re.I)),
    ("cookie", re.compile(r"cookie", re.I)),
    ("eval", re.compile(r"\beval\s*\(")),
    ("new Function", re.compile(r"\bnew\s+Function\b")),
    ("string timer", re.compile(r"set(?:Timeout|Interval)\s*\(\s*['\"`]")),
    ("console.", re.compile(r"\bconsole\s*\.")),
    ("import()", re.compile(r"\bimport\s*\(")),
    ("external URL", re.compile(r"(?:https?:)?//[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+(?::\d+)?/?")),
    ("mock transport", re.compile(r"createMockTransport|mock=1|hn-mock|__HN_TRANSPORT__", re.I)),
    ("prototype chrome", re.compile(r"proto-bar|pbTheme|pbCaps|pbFault|setFault|setBackend")),
    ("contract compared to 3", re.compile(r"contract(?:_max)?\s*[!=]==?\s*3|3\s*[!=]==?\s*\w*contract")),
    ("banned wording", re.compile("\u673a\u573a|\u8ba2\u9605\u5546|qwrt|wqrt|openclash", re.I)),
]
# The only two allowed occurrences of the frozen intent wire key (api.js).
WIRE_KEY_LINES = (
    "  var SUB_KEY = 'airports'; // intent.json data-layer key (v2.1 schema), never rendered",
    "  var VIA_SUB_KEY = 'airport'; // intent.json data-layer key (v2.1 schema), never rendered",
)
SPDX = "SPDX-License-Identifier: GPL-3.0-or-later"


def _read(path: str) -> str:
    with open(path, "r", encoding="utf-8", newline="") as fh:
        return fh.read()


def _sh() -> str | None:
    for cand in ("sh", "dash", "bash"):
        p = shutil.which(cand)
        if p and os.name != "nt":
            return p
    return None


def _gnu_tar() -> bool:
    tar = shutil.which("tar")
    if not tar:
        return False
    try:
        out = subprocess.run([tar, "--version"], capture_output=True, text=True, timeout=10).stdout
    except (OSError, subprocess.SubprocessError):
        return False
    return "GNU" in out


def _manifest() -> dict[str, tuple[str, str]]:
    out = {}
    for line in files.catalog.spec("homenet-web")["files"]:
        mode, dst, src = line.split()
        out[dst] = mode, src.removeprefix("homenet-web/")
    return out


class TestHomenetWebPackage(unittest.TestCase):
    # ---------------------------------------------------------------- layout
    def test_manifest_matches_expected_payload(self) -> None:
        man = _manifest()
        self.assertEqual({k: v[0] for k, v in man.items()}, EXPECTED_PAYLOAD)
        for dst, (_mode, src) in man.items():
            self.assertTrue(os.path.isfile(os.path.join(PKG, src)), src)

    def test_makefile_contract(self) -> None:
        mk = _read(MAKEFILE)
        self.assertIn("PKG_NAME:=homenet-web", mk)
        self.assertIn("PKG_VERSION:=$(word 1,$(HN_VERSION))", mk)
        self.assertIn("PKG_RELEASE:=$(word 2,$(HN_VERSION))", mk)
        self.assertIn("PKG_LICENSE:=GPL-3.0-or-later", mk)
        self.assertIn("DEPENDS:=+uhttpd +uhttpd-mod-ubus +rpcd +homenet", mk)
        self.assertIn("EXTRA_DEPENDS:=homenet (>= $(HN_CORE_MIN))", mk)
        self.assertIn("PKGARCH:=all", mk)
        self.assertRegex(mk, r"define Package/homenet-web/conffiles\n/etc/config/homenet_web\nendef")
        installed = set(re.findall(r"\$\(INSTALL_(?:BIN|DATA|CONF)\) \S+ \$\(1\)/(\S+)\n", mk))
        self.assertEqual(installed, set(EXPECTED_PAYLOAD), "Makefile install list differs from the common staging helper")
        self.assertIn("$(INSTALL_BIN) ./root/etc/init.d/homenet-web", mk)
        self.assertIn("$(INSTALL_CONF) ./root/etc/config/homenet_web", mk)
        for f in SPA_FILES:  # js / css installed from the stripped PKG_BUILD_DIR copy
            src = "$(PKG_BUILD_DIR)/www/" if f.endswith((".js", ".css")) else "./www/"
            self.assertIn(src + f + " $(1)/usr/share/homenet/www/" + f, mk)

    def test_maintainer_scripts_identical(self) -> None:
        mk = _read(MAKEFILE)
        scripts = files.hooks("homenet-web")
        for name in ("postinst", "prerm"):
            m = re.search(r"define Package/homenet-web/%s\n(.*?)\nendef" % name, mk, re.S)
            self.assertIsNotNone(m)
            self.assertEqual(m.group(1).replace("$$", "$") + "\n", scripts[name].decode())
        self.assertIn(b"/etc/init.d/rpcd reload", scripts["postinst"])

    def test_package_hooks_follow_service_state(self) -> None:
        build = files.hooks("homenet-web")
        for hook, present, failed, expected, code in (
            ("postinst", False, "", "reload enable status start", 0),
            ("postinst", True, "", "reload enable status restart", 0),
            ("prerm", False, "", "status disable", 0),
            ("prerm", True, "", "status stop disable", 0),
            ("postinst", False, "start", "reload enable status start", 7),
            ("postinst", True, "restart", "reload enable status restart", 7),
            ("prerm", True, "stop", "status stop", 7),
        ):
            with self.subTest(hook=hook, present=present, failed=failed):
                body = build[hook].decode()
                # Run the shipped hook with init commands recording actions on stderr.
                body = body.replace("/etc/init.d/homenet-web", "service_cmd").replace("/etc/init.d/rpcd", "service_cmd")
                stub = """service_cmd() {
    echo "$1" >&2
    [ "$1" != "$FAIL_ACTION" ] || return 7
    [ "$1" != status ] || [ "$PRESENT" = 1 ]
}
"""
                result = subprocess.run(["sh", "-c", stub + body],
                                        env=dict(os.environ, IPKG_INSTROOT="", PRESENT=str(int(present)), FAIL_ACTION=failed),
                                        capture_output=True, text=True)
                self.assertEqual(result.stderr.split(), expected.split())
                self.assertEqual(result.returncode, code)

    # ---------------------------------------------------------------- init / hotplug / uci
    def test_init_script_guarantees(self) -> None:
        text = _read(INIT)
        code = "\n".join(l for l in text.splitlines() if not l.lstrip().startswith("#"))
        self.assertTrue(text.startswith("#!/bin/sh /etc/rc.common\n"))
        self.assertIn(SPDX, text)
        self.assertIn("START=99", code)
        self.assertIn("USE_PROCD=1", code)
        self.assertIn("procd_set_param respawn", code)
        self.assertIn('procd_add_reload_trigger "homenet_web"', code)
        self.assertIn("ubus call network.interface.lan status", code)
        self.assertIn("jsonfilter", code)
        self.assertIn("uhttpd -f -h \"$HNW_DOCROOT\" -u /ubus -D -S -R -n 3", code)
        self.assertNotRegex(code, r"(^|\s)-(a|X)(\s|$)")
        self.assertNotIn("0.0.0.0", code)
        self.assertNotIn("[::]", code)
        self.assertNotIn("/etc/config/uhttpd", code)
        self.assertNotRegex(code, r"firewall|iptables|nft\s|fw3|fw4")
        self.assertIn("HNW_DOCROOT=/usr/share/homenet/www", code)
        self.assertIn("HNW_DEFAULT_PORT=8090", code)

    def test_hotplug_and_uci(self) -> None:
        hp = _read(HOTPLUG)
        self.assertIn(SPDX, hp)
        self.assertIn('[ "$ACTION" = "ifup" ] || exit 0', hp)
        self.assertIn('[ "$INTERFACE" = "lan" ] || exit 0', hp)
        self.assertIn("/etc/init.d/homenet-web enabled || exit 0", hp)
        uci = _read(UCI)
        self.assertIn(SPDX, uci)
        self.assertIn("config homenet_web 'main'", uci)
        self.assertIn("option enabled '1'", uci)
        self.assertIn("option port '8090'", uci)

    def test_init_harness(self) -> None:
        sh = _sh()
        if not sh:
            self.skipTest("POSIX sh is not available on this platform")
        proc = subprocess.run([sh, os.path.join(TEST_DIR, "init_test.sh")], capture_output=True, text=True, timeout=120)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertRegex(proc.stdout, r"\n\d+ passed, 0 failed\n")

    # ---------------------------------------------------------------- ACL (contracts/acl-groups.json)
    def test_acl_matches_contract_groups(self) -> None:
        acl = json.loads(_read(ACL))
        spec = json.loads(_read(os.path.join(CONTRACTS, "acl-groups.json")))
        names = spec["packages"]["homenet-web"]["group_names"]
        extras = spec["package_extras"]["homenet-web"]
        self.assertEqual(spec["packages"]["homenet-web"]["acl_file"], "homenet-web/root/usr/share/rpcd/acl.d/homenet-web.json")
        self.assertEqual(set(acl), set(names.values()))
        # Pin the full privilege split independently of both JSON copies.
        expected = {
            "read": "status snapshots task_status intent_get secret_list audit_v4 render_report "
                    "nezha_status web_config adopt_preview sub_status service_rules access_status",
            "diag": "task_start_probe task_start_nezha_pull task_start_data_refresh task_start_sub_update",
            "admin": "task_start_sync task_start_apply task_start_public public_result task_start_rollback "
                     "intent_set secret_set secret_batch secret_delete inbound_rotate inbound_export "
                     "inbound_network access_manage network_review dns_reconnect media_unpin nezha_import "
                     "task_start_acme_renew web_config_set task_start_adopt task_start_adopt_restore "
                     "task_start_vps_discover task_start_vps_nodes",
        }
        self.assertEqual(spec["object"], "homenet")
        self.assertEqual(set(names), set(expected))
        self.assertEqual(set(spec["groups"]), set(expected))
        for group, rule in spec["groups"].items():
            self.assertEqual(names[group], "homenet-web" + ("" if group == "read" else "-" + group))
            self.assertEqual(rule["acl_mode"], "read" if group == "read" else "write")
            self.assertCountEqual(rule["methods"], expected[group].split(), group)
            entry = acl[names[group]]
            mode = rule["acl_mode"]
            self.assertEqual(set(entry), {"description", mode}, group)
            self.assertEqual(entry[mode]["ubus"][spec["object"]], rule["methods"], group)
            want_ubus = {spec["object"]} | set(extras.get(group, {}).get("ubus", {}))
            self.assertEqual(set(entry[mode]["ubus"]), want_ubus, group)
            for obj, methods in extras.get(group, {}).get("ubus", {}).items():
                self.assertEqual(entry[mode]["ubus"][obj], methods, f"{group}.{obj}")
            self.assertEqual(set(entry[mode]) - {"ubus"}, set(extras.get(group, {})) - {"ubus"}, group)
        self.assertEqual(acl["homenet-web"]["read"]["ubus"]["session"], ["access", "destroy"])
        methods = [m for rule in spec["groups"].values() for m in rule["methods"]]
        self.assertNotIn("access_grant", methods)
        self.assertIn("access_status", spec["groups"]["read"]["methods"])
        self.assertIn("access_manage", spec["groups"]["admin"]["methods"])
        self.assertEqual(len(methods), 40)
        self.assertEqual(len(set(methods)), len(methods))
        for method in ("task_start_public", "public_result", "access_manage"):
            owners = [name for name, rule in spec["groups"].items() if method in rule["methods"]]
            self.assertEqual(owners, ["admin"], method)

    # ---------------------------------------------------------------- UCI / init vs contracts/uci-homenet_web.json
    def test_uci_and_init_match_config_contract(self) -> None:
        cfg = json.loads(_read(os.path.join(CONTRACTS, "uci-homenet_web.json")))["homenet_web"]["main"]
        port, enabled = cfg["port"], cfg["enabled"]
        uci = _read(UCI)
        self.assertIn("config %s 'main'" % cfg["section_type"], uci)
        self.assertIn("option port '%d'" % port["default"], uci)
        self.assertIn("option enabled '%d'" % enabled["default"], uci)
        reserved = "/".join(str(p) for p in port["reserved"])
        self.assertIn("%d-%d, never %s" % (port["min"], port["max"], reserved), uci)
        code = "\n".join(l for l in _read(INIT).splitlines() if not l.lstrip().startswith("#"))
        self.assertIn("HNW_DEFAULT_PORT=%d" % port["default"], code)
        self.assertIn("\t\t%s) echo" % "|".join(str(p) for p in port["reserved"]), code)
        self.assertIn('[ "$_p" -lt %d ] || [ "$_p" -gt %d ]' % (port["min"], port["max"]), code)
        self.assertIn("_enabled=$(hnw_uci enabled %d)" % enabled["default"], code)
        # the harness exercises exactly the contract's reserved and boundary ports
        harness = _read(os.path.join(TEST_DIR, "init_test.sh"))
        self.assertIn("for p in %s; do" % " ".join(str(p) for p in port["reserved"]), harness)
        self.assertIn("for p in %d %d " % (port["min"] - 1, port["max"] + 1), harness)

    def test_contract_node_suite(self) -> None:
        node = os.environ.get("HOMENET_NODE") or shutil.which("node")
        if not node:
            if REQUIRE_NODE:
                self.fail("REQUIRE_NODE=1 but no node binary was found")
            self.skipTest("node is not installed")
        proc = subprocess.run([node, "--test", os.path.join(TEST_DIR, "contracts.test.js")], capture_output=True, text=True, timeout=180)
        self.assertEqual(proc.returncode, 0, proc.stdout[-3000:] + proc.stderr[-2000:])
    # ---------------------------------------------------------------- SPA hygiene
    def _spa(self) -> dict[str, str]:
        return {f: _read(os.path.join(WWW, f)) for f in SPA_TEXT}

    def test_spa_tree_is_exactly_the_shipped_files(self) -> None:
        self.assertEqual(sorted(os.listdir(WWW)), sorted(SPA_FILES))

    def test_spa_spdx_utf8_lf(self) -> None:
        for name in SPA_TEXT:
            with open(os.path.join(WWW, name), "rb") as payload:
                raw = payload.read()
            self.assertFalse(raw.startswith(b"\xef\xbb\xbf"), name)
            self.assertNotIn(b"\r", raw, name)
            self.assertIn(SPDX.encode(), raw[:200], name)
        for path in (INIT, HOTPLUG, UCI, BUILD, MAKEFILE, os.path.join(TEST_DIR, "init_test.sh")):
            self.assertIn(SPDX, _read(path)[:400], path)

    def test_binary_data_and_loader_scope(self) -> None:
        # The loader is now all code. The original CSS and JSON are checked
        # below, and lang.test.js compares decoded assets to those sources.
        self.assertGreater(os.path.getsize(os.path.join(WWW, "static.bin")), 0)
        self.assertIn("static.bin", _read(os.path.join(WWW, "lang-en.js")))
        notice = _read(os.path.join(PKG, "assets", "NOTICE.md"))
        for name in ("CC0-1.0", "MIT License", "tiny-inflate"):
            self.assertIn(name, notice)
        self.assertRegex('decode("qwrT", size)', dict(FORBIDDEN)["banned wording"])

    def test_spa_forbidden_constructs(self) -> None:
        sources = self._spa()
        fragments = json.loads(_read(os.path.join(PKG, "assets", "markup.json")))
        for key, parts in fragments.items():
            sources["markup:" + key] = "\n".join(parts)
        for filename in ("services.json", "brands.json", "en.json", "messages.json",
                         "app.css", "business-review.css", "business-editor.css", "business-page.css"):
            sources["source:" + filename] = _read(os.path.join(PKG, "assets", filename))
        for name, text in sources.items():
            clean = text.replace(SVG_NS, "")
            # ".console .child" in source CSS is a descendant selector.
            # No exemption for executable code or the shipped JS loader.
            if name.startswith("source:") and name.endswith(".css"):
                clean = re.sub(r"\.console(?=\s+\.)", ".root", clean)
            for line in WIRE_KEY_LINES:
                clean = clean.replace(line, "")
            for label, rx in FORBIDDEN:
                self.assertIsNone(rx.search(clean), f"{name}: {label}: {rx.search(clean)}")
            self.assertNotRegex(clean, re.compile(r"airport", re.I), name)

    def test_wire_key_exemption_is_closed(self) -> None:
        api = _read(os.path.join(WWW, "api.js"))
        for line in WIRE_KEY_LINES:
            self.assertEqual(api.split("\n").count(line), 1, line)

    def test_guard_catches_known_bad_snippets(self) -> None:
        rules = dict(FORBIDDEN)
        bad = {
            "localStorage": "localStorage.setItem('x', 1)", "cookie": "document.cookie = 'a'",
            "eval": "eval('1')", "external URL": "fetch('https://cdn.example.net/x.js')",
            "mock transport": "Api.createMockTransport()", "contract compared to 3": "if (st.contract === 3)",
            "banned wording": "\u673a\u573a",
        }
        for label, snippet in bad.items():
            self.assertIsNotNone(rules[label].search(snippet), label)

    def test_spa_gating_and_copy(self) -> None:
        # the console is app.js plus the page-*.js files; the checks cover all of them
        app = "\n".join(_read(os.path.join(WWW, f)) for f in SPA_FILES if f.endswith(".js") and f not in ("api.js", "qr.js", "lang.js", "lang-en.js"))
        source = _read(os.path.join(PKG, "assets", "app.js"))
        self.assertIn("S.status.contract >= 4", source)
        self.assertRegex(app, r"\.status\.contract\s*>=\s*4\b")  # also check the shipped build
        # Check only literals actually referenced by each shipped bundle.
        # lang.test.js verifies the decoded fragment lists byte for byte.
        fragments = json.loads(_read(os.path.join(PKG, "assets", "markup.json")))
        labels = []
        for name in SPA_FILES:
            if name not in ("app.js","api.js") and not name.startswith("page-"):
                continue
            code = _read(os.path.join(WWW, name))
            key = re.search(r'HomeNetFragments\["([a-f0-9]+)"\]', code)
            self.assertIsNotNone(key, name)
            # The generated IIFE destructures its own content-addressed list.
            params = re.search(r"function\(\[([^\]]*)\]\)", code)
            self.assertIsNotNone(params, name)
            ids = [value.strip() for value in params[1].split(",")]
            count = re.search(r'HomeNetFragments\["[a-f0-9]+"\],(\d+)\)', code)
            self.assertIsNotNone(count, name)
            singles = int(count[1])
            self.assertEqual(len(ids) - 1 + singles, len(fragments[key[1]]), name)
            alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ$_"
            aliases = {(alphabet[i // 54 - 1] if i >= 54 else "") + alphabet[i % 54] for i in range(singles)}
            referenced = re.findall(r'(?<![\w$])' + re.escape(ids[0]) + r'\.([a-zA-Z_$]+)', code[params.end():])
            self.assertFalse(aliases - set(referenced), name)
            self.assertEqual(len(set(ids)), len(ids), name)
            used = set(re.findall(r"[A-Za-z_$][A-Za-z0-9_$]*", code[params.end():]))
            self.assertFalse(set(ids) - used, name)
            labels.extend(fragments[key[1]])
        app += "\n" + "\n".join(labels)
        self.assertIn("探测间隔下限 600 秒", app)
        self.assertIn("延迟相差不到 100 毫秒时优先保留当前线路", app)
        for s in ("延迟加载", "5 秒超时", "常规组失败 5 次触发检查", "错峰探测"):
            self.assertIn(s, app)
        for gone in ("超时 8 s", "失败 3 次", "TCP 并发"):
            self.assertNotIn(gone, app)
        self.assertIn("技术详情", app)
        self.assertNotRegex(app, r"'contract ' \+")
        messages = json.loads(_read(os.path.join(PKG, "assets", "messages.json")))
        self.assertIn("window.HomeNetMessages.REASON_ZH", app)
        self.assertEqual(messages["REASON_ZH"]["action_busy"], "该服务器有其他操作正在进行，请稍后再试")
        self.assertIn('id="inpUser" value="root"', app)
        self.assertIsNone(re.search(r"(?:S\.status|\bst|\bstatus\(\))\.acme\b|[\x27\"]acme_status", app), "status.acme must not be read")
        css = _read(os.path.join(PKG, "assets", "app.css"))
        self.assertNotRegex(css, r"\.btn\s*\+\s*\.btn")
        self.assertRegex(css, r"\.btn-row, \.modal-foot, \.item-actions, \.dirty-actions, \.task-actions\s*\{[^}]*gap:\s*8px")

    def test_spa_size(self) -> None:
        total = sum(os.path.getsize(os.path.join(WWW, f)) for f in SPA_FILES)
        self.assertGreater(total, 0)
        self.assertLessEqual(total, SIZE_CAP)
        if total > SIZE_TARGET:
            print(f"::warning::Generated www/ is {total} B (target {SIZE_TARGET})")

    def test_spa_size_boundaries(self) -> None:
        # Exercise the standalone generated-tree gate even above the advisory target.
        for size in (0, SIZE_CAP, SIZE_CAP + 1):
            sizes = [size] + [0] * (len(SPA_FILES) - 1)
            with self.subTest(size=size), patch("os.path.getsize", side_effect=sizes), patch("builtins.print") as log:
                if size == SIZE_CAP:
                    self.test_spa_size()
                    log.assert_called_once()
                else:
                    with self.assertRaises(AssertionError):
                        self.test_spa_size()

    # ---------------------------------------------------------------- node unit test
    def test_api_client_unit(self) -> None:
        node = os.environ.get("HOMENET_NODE") or shutil.which("node")
        if not node:
            if REQUIRE_NODE:
                self.fail("REQUIRE_NODE=1 but no node binary was found")
            self.skipTest("node is not installed")
        suites = ["adopt-rebuild.test.js", "api.test.js", "recovery.test.js", "resume-restore.test.js", "lang.test.js"]
        proc = subprocess.run([node, "--test", *(os.path.join(TEST_DIR, f) for f in suites)],
                              capture_output=True, text=True, encoding="utf-8", timeout=120)
        self.assertEqual(proc.returncode, 0, proc.stdout[-3000:] + proc.stderr[-2000:])

if __name__ == "__main__":
    unittest.main()
