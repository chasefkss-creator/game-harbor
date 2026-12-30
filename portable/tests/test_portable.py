"""Exercise the installer, separate owner, browser guests and Game Night entirely on loopback."""
import contextlib
import errno
import hashlib
from http.client import HTTPConnection
import ipaddress
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import MagicMock, patch
from urllib.parse import urlsplit

PROJECT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(PROJECT))
import install
import host
import home_network
import remote_games
import platform_tools
import profile_session

NET = dict(id='a' * 64, interface='enp3s0', address='10.15.2.7',
           subnet='10.15.2.0/24', label='Ethernet', recommended=True)


def http(s, route, body=None, cookie='', **extra):
    with contextlib.closing(HTTPConnection(*s.server_address, timeout=4)) as link:
        headers = {'Cookie': cookie, 'Content-Type': 'application/json', 'Origin': 'http://' + s.authority, **extra}
        link.request('GET' if body is None else 'POST', route, None if body is None else json.dumps(body), headers)
        result = link.getresponse()
        raw = result.read().decode()
        data = json.loads(raw) if result.getheader('Content-Type', '').startswith('application/json') else raw
        return result.status, data, result.getheader('Set-Cookie', '').split(';')[0]


class Household(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.base = self.home / '.local/share/game-harbor'
        self.enterContext(patch.object(install, 'BASE', self.base))
        self.enterContext(patch.object(install, 'MENU', self.home / "apps" / "game.desktop"))
        self.detect = self.enterContext(patch.object(home_network, 'discover', return_value=[NET]))
        self.enterContext(patch.dict(os.environ, GAME_HARBOR_BIND=NET['address'], GAME_HARBOR_SUBNET=NET['subnet']))

    def server(self, s):
        self.enterContext(s)
        threading.Thread(target=s.serve_forever, kwargs={'poll_interval':0.01}, daemon=True).start()
        self.addCleanup(s.shutdown)
        return s

    def test_install_only_on_validated_choice(self):
        wizard = self.server(install.create_server())
        headers = {'X-Harbor-Setup':wizard.token}
        inspect = {'action':'inspect'}
        self.assertEqual(http(wizard, '/api/setup', inspect)[0], 403)
        self.assertEqual(http(wizard, '/api/setup', inspect, Origin='https://other.invalid', **headers)[0],403)
        self.assertEqual(http(wizard, '/api/setup', inspect, Host='example.invalid', **headers)[0],403)
        self.assertNotIn('interface', http(wizard, '/api/setup', inspect, **headers)[1]['networks'][0])
        self.assertFalse(self.base.exists())
        body = dict(action='install', name='Den PC', network=NET['id'])
        for bad in [dict(network='10.0.0.1'),dict(name='../Home'),dict(name='bad\nline'),dict(bind='0.0.0.0')]:
            self.assertEqual(http(wizard,'/api/setup',body | bad, **headers)[0],400)
        self.assertFalse(self.base.exists())
        status, result, _ = http(wizard, '/api/setup', body, **headers)
        self.assertEqual(status,200,result)
        self.assertTrue(result['shortcut'])
        self.assertIn(NET['address'], result['guide'])
        self.assertNotIn('__HOME_ADDRESS__', result['guide'])
        self.assertEqual(http(wizard,'/api/setup',body, **headers)[0],403)
        self.assertEqual(install.config()['network'], NET)
        self.assertEqual(self.base.stat().st_mode & 0o777, 0o700)
        self.assertTrue(os.access(result['launcher'],os.X_OK))
        self.assertTrue(result['setupShortcut'])
        for name in ('Game Harbor', 'Game Harbor Setup'):
            compile((self.base/name).read_text(),name,'exec')
        installed = self.base/install.config()['release']
        subprocess.run([sys.executable,'-I','-B','-c',
            "import sys;sys.path.insert(0,'.');import install;assert install.payload();import host"],
            cwd=installed,check=True)
        self.assertNotIn('eula.txt',str(list(self.base.rglob('*'))))
        self.assertFalse((self.base/'data').exists())

    def test_upgrade_keeps_worlds_and_detects_changes(self):
        install.install('My Host', NET['id'])
        old = install.config()
        existing = self.base/'data'/'world'
        existing.parent.mkdir()
        existing.write_text('safe')
        self.detect.return_value=[]
        with self.assertRaises(ValueError):
            install.install('Room', NET['id'])
        self.assertEqual(install.config(),old)
        new = dict(NET, id='b'*64,address='172.18.3.2',subnet='172.18.3.0/24')
        self.detect.return_value = [new]
        with self.assertRaises(ValueError):
            home_network.restore(old['network'])
        with patch.object(subprocess, 'run') as probe:
            probe.return_value.stdout = b'game-harbor-local-valheim.service'
            with self.assertRaisesRegex(ValueError, "stop"):
                install.install('Room',new['id'])
            self.assertEqual(install.config(),old)
            probe.return_value.stdout = b''
            install.install('Room',new['id'])
        self.assertEqual(install.config()['network'],new)
        self.assertEqual(existing.read_text(),'safe')
        self.assertTrue((self.base/old['release']/'host.py').exists())

    def test_dont_overwrite_unrelated_files(self):
        self.base.mkdir(parents=True)
        file = self.base/'mine'
        file.write_text('my files')
        with self.assertRaises(ValueError):
            install.install('Room', NET['id'])
        self.assertEqual(file.read_text(),'my files')

    def test_interruption_keeps_previous_release(self):
        install.install('Den', NET['id'])
        old = install.config()
        with patch.object(install,'atomic',side_effect=OSError):
            with self.assertRaises(OSError):
                install.install('Other', NET['id'])
        self.assertEqual(install.config(),old)
        self.assertEqual(len(list(self.base.glob('*/host.py'))),1)

    def test_no_automatic_eula_or_download(self):
        with patch.object(host.minecraft_versions, 'install') as create:
            for choice in ({},dict(accept=False),dict(accept=1)):
                with self.assertRaises(ValueError):
                    host.prepare_minecraft(choice)
            create.assert_not_called()

    def test_profile_eula_without_default_java_or_jar(self):
        with patch.object(host.minecraft_versions,'install') as install_mc, patch.multiple(
                host.harbor, JAVA=self.home/"nojava", JAR=self.home/"nojar",
                EULA=self.home/"minecraft"/"eula.txt", SYSTEMD_RUN=sys.executable):
            for choice in ({"accept":False, "profilesOnly":True},{"accept":1,"profilesOnly":True}):
                with self.assertRaises(ValueError):
                    host.prepare_minecraft(choice)
            self.assertFalse(host.prepare_minecraft(None)["eula"])
            result = host.prepare_minecraft({"accept":True, "profilesOnly":True})
            self.assertTrue(result["eula"])
            self.assertFalse(result["ready"])
            install_mc.assert_not_called()
            minecraft = host.GameHarbor(self.home/"worlds").harbor.catalog()["games"][0]
            self.assertTrue(minecraft["profileReady"])
            self.assertFalse(minecraft["available"])

    def test_local_minecraft_setup_requires_matching_jar(self):
        jar = self.home / "server.jar"
        jar.write_bytes(b'Simulated jar')
        root = self.home / 'minecraft'
        with patch.object(host.minecraft_versions,'install',return_value=jar), patch.multiple(
                host.harbor, JAVA=Path(sys.executable),JAR=root/'cache/server.jar',EULA=root/'eula.txt'):
            with self.assertRaises(ValueError):
                host.prepare_minecraft(dict(accept=True))
            self.assertFalse((root/'eula.txt').exists())
            with patch.object(host.harbor, 'JAR_SHA256', hashlib.sha256(jar.read_bytes()).hexdigest()):
                self.assertTrue(host.prepare_minecraft(dict(accept=True))['ready'])
            self.assertEqual((root/'eula.txt').read_text(),'eula=true\n')
            self.assertEqual(jar.stat().st_nlink, 1)

    def test_setup_fetches_private_java_only_after_explicit_consent(self):
        jar = self.home/"source.jar"
        jar.write_bytes(b"simulated server")
        root = self.home/"minecraft"
        with patch.object(host, "HOME", self.home), patch.object(host.minecraft_versions, "install", return_value=jar), \
                patch.object(host.managed_java, "available",return_value=True), \
                patch.object(host.managed_java,"prepare") as prepare, patch.multiple(
                host.harbor, JAVA=self.home/"absent", JAR=root/"cache/server.jar", EULA=root/"eula.txt",
                JAR_SHA256=hashlib.sha256(jar.read_bytes()).hexdigest(),SYSTEMD_RUN=sys.executable):
            view = host.prepare_minecraft(None)
            self.assertTrue(view["automatic"])
            self.assertFalse(view["java"])
            with self.assertRaises(ValueError):
                host.prepare_minecraft({"accept":False})
            host.prepare_minecraft({"accept":True, "profilesOnly":True})
            prepare.assert_not_called()
            self.assertTrue(host.prepare_minecraft({"accept":True})["ready"])
            prepare.assert_called_once_with(self.home/"harbor",21)

    def test_common_java_locations_and_shared_version_check(self):
        for version, folder in [('21','java-21-openjdk-amd64'), ('27','java-27-openjdk-27.0.1.x86_64')]:
            binary = self.home / folder / "bin/java"
            binary.parent.mkdir(parents=True)
            binary.touch(mode=0o700)
            self.assertEqual(platform_tools.java_runtime(int(version), (self.home,)),binary)
        with patch.object(profile_session, 'java_runtime', return_value=binary) as find:
            profile_session.java('1.21.4')
            find.assert_called_with(21)
            profile_session.java('26.3')
            find.assert_called_with(25)

    def test_temporary_disconnect_pauses_guest_and_restores_same_network(self):
        self.detect.side_effect = [[NET], [], [], [NET]]
        app = MagicMock()
        app.harbor.bind = NET['address']
        local, first, restored = MagicMock(), MagicMock(), MagicMock()
        for server in (local, first, restored):
            server.__enter__.return_value = server
            server.authority = NET['address'] + ':8798'
            server.server_port = host.PORT
        event = MagicMock()
        event.wait.side_effect = [False,False,False,True]
        with patch.object(host,'BASE',self.base), patch.object(host,'GameHarbor',return_value=app), \
                patch.object(host,'endpoint',side_effect=[local,first,restored]) as start, \
                patch.object(host,'open_owner'), patch.object(host.signal,'signal'), \
                patch.object(host.threading,'Thread'), patch.object(host.threading,'Event',return_value=event), \
                patch.dict(os.environ,{}), patch('builtins.print'):
            host.run(dict(network=NET,name="Living Room PC"))
        self.assertTrue(first.shutdown.called)
        self.assertEqual(start.call_args_list[1],start.call_args_list[2])
        self.assertEqual(app.access.lan,'http://'+NET['address']+':8798')
        app.harbor.tick.assert_called_once()

    def test_offline_and_changed_network_keep_private_dashboard(self):
        moved = dict(NET, id='b'*64, address='10.15.2.8')
        for initial in ([], [NET], [moved]):
            with self.subTest(initial=initial):
                self.detect.side_effect = [initial, [moved], [moved]]
                app = host.GameHarbor(self.home/'offline')
                local, guest = MagicMock(), MagicMock()
                for endpoint in [local,guest]:
                    endpoint.__enter__.return_value = endpoint
                    endpoint.authority = NET['address'] + ':8798'
                    endpoint.server_port = host.PORT
                event = MagicMock()
                event.wait.side_effect = [False,False,True]
                with patch.object(host,'BASE',self.base), patch.object(host,'GameHarbor',return_value=app), \
                        patch.object(host,'endpoint',side_effect=[local,guest]) as bind, \
                        patch.object(host,'open_owner') as launch, patch.object(host.signal,'signal'), \
                        patch.object(host.threading,'Thread'), patch.object(host.threading,'Event',return_value=event), \
                        patch.object(host.DiscordLogin,'load',return_value=None), \
                        patch.dict(os.environ,{}), patch('builtins.print'):
                    host.run(dict(network=NET,name="Den"))
                    self.assertEqual(os.environ["GAME_HARBOR_BIND"], "")
                self.assertEqual(bind.call_args_list[0].args[0], ('127.0.0.1',0))
                self.assertEqual(bind.call_count, 2 if initial == [NET] else 1)
                launch.assert_called_once_with(local)
                self.assertTrue(app.home_paused)
                self.assertEqual((app.access.lan, app.harbor.bind), ("",""))
                if initial == [NET]:
                    self.assertTrue(guest.shutdown.called)

    def test_paused_home_disables_guest_invites_and_launches(self):
        app = host.GameHarbor(self.home/'data')
        owner = host.Owner()
        scope = ipaddress.ip_network('127.0.0.1/32')
        local,guest = [self.server(host.endpoint(('127.0.0.1',0), scope, 'Den', app, x)) for x in (owner,None)]
        ok,_,admin = http(local,'/api/open',{'token':owner.issue()})
        self.assertEqual(ok, 200)
        host.home_state(app, None)
        self.assertTrue(http(local,'/api/harbor',None,admin)[1]['homePaused'])
        self.assertIn("Game Harbor Setup", http(local,'/harbor',None,admin)[1])
        self.assertEqual(http(guest, '/play')[0],403)
        for path,data in (('/api/harbor',{'game':'minecraft'}),('/api/invite',{'local':True,'name':'Pat'}),
                          ('/api/dedicated',{'action':'start'}),('/api/valheim',{'action':'start'}),
                          ('/api/terraria',{'action':'start'})):
            status,msg,_ = http(local,path,data,admin)
            self.assertEqual(status,400)
            self.assertIn("Game Harbor Setup",msg['error'])

    def test_busy_default_port_uses_alternate_on_same_interface(self):
        with patch.object(host, "endpoint", side_effect=[OSError(errno.EADDRINUSE, "in use"), "alternate"]) as bind:
            self.assertEqual(host.guest_endpoint(NET, "Den", None, port=None), "alternate")
            self.assertEqual(bind.call_args_list[0].args[0], (NET["address"], host.PORT))
            self.assertEqual(bind.call_args_list[1].args[0], (NET["address"], host.ALTERNATE_PORT))
            self.assertEqual(bind.call_args_list[0].args[1], bind.call_args_list[1].args[1])
        with patch.object(host, "endpoint", side_effect=OSError(errno.EADDRNOTAVAIL, "wrong address")) as bind:
            with self.assertRaises(OSError):
                host.guest_endpoint(NET, "Den", None)
            bind.assert_called_once()

    def test_steamcmd_search_only_selects_supported_folders(self):
        with patch.object(platform_tools.shutil,'which',return_value=None), \
                patch.object(platform_tools.Path,'home',return_value=self.home):
            self.assertIsNone(platform_tools.steamcmd())
            path = self.home / "Steam/steamcmd.sh"
            path.parent.mkdir()
            path.touch(mode=0o700)
            self.assertEqual(platform_tools.steamcmd(),path)

    def test_installed_setup_can_reopen_without_the_download_folder(self):
        install.install('My PC',NET['id'])
        with subprocess.Popen([str(self.base/'Game Harbor Setup')], cwd=self.home, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                              env=dict(os.environ, HOME=str(self.home), BROWSER='/bin/true')) as process:
            try:
                self.assertIn("Setup runs only",process.stdout.readline())
                url=urlsplit(process.stdout.readline().strip())
                self.assertEqual(url.hostname,'127.0.0.1')
                with contextlib.closing(HTTPConnection(url.hostname,url.port,timeout=3)) as client:
                    client.request('GET','/')
                    page = client.getresponse()
                    self.assertEqual(page.status,200)
                    self.assertIn(b'Choose a home network', page.read())
            finally:
                process.terminate()
                process.wait(timeout=3)

    def test_separate_owner_and_guest(self):
        app = host.GameHarbor(self.home/'data')
        self.assertEqual(app.harbor.bind,NET['address'])
        app.access.lan = 'http://' + NET['address'] + ':8798'
        owner = host.Owner()
        scope = ipaddress.ip_network('127.0.0.1/32')
        local,guest = [self.server(host.endpoint(('127.0.0.1',0),scope,'Den PC',app,x)) for x in (owner,None)]
        secret = owner.issue()
        self.assertEqual(http(guest,'/api/open',{'token':secret})[0],401)
        self.assertEqual(http(local,'/api/harbor')[0],401)
        self.assertEqual(http(local,'/api/open',{'token':secret}, Origin='https://other.invalid')[0],403)
        ok,_,admin = http(local,'/api/open',{'token':secret})
        self.assertEqual(ok,200)
        self.assertEqual(http(local,'/api/open',{'token':secret})[0],400)
        self.assertEqual(http(guest,'/api/access',None,admin)[0],401)
        self.assertIn('Den PC',http(local,'/harbor',None,admin)[1])
        self.assertIn(NET['address'],http(local,'/help',None,admin)[1])
        self.assertTrue(http(local,'/api/harbor',None,admin)[1]['owner'])
        self.assertEqual(http(local,'/api/approvals',None,admin)[1]['releases'],[])
        self.assertEqual(http(local,'/api/invite',dict(name='Pat',local=False),admin)[0],403)
        link = http(local,'/api/invite',dict(name='Pat',local=True),admin)[1]['link']
        self.assertTrue(link.startswith(app.access.lan+'/join#'))
        token = dict(token=urlsplit(link).fragment)
        status, result, key = http(guest,'/api/pair',token)
        self.assertEqual(status,200)
        self.assertFalse(result['owner'])
        self.assertEqual(http(guest,'/api/pair',token)[0],400)
        self.assertFalse(http(guest,'/api/harbor',None,key)[1]['owner'])
        self.assertEqual(http(guest,'/help',None,key)[0],403)
        for route in ('/packs', '/workshop', '/prism-library.js', '/bedrock', '/integrations', '/api/integrations', '/api/packs'):
            self.assertEqual(http(guest, route, None, key)[0], 403)
            self.assertEqual(http(local, route, None, admin)[0], 200)
        self.assertEqual(http(guest,'/api/packs',dict(action='search',query='test'),key)[0],403)
        self.assertEqual(http(guest,'/api/workshop',None,key)[0],403)
        self.assertEqual(http(guest,'/api/workshop',dict(action='mod',confirm=True),key)[0],403)
        self.assertEqual(http(guest,'/api/mods',dict(action='downloads'),key)[0],403)
        self.assertEqual(http(guest,'/api/steam-workshop',dict(input='1234'),key)[0],403)
        self.assertEqual(http(guest,'/export/'+'e'*64+'.mrpack',None,key)[0],403)
        self.assertEqual(http(local,'/export/'+'e'*64+'.mrpack',None,admin)[0],400)
        self.assertEqual(http(guest,'/api/prepare-minecraft',dict(accept=True),key)[0],403)
        self.assertEqual(http(guest,'/api/access',None,key)[0],403)
        with patch.object(host,'BASE',self.base):
            self.base.mkdir(parents=True)
            endpoints=dict(minecraft='realm.example.org:25566',players='Alex')
            self.assertEqual(http(guest,'/api/game-addresses',endpoints,key)[0],403)
            self.assertEqual(http(local,'/api/game-addresses',endpoints,admin)[1],dict(saved=True))
            self.assertEqual(http(local,'/api/game-addresses',None,admin)[1],endpoints)
            self.assertEqual(http(local,'/api/game-addresses',{},admin)[1],dict(saved=True))
            self.assertEqual(http(local,'/api/game-addresses',None,admin)[1],{})
        plan = dict(action='schedule',starts=int(time.time())+3600, world='new')
        self.assertEqual(http(guest,'/api/game-night',plan,key)[0],403)
        night = http(local,'/api/game-night',plan,admin)[1]['night']
        self.assertEqual(night['link'],app.access.lan+'/play#night='+night['id'])
        vote = dict(action='rsvp',id=night['id'],choice='in')
        self.assertEqual(http(guest,'/api/game-night',vote,key)[1]['night']['going'],['Pat'])
        self.assertEqual(http(local,'/api/revoke',dict(id=app.access.devices[key.split('=')[1]]['id']),admin)[0],200)
        self.assertEqual(http(guest,'/api/harbor',None,key)[0],401)
        self.assertFalse(http(local,'/api/harbor',None,admin)[1]['night']['going'])
        guest.network=ipaddress.ip_network('10.0.0.0/24')
        self.assertEqual(http(guest,'/play')[0],403)

    def test_optional_relay_settings_are_limited_to_games(self):
        path = self.home/'games.json'
        with patch.dict(os.environ,{},clear=True):
            remote_games.configure(path)
            self.assertEqual(dict(os.environ),{})
            for bad in [{'minecraft':'play.example.org:25565'}, {'admin':'127.0.0.1:8798'},
                        {'palworld':'192.168.0.2:8211'}, {'players':'Alex'}]:
                path.write_text(json.dumps(bad))
                with self.assertRaises(ValueError):
                    remote_games.configure(path)
            path.write_text(json.dumps(dict(minecraft='play.example.org:25565',players='Alex,Jamie')))
            remote_games.configure(path)
            self.assertEqual(os.environ['HARBOR_MINECRAFT_PLAYERS'],'Alex,Jamie')

if __name__ == '__main__':
    unittest.main()
