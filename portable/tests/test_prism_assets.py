"""Local-only Modrinth fixtures for verified ZIP downloads."""
import hashlib
import io
import zipfile
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import prism_assets as assets


class AssetTests(unittest.TestCase):
    def test_asset_download_limits_and_recheck(self):
        out = io.BytesIO()
        with zipfile.ZipFile(out, "w") as archive:
            archive.writestr("pack.mcmeta", "{}")
        raw = out.getvalue()
        item = dict(filename="Pack.zip", size=len(raw), hashes=dict(sha512=hashlib.sha512(raw).hexdigest()),
                    url="https://cdn.modrinth.com/data/Proj0001/versions/Vers0001/Pack.zip", primary=True)
        row = dict(id="Vers0001", project_id="Proj0001", status="listed", version_type="release",
                   loaders=["minecraft"], files=[item], date_published="2026", game_versions=["1.21"], version_number="1")
        args = dict(game="1.21", project="Proj0001", section="resourcepack", confirm=True)
        with tempfile.TemporaryDirectory() as tmp, patch.object(assets,"DOWNLOADS",Path(tmp)), \
             patch.object(assets.catalog,"_api",return_value=[row]) as api, patch.object(assets.catalog,"_read") as fetch:
            with self.assertRaises(ValueError):
                assets.handle(dict(args,action="assetreview",confirm=False))
            api.assert_not_called()
            meta = assets.handle(dict(args,action="assetreview"))
            for invalid in (dict(game="1.20"), dict(section="datapack"), dict(section="shader")):
                with self.assertRaises(ValueError):
                    assets.handle(dict(args,action="assetreview",**invalid))
            save = dict(args,action="assetsave",release=meta["version"],plan=meta["sha"])
            with self.assertRaises(ValueError):
                assets.handle(dict(save,plan="bad"))
            fetch.assert_not_called()
            fetch.side_effect = lambda *a,**k:k["sink"].write(raw[:-1]+b"X")
            with self.assertRaisesRegex(ValueError,"Checksum"):
                assets.handle(save)
            self.assertFalse(list(Path(tmp).iterdir()))
            fetch.side_effect = lambda *a,**k:k["sink"].write(raw)
            dest = Path(tmp)/assets.handle(save)["saved"]
            self.assertEqual(dest.read_bytes(),raw)
            dest.write_bytes(b"original")
            with self.assertRaises(ValueError):
                assets.handle(save)
            self.assertEqual(dest.read_bytes(),b"original")
            item["url"]="https://example.org/Pack.zip"
            with self.assertRaises(ValueError):
                assets.handle(save)
