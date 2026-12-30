import unittest
from unittest.mock import patch

import harbor_releases
from app import GameHarbor, OWNER


class Releases(unittest.TestCase):
    def test_public_and_complete(self):
        tag = 'windows-host-v0.1.0-preview.18'
        assets = [dict(name=name, size=200, state='uploaded') for name in
                  ('SHA256SUMS', 'Game-Harbor-Lighthouse-Preview-18-linux-x64.zip')]
        row = dict(draft=False, prerelease=True, tag_name=tag, assets=assets)
        self.assertEqual(harbor_releases.candidates([row, row | dict(draft=True), row | dict(assets=assets[:1]),
                                                    row | dict(tag_name=tag+'/unexpected'),
                                                    row | dict(tag_name='v1.0.0')]), dict(tags=[tag]))

    def test_local_owner_post_only(self):
        with patch.object(harbor_releases, 'check', return_value={'tags': []}) as check:
            for actor, body, scope in [(OWNER, {}, 'lan'), ('guest', {}, 'local'), (OWNER, None, 'local')]:
                with self.assertRaises(PermissionError):
                    GameHarbor.api(self, '/api/harbor-releases', actor, body, scope, '')
            check.assert_not_called()
            self.assertEqual(GameHarbor.api(self, '/api/harbor-releases', OWNER, {}, 'local', ''), {'tags': []})

    harbor = None

    def test_notices_require_local_opt_in(self):
        from pathlib import Path
        from tempfile import TemporaryDirectory
        from types import SimpleNamespace
        with TemporaryDirectory() as folder:
            self.harbor = SimpleNamespace(root=Path(folder))
            def pref(body, who=OWNER, scope="local"):
                return GameHarbor.api(self, "/api/release-notices", who, body, scope, "")["channel"]
            self.assertEqual(pref({}), "off")
            for who, scope in [(OWNER, "lan"), ("guest", "local")]:
                with self.assertRaises(PermissionError):
                    pref({"channel": "preview"}, who, scope)
            with self.assertRaises(ValueError):
                pref({"channel": "invalid"})
            for channel in ("preview", "stable", "off"):
                self.assertEqual(pref({"channel": channel}), channel)
                self.assertEqual(pref({}), channel)
            (Path(folder) / "release-notices.json").write_text("invalid")
            self.assertEqual(pref({}), "off")
