# SPDX-License-Identifier: GPL-3.0-or-later
from __future__ import annotations
CADDY_SHA = {"x86_64": "fcb050ee60dc4711afec6d9f12706da3a391b241b7ca5b6437f4919cc8bda15e", "aarch64": "7066217303dd2b67f940e0ddc658d99fd50fb85048dce0f92b9e9df92f1b713b"}
SB_SHA = {"x86_64": "3e061edbe5b44c1d6fcaa56858ed68bd3dec500151c2d183f7788dbc130b04a5",
          "aarch64": "c7abde4741ec364851f78105efdc369a9abc3f5cd91fb726ee26ae165ae412ef"}
PROBE_SHA = {"x86_64": "7153ba98e0ed1a766401f4ac404d6519cf55487ab59e4103d1a3c92122b0ce9d",
             "aarch64": "98fad8d080474353dcd7665dc9eb36894cc528f354808737dfe0c3c4412b847c"}
SB_PLATFORM = {"x86_64": "38143be951f7da9ae5b456f6b041bae7a7e9631be4ef675255b57e9f14e6825d",
               "aarch64": "57bc69e3f0f308065f3840967548507c9fd32185fd8999b52d2526f433f0825e"}


def engine_of(n):
    return "caddy" if n.get("backend") in ("caddy", "custom") else ENGINE[n["proto"]]


def config_flag(n):
    return "--config" if engine_of(n) == "caddy" else "-c"


def node_version(n):
    if n.get("backend") == "custom":
        return "custom-" + n["sha256"]
    return VERSIONS[engine_of(n)]


def trusted_file(path, private=False):
    try:
        meta = os.lstat(path)
        return (stat.S_ISREG(meta.st_mode) and not meta.st_mode & (0o077 if private else 0o022)
                and (FAKE or meta.st_uid == 0) and os.path.realpath(path) == path)
    except OSError:
        return False


def verify_tool(path, sums):
    if not trusted_file(path) or not os.access(path, os.X_OK):
        die("unsafe verifier or engine")
    digest = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(65536), b""):
            digest.update(block)
    if digest.hexdigest() != sums.get(host_machine()):
        die("verifier or engine digest mismatch")


def artifact_profile(n):
    name = n.get("artifact", "")
    if not NAME.fullmatch(name):
        die("invalid custom profile")
    path = STATE_DIR + "/artifacts/" + name + ".json"
    if not trusted_file(path, True) or os.stat(path).st_size > 4096:
        die("unsafe or missing local artifact profile")
    spec = read_json(path)
    keys = {"path", "sha256"} if is_host(n) else {"image"}
    if (not isinstance(spec, dict) or set(spec) - {"supports_uot"} != keys
            or type(spec.get("supports_uot", False)) is not bool or not all(isinstance(spec[k], str) for k in keys)):
        die("invalid local artifact profile")
    if n["uot_version"] != "off" and not spec.get("supports_uot"):
        die("custom artifact has no UoT capability")
    if is_host(n):
        if (not re.fullmatch(r"/[a-zA-Z0-9_./-]{1,240}", spec["path"]) or os.path.normpath(spec["path"]) != spec["path"]
                or not re.fullmatch("[0-9a-f]{64}", spec["sha256"])):
            die("custom binary needs an absolute path and SHA256")
    elif not re.fullmatch(r"[a-z0-9][a-z0-9.-]*(?::[0-9]{1,5})?(?:/[a-z0-9][a-z0-9._-]*)+@sha256:[a-f0-9]{64}", spec["image"]):
        die("custom image needs an immutable digest")
    if any(k in n and n[k] != spec[k] for k in keys):
        die("custom profile changed; create a new node")
    n.update({k: spec[k] for k in keys})


def check_naive(n):
    if (not host_ok(n.get("sni")) or n["backend"] not in ("sing-box", "caddy", "custom")
            or n["transport"] not in ("https", "quic") or n["uot_version"] not in ("off", "1", "2")):
        die("invalid Naive configuration")
    if (("artifact" in n) != (n["backend"] == "custom")
            or ("site" in n) == (n["backend"] == "sing-box")
            or n.get("site", "static") not in ("static", "local")
            or n["backend"] == "caddy" and n["uot_version"] != "off"):
        die("unsupported Naive backend options")
    if n["backend"] == "sing-box" and n["uot_version"] != "off":
        die("managed sing-box requires UoT off: per-destination UDP ACL is not guaranteed")
    if n.get("site") == "local" and n["port"] == 18080:
        die("site upstream must not point to its own listener")
    if n["backend"] == "custom":
        artifact_profile(n)
    path = TLS_DIR + "/" + n["sni"]
    if not trusted_file(path + ".key", True) or not trusted_file(path + ".crt"):
        die("missing or unsafe managed TLS pair")
    if not FAKE:
        if os.path.lexists(DEPLOY_DIR + "/verify-" + n["sni"]):
            die("finish pending certificate verification before changing Naive")
        cmd = ["openssl", "verify", "-purpose", "sslserver", "-verify_hostname", n["sni"],
               "-untrusted", path + ".crt", path + ".crt"]
        if run(cmd)[0] or "DNS:" not in run(["openssl", "x509", "-in", path + ".crt", "-noout", "-ext", "subjectAltName"])[1]:
            die("invalid certificate chain or name")
        verify_tool(BIN_DIR + "/naive-check", PROBE_SHA)
        if not trusted_file(BIN_DIR + "/mihomo") or not trusted_file(STATE_DIR + "/probe.json", True):
            die("install the local Naive verifier first")


def caddy_path(n, ver):
    dest = host_bin("caddy", ver)
    path = dest if os.path.lexists(dest) else ROOT + n.get("path", "")
    expected = n.get("sha256") or CADDY_SHA.get(host_machine())
    if FAKE and n.get("backend") == "caddy":
        atomic_write(dest, "#!/bin/sh\nexit 0\n", 0o755)
        return dest
    if not trusted_file(path) or not expected or os.stat(path).st_size > 256 << 20:
        die("missing or unsafe Caddy binary")
    check_machine(path, host_machine())
    with open(path, "rb") as f:
        data = f.read()
    if hashlib.sha256(data).hexdigest() != expected:
        die("Caddy binary digest mismatch")
    if path != dest:
        atomic_write(dest, data, 0o755, durable=True)
        sync_dir(os.path.dirname(dest))
    return dest


def caddy_image(n):
    # Import only the checked ELF in an empty filesystem. Retain the immutable
    # image ID; tags are never used for launch or rollback.
    import tempfile, tarfile
    path = caddy_path(n, node_version(n))
    if FAKE:
        return "sha256:" + "c" * 64
    with tempfile.TemporaryDirectory(dir=STATE_DIR) as d:
        with tarfile.open(d + "/root.tar", "w") as tar:
            tar.add(path, "caddy", recursive=False)
        rc, image = run(["docker", "import", "-c", 'ENTRYPOINT ["/caddy"]', d + "/root.tar"])
    if rc or not re.fullmatch("sha256:[0-9a-f]{64}", image.strip()):
        die("cannot import verified Caddy")
    return image.strip()


def prepare_naive(n):
    caddy = engine_of(n) == "caddy"
    args = ["validate", "--config"] if caddy else ["check", "-c"]
    if is_host(n):
        ver = n.get("bin_version") or node_version(n)
        exe = caddy_path(n, ver) if caddy else install_bin("sing-box", ver)
        if not caddy and not FAKE and ver == VERSIONS["sing-box"]:
            verify_tool(exe, SB_SHA)
        cmd = [exe]
    else:
        scope = tls_scope(n["sni"])
        if not n.get("image"):
            n["image"] = caddy_image(n) if caddy else IMAGES["sing-box"]
        image = n["image"]
        if n["backend"] == "custom":
            if run(["docker", "image", "inspect", "-f", "{{.Id}}", image])[0] and run(["docker", "pull", image])[0]:
                die("local Docker credentials or image unavailable")
        elif not caddy and image == IMAGES["sing-box"]:
            platform = SB_PLATFORM.get(host_machine())
            if not platform:
                die("unsupported Docker architecture")
            image = image.split("@")[0] + "@sha256:" + platform
            n["image"] = image
        cmd = ["docker", "run", "--rm", "--network", "none", "--log-driver", "none", "--read-only",
               "--cap-drop", "ALL", "--user", "0", "-v", node_dir(n) + ":/etc/hn:ro",
               "-v", scope + ":/etc/hn-tls:ro", image]
    if not FAKE and run(cmd + args + [cfg_dir(n) + "/config.json"])[0]:
        die("candidate validation failed")


def verify_naive(n, fatal=True):
    if n["proto"] != "naive":
        return True
    if FAKE:
        failed = os.environ.get("HOMENET_NODES_FAKE_PROBE_FAIL") == n["name"]
    else:
        failed = run([BIN_DIR + "/naive-check"], data=json_text(n), timeout=35)[0]
    if failed and fatal:
        die("Naive content verification failed", 6)
    return not failed
