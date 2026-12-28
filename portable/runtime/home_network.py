"""Local Linux IPv4 choices for Game Harbor. No packets are sent.

Only the private launcher config should retain 'interface' (some names contain
a hardware address). The id detects configuration changes. Different LANs
can reuse the same IP and gateway, so users must still decide which to trust.
"""

import hashlib
import ipaddress
import json
from pathlib import Path
import re
import subprocess


_PRIVATE = tuple(ipaddress.IPv4Network(cidr) for cidr in (
    "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"
))
# Conventional kernel names and predictable Ethernet / Wi-Fi names.
_NIC = re.compile(
    r"(?:eth[0-9]+|wlan[0-9]+|(?:en|wl)(?:x[0-9a-f]{12}|"
    r"(?:(?:P[0-9]+)?p[0-9]+s|o|s)[0-9]+(?:[a-z]+[0-9]+)*))"
)


def _ip(*args):
    for path in ("/usr/bin/ip", "/usr/sbin/ip", "/sbin/ip"):
        try:
            result = subprocess.run(
                [path, "-j", "-4", *args], check=True, timeout=3,
                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL, env={"LC_ALL": "C"},
            )
        except FileNotFoundError:
            continue
        rows = json.loads(result.stdout)
        if not isinstance(rows, list) or any(not isinstance(r, dict) for r in rows):
            raise ValueError("Invalid network data")
        return rows
    raise FileNotFoundError("ip unavailable")


def _physical(name):
    # Also reject software devices renamed to look like Ethernet.
    # ip -4 can omit link_type. The Linux ARPHRD_ETHER type is 1.
    path = Path("/sys/class/net") / name
    device = path / "device"
    return (device.exists() and (path / "type").read_text().strip() == "1"
            and (device / "subsystem").resolve().name not in {"virtio", "xen", "vmbus"}
            and (device / "driver").resolve().name != "vmxnet3")


def _connected(row):
    name = row.get("ifname")
    flags = row.get("flags")
    return (
        isinstance(name, str) and len(name) <= 15 and _NIC.fullmatch(name)
        and row.get("link_type", "ether") == "ether" and row.get("operstate") == "UP"
        and isinstance(flags, list) and all(isinstance(f, str) for f in flags)
        and {"UP", "LOWER_UP", "BROADCAST"}.issubset(flags)
        and not {"LOOPBACK", "POINTOPOINT", "NO-CARRIER", "DORMANT", "SLAVE"}.intersection(flags)
        and not row.keys() & {"master", "linkinfo", "link_netnsid", "link_index"}
        and _physical(name)
    )


def _ipv4(info):
    prefix = info.get("prefixlen")
    if (info.get("family") != "inet" or not isinstance(info.get("local"), str)
            or type(prefix) is not int or not 0 <= prefix <= 32):
        raise ValueError("Invalid IPv4 address")
    return ipaddress.IPv4Interface((ipaddress.IPv4Address(info["local"]), prefix))


def _usable(address, network):
    return address in network and address not in (network.network_address, network.broadcast_address)


def _choices(rows, routes):
    # Resolve priority across *all* routes. A preferred VPN or an equal-cost
    # tie should not silently recommend a different LAN.
    defaults = {}
    metrics = []
    for route in routes:
        metric = route.get("metric", 0)
        dev = route.get("dev")
        if (route.get("dst") != "default" or type(metric) is not int or metric < 0
                or not isinstance(dev, str) or route.get("type", "unicast") != "unicast"
                or route.get("nexthops")):
            return []
        defaults.setdefault(dev, []).append(route)
        metrics.append(metric)
    best = min(metrics, default=None)
    unique = metrics.count(best) == 1

    # Include software devices in overlap checks, never in the picker.
    networks = []
    candidates = []
    seen = set()
    for row in rows:
        name = row.get("ifname")
        if not isinstance(name, str) or name in seen:
            return []
        seen.add(name)
        infos = row.get("addr_info", [])
        if not isinstance(infos, list) or any(not isinstance(i, dict) for i in infos):
            return []
        ips = [_ipv4(i) for i in infos]
        networks.extend(ip.network for ip in ips)
        if len(ips) != 1 or not _connected(row):
            continue
        info = infos[0]
        if (info.get("scope") != "global" or "peer" in info
                or any(info.get(k) for k in ("tentative", "dadfailed", "deprecated", "secondary"))
                or info.get("valid_life_time") == 0 or info.get("preferred_life_time") == 0):
            continue
        ip = ips[0]
        net = ip.network
        if (net.prefixlen > 30 or not _usable(ip.ip, net)
                or not any(net.subnet_of(block) for block in _PRIVATE)
                or info.get("broadcast", str(net.broadcast_address)) != str(net.broadcast_address)):
            continue
        candidates.append((row["ifname"], ip))

    choices = []
    for name, ip in candidates:
        net = ip.network
        if sum(net.overlaps(other) for other in networks) != 1:
            continue
        paths = defaults.get(name, [])
        if len(paths) > 1:
            continue
        gateway = ""
        recommended = False
        if paths:
            route = paths[0]
            gateway = route.get("gateway")
            if (not isinstance(gateway, str) or not _usable(ipaddress.IPv4Address(gateway), net)
                    or gateway == str(ip.ip) or route.get("flags")
                    or route.get("prefsrc", str(ip.ip)) != str(ip.ip)):
                continue
            recommended = unique and route.get("metric", 0) == best
        key = f"{name}|{ip}|{gateway}".encode("ascii")
        choices.append({
            "id": hashlib.sha256(key).hexdigest(),
            "label": "Wi-Fi" if name.startswith("wl") else "Ethernet",
            "address": str(ip.ip), "subnet": str(net), "interface": name,
            "recommended": recommended,
        })
    return sorted(choices, key=lambda c: (not c["recommended"], c["label"], c["address"]))


def discover():
    """Return private LAN choices, or [] on failure.

    Only the unique lowest-metric default route can be recommended. Other
    connected, unambiguous private LANs remain available for manual selection.
    """
    try:
        return _choices(_ip("addr", "show", "up", "scope", "global"),
                        _ip("route", "show", "default"))
    except (OSError, ValueError, RecursionError, subprocess.SubprocessError):
        return []


def select(network_id: str):
    """Re-check a picker selection, never accepting client-provided addresses."""
    if isinstance(network_id, str) and network_id:
        for choice in discover():
            if choice["id"] == network_id:
                return choice
    raise ValueError("Network unavailable or changed. Choose your home network again.")


def restore(saved: dict):
    """Require reselection after a DHCP address, subnet, NIC or gateway change."""
    if isinstance(saved, dict):
        current = select(saved.get("id"))
        if all(current[key] == saved.get(key) for key in ("interface", "address", "subnet")):
            return current
    raise ValueError("Saved network changed. Choose your home network again.")
