"""Synthetic packs and instances only. No games or network needed."""
import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import catalog
import pack_review
import prism
import workshop

PROJECT, OLD, NEW = "Pack0001", "Rel00001", "Rel00002"


def archive(files):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        for name, data in files.items():
            z.writestr(name, data)
    return out.getvalue()


def entry(name, data, project, **extra):
    return dict(path="mods/" + name, fileSize=len(data), hashes=dict(sha512=hashlib.sha512(data).hexdigest()),
                downloads=[f"https://cdn.modrinth.com/data/{project}/versions/File0001/{name}"], **extra)


def pack(files, overrides, game="1.21.1", loader="21.1.1", family="neoforge"):
    index = dict(formatVersion=1, game="minecraft", dependencies={"minecraft": game, family: loader}, files=files)
    return archive({"modrinth.index.json": json.dumps(index), **overrides})


class PackReview(unittest.TestCase):
    def setUp(self):
        home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.object(prism, "INSTANCES", home / "instances"))
        self.root = home / "instances/Night"
        self.mods = self.root / "minecraft/mods"
        self.mods.mkdir(parents=True)
        self.cfg = ("[General]\nInstanceType=OneSix\nManagedPack=true\nManagedPackType=modrinth\nname=Night\n"
                    f"ManagedPackID={PROJECT}\nManagedPackVersionID={OLD}\nManagedPackName=Sea Breeze\n")
        (self.root / "instance.cfg").write_text(self.cfg)
        self.components()
        for name, data in {"a-1.jar": b"a1", "b.jar.disabled": b"b", "c.jar": b"edited", "mine.jar": b"mine"}.items():
            (self.mods / name).write_bytes(data)
        self.packs = {
            OLD: pack([entry("a-1.jar", b"a1", "ModAAAAA"), entry("b.jar", b"b", "ModBBBBB"), entry("gone.jar", b"g", "ModGGGGG"),
                       entry("maybe.jar", b"m", "ModMMMMM", env=dict(client="optional", server="optional")),
                       entry("host.jar", b"h", "ModHHHHH", env=dict(client="unsupported", server="required"))],
                      {"overrides/mods/c.jar": b"c", "overrides/config/x.toml": b"1", "overrides/config/old.toml": b"1"}),
            NEW: pack([entry("a-2.jar", b"a2", "ModAAAAA"), entry("b.jar", b"b", "ModBBBBB"), entry("n.jar", b"n", "ModNNNNN")],
                      {"overrides/mods/c.jar": b"c", "overrides/config/x.toml": b"2"}, loader="21.1.9")}
        self.rows = [self.release(OLD, "1.0", "2026-01-01T00:00:00Z"), self.release(NEW, "2.0", "2026-02-01T00:00:00Z")]
        self.enterContext(patch.object(catalog, "_api", side_effect=lambda *a, **k: self.rows))
        self.read = self.enterContext(patch.object(catalog, "_read", side_effect=self.download))

    def components(self, uid="net.neoforged", version="21.1.1", game="1.21.1"):
        (self.root / "mmc-pack.json").write_text(json.dumps(dict(formatVersion=1, components=[
            dict(uid="net.minecraft", version=game), dict(uid=uid, version=version)])))

    def release(self, version, number, when, **extra):
        data = self.packs.get(version, b"x")
        return dict(dict(id=version, project_id=PROJECT, name=number, version_number=number, status="listed",
                         version_type="release", date_published=when, game_versions=["1.21.1"], loaders=["neoforge"],
                         files=[dict(primary=True, filename="p.mrpack", size=len(data),
                                     url=f"https://cdn.modrinth.com/data/{PROJECT}/versions/{version}/p.mrpack",
                                     hashes=dict(sha512=hashlib.sha512(data).hexdigest()))]), **extra)

    def download(self, host, path, limit, *, sink=None, **_):
        self.assertEqual(host, catalog.CDN)
        sink.write(self.packs[path.split("/")[4]])
        return b""

    def ask(self, action, **fields):
        body = dict(action=action, instance="Night", revision=prism._instance("Night")["inventoryRevision"], **fields)
        return pack_review.handle("Night", body)

    def files(self):
        return {p: (p.read_bytes(), p.stat().st_mtime_ns) for p in self.root.rglob("*") if p.is_file()}

    def test_versions_keep_loader_and_channel(self):
        later = "2026-03-01T00:00:00Z"
        self.rows += [self.release("Beta0001", "3b", later, version_type="beta"),
                      self.release("Forge001", "3f", later, loaders=["forge"]),
                      self.release("Early001", "0.9", "2025-01-01T00:00:00Z"),
                      self.release("Hidden01", "4", later, status="draft"), None]
        result = self.ask("packversions", confirm=True)
        self.assertEqual((result["title"], result["number"]), ("Sea Breeze", "1.0"))
        self.assertEqual([v["version"] for v in result["versions"]], [NEW])
        self.read.assert_not_called()
        for target in ("Beta0001", "Forge001", "Early001", OLD, "../../x"):
            with self.assertRaises(ValueError):
                self.ask("packcompare", target=target, confirm=True)
        self.read.assert_not_called()

    def test_compare_lists_pack_and_local_changes_without_writing(self):
        before = self.files()
        result = self.ask("packcompare", target=NEW, confirm=True)
        self.assertEqual(before, self.files())
        self.assertEqual((result["number"], result["loader"], result["edited"]), (["1.0", "2.0"], ["21.1.1", "21.1.9"], False))
        self.assertEqual(result["mods"]["changed"], dict(items=[{"from": "mods/a-1.jar", "to": "mods/a-2.jar"}], total=1))
        self.assertEqual(result["mods"]["added"]["items"], ["mods/n.jar"])
        self.assertEqual(result["mods"]["removed"]["items"], ["mods/gone.jar", "mods/maybe.jar"])
        self.assertEqual(result["files"]["changed"]["items"], [{"from": "config/x.toml", "to": "config/x.toml"}])
        self.assertEqual(result["files"]["removed"]["items"], ["config/old.toml"])
        self.assertEqual({k: v["items"] for k, v in result["local"].items()},
                         dict(added=["mine.jar"], changed=["c.jar"], off=["b.jar"], missing=["gone.jar"]))

    def test_disabled_optional_mod_is_not_a_user_change(self):
        (self.mods / "maybe.jar.disabled").write_bytes(b"m")
        result = self.ask("packcompare", target=NEW, confirm=True)
        self.assertEqual(result["local"]["off"]["items"], ["b.jar"])

    def test_compare_refuses_bad_archives_and_loader_changes(self):
        good = self.packs[NEW]
        self.packs[NEW] = good[:-1] + b"x"
        with self.assertRaises(ValueError):
            self.ask("packcompare", target=NEW, confirm=True)
        for data in (pack([], {"overrides/../../x": b"x"}), pack([], {}, family="forge"), b"not a zip"):
            self.packs[NEW] = data
            self.rows[1] = self.release(NEW, "2.0", "2026-02-01T00:00:00Z", loaders=["neoforge", "forge"])
            with self.assertRaises(ValueError):
                self.ask("packcompare", target=NEW, confirm=True)

    def test_needs_a_managed_pack_fresh_revision_and_consent(self):
        with self.assertRaisesRegex(ValueError, "changed"):
            pack_review.handle("Night", dict(action="packversions", instance="Night", revision="old", confirm=True))
        with self.assertRaisesRegex(ValueError, "Confirm"):
            self.ask("packversions", confirm=False)
        self.rows.pop(0)
        with self.assertRaisesRegex(ValueError, "no longer lists"):
            self.ask("packversions", confirm=True)
        (self.root / "instance.cfg").write_text(self.cfg.replace("=modrinth", "=flame"))
        with self.assertRaisesRegex(ValueError, "no Modrinth pack"):
            self.ask("packversions", confirm=True)

    def test_loader_check(self):
        for path in self.mods.iterdir():
            path.unlink()
        fabric, toml = json.dumps(dict(id="one", version="1")), '[[mods]]\nmodId="two"\n'
        for name, files in {"fabric.jar": {"fabric.mod.json": fabric}, "forge.jar": {"META-INF/mods.toml": toml},
                            "neo.jar": {"META-INF/neoforge.mods.toml": toml}, "library.jar": {"x": "x"},
                            "off.jar.disabled": {"fabric.mod.json": fabric},
                            "both.jar": {"fabric.mod.json": fabric, "META-INF/neoforge.mods.toml": toml}}.items():
            (self.mods / name).write_bytes(archive(files))
        for uid, game, wrong, unknown in (
                ("net.neoforged", "1.21.1", {"fabric.jar", "forge.jar"}, {"library.jar"}),
                ("net.neoforged", "1.20.1", {"fabric.jar"}, {"library.jar", "forge.jar"}),
                ("net.minecraftforge", "1.20.1", {"fabric.jar", "neo.jar", "both.jar"}, {"library.jar"}),
                ("org.quiltmc.quilt-loader", "1.21.1", {"forge.jar", "neo.jar"}, {"library.jar"})):
            with self.subTest(uid=uid, game=game):
                self.components(uid, "1", game)
                body = dict(action="loadercheck", instance="Night", revision=prism._instance("Night")["inventoryRevision"])
                result = workshop.handle(type("Host", (), dict(root=self.root))(), body)
                self.assertEqual({m["file"] for m in result["wrong"]}, wrong)
                self.assertEqual(set(result["unknown"]), unknown)
                self.assertEqual(result["checked"], 5)
        self.read.assert_not_called()


if __name__ == "__main__":
    unittest.main()
