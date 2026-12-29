# SPDX-License-Identifier: GPL-3.0-or-later
from __future__ import annotations
# The handlers resolve before connecting. Never allow a domain to bypass the
# destination network policy. This policy also applies to authenticated users.
RESERVED = [
    "0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
    "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
    "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
    "::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23",
    "2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
]


def naive_config(n, addr, port, crt, key):
    user = n["creds"]
    quic = n["transport"] == "quic"
    if n["backend"] == "sing-box":
        inbound = dict(type="naive", listen=addr, listen_port=port, network="udp" if quic else "tcp",
                       users=[user], tls=dict(enabled=True, certificate_path=crt, key_path=key))
        # Transport QUIC is independent of the destinations. Reject application
        # UDP before resolving or routing, even if an old candidate sets UoT.
        rules = [{"network": "udp", "action": "reject"}, {"action": "resolve"},
                 {"ip_cidr": RESERVED, "action": "reject"}]
        return {"log": {"disabled": True}, "inbounds": [inbound], "route": {"rules": rules},
                "outbounds": [{"type": "direct"}]}
    # Go unmarshals each auth_credentials element into []byte. The bytes
    # themselves must equal the base64 token from the HTTP auth header.
    token = base64.b64encode((user["username"] + ":" + user["password"]).encode())
    proxy = dict(handler="forward_proxy", auth_credentials=[base64.b64encode(token).decode()],
                 hide_ip=True, hide_via=True, probe_resistance={}, acl=[dict(allow=False, subjects=RESERVED)])
    site = dict(handler="static_response", status_code=200, body="Welcome\n")
    if n.get("site") == "local":
        site = dict(handler="reverse_proxy", upstreams=[dict(dial="127.0.0.1:18080")],
                    headers=dict(request={"delete": ["Proxy-Authorization", "Proxy-Connection", "Authorization"],
                                          "set": {"Host": [n["sni"]]}}))
    routes = [{"match": [{"method": ["CONNECT"]}], "handle": [proxy]},
              {"match": [{"host": [n["sni"]], "method": ["GET", "HEAD"]}], "handle": [site]},
              {"handle": [dict(handler="static_response", status_code=404)]}]
    server = dict(listen=["%s:%d" % (addr, port)], protocols=["h3"] if quic else ["h1", "h2"],
                  automatic_https={"disable": True}, tls_connection_policies=[{"match": {"sni": [n["sni"]]}}],
                  routes=routes)
    return {"admin": {"disabled": True}, "logging": {"logs": {"default": {"writer": {"output": "discard"}}}},
            "apps": {"http": {"servers": {"node": server}},
                     "tls": {"certificates": {"load_files": [{"certificate": crt, "key": key}]}}}}
