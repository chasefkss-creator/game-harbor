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
import shlex
import shutil
import sys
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


# Firewall changes are deliberately terminal-only. No browser route supplies
# arguments or approval, and no Harbor script ever runs with elevated rights.
_SUDO = ("/usr/bin/sudo", "--")
_FIREWALL = "/usr/bin/firewall-cmd"


def _command(args):
    try:
        zone_query = args[0] == _FIREWALL and args[-1].startswith("--get-zone-of-interface=")
        result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT if zone_query else None,
                                env={"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C"},
                                timeout=90 if args[0] == _SUDO[0] else 5, text=True)
    except subprocess.TimeoutExpired:
        raise ValueError("Firewall command timed out.") from None
    return result.returncode, result.stdout.strip()


def _active_zone(net):
    result = _command((_FIREWALL, "--get-zone-of-interface=" + net["interface"]))
    if result[1] == "no zone" and result[0] in (0, 1, 2):
        return _command((_FIREWALL, "--get-default-zone"))
    return result


def _firewall(net):
    """Inspect only. firewalld can report its active zone without sudo."""
    if Path(_FIREWALL).is_file() and _command((_FIREWALL, "--state")) == (0, "running"):
        code, zone = _active_zone(net)
        if code or not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}", zone):
            raise ValueError("Could not determine the active firewall zone.")
        if zone in ("trusted", "drop", "block"):
            print("This zone has an explicit trust or blocking policy. Review it in your firewall settings.")
            return
        print("firewalld · zone", zone, "· temporary rules expire after four hours.")
        return _FIREWALL, zone
    ufw = shutil.which("ufw", path="/usr/sbin:/usr/bin")
    if not ufw:
        print("No running firewalld or installed UFW found. Check this PC’s firewall settings.")
        return
    status = (*_SUDO, ufw, "status")
    print(shlex.join(status))
    if input("Type check to read UFW status with administrator permission, or Enter to cancel. ").strip() != "check":
        return
    code, report = _command(status)
    if code or report.partition("\n")[0] != "Status: active":
        print("UFW is inactive or unavailable. No rules requested.")
        return
    print("UFW rules stay active until removed. Save the undo commands if you add rules.")
    return ufw, report


def _rule(net, firewall, protocol, port):
    """Return exact add and undo commands. Skip known matches and unresolved checks."""
    tool, state = firewall
    ip, subnet, nic = net["address"], net["subnet"], net["interface"]
    if tool == _FIREWALL:
        base = (tool, "--zone=" + state)
        rich = (f'rule family="ipv4" source address="{subnet}" destination address="{ip}" '
                f'port port="{port}" protocol="{protocol}" accept')
        for query in (f"--query-port={port}/{protocol}", "--query-rich-rule=" + rich):
            code, _ = _command((*base, query))
            if code == 0:
                return
            if code != 1:
                raise ValueError("Could not check the existing rule.")
        return ((*_SUDO, *base, "--add-rich-rule=" + rich, "--timeout=4h"),
                (*_SUDO, *base, "--remove-rich-rule=" + rich))
    for line in state.splitlines():
        # UFW status columns are To, Action, From. Leave matching explicit denials alone too.
        rule = " ".join(line.partition("#")[0].split())
        match = re.fullmatch(r"(.+?) (ALLOW|DENY|REJECT|LIMIT)(?: IN)? (\S+)", rule)
        if match and match[3] in (subnet, "Anywhere"):
            if any(match[1] == f"{dest}{port}/{protocol}{interface}"
                   for dest in ("", ip + " ") for interface in ("", " on " + nic)):
                return
    args = ("allow", "in", "on", nic, "proto", protocol, "from", subnet, "to", ip, "port", str(port))
    return (*_SUDO, tool, *args), (*_SUDO, tool, "delete", *args)


def review_firewall(saved, listeners, stopped):
    """Run only on the desktop launcher's input thread, after typing firewall."""
    if not sys.stdin.isatty() or not sys.stdout.isatty() or stopped.is_set():
        return
    net = restore(saved)
    if ipaddress.IPv4Network(net["subnet"]).prefixlen < 16:
        print("This subnet is very large. Review individual player addresses in your firewall settings.")
        return
    ports = listeners(net["address"])
    print(f"Incoming connections from {net['subnet']} to {net['address']} on {net['interface']}.")
    firewall = _firewall(net)
    if not firewall:
        return
    print("Review only if players cannot connect. Matching rules are skipped. Other policies may still block traffic.")
    for label, protocol, port in ports:
        commands = _rule(net, firewall, protocol, port)
        if not commands:
            continue
        add, undo = commands
        print(f"{label} · {protocol.upper()} {port}\n{shlex.join(add)}")
        answer = input("Type allow to apply this rule, Enter to skip or q to quit. ").strip()
        if answer == "q":
            break
        if answer != "allow":
            continue
        # DHCP, a new game session or a different zone can invalidate a pending approval.
        tool, state = firewall
        if tool == _FIREWALL:
            if _active_zone(net) != (0, state):
                print("Firewall zone changed. Check the current rules again.")
                return
        else:
            code, state = _command((*_SUDO, tool, "status"))
            if code or state.partition("\n")[0] != "Status: active":
                print("UFW is inactive or unavailable. Stopping here.")
                return
        if (_rule(net, (tool, state), protocol, port) != commands or stopped.is_set()
                or restore(saved) != net or (label, protocol, port) not in listeners(net["address"])):
            print("The firewall, network or server changed. Check the current rules again.")
            return
        code, _ = _command(add)
        if code:
            print("Could not apply this rule. Check administrator permission and the firewall settings.")
            return
        print("Firewall accepted the command. To remove this rule later, run", shlex.join(undo))
    print("Review finished. Ask a player on your home network to try connecting again.")


def check_listeners(saved, listeners):
    """Show only the current Harbor endpoints. No probes or privilege changes."""
    net = restore(saved)
    ip = net["address"]
    targets = listeners(ip)
    sockets = {}
    for label, protocol, port in targets:
        if protocol not in sockets:
            try:
                code, rows = _command(("/usr/bin/ss", "-H", "-4", "-ln" + protocol[0]))
            except (OSError, ValueError):
                code, rows = 1, ""
            sockets[protocol] = None if code else {
                fields[3] for row in rows.splitlines() if len(fields := row.split()) >= 5
            }
        bound = sockets[protocol]
        if bound is None:
            status = "Could not read local sockets. Check that ss is installed."
        elif {f"{ip}:{port}", f"0.0.0.0:{port}", f"*:{port}"} & bound:
            status = "Port open locally. Test from a second device."
        elif f"127.0.0.1:{port}" in bound:
            status = "Only a loopback listener was found. Check the server address."
        else:
            status = "No matching IPv4 listener. Wait for startup and check the server log."
        print(f"{label} · {protocol.upper()} {ip}:{port} · {status}")
    if not targets:
        print("Start a game or enable home sharing first.")
    else:
        print("Local ports do not confirm LAN access. If another device times out, check guest Wi-Fi isolation and type firewall to review rules.")
