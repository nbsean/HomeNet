#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""v1.4 S1 P2: repository-level guards around contracts/.

- luci-app-homenet ACL parity: the luci ACL file matches
  contracts/acl-groups.json. homenet-web checks its own ACL in
  homenet-web/tests.
- Shared config contract: the luci launcher (overview.js and the LuCI 1
  overview.htm) uses the default port, range and reserved ports of
  contracts/uci-homenet_web.json. The luci files are only read here.
- No-version-equality guard: shipped JS never compares `contract` or
  `contract_max` with == / === / != / !== against a number, in either
  order. Clients gate on `contract_max >=` and on capabilities.
- One-way dependency guard: the source and tests under homenet-web/ and
  luci-app-homenet/ never reference internal/, cmd/ or the other client
  package. Build entry points may call their registered packaging helpers.
- Every contracts/ file carries SPDX and x-contract-version ==
  contract_max (contractMax in internal/surface/rpcd_contract_gen.go).
"""

from __future__ import annotations

import glob
import json
import os
import re
import sys
import unittest

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, REPO)
from scripts.packages.catalog import BACKENDS, backend

BUILD_TOOLS = {"Makefile": "scripts/packages/catalog.py"}
for name in BACKENDS:
    BUILD_TOOLS[f"build-{backend(name).FORMAT.lower()}.sh"] = f"packaging/{name}/build.sh"
CONTRACTS = os.path.join(REPO, "contracts")
LUCI = os.path.join(REPO, "luci-app-homenet")
WEB = os.path.join(REPO, "homenet-web")
LUCI_ACL = os.path.join(LUCI, "root", "usr", "share", "rpcd", "acl.d", "luci-app-homenet.json")
LUCI_JS = os.path.join(LUCI, "htdocs", "luci-static", "resources", "view", "homenet", "console.js")
LUCI_HTM = os.path.join(LUCI, "root", "usr", "lib", "lua", "luci", "view", "homenet", "overview.htm")
PACKAGES = {"homenet-web": WEB, "luci-app-homenet": LUCI}
SPDX = "SPDX-License-Identifier: GPL-3.0-or-later"


def _read(path: str) -> str:
    with open(path, "r", encoding="utf-8", newline="") as fh:
        return fh.read()


def _contract(name: str) -> dict:
    return json.loads(_read(os.path.join(CONTRACTS, name)))


# ---------------------------------------------------------------- guards (pure functions, self-tested)
VERSION_EQ = [
    re.compile(r"\bcontract(?:_max)?\b['\"]?\]?\s*[!=]==?\s*\d"),
    re.compile(r"\d\s*[!=]==?\s*[\w$.\[\]'\"]*\bcontract(?:_max)?\b"),
]


def version_equality(text: str) -> list[str]:
    return [m.group(0) for rx in VERSION_EQ for m in rx.finditer(text)]


FORBIDDEN_REF = {
    "homenet-web": [re.compile(r"(?<![\w.-])(?:internal|cmd)/[a-z]"), re.compile(r"luci-app-homenet/|luci-static/")],
    "luci-app-homenet": [re.compile(r"(?<![\w.-])(?:internal|cmd)/[a-z]"), re.compile(r"homenet-web/(?:www|root|tests|build-|Makefile)")],
}
# relative parent steps: '../' sequences and '..' path arguments ('..', "..")
UP_LITERAL = re.compile(r"((?:\.\./)+)")
UP_ARGS = re.compile(r"((?:['\"]\.\.['\"]\s*,\s*)+)")


def escapes(pkg_root: str, rel_file: str, text: str) -> list[str]:
    """Relative parent paths in text that resolve outside pkg_root (from the
    file's own directory). Check exact build-helper paths before allowing them."""
    here = os.path.dirname(os.path.join(pkg_root, rel_file))
    out = []
    for rx in (UP_LITERAL, UP_ARGS):
        for m in rx.finditer(text):
            ups = m.group(1).count("..")
            target = os.path.normpath(os.path.join(here, *[".."] * ups))
            if os.path.commonpath([os.path.abspath(target), os.path.abspath(pkg_root)]) == os.path.abspath(pkg_root):
                continue
            tail = text[m.end():m.end() + 40]
            if (rel_file in BUILD_TOOLS and m.group() == "../" and
                    re.match(re.escape(BUILD_TOOLS[rel_file]) + r'(?=\s|")', tail)):
                continue
            if re.match(r"['\"]?\s*,?\s*['\"]?contracts\b", tail) or tail.startswith("contracts/"):
                continue
            out.append(m.group(0))
    return out


def package_files(root: str) -> list[str]:
    """Source and test files of a client package (docs and lockfiles excluded)."""
    out = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in ("node_modules", "test-results")]
        for name in filenames:
            if name.endswith(".md") or name in ("package-lock.json", ".gitattributes"):
                continue
            out.append(os.path.relpath(os.path.join(dirpath, name), root))
    return sorted(out)


class TestContractFiles(unittest.TestCase):
    def test_spdx_and_version(self) -> None:
        go = _read(os.path.join(REPO, "internal", "surface", "rpcd_contract_gen.go"))
        cmax = int(re.search(r"contractMax\s*=\s*(\d+)", go).group(1))
        files = sorted(os.listdir(CONTRACTS))
        self.assertIn("README.md", files)
        for name in files:
            text = _read(os.path.join(CONTRACTS, name))
            self.assertIn(SPDX, text[:300], name)
            self.assertFalse(text.startswith("\ufeff") or "\r" in text, name)
            if name.endswith(".json"):
                self.assertEqual(json.loads(text)["x-contract-version"], cmax, name)


class TestLuciAgainstContract(unittest.TestCase):
    def test_luci_acl_matches_contract_groups(self) -> None:
        acl = json.loads(_read(LUCI_ACL))
        spec = _contract("acl-groups.json")
        names = spec["packages"]["luci-app-homenet"]["group_names"]
        extras = spec["package_extras"]["luci-app-homenet"]
        self.assertEqual(spec["packages"]["luci-app-homenet"]["acl_file"], os.path.relpath(LUCI_ACL, REPO).replace(os.sep, "/"))
        self.assertEqual(set(acl), set(names.values()))
        for group, rule in spec["groups"].items():
            entry = acl[names[group]]
            mode = rule["acl_mode"]
            self.assertEqual(set(entry), {"description", mode}, group)
            self.assertEqual(entry["description"], spec["packages"]["luci-app-homenet"]["descriptions"][group])
            ubus = entry[mode]["ubus"]
            self.assertEqual(ubus[spec["object"]], rule["methods"], group)
            extra = extras.get(group, {})
            self.assertEqual(set(ubus), {spec["object"]} | set(extra.get("ubus", {})), group)
            for obj, methods in extra.get("ubus", {}).items():
                self.assertEqual(ubus[obj], methods, f"{group}.{obj}")
            for key, val in extra.items():
                if key != "ubus":
                    self.assertEqual(entry[mode][key], val, f"{group}.{key}")
            self.assertEqual(set(entry[mode]), {"ubus"} | set(extra), group)

    def test_luci_launcher_matches_config_contract(self) -> None:
        # v1.5.0 PR L: the port rules live in homenet web_config(_set) (Go) and
        # the init script; the LuCI 1 card shows the port only within the range
        # and posts it to web_config_set; the LuCI 2 view has no port at all.
        port = _contract("uci-homenet_web.json")["homenet_web"]["main"]["port"]
        js = _read(LUCI_JS)
        self.assertNotRegex(js, r"\b%d\b" % port["default"])
        htm = _read(LUCI_HTM)
        self.assertIn("web.port >= %d and web.port <= %d" % (port["min"], port["max"]), htm)
        self.assertIn('local port, enabled, running = %d, false, false' % port["default"], htm)
        self.assertIn('min="%d" max="%d"' % (port["min"], port["max"]), htm)
        go = _read(os.path.join(REPO, "internal", "surface", "rpcd_cfg_web.go"))
        self.assertIn("webAlwaysReserved = []int{%s}" % ", ".join(str(p) for p in port["reserved"]), go)
        self.assertIn("port < %d || port > %d" % (port["min"], port["max"]), go)
        self.assertIn("webDefaultPort = %d" % port["default"], go)


class TestNoVersionEquality(unittest.TestCase):
    def _js(self) -> list[str]:
        files = glob.glob(os.path.join(os.environ["HN_GENERATED_ROOT"], "homenet-web", "www", "*.js"))
        files += glob.glob(os.path.join(LUCI, "htdocs", "**", "*.js"), recursive=True)
        self.assertGreaterEqual(len(files), 5)
        return files

    def test_shipped_js_never_compares_contract_for_equality(self) -> None:
        for path in self._js():
            self.assertEqual(version_equality(_read(path)), [], os.path.relpath(path, REPO))

    def test_guard_catches_known_bad_and_allows_gating(self) -> None:
        for bad in ("if (st.contract === 3)", "s.contract == 2", "r.contract_max !== 3", "3 === st.contract",
                    "2 == status.contract", "r['contract'] === 2", "if (x.contract_max==3)"):
            self.assertTrue(version_equality(bad), bad)
        for ok in ("S.status.contract_max >= 3", "typeof st.contract_max === 'number'", "contract: r.contract",
                   "caps.vps_nodes === true", "st.contract == null ? '-' : st.contract"):
            self.assertEqual(version_equality(ok), [], ok)


class TestOneWayDependencies(unittest.TestCase):
    def test_client_packages_reference_only_contracts(self) -> None:
        for pkg, root in PACKAGES.items():
            files = package_files(root)
            self.assertGreater(len(files), 6, pkg)  # v1.5.0 PR L: luci-app-homenet ships 7 source files
            for rel in files:
                try:
                    text = _read(os.path.join(root, rel))
                except UnicodeDecodeError:
                    continue
                for rx in FORBIDDEN_REF[pkg]:
                    m = rx.search(text)
                    self.assertIsNone(m, f"{pkg}/{rel}: {m and m.group(0)}")
                self.assertEqual(escapes(root, rel, text), [], f"{pkg}/{rel}")

    def test_guard_catches_known_bad(self) -> None:
        rel = "tests/x.test.js"
        self.assertTrue(escapes(WEB, rel, "path.join(__dirname, '..', '..', 'luci-app-homenet')"))
        self.assertTrue(escapes(WEB, rel, 'INIT="$here/../../homenet-web/root"'))
        self.assertEqual(escapes(WEB, rel, "path.join(__dirname, '..', 'www')"), [])
        self.assertEqual(escapes(WEB, "tests/ui/stub/s.js", "require(path.join(__dirname, '..', '..', 'paths.js'))"), [])
        self.assertEqual(escapes(WEB, rel, "path.join(__dirname, '..', '..', 'contracts')"), [])
        self.assertIsNotNone(FORBIDDEN_REF["homenet-web"][0].search("see internal/surface/x.go"))
        self.assertIsNotNone(FORBIDDEN_REF["homenet-web"][1].search("luci-app-homenet/root/usr"))
        self.assertIsNotNone(FORBIDDEN_REF["luci-app-homenet"][1].search("homenet-web/www/app.js"))
        self.assertIsNone(FORBIDDEN_REF["luci-app-homenet"][1].search("install homenet-web"))
        for entry, helper in BUILD_TOOLS.items():
            self.assertEqual(escapes(WEB, entry, f'../{helper} "arg"'), [])
            self.assertTrue(escapes(WEB, "other.sh", f'../{helper} "arg"'))
            self.assertTrue(escapes(WEB, entry, f'../{helper}.other'))


# Track E_* and public task literals at their output sites. The same spelling can be legal in
# multiple channels. A new or unrecognised site must pass the outer RPC guard.
CODE_LITERAL = re.compile(r'["`]([A-Z][A-Z0-9_]*)["`]')

# E_TIMEOUT remains a declared RPC failure. Today's deadline producers are
# task/plan results. Neither those nor Route B count as RPC emitters.
RESERVED_RPC = {"E_TIMEOUT"}
PUBLIC_RESULTS = {"PUBLIC_DONE", "PUBLIC_FAILED", "E_RECEIPT_UNAVAILABLE", "E_TIMEOUT", "E_INTERNAL",
                  "E_INVALID_PARAM", "E_RECOVERY_REQUIRED"}
EXPECTED = {
    "task": PUBLIC_RESULTS | {
        "E_STALE", "ACCESS_INSTALLED", "ACCESS_INSTALL_FAILED", "APPLIED_WITH_WARNING",
        "ROLLBACK_WITH_WARNING", "DATA_REFRESH_FAILED", "DATA_REFRESH_OK",
        "PROBE_FAILED", "PROBE_OK", "SUB_UPDATE_FAILED", "SUB_UPDATE_OK",
    },
    "public_status": PUBLIC_RESULTS,
    "task_compare": {"E_TIMEOUT"},
    "plan_compare": {"E_TIMEOUT", "E_ACTIVATION_RESTORED", "E_RECOVERY_REQUIRED"},
    "plan": {"E_BASELINE_REQUIRED", "E_MEMORY", "E_RECOVERY_REQUIRED", "E_TIMEOUT",
             "E_PRECHECK_FAILED", "E_UNVERIFIED_HTTP", "E_ACTIVATION_FAILED",
             "E_ACTIVATION_RESTORED", "E_HISTORY_INCOMPLETE", "E_HISTORY_LIMIT",
             "E_HISTORY_RECHECK_REQUIRED", "E_DERIVED_LIMIT", "E_NO_CHANGES"},
    "storage": {"E_HISTORY_LIMIT", "E_HISTORY_SPACE", "E_HISTORY_STORE", "E_HISTORY_INCOMPLETE",
                "E_BUSY", "E_CONFLICT", "E_PRECHECK_FAILED", "E_INDEX_STORE", "E_INDEX_SPACE",
                "E_INDEX_LIMIT", "E_INDEX_REFERENCES", "E_INDEX_PINNED"},
    "keeper": {"E_INPUT", "E_REFERENCES", "E_CUT_PINNED", "E_CUT_UNOWNED", "E_OWNERSHIP",
               "E_RECOVERY", "E_TREE", "E_ACTION", "E_ROOT", "E_BUSY", "E_MEMORY", "E_CONTENT",
               "E_DERIVED_LIMIT", "E_SPACE", "E_STORE", "E_SCAN", "E_NEED_ROOM",
               "E_PINNED"},
    "cli": {"E_OUTPUT_BUDGET", "E_RECOVERY_REQUIRED", "E_BUSY"},
    "http": {"E_AUTH", "E_INTERNAL", "E_INVALID_PARAM", "E_NOT_FOUND", "E_RATE_LIMIT", "E_UNAVAILABLE"},
}


def channel(path: str, prefix: str) -> str:
    """Recognise only the non-RPC value positions used by the current Go emitters."""
    if path.startswith(("internal/serve/", "cmd/homenet-serve/")):
        return "http"
    if path == "internal/surface/rpcd_task_methods.go" and prefix.startswith("case "):
        return "public_status"
    if re.search(r'(?:\bResultCode(?:, \w+\.Reason)?|"result_code"\]?)\s*[:=]\s*$', prefix):
        return "task"
    if path == "internal/task/run.go" and prefix.endswith(".ResultCode == "):
        return "task_compare"
    if path == "internal/surface/taskrun_public.go":
        if prefix in ('if body["code"] == ', 'case '):
            return "plan_compare"
        if prefix in ("body := cfgErr(", "body = cfgErr("):
            return "plan"
    # Sealed ledger read returns a plan outcome, never an outer RPC envelope.
    if path == "internal/surface/cli_public_ledger.go" and prefix == "return cfgErr(":
        return "plan"
    if path in ("internal/surface/cli_public.go", "internal/surface/cli_public_saved.go",
                "internal/surface/cli_public_history.go"):
        if prefix in ("return cfgErr(", "fail := cfgErr(", "code := ", "code = "):
            return "plan"
    if path in ("internal/txn/public_history.go", "internal/txn/public_proof.go",
                "internal/txn/public_rotate.go") and prefix in ("return ", "return nil, 0, "):
        return "storage"
    if path in ("internal/surface/cli_rule_cut_linux.go", "internal/surface/cli_rule_keeper_linux.go"):
        if prefix in ("return ", 'return "", ', "r.Code = "):
            return "keeper"
    if prefix in ('return emitError("config", ', "return cliIntentError(c, "):
        return "cli"
    # Includes snapshots.go -> callMethod and compiler/report.go -> render_report.
    return "rpc"


def collect_line(found, path: str, line: str) -> None:
    line = line.lstrip()
    if line.startswith("//"):
        return
    for match in CODE_LITERAL.finditer(line):
        name = channel(path, line[:match.start()])
        # Task writers and the read filter also use non-error status codes.
        if name in ("task", "public_status") or re.match(r"(?:E|PUBLIC)_[A-Z0-9]", match[1]):
            found[name].add(match[1])


def code_channels(root: str) -> dict[str, set[str]]:
    found = {name: set() for name in (*EXPECTED, "rpc")}
    for top in ("internal", "cmd"):
        for path in glob.glob(os.path.join(root, top, "**", "*.go"), recursive=True):
            if path.endswith("_test.go"):
                continue
            rel = os.path.relpath(path, root).replace(os.sep, "/")
            with open(path, encoding="utf-8") as f:
                for line in f:
                    collect_line(found, rel, line)
    return found


def schema_error_codes() -> set[str]:
    with open(os.path.join(REPO, "contracts", "error.schema.json"), encoding="utf-8") as f:
        doc = json.load(f)
    return set(doc["$defs"]["code"]["enum"])


class TestErrorCodeEnum(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.codes = code_channels(REPO)

    def check_channels(self, codes, schema):
        self.assertEqual(codes["rpc"] & RESERVED_RPC, set())
        self.assertEqual(codes["rpc"] | RESERVED_RPC, schema)
        for name, expected in EXPECTED.items():
            self.assertEqual(codes[name], expected, name)
        # Consumers cannot keep a deleted producer alive.
        for name in ("task", "plan"):
            self.assertLessEqual(codes[name + "_compare"], codes[name])

    def test_emitted_codes_equal_schema_enum(self) -> None:
        self.check_channels(self.codes, schema_error_codes())
        self.assertIn("E_UNAVAILABLE", self.codes["rpc"])
        self.assertIn("E_TIMEOUT", self.codes["plan"] & self.codes["task"])
        self.assertEqual(len(self.codes["rpc"]), 14)

    def test_guard_catches_planted_code(self) -> None:
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            pkg = os.path.join(tmp, "internal", "x")
            os.makedirs(pkg)
            with open(os.path.join(pkg, "x.go"), "w", encoding="utf-8") as f:
                f.write('package x\nconst a = "E_BUSY"\nconst b = "E_PLANTED_NEW"\n')
            with open(os.path.join(pkg, "x_test.go"), "w", encoding="utf-8") as f:
                f.write('package x\nconst c = "E_TEST_ONLY"\n')
            got = code_channels(tmp)["rpc"]
        self.assertEqual(got, {"E_BUSY", "E_PLANTED_NEW"})
        self.assertIn("E_PLANTED_NEW", got - schema_error_codes())

    def test_wrong_channel_or_missing_producer(self) -> None:
        schema = schema_error_codes()
        for path, line in (
            ("rpcd_task_methods.go", 'return emitBusiness(method, "E_RECEIPT_UNAVAILABLE", msg)'),
            ("taskrun_public.go", 'return emitError(method, "E_ACTIVATION_FAILED", msg)'),
            ("cli_public.go", 'return emitCfg(method, cfgErr("E_MEMORY"))'),
            ("taskrun_public.go", 'result.ResultCode = "E_VALIDATION"'),
            ("taskrun_public.go", 'result.ResultCode = "E_NEW_TASK_2"'),
            ("taskrun_public.go", 'result.ResultCode = "PUBLIC_UNKNOWN"'),
            ("rpcd_task_methods.go", 'out["result_code"] = "E_VALIDATION"'),
            ("rpcd_task_methods.go", 'case "E_UNKNOWN_TASK":'),
            ("rpcd_task_methods.go", 'case "PUBLIC_DONE", "UNFILTERED":'),
            ("taskrun_public.go", 'result.ResultCode = "UNCLASSIFIED"'),
            ("cli_public.go", 'return cfgErr("E_NEW_PLAN")'),
            ("cli_public_ledger.go", 'return cfgErr("E_NEW_PLAN")'),
            ("cli_public_ledger.go", 'return emitCfg(method, cfgErr("E_MEMORY"))'),
            ("cli_rule_keeper_linux.go", 'return "E_NEW_KEEPER"'),
        ):
            with self.subTest(line=line):
                wrong = {name: values.copy() for name, values in self.codes.items()}
                collect_line(wrong, "internal/surface/" + path, line)
                with self.assertRaises(AssertionError):
                    self.check_channels(wrong, schema)
        for name, code in (("rpc", "E_UNAVAILABLE"), ("task", "E_TIMEOUT"), ("plan", "E_MEMORY")):
            with self.subTest(removed=code), self.assertRaises(AssertionError):
                self.check_channels({**self.codes, name: self.codes[name] - {code}}, schema)
        with self.assertRaises(AssertionError):
            self.check_channels(self.codes, schema - {"E_TIMEOUT"})

    def test_route_b_codes(self) -> None:
        got = self.codes["http"]
        self.assertIn("E_AUTH", got)
        self.assertEqual(sorted(got - schema_error_codes() - {"E_AUTH"}), [])

if __name__ == "__main__":
    unittest.main()
