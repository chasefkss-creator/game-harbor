"""Synthetic Linux network fixtures only. No commands or sysfs access."""

import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import Mock, patch

import home_network as lan


def nic(name="enp3s0", address="192.168.10.23", prefix=24, **attrs):
    row = {
        "ifname": name, "flags": ["UP", "BROADCAST", "MULTICAST", "LOWER_UP"],
        "operstate": "UP", "link_type": "ether", "address": "00:11:22:33:44:55",
        "addr_info": [{"family": "inet", "scope": "global", "local": address,
                       "prefixlen": prefix, "dynamic": True}],
    }
    row.update(attrs)
    return row


def route(name="enp3s0", gateway="192.168.10.1", metric=100):
    return {"dst": "default", "gateway": gateway, "dev": name, "metric": metric, "flags": []}


class SysfsTests(unittest.TestCase):
    @patch.object(Path, "exists", return_value=True)
    @patch.object(Path, "read_text", return_value="1\n")
    @patch.object(Path, "resolve")
    def test_backing_device(self, resolve, read_text, exists):
        resolve.side_effect = [Path("/bus/pci"), Path("/drivers/igc"), Path("/bus/virtio")]
        self.assertTrue(lan._physical("enp3s0"))
        self.assertFalse(lan._physical("enp3s0"))
        read_text.return_value = "772\n"
        self.assertFalse(lan._physical("enp3s0"))
        read_text.return_value = "1\n"
        exists.return_value = False
        self.assertFalse(lan._physical("enp3s0"))


class NetworkTests(unittest.TestCase):
    def setUp(self):
        self.rows = [nic()]
        self.routes = [route()]

        def fake_run(argv, **kwargs):
            data = self.rows if argv[3] == "addr" else self.routes
            return Mock(stdout=json.dumps(data).encode())

        commands = patch.object(subprocess, "run", side_effect=fake_run)
        self.run_ip = commands.start()
        self.addCleanup(commands.stop)
        physical = patch.object(lan, "_physical", return_value=True)
        self.physical = physical.start()
        self.addCleanup(physical.stop)

    def test_commands_and_result(self):
        del self.rows[0]["link_type"]  # -4 may suppress link details
        choice, = lan.discover()
        self.assertEqual(set(choice), {"id", "interface", "label", "address", "subnet", "recommended"})
        self.assertEqual(choice["interface"], "enp3s0")
        self.assertEqual(choice["address"], "192.168.10.23")
        self.assertEqual(choice["subnet"], "192.168.10.0/24")
        self.assertEqual(choice["label"], "Ethernet")
        self.assertIs(choice["recommended"], True)
        self.assertNotIn(self.rows[0]["address"], str(choice))
        self.assertEqual([call.args[0] for call in self.run_ip.call_args_list], [
            ["/usr/bin/ip", "-j", "-4", "addr", "show", "up", "scope", "global"],
            ["/usr/bin/ip", "-j", "-4", "route", "show", "default"],
        ])
        for call in self.run_ip.call_args_list:
            self.assertTrue(0 < call.kwargs["timeout"] <= 5)
            self.assertFalse(call.kwargs.get("shell"))
            self.assertTrue(call.kwargs["check"])
        self.assertEqual(lan.select(choice["id"]), choice)

    def test_multiple_interfaces(self):
        self.rows.append(nic("wlp0s20f3", "10.20.0.40"))
        self.routes.append(route("wlp0s20f3", "10.20.0.1", 5))
        wifi, wired = lan.discover()
        self.assertEqual(wifi["label"], "Wi-Fi")
        self.assertIs(wifi["recommended"], True)
        self.assertIs(wired["recommended"], False)
        self.rows.reverse()
        self.routes.reverse()
        self.assertEqual(lan.discover(), [wifi, wired])
        self.routes[0]["metric"] = 100
        self.assertEqual([c["recommended"] for c in lan.discover()], [False, False])
        self.routes.append(route("tun0", "10.8.0.1", 0))
        self.assertEqual([c["recommended"] for c in lan.discover()], [False, False])
        self.routes.clear()
        self.assertEqual([c["recommended"] for c in lan.discover()], [False, False])

    def test_private_boundaries_and_names(self):
        self.routes = []
        for name, address, prefix in [
            ("eth0", "10.0.0.1", 8), ("ens18", "172.16.0.1", 12),
            ("wlan0", "172.31.255.254", 30), ("eno1", "192.168.1.1", 16),
            ("wlx001122334455", "192.168.1.6", 24), ("enx001122334455", "10.1.0.2", 16),
        ]:
            with self.subTest(name=name):
                self.rows = [nic(name, address, prefix)]
                choice, = lan.discover()
                self.assertEqual(choice["address"], address)
                self.assertNotIn("001122334455", choice["label"] + choice["id"])

    def test_non_private_or_unusable_addresses(self):
        self.routes = []
        for address, prefix in [
            ("192.168.0.1", 15), ("10.1.1.1", 7), ("172.31.0.1", 11),
            ("192.168.1.0", 24), ("192.168.1.255", 24), ("192.168.2.2", 31),
            ("192.168.2.2", 32), ("100.64.0.1", 24), ("169.254.1.1", 16),
            ("127.0.0.1", 8), ("203.0.113.1", 24), ("224.0.0.1", 24),
            ("8.8.8.8", 24), ("172.32.0.1", 24), ("::1", 24), ("10.1.0.1", "24"),
        ]:
            with self.subTest(address=address, prefix=prefix):
                self.rows = [nic("eno1", address, prefix)]
                self.assertEqual(lan.discover(), [])

    def test_non_physical_links(self):
        self.routes = []
        for name in ("lo", "tun0", "tap0", "wg0", "tailscale0", "br0", "virbr0",
                     "docker0", "veth123", "vpn0", "enp1s0.1", "eth0@if5", "../eth0"):
            self.rows = [nic(name)]
            self.assertEqual(lan.discover(), [], name)
        self.physical.assert_not_called()
        self.physical.return_value = False
        self.rows = [nic("eth0")]
        self.assertEqual(lan.discover(), [])

    def test_disconnected_ambiguous_or_invalid(self):
        for attrs in ({"operstate": "DOWN"}, {"flags": ["UP", "BROADCAST"]},
                      {"master": "br0"}, {"linkinfo": {"info_kind": "veth"}},
                      {"link_type": "none"}, {"link_netnsid": 0}):
            self.rows = [nic(**attrs)]
            self.assertEqual(lan.discover(), [], attrs)
        for attrs in ({"scope": "host"}, {"peer": "192.168.10.3"}, {"deprecated": True},
                      {"broadcast": "10.0.0.255"}, {"preferred_life_time": 0}):
            self.rows = [nic()]
            self.rows[0]["addr_info"][0].update(attrs)
            self.assertEqual(lan.discover(), [], attrs)
        self.rows = [nic()]
        self.rows[0]["addr_info"].append(nic(address="10.0.0.2")["addr_info"][0])
        self.assertEqual(lan.discover(), [])
        for other in ("wlan0", "docker0", "enp3s0"):
            self.rows = [nic(), nic(other, "192.168.10.33", 25)]
            self.assertEqual(lan.discover(), [], other)

    def test_invalid_or_ambiguous_routes(self):
        for routes in ([route(), route(gateway="192.168.10.2")], [route(gateway="8.8.8.8")],
                       [route(gateway="192.168.10.23")], [route(metric="5")],
                       [dict(route(), flags=["linkdown"])], [{"dst": "default", "nexthops": []}]):
            self.routes = routes
            self.assertEqual(lan.discover(), [], routes)

    def test_restore_rechecks_guest_or_dhcp_change(self):
        saved, = lan.discover()
        self.assertEqual(lan.restore(saved), saved)
        for rows, routes in [
            ([nic(address="192.168.30.23")], [route(gateway="192.168.30.1")]),
            ([nic(address="192.168.10.24")], [route()]),
            ([nic(prefix=25)], [route()]),
            ([nic("wlan0")], [route("wlan0")]),
            ([nic()], [route(gateway="192.168.10.2")]), ([nic()], []), ([], []),
        ]:
            self.rows, self.routes = rows, routes
            with self.assertRaises(ValueError):
                lan.restore(saved)
            with self.assertRaises(ValueError):
                lan.select(saved["id"])

    def test_forged_or_missing_selection(self):
        saved, = lan.discover()
        for invalid in (None, {}, [], "", "forged", 5, saved["address"]):
            with self.assertRaises(ValueError):
                lan.select(invalid)
            with self.assertRaises(ValueError):
                lan.restore(invalid)
        for key in ("interface", "id", "address", "subnet"):
            with self.assertRaises(ValueError):
                lan.restore({**saved, key: "forged"})

    def test_fail_closed(self):
        for error in (subprocess.TimeoutExpired("ip", 3), FileNotFoundError(),
                      subprocess.CalledProcessError(1, "ip"), PermissionError()):
            self.run_ip.side_effect = error
            self.assertEqual(lan.discover(), [])
        self.run_ip.side_effect = None
        for invalid in (b"oops", b"{}", b"[null]", b'[{"ifname":[]}]', b"\xff"):
            self.run_ip.return_value = Mock(stdout=invalid)
            self.assertEqual(lan.discover(), [])


if __name__ == "__main__":
    unittest.main()
