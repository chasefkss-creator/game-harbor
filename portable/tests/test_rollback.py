"""Switch between saved Linux versions and remove shortcuts, all in a disposable home."""
import contextlib
import fcntl
import hashlib
from http.client import HTTPConnection
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

PROJECT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(PROJECT))
import install
import home_network

NET = dict(id='a' * 64, interface='enp3s0', address='10.15.2.7',
           subnet='10.15.2.0/24', label='Ethernet', recommended=True)


class Rollback(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.base = self.home / '.local/share/game-harbor'
        self.menu = self.home / 'apps/game.desktop'
        self.enterContext(patch.object(install, 'BASE', self.base))
        self.enterContext(patch.object(install, 'MENU', self.menu))
        self.enterContext(patch.object(home_network, 'discover', return_value=[NET]))
        # Never ask the real desktop about running worlds.
        self.units = self.enterContext(patch.object(install.subprocess, 'run'))
        self.units.return_value.stdout = b''
        install.install('Den', NET['id'])
        self.old = install.config()['release']
        self.relabel(self.old, 'Preview 23')
        install.install('Den', NET['id'])
        self.new = install.config()['release']
        self.world = self.base / 'data/world'
        self.world.parent.mkdir()
        self.world.write_text('safe')

    def relabel(self, release, label):
        """Turn an installed copy into a different, internally consistent version."""
        folder = self.base / release
        (folder / ".setup-checksums").unlink()  # simulate a legacy installation
        page = f'<small>You’re running {label}.</small>'.encode()
        (folder / 'web/host.html').write_bytes(page)
        manifest = json.loads((folder / 'files.json').read_text())
        manifest['web/host.html'] = hashlib.sha256(page).hexdigest()
        (folder / 'files.json').write_text(json.dumps(manifest))

    def snapshot(self):
        return {str(p.relative_to(self.home)): p.read_bytes() for p in self.home.rglob('*')
                if p.is_file() and not p.is_symlink() and p.name != '.lock'}

    def refused(self, message, release=None):
        before = self.snapshot()
        with self.assertRaisesRegex(ValueError, message):
            install.switch_version(release or self.old, True)
        self.assertEqual(self.snapshot(), before)

    def test_switch_back_and_forward_keeps_worlds_and_settings(self):
        before = install.config()
        listing = install.saved_versions()
        self.assertEqual([(v['id'], v['label']) for v in listing['versions']], [(self.old, 'Preview 23')])
        with patch.object(install, 'SOURCE', self.base / self.new):
            result = install.switch_version(self.old, True)
        self.assertEqual(result['version'], 'Preview 23')
        self.assertTrue(result['shortcut'])
        after = install.config()
        self.assertEqual({k: after[k] for k in ('name', 'network', 'format')},
                         {k: before[k] for k in ('name', 'network', 'format')})
        self.assertIn('Preview 23', (self.base / after['release'] / 'web/host.html').read_text())
        self.assertEqual(after['setup'], self.new)
        self.assertEqual(self.world.read_text(), 'safe')
        for release in (self.old, self.new):
            self.assertTrue((self.base / release / 'host.py').is_file())
        # The older copy is active now, so only the newer version is offered.
        self.assertEqual([v['id'] for v in install.saved_versions()['versions']], [self.new])
        install.switch_version(self.new, True)
        self.assertEqual(install.saved_versions()['current'], install.version_label(install.payload()))

    def test_launchers_open_the_chosen_program_and_the_retained_setup(self):
        with patch.object(install, 'SOURCE', self.base / self.new):
            install.switch_version(self.old, True)
        settings = install.config()
        for name, expected in (('Game Harbor', settings['release'] + '/host.py'),
                               ('Game Harbor Setup', self.new + '/install.py')):
            with patch('os.execv') as start, patch.object(sys, 'argv', [name]):
                exec(compile((self.base / name).read_text(), name, 'exec'), {'__file__': str(self.base / name)})
            self.assertEqual(start.call_args.args[1][-1], str(self.base / expected))
        install.install('Den', NET['id'])
        self.assertNotIn('setup', install.config())

    def test_only_checked_files_are_copied(self):
        cache = self.base / self.old / '__pycache__'
        cache.mkdir()
        (cache / 'host.cpython-311.pyc').write_bytes(b'stale')
        (self.base / self.old / 'json.py').write_text('raise SystemExit')
        install.switch_version(self.old, True)
        folder = self.base / install.config()['release']
        self.assertFalse((folder / '__pycache__').exists())
        self.assertFalse((folder / 'json.py').exists())

    def test_incomplete_legacy_manifest_and_damaged_setup(self):
        folder = self.base / self.old
        manifest = json.loads((folder / 'files.json').read_text())
        del manifest['app.py']
        (folder / 'files.json').write_text(json.dumps(manifest))
        self.refused('did not switch')
        (self.base / self.new / 'install.py').write_bytes(b'')
        self.assertIsNone(install.setup_release(install.config()))
        self.assertEqual(install.saved_versions()['versions'], [])

    def test_old_rotation_cannot_discard_extra_backups(self):
        folder = self.base / self.old
        legacy = b'keep = 6'
        (folder / 'dedicated.py').write_bytes(legacy)
        manifest = json.loads((folder / 'files.json').read_text())
        manifest['dedicated.py'] = hashlib.sha256(legacy).hexdigest()
        (folder / 'files.json').write_text(json.dumps(manifest))
        for game in ('palworld', 'zomboid'):
            room = self.base / 'data' / 'harbor' / 'dedicated' / game / 'rooms' / 'one'
            backups = room / 'backups'
            backups.mkdir(parents=True)
            for n in range(12):
                (backups / str(n)).mkdir()
            for value in ('12', '24', 'bad'):
                (room / 'retention.json').write_text(value)
                self.refused('could delete older')
            self.assertEqual(len(list(backups.iterdir())), 12)
            (room / 'retention.json').write_text('6')
        self.assertTrue(install.switch_version(self.old, True)['switched'])

    def test_changed_saved_setup_resources(self):
        (self.base / self.new / 'setup.html').write_text('changed')
        with self.assertRaises(ValueError):
            install.saved_version(self.new)

    def test_changed_missing_or_linked_versions_are_refused(self):
        target = self.base / self.old / 'host.py'
        original = target.read_bytes()
        target.write_bytes(original + b'\n')
        self.refused('did not switch')
        self.assertEqual(install.saved_versions()['damaged'], 1)
        target.unlink()
        self.refused('did not switch')
        outside = self.home / 'outside.py'
        outside.write_bytes(original)
        target.symlink_to(outside)
        self.refused('did not switch')
        target.unlink()
        target.write_bytes(original)
        web = self.base / self.old / 'web'
        web.rename(self.home / 'web')
        web.symlink_to(self.home / 'web')
        self.refused('did not switch')
        linked = 'c' * 24
        (self.base / linked).symlink_to(self.base / self.new)
        for ident in (linked, '../' + self.old, 'd' * 24):
            self.refused('did not switch', ident)
        self.assertEqual(install.saved_versions()['versions'], [])

    def test_open_dashboard_running_world_or_unknown_state_blocks_changes(self):
        with (self.base / '.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            self.refused('Close Game Harbor')
            with self.assertRaisesRegex(ValueError, 'Close Game Harbor'):
                install.remove_shortcuts(True)
        self.units.return_value.stdout = b'game-harbor-local-valheim.service'
        self.refused('stop your running worlds')
        with self.assertRaisesRegex(ValueError, 'stop your running worlds'):
            install.remove_shortcuts(True)
        self.units.side_effect = subprocess.TimeoutExpired('systemctl', 5)
        self.refused('Could not check')
        self.assertTrue(self.menu.exists())

    def test_linked_lock_or_launcher_is_refused(self):
        outside = self.home / 'outside'
        outside.write_text('mine')
        launcher = self.base / 'Game Harbor'
        launcher.unlink()
        launcher.symlink_to(outside)
        self.refused('different launcher')
        lock = self.base / '.lock'
        lock.unlink()
        lock.symlink_to(outside)
        self.refused('Could not lock')
        self.assertEqual(outside.read_text(), 'mine')

    def test_interrupted_switch_keeps_the_current_version(self):
        before, folders = install.config(), set(self.base.iterdir())
        real = install.atomic

        def write(path, *args):
            if path.name == 'settings.json':
                raise OSError('disk full')
            real(path, *args)
        with patch.object(install, 'atomic', write), self.assertRaises(OSError):
            install.switch_version(self.old, True)
        self.assertEqual(install.config(), before)
        self.assertEqual(set(self.base.iterdir()), folders)

    def test_damaged_current_version_can_be_left(self):
        (self.base / self.new / 'host.py').write_text('broken')
        listing = install.saved_versions()
        self.assertIsNone(listing['current'])
        self.assertEqual([v['id'] for v in listing['versions']], [self.old])
        install.switch_version(self.old, True)
        settings = install.config()
        self.assertEqual(settings['setup'], settings['release'])

    def test_shortcut_removal_keeps_everything_else(self):
        setup = install.menu_path(True)
        before = self.snapshot()
        with self.assertRaises(ValueError):
            install.remove_shortcuts(False)
        self.assertEqual(self.snapshot(), before)
        # Removal still works when the settings are damaged.
        (self.base / 'settings.json').write_text('{')
        before = self.snapshot()
        result = install.remove_shortcuts(True)
        self.assertEqual(result['removed'], ['Game Harbor', 'Game Harbor Setup'])
        for path in (self.menu, setup):
            self.assertFalse(path.exists())
            del before[str(path.relative_to(self.home))]
        self.assertEqual(self.snapshot(), before)

    def test_unrelated_or_linked_shortcuts_are_kept(self):
        self.menu.write_text(install.MARK + '\n[Desktop Entry]\nExec="/opt/other"\n')
        setup = install.menu_path(True)
        outside = self.home / 'setup.desktop'
        setup.rename(outside)
        setup.symlink_to(outside)
        result = install.remove_shortcuts(True)
        self.assertEqual((result['removed'], result['kept']), ([], ['Game Harbor', 'Game Harbor Setup']))
        self.assertTrue(self.menu.exists() and setup.is_symlink() and outside.exists())

    def test_setup_page_requires_explicit_choices(self):
        server = self.enterContext(install.create_server())
        threading.Thread(target=server.serve_forever, kwargs={'poll_interval': 0.01}, daemon=True).start()
        self.addCleanup(server.shutdown)

        def post(body, token=server.token):
            with contextlib.closing(HTTPConnection(*server.server_address, timeout=10)) as link:
                link.request('POST', '/api/setup', json.dumps(body), {
                    'Content-Type': 'application/json', 'Origin': 'http://' + server.authority, 'X-Harbor-Setup': token})
                reply = link.getresponse()
                return reply.status, json.loads(reply.read())
        self.assertEqual(post({'action': 'versions'}, 'wrong')[0], 403)
        self.assertEqual(post({'action': 'versions'})[1]['versions'][0]['id'], self.old)
        before = self.snapshot()
        for body in ({'action': 'switch', 'release': self.old}, {'action': 'remove-shortcuts'},
                     {'action': 'switch', 'release': self.old, 'confirm': 1},
                     {'action': 'switch', 'release': [self.old], 'confirm': True},
                     {'action': 'remove-shortcuts', 'confirm': True, 'path': '/tmp'}):
            self.assertEqual(post(body)[0], 400)
        self.assertEqual(self.snapshot(), before)
        status, result = post({'action': 'switch', 'release': self.old, 'confirm': True})
        self.assertEqual((status, result['switched']), (200, True))
        self.assertEqual(post({'action': 'versions'})[0], 403)


if __name__ == '__main__':
    unittest.main()
