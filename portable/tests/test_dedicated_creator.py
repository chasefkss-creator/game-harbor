import tempfile
import unittest
from unittest import mock
from pathlib import Path

import dedicated
import dedicated_games as games
import steam_workshop


class Creator(unittest.TestCase):
    def test_owner_profiles(self):
        with tempfile.TemporaryDirectory() as tmp:
            host = dedicated.Dedicated(tmp)
            body = dict(action='profile', game='zomboid', name='Sunday',
                        settings={'startMonth': 4, 'starterKit': 1}, mods=[dict(workshop='123', id='Demo')])
            with self.assertRaises(PermissionError):
                host.handle('guest', 'guest', False, '', body)
            room, = host.handle('owner', 'local', True, '', body)['rooms']
            self.assertEqual(room['status'], 'stopped')
            self.assertNotIn('admin', room)
            self.assertEqual(room['mods'][0]['id'], 'Demo')
            body.update(id=room['id'], name='Sunday evening', settings={'pvp': 1})
            room, = host.handle('owner', 'local', True, '', body)['rooms']
            self.assertEqual(room['name'], body['name'])
            self.assertEqual(room['settings']['pvp'], 1)
            with self.assertRaises(ValueError):
                host.handle('owner', 'local', True, '', dict(body, settings={'pvp': 0.5}))
            with self.assertRaises(ValueError):
                host.handle('owner', 'local', True, '', dict(body, id='../bad'))

    def test_new_session_and_password_on_resume(self):
        for game in ('palworld', 'zomboid'):
            with self.subTest(game=game), tempfile.TemporaryDirectory() as tmp, \
                    mock.patch.object(dedicated.subprocess, 'run'), mock.patch.object(dedicated, 'free_port', return_value=8211):
                host = dedicated.Dedicated(tmp)
                server = host.root / game / 'server'
                server.mkdir()
                (server / games.GAMES[game]['exe']).touch()
                def run(body):
                    room, = host.handle('owner', 'local', True, '192.168.1.2', body)['rooms']
                    self.assertFalse(room['password'])
                    folder = host.root / game / 'rooms' / room['id']
                    dedicated.write_status(folder, 'stopped', 'Saved')
                    return dedicated.read(folder / 'room.json')
                first = run(dict(action='start', game=game, network='online', name='Sunday'))
                second = run(dict(action='resume', id=first['id']))
                self.assertTrue(first['password'] and second['password'])
                self.assertNotEqual(first['password'], second['password'])
                self.assertNotEqual(first['session'], second['session'])

    def test_generated_settings(self):
        with tempfile.TemporaryDirectory() as tmp:
            engine = Path(tmp) / 'engine'
            world = Path(tmp) / 'world'
            preset = engine / 'media/lua/shared/Sandbox/Apocalypse.lua'
            preset.parent.mkdir(parents=True)
            preset.write_text("return {\nDayLength = 3,\nZombies = 2,\nGlobal = 1,\nPopulationMultiplier = 1,\n"
                              "StarterKit = false,\nMultiHitZombies = false,\nStartMonth = 7,\n}\n")
            room = dict(game='zomboid', name='Sunday', password='private', admin='secret', settings={
                'startMonth': 4, 'starterKit': 1, 'multiHit': 1, 'pvp': 1, 'pauseEmpty': 0, 'saveMinutes': 10})
            games.validate(room)
            games._zomboid(engine, world, room)
            config = (world/'Server/harbor.ini').read_text()
            for field in ['Password=private', 'PVP=true', 'PauseEmpty=false', 'SaveWorldEveryMinutes=10']:
                self.assertIn(field, config)
            lua = (world/'Server/harbor_SandboxVars.lua').read_text()
            for field in ['StartMonth = 4,', 'MultiHitZombies = true,', 'StarterKit = true,']:
                self.assertIn(field, lua)
            room.update(game='palworld',settings={'bases': 6, 'raids': 0, 'spawn': 2, 'deterioration': 0})
            games.validate(room)
            (engine/'DefaultPalWorldSettings.ini').write_text('OptionSettings=(PalSpawnNumRate=1)')
            args = games._palworld(engine, world, room)
            self.assertIn('-QueryPort=8212', args)
            config = (world/'Saved/Config/LinuxServer/PalWorldSettings.ini').read_text()
            for field in ['ServerPassword="private"', 'BaseCampMaxNumInGuild=6', 'bEnableInvaderEnemy=False',
                          'PalSpawnNumRate=2', 'BuildObjectDeteriorationDamageRate=0']:
                self.assertIn(field, config)

    def test_workshop_build_warning(self):
        item = steam_workshop._entry('123',dict(result=1, consumer_app_id=108600, visibility=0,
                                                title='Old (B41)', description='Mod ID: Demo'))
        self.assertIn('Only Build 41', item['warnings'][0])
