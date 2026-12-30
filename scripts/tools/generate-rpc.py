#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Generate the rpcd registry, list reply and package ACLs from contracts/."""
from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / "contracts"
MODES = {"read": "read", "diag": "write", "admin": "write"}
PACKAGES = ("luci-app-homenet", "homenet-web")
EXAMPLES = {"string": "string", "int": 0, "bool": True, "array": [], "object": {}}
PROTOCOLS = ("ca_fingerprint_protocols", "vps_protocols")
DISPATCH = {"cfg": ("run", "write"), "task": (), "vps": ("binding",), "direct": ()}
GO = "internal/surface/rpcd_contract_gen.go"
SERVE = "cmd/homenet-serve/acl-groups.json"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def unique(pairs):
    obj = {}
    for key, value in pairs:
        require(key not in obj, f"duplicate JSON key {key}")
        obj[key] = value
    return obj


def load(source, name):
    return json.loads((source / name).read_text(encoding="utf-8"), object_pairs_hook=unique)


def keys(obj, expected, where):
    require(isinstance(obj, dict) and set(obj) == set(expected), f"{where}: expected keys {sorted(expected)}")


def identifier(name):
    require(isinstance(name, str) and re.fullmatch("[a-z][a-z0-9]*(_[a-z0-9]+)*", name)
            and name != "ubus_rpc_session", f"invalid or reserved name {name!r}")


def permissions(acl, methods):
    keys(acl, ("$comment", "x-contract-version", "object", "groups", "packages", "package_extras"), "ACL")
    require(acl["object"] == "homenet", "unexpected ubus object")
    keys(acl["groups"], MODES, "groups")
    keys(acl["packages"], PACKAGES, "packages")
    keys(acl["package_extras"], PACKAGES, "package_extras")
    owners = {}
    for group, mode in MODES.items():
        rule = acl["groups"][group]
        keys(rule, ("acl_mode", "methods"), group)
        require(rule["acl_mode"] == mode and isinstance(rule["methods"], list) and rule["methods"],
                f"{group}: bad mode or empty group")
        for name in rule["methods"]:
            identifier(name)
            require(name not in owners, f"duplicate ACL method {name}")
            require(group != "read" or not name.startswith("task_start_"), f"{name} in read group")
            owners[name] = group
    require(owners.keys() == methods.keys(), f"ACL/RPC mismatch: {sorted(owners.keys() ^ methods.keys())}")
    return owners


def package_acl(acl, package):
    spec = acl["packages"][package]
    keys(spec, ("acl_file", "group_names", "descriptions"), package)
    path = f"{package}/root/usr/share/rpcd/acl.d/{package}.json"
    require(spec["acl_file"] == path, f"{package}: unexpected ACL path")
    keys(spec["group_names"], MODES, "group names")
    keys(spec["descriptions"], MODES, "descriptions")
    extras = acl["package_extras"][package]
    # These are the only additional rights the two launchers may request.
    keys(extras, ("read",), "extras")
    read = extras["read"]
    if package == "luci-app-homenet":
        keys(read, ("uci", "ubus"), package)
        keys(read["ubus"], ("uci", "session"), package)
        require(read["uci"] == ["homenet_web"] and read["ubus"]["uci"] == ["get"], "unsafe UCI grant")
        session = ["access"]
    else:
        keys(read, ("ubus",), package)
        keys(read["ubus"], ("session",), package)
        session = ["access", "destroy"]
    require(read["ubus"]["session"] == session, f"{package}: unsafe session grant")
    out = {}
    for group, mode in MODES.items():
        name = spec["group_names"][group]
        desc = spec["descriptions"][group]
        require(name == package + ("" if group == "read" else "-" + group), f"invalid group {name}")
        require(isinstance(desc, str) and desc.strip(), f"empty description for {name}")
        rights = extras.get(group, {}).copy()
        rights["ubus"] = {**rights.pop("ubus", {}), acl["object"]: acl["groups"][group]["methods"]}
        out[name] = {"description": desc, mode: rights}
    # rpcd treats every top-level key as a grant. No comments or metadata.
    return path, (json.dumps(out, ensure_ascii=False, indent="\t") + "\n").encode()


def params(fields):
    require(isinstance(fields, dict), "expected a parameter object")
    rows = []
    for key, field in fields.items():
        identifier(key)
        keys(field, ("type", "required"), key)
        kind, required = field["type"], field["required"]
        require(kind in EXAMPLES and type(required) is bool, f"{key}: invalid type or required flag")
        rows.append(f'{{"{key}", kind{kind.title()}, {str(required).lower()}}}')
    return "[]paramSpec{" + ", ".join(rows) + "}" if rows else "nil"


def camel(name):
    first, *rest = name.split("_")
    return first + "".join(word.title() for word in rest)


def public_requests(doc):
    keys(doc, ("types", "variants"), "public_request")
    types = doc["types"]
    require(types["action"] == types["head"] == "string", "invalid public action or head")
    actions, used = set(), set()
    tables, cases = [], []
    for rule in doc["variants"]:
        keys(rule, ("actions", "required", "optional"), "public request variant")
        names = rule["actions"]
        require(all(isinstance(v, list) for v in rule.values()) and names, "invalid public actions")
        for op in names:
            identifier(op)
            require(op not in actions, f"duplicate public action {op}")
            actions.add(op)
        fields = {}
        for group in ("required", "optional"):
            for name in rule[group]:
                require(name in types and name not in fields, f"unknown or duplicate public field {name}")
                fields[name] = {"type": types[name], "required": group == "required"}
        require("action" in rule["required"] and "head" in fields, "missing public action or head")
        for op in names:
            require(fields["head"]["required"] == (op not in ("read", "history")),
                    f"{op}: invalid public head requirement")
        used.update(fields)
        table = camel("request_" + names[0]) + "Params"
        tables.append(f"var {table} = {params(fields)}")
        cases.append("\tcase " + ", ".join(map(json.dumps, names)) + ":\n\t\treturn " + table)
    require(used == types.keys(), "unused public request fields")
    return [*tables, "", "func publicRequestParams(action string) []paramSpec {", "\tswitch action {",
            *cases, "\t}", "\treturn nil", "}"]


def registry(methods, owners):
    cfg, tasks, tables, direct, signatures = [], [], [], [], {}
    bindings = set()
    for name, row in methods.items():
        identifier(name)
        dispatch = row["dispatch"]
        require(dispatch in DISPATCH, f"unknown dispatch for {name}")
        require(owners[name] != "diag" or dispatch == "task", f"invalid diagnostic task {name}")
        extra = DISPATCH[dispatch]
        if dispatch == "cfg" and "binding" in row:
            extra += ("binding",)
        keys(row, ("dispatch", "params", *extra), name)
        if "binding" in row:
            binding = row["binding"]
            require(re.fullmatch("[a-z][a-zA-Z0-9]*", binding) and binding not in bindings,
                    f"invalid or duplicate Go binding for {name}")
            bindings.add(binding)
        fields = row["params"]
        spec = params(fields)
        signatures[name] = {k: EXAMPLES[f["type"]] for k, f in fields.items()}
        if dispatch == "cfg":
            run, write = row["run"], row["write"]
            require(re.fullmatch("run[A-Z][A-Za-z0-9]*", run), f"invalid handler {run}")
            require(type(write) is bool and (not write or owners[name] == "admin"), f"unsafe write {name}")
            if "binding" in row:  # shapes reused inside secret_batch
                tables.append(f"var {binding}Params = {spec}")
                spec = binding + "Params"
            cfg.append(f'\t{{name: "{name}", run: {run}, write: {str(write).lower()}, params: {spec}}},')
        elif dispatch == "task":
            require(name.startswith("task_start_") and all(f["type"] == "string" for f in fields.values()),
                    f"{name}: expected a string task")
            action = name.removeprefix("task_start_")
            identifier(action)
            tasks.append(f'\t{{"{name}", "{action}", {spec}}},')
        elif dispatch == "vps":
            require(name.startswith("task_start_") and owners[name] == "admin"
                    and fields.get("deploy_pat") == {"type": "string", "required": True}, f"invalid VPS task {name}")
            tables.extend(["", f'const {binding}Method = "{name}"', "", f"var {binding}Params = {spec}"])
        else:
            # These entry points have custom stdin and recovery rules.
            if name in ("status", "snapshots"):
                require(not fields and owners[name] == "read", f"invalid drain-only RPC {name}")
            else:
                require(name in ("task_status", "task_start_public", "public_result") and len(fields) == 1,
                        f"invalid direct RPC {name}")
                require(owners[name] == ("read" if name == "task_status" else "admin"), f"unsafe ACL for {name}")
                direct.append(f"var {camel(name)}Params = {spec}")
    # Match encoding/json's sorted map keys and compact example values.
    listing = json.dumps(signatures, separators=(",", ":"), sort_keys=True)
    return [f"const rpcdList = `{listing}`", "", *tables, "", *direct, "", "var cfgMethods = [...]cfgMethod{",
            *cfg, "}", "", "var taskStartActions = [...]taskMethod{", *tasks, "}"]


def capabilities(schema):
    # JSON property order is the existing wire order. Never copy the protocol
    # names from vault or nezha into the contract or the binary a second time.
    pieces = [""]
    for name, field in schema["properties"].items():
        identifier(name)
        prefix = "," if pieces[-1] else ""
        pieces[-1] += prefix + json.dumps(name) + ":"
        if name in PROTOCOLS:
            require(name == PROTOCOLS[len(pieces) - 1] and field == {"type": "array", "items": {"type": "string"}},
                    f"invalid protocol array or order: {name}")
            pieces[-1] += '["'
            pieces.append('"]')
        else:
            require(field["type"] == "boolean", f"invalid capability {name}")
            pieces[-1] += "true"
    require(len(pieces) == 3 and set(schema["required"]) <= schema["properties"].keys(), "missing capabilities")
    return [f"const {name} = `{value}`" for name, value in zip(("capsPrefix", "capsMiddle", "capsSuffix"), pieces)]


def generate(source=SOURCE, target="all"):
    acl = load(source, "acl-groups.json")
    doc = load(source, "rpc-methods.json")
    caps = load(source, "capabilities.schema.json")
    status = load(source, "status.schema.json")
    keys(doc, ("$comment", "x-contract-version", "methods", "objects", "public_request"), "RPC contract")
    version = status["properties"]["contract"]["const"]
    maximum = status["properties"]["contract_max"]["const"]
    require(type(version) is int and type(maximum) is int and 0 < version <= maximum, "invalid contract version")
    for document in (acl, doc, caps, status):
        require(type(document["x-contract-version"]) is int and document["x-contract-version"] == maximum,
                "inconsistent x-contract-version")
    methods = doc["methods"]
    owners = permissions(acl, methods)
    outputs = {}
    for package in PACKAGES:
        if target in ("all", package):
            path, data = package_acl(acl, package)
            # Client source paths belong to HomeNet-web. Still validate both grants.
            if target == package:
                outputs[path] = data
    if target in ("all", "serve"):
        outputs[SERVE] = (source / "acl-groups.json").read_bytes()
    if target not in ("core", "all"):
        return outputs
    lines = [
        "// SPDX-License-Identifier: GPL-3.0-or-later", "",
        "// Code generated by scripts/tools/generate-rpc.py. DO NOT EDIT.", "package surface", "",
        f"const contractVersion = {version}", f"const contractMax = {maximum}", "",
        *capabilities(caps), "", *registry(methods, owners), "",
    ]
    for name, fields in doc["objects"].items():
        require(re.fullmatch("[a-z][a-zA-Z0-9]*", name) and fields, f"invalid object {name}")
        lines.append(f"var {name}Params = {params(fields)}")
    lines.extend(["", *public_requests(doc["public_request"]), ""])
    outputs[GO] = "\n".join(lines).encode()
    return outputs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true", help="report all missing or stale outputs")
    mode.add_argument("--write", action="store_true", help="write changed outputs only")
    parser.add_argument("--target", choices=("all", "core", "serve", *PACKAGES), default="all")
    parser.add_argument("--contracts", type=Path, default=SOURCE)
    parser.add_argument("--output-root", type=Path, default=ROOT)
    args = parser.parse_args()
    try:
        outputs = generate(args.contracts, args.target)
    except (ValueError, TypeError, KeyError, AttributeError, OSError) as exc:
        sys.exit(f"Invalid RPC contract: {exc}")
    drift = False
    for name, data in outputs.items():
        path = args.output_root / name
        if path.is_file() and path.read_bytes() == data:
            continue
        if args.write:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            print(f"Updated {name}")
        else:
            drift = True
            print(f"Stale or missing: {name}", file=sys.stderr)
    if drift:
        sys.exit("Run python3 scripts/tools/generate-rpc.py --write")


if __name__ == "__main__":
    main()
