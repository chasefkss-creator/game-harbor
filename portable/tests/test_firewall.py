"""Synthetic host and firewall commands. Never contact a system firewall."""
import threading
import unittest
from unittest.mock import Mock, patch

import home_network as lan
import host

NET = dict(address="192.168.10.23", subnet="192.168.10.0/24", interface="enp3s0", id="test")
PORTS = [("Game Night and guest invitations", "tcp", 8808), ("Valheim", "udp", 2458)]


class Firewall(unittest.TestCase):
    def setUp(self):
        self.command = self.enterContext(patch.object(lan, "_command"))
        self.discover = self.enterContext(patch.object(lan, "discover", return_value=[NET]))
        self.tty = self.enterContext(patch.object(lan.sys.stdin, "isatty", return_value=True))
        self.enterContext(patch.object(lan.sys.stdout, "isatty", return_value=True))
        self.output = self.enterContext(patch("builtins.print"))
        self.answer = self.enterContext(patch("builtins.input"))
        self.firewalld = self.enterContext(patch.object(lan.Path, "is_file", return_value=False))
        self.ufw = self.enterContext(patch.object(lan.shutil, "which", return_value="/usr/sbin/ufw"))
        self.listeners = Mock(return_value=PORTS)

    def review(self, *answers):
        self.answer.side_effect = answers
        lan.review_firewall(NET, self.listeners, threading.Event())

    def test_listener_diagnostics_are_read_only_and_filter_unrelated_sockets(self):
        self.command.side_effect = [
            (0, "LISTEN 0 80 127.0.0.1:8808 0.0.0.0:*\nLISTEN 0 80 0.0.0.0:22 0.0.0.0:*"),
            (0, "UNCONN 0 0 0.0.0.0:2458 0.0.0.0:*")]
        lan.check_listeners(NET, self.listeners)
        output = str(self.output.call_args_list)
        self.assertIn("loopback", output)
        self.assertIn("Port open locally", output)
        self.assertNotIn(":22 ", output)
        self.assertTrue(all(c.args[0][0] == "/usr/bin/ss" for c in self.command.call_args_list))

    def test_only_active_local_ports(self):
        ip = NET["address"]
        app = Mock(home_paused=False, guest_port=8808)
        app.access.lan = f"http://{ip}:8808"
        app.harbor.bind = ip
        app.terraria.rooms.return_value = [dict(Address=f"{ip}:7816"), dict(Address=f"{ip}:22")]
        row = dict(status="running", network="lan", location="local", address=f"{ip}:2458")
        app.valheim.handle.return_value = dict(rooms=[row, row | dict(network="online")])
        zombie = row | dict(game="zomboid", address=f"{ip}:16265")
        app.dedicated.handle.return_value = dict(rooms=[
            zombie, zombie | dict(location="windows"), zombie | dict(status="stopped"),
            zombie | dict(address="192.168.10.1:16261"), zombie | dict(address=f"{ip}:22"),
            row | dict(game="palworld", address=f"{ip}:8211")])
        with patch.object(host, "minecraft_rooms", return_value=[dict(Address=f"{ip}:25578")]):
            found = host.firewall_ports(app, ip)
        self.assertEqual([(proto, port) for _, proto, port in found], [
            ("tcp", 8808), ("tcp", 25578), ("tcp", 7816), ("udp", 2458), ("udp", 2459),
            ("udp", 16265), ("udp", 16266), ("udp", 8211)])
        app.home_paused = True
        with self.assertRaises(ValueError):
            host.firewall_ports(app, ip)

    def test_requires_terminal_and_authorization(self):
        self.tty.return_value = False
        self.review()
        self.answer.assert_not_called()
        self.tty.return_value = True
        self.review("")
        self.command.assert_not_called()
        self.command.return_value = (0, "Status: inactive")
        self.review("check")
        self.command.assert_called_once_with((*lan._SUDO, "/usr/sbin/ufw", "status"))

    def test_ufw_existing_rule_and_exact_approval(self):
        self.command.return_value = (0, "Status: active\n192.168.10.23 8808/tcp on enp3s0   ALLOW   192.168.10.0/24")
        self.review("check", "allow")
        self.assertEqual(self.command.call_count, 3)
        self.assertEqual(self.command.call_args.args[0], (*lan._SUDO, "/usr/sbin/ufw", "allow", "in", "on",
                         "enp3s0", "proto", "udp", "from", NET["subnet"], "to", NET["address"], "port", "2458"))
        self.assertIn("ufw delete allow", str(self.output.call_args_list))

    def test_firewalld_scoped_runtime_rule(self):
        self.firewalld.return_value = True
        def reply(args):
            if args[-1] == "--state":
                return 0, "running"
            if args[-1] == "--get-zone-of-interface=enp3s0":
                return 0, "home"
            if args[-1].startswith("--query-"):
                return 1, "no"
            return 0, "success"
        self.command.side_effect = reply
        self.review("allow", "")
        elevated = [call.args[0] for call in self.command.call_args_list if call.args[0][0] == "/usr/bin/sudo"]
        self.assertEqual(elevated, [(*lan._SUDO, lan._FIREWALL, "--zone=home",
            '--add-rich-rule=rule family="ipv4" source address="192.168.10.0/24" destination address="192.168.10.23" port port="8808" protocol="tcp" accept',
            "--timeout=4h")])
        self.assertIn("--remove-rich-rule", str(self.output.call_args_list))

    def test_default_zone_only_for_unassigned_interface(self):
        self.command.side_effect = [(2, "no zone"), (0, "home"), (2, "not authorized")]
        self.assertEqual(lan._active_zone(NET), (0, "home"))
        self.assertEqual(lan._active_zone(NET), (2, "not authorized"))
        self.assertEqual(self.command.call_count, 3)

    def test_stale_listener_or_network_cancels(self):
        self.command.return_value = (0, "Status: active")
        self.listeners.side_effect = [PORTS, []]
        self.review("check", "allow")
        self.assertTrue(all(call.args[0][-1] == "status" for call in self.command.call_args_list))
        self.discover.return_value = []
        with self.assertRaises(ValueError):
            self.review()
