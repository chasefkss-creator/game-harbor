"""Synthetic local Prism fixtures. No network calls, game launches or account access."""
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import custom_packs as packs
import prism


BASE = "https://cdn.modrinth.com/data/Pack0001/versions/Test0001/"


def jar_bytes(raw, compression=zipfile.ZIP_DEFLATED):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", compression) as jar:
        jar.writestr("fabric.mod.json", raw)
        jar.writestr("private.class", b"private contents")
    return buf.getvalue()


class CustomExport(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.object(prism, "INSTANCES", self.root))
        self.enterContext(patch("socket.socket", side_effect=AssertionError("offline only")))
        self.name = "Private nickname"
        self.path = self.root / self.name
        self.mods = self.path / "minecraft/mods"
        self.index = self.mods / ".index"
        self.index.mkdir(parents=True)
        (self.path / "instance.cfg").write_text(
            "[General]\nname=Private name\nnotes=private notes\nManagedPack=true\n"
            "ManagedPackType=modrinth\nManagedPackID=1KVo5zza\n")
        (self.path / "mmc-pack.json").write_text(json.dumps(dict(
            components=[dict(uid="net.minecraft", version="26.3"),
                        dict(uid="net.fabricmc.fabric-loader", version="0.20.1")])))
        (self.path / "minecraft/options.txt").write_text("private settings")

    def add(self, key, *, file=None, source="modrinth", locked=False, side="both",
            env="*", requires=(), aliases=(), url=None, slug=None):
        file = file or key + ".jar"
        raw = jar_bytes(json.dumps(dict(id=key, version="1.0", environment=env,
                                        depends={x: "*" for x in requires}, provides=aliases)))
        (self.mods / file).write_bytes(raw)
        if not source:
            return
        if source == "modrinth":
            download = (f'mode="url"\nurl="{url or BASE + file}"\nhash-format="sha512"\n'
                        f'hash="{hashlib.sha512(raw).hexdigest()}"\n[update.modrinth]\n'
                        'mod-id="Pack0001"\nversion="Test0001"\n')
        else:
            download = ('mode="metadata:curseforge"\nhash-format="sha1"\n'
                        f'hash="{hashlib.sha1(raw, usedforsecurity=False).hexdigest()}"\n'
                        '[update.curseforge]\nproject-id=1000\nfile-id=2000\n')
        meta = self.index / ((slug or key) + ".pw.toml")
        meta.write_text(f'filename="{file}"\nname="Private label"\nside="{side}"\n'
                        f'x-prismlauncher-lock-update={str(locked).lower()}\n[download]\n{download}')
        return meta

    def inspect(self):
        return packs.inspect_instance(self.name)

    def rows(self):
        return {r["file"]: r for r in self.inspect()["mods"]}

    def export(self, sides=None):
        result, missing = packs.export(self.name, self.inspect()["revision"], sides)
        with zipfile.ZipFile(io.BytesIO(result)) as z:
            index = json.loads(z.read("modrinth.index.json"))
            self.assertEqual(z.namelist(), ["modrinth.index.json"] +
                             (["game-harbor.missing.json"] if missing else []))
            manual = json.loads(z.read("game-harbor.missing.json")) if missing else []
            self.assertEqual(missing, [m["name"] for m in manual])
            for name in z.namelist():
                self.assertNotIn(b"private", z.read(name).lower())
                self.assertNotIn(str(self.root).encode(), z.read(name))
        return index, manual

    def test_stable_snapshot_and_reference_only_export(self):
        self.add("sample", file="A lib+test.jar")
        self.add("onlyclient", env="client")
        self.add("onlyserver", env="server")
        (self.mods / "off.jar.disabled").write_bytes(b"not inspected")
        previous = {p: p.read_bytes() for p in self.root.rglob("*") if p.is_file()}
        pack = self.inspect()
        self.assertRegex(pack["revision"], "^[0-9a-f]{64}$")
        self.assertEqual(pack, self.inspect())
        self.assertEqual(pack["minecraft"], "26.3")
        self.assertEqual(pack["loader"], "0.20.1")
        self.assertFalse(self.rows()["off.jar"]["enabled"])
        self.assertEqual({m["id"] for m in pack["mods"]},
                         {m["id"] for m in prism._instance(self.name)["mods"]})
        index, manual = self.export({r["id"]: r["side"] for r in pack["mods"] if r["enabled"]})
        self.assertEqual(manual, [])
        self.assertEqual(index["name"], "Game Harbor")
        self.assertEqual(index["dependencies"], {"minecraft": "26.3", "fabric-loader": "0.20.1"})
        first, second, third = index["files"]
        self.assertEqual(first["path"], "mods/A lib+test.jar")
        self.assertEqual(first["downloads"], [BASE + "A%20lib%2Btest.jar"])
        data = (self.mods / "A lib+test.jar").read_bytes()
        self.assertEqual(first["hashes"], dict(sha512=hashlib.sha512(data).hexdigest(),
                                               sha1=hashlib.sha1(data, usedforsecurity=False).hexdigest()))
        self.assertEqual(first["fileSize"], len(data))
        self.assertEqual(first["env"], dict(client="required", server="required"))
        self.assertEqual(second["env"], dict(client="required", server="unsupported"))
        self.assertEqual(third["env"], dict(client="unsupported", server="required"))
        self.assertEqual(packs.export(self.name, pack["revision"]), packs.export(self.name, pack["revision"]))
        self.assertEqual(previous, {p: p.read_bytes() for p in self.root.rglob("*") if p.is_file()})

    def test_manual_curse_hints_and_unindexed_mod(self):
        meta = self.add("local", source="curse", slug="release-mod")
        self.add("unknown", source=None)
        index, (curse, raw) = self.export()
        self.assertEqual(index["files"], [])
        self.assertEqual(curse["curseProject"], 1000)
        self.assertEqual(curse["curseFile"], 2000)
        self.assertEqual(curse["curseSlug"], "release-mod")
        self.assertEqual(curse["side"], "both")
        data = (self.mods / "unknown.jar").read_bytes()
        self.assertEqual(raw, dict(name="unknown.jar", side="client", size=len(data),
                                   sha512=hashlib.sha512(data).hexdigest()))
        meta.write_text(meta.read_text() + 'slug="../../path"\n')
        self.assertNotIn("curseSlug", self.export()[1][0])
        meta.write_text(meta.read_text().replace("file-id=2000", "file-id=true"))
        self.assertNotIn("curseProject", self.export()[1][0])

    def test_unsafe_metadata_never_authorizes_download(self):
        for i, url in enumerate(["http://cdn.modrinth.com/data/Pack0001/versions/Test0001/mod.jar",
                                 BASE + "bad.jar?query", BASE + "bad%2fchild.jar", BASE + "%2e%2e%5cbad.jar",
                                 BASE + "bad%252f.jar", BASE.replace("Pack0001", "Other001") + "mod.jar",
                                 BASE.replace(".com", ".com.evil") + "mod.jar", BASE + "mod.jar#foo"]):
            self.add("bad" + str(i), url=url)
        altered = self.add("modified")
        altered.write_text(altered.read_text().replace('hash="', 'hash="000'))
        copied = self.add("ambiguous")
        (self.index / "other.pw.toml").write_bytes(copied.read_bytes())
        index, manual = self.export()
        self.assertEqual(index["files"], [])
        self.assertEqual(len(manual), 10)

    def test_fabric_aliases_and_transitive_promotion_on_both_sides(self):
        self.add("fabric-api", aliases=["fabric", 42, {}], locked=True)
        self.add("lib", aliases=["alt"], requires=["fabric"], locked=True)
        self.add("serverlib", side="server")
        self.add("other", locked=True)
        self.add("ui", requires=["serverlib"], env="client")
        self.add("extra", requires=["alt"])
        rows = self.rows()
        for file in ("fabric-api.jar", "lib.jar", "serverlib.jar"):
            self.assertEqual(rows[file]["side"], "both")
            self.assertTrue(rows[file]["sharedDependency"])
        self.assertEqual(rows["other.jar"]["side"], "client")
        with self.assertRaisesRegex(ValueError, "needs .*lib.jar on the server"):
            self.export({rows["lib.jar"]["id"]: "client"})
        self.assertEqual(len(self.export()[0]["files"]), 6)

    def test_ids_precede_aliases_and_fabric_modules_resolve(self):
        self.add("alias", aliases=["real"], env="client")
        self.add("real", locked=True)
        self.add("fabric-api", locked=True)
        self.add("extra", requires=["real", "fabric-networking-api-v1"])
        self.assertFalse(self.inspect()["duplicate"])
        self.assertEqual(self.rows()["real.jar"]["side"], "both")
        self.assertEqual(self.rows()["fabric-api.jar"]["side"], "both")
        self.export()

    def test_conflicts_visible_during_inspect_and_block_export(self):
        self.add("lib", env="client")
        self.add("extra", requires=["lib"])
        self.assertIn("extra.jar needs lib.jar on the server", self.inspect()["conflict"])
        with self.assertRaisesRegex(ValueError, "needs lib.jar"):
            self.export()
        rows = self.rows()
        with self.assertRaisesRegex(ValueError, "original game side"):
            self.export({rows["lib.jar"]["id"]: "both"})
        self.export({rows["extra.jar"]["id"]: "client"})

    def test_stale_config_versions_mods_and_metadata(self):
        meta = self.add("enabled")
        revision = self.inspect()["revision"]
        for target in [self.path / "instance.cfg", self.path / "mmc-pack.json", self.mods / "enabled.jar"]:
            target.write_bytes(target.read_bytes())
            with self.assertRaisesRegex(ValueError, "changed"):
                packs.export(self.name, revision)
            revision = self.inspect()["revision"]
        meta.write_text(meta.read_text().replace('side="both"', 'side="client"'))
        with self.assertRaisesRegex(ValueError, "changed"):
            packs.export(self.name, revision)
        revision = self.inspect()["revision"]
        (self.mods / "another.jar.disabled").write_bytes(b"disabled")
        with self.assertRaisesRegex(ValueError, "changed"):
            packs.export(self.name, revision)
        for invalid in [{"foo": "both"}, {self.rows()["another.jar"]["id"]: "client"},
                        {"x": "optional"}, [], "server"]:
            with self.assertRaises(ValueError):
                self.export(invalid)

    def test_duplicate_mod_ids_and_disabled_copy(self):
        self.add("same")
        self.add("same", file="second.jar", source=None)
        self.assertTrue(self.inspect()["duplicate"])
        with self.assertRaisesRegex(ValueError, "duplicate"):
            self.export()
        (self.mods / "second.jar").rename(self.mods / "second.jar.disabled")
        self.assertFalse(self.inspect()["duplicate"])
        self.export()

    def test_reject_non_fabric_invalid_and_oversized_descriptors(self):
        valid = b'\xef\xbb\xbf{"id":"example","description":"one\ntwo"}'
        self.assertEqual(packs._descriptor(io.BytesIO(jar_bytes(valid)))["id"], "example")
        for raw in [b"invalid", jar_bytes(b"{}"), jar_bytes(b"[]"), jar_bytes(b'{"id":"a","id":"b"}'),
                    jar_bytes(b'{"id":"mod","environment":"unknown"}'), jar_bytes(valid, zipfile.ZIP_BZIP2),
                    jar_bytes(valid + b" " * 1024**2)]:
            with self.assertRaisesRegex(ValueError, "descriptor"):
                packs._descriptor(io.BytesIO(raw))
        self.add("example")
        path = self.path / "mmc-pack.json"
        path.write_text(path.read_text().replace("net.fabricmc.fabric-loader", "net.minecraftforge"))
        with self.assertRaises(ValueError):
            self.inspect()

    def test_local_paths_links_and_nonportable_filenames(self):
        self.add("good")
        for name in ["../Example", "/", ".hidden", "bad\\path", "A:B", None, []]:
            with self.assertRaises(ValueError):
                packs.inspect_instance(name)
        for name in ["CON.jar", "AUX .mod.jar", "a\\b.jar", ".hidden.jar", "a?.jar", "other.JAR"]:
            path = self.mods / name
            path.write_bytes(b"not read")
            with self.assertRaisesRegex(ValueError, "portable"):
                self.inspect()
            path.unlink()
        target = self.mods / "linked.jar"
        target.symlink_to(self.mods / "good.jar")
        with self.assertRaises(ValueError):
            self.inspect()
        target.unlink()
        os.link(self.mods / "good.jar", target)
        with self.assertRaises(ValueError):
            self.inspect()
        target.unlink()
        (self.root / "Elsewhere").symlink_to(self.path)
        with self.assertRaises(ValueError):
            packs.inspect_instance("Elsewhere")
