"""Installed-file checks in an isolated Prism tree and synthetic HTTPS transports."""
import hashlib
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
import zipfile
from unittest.mock import MagicMock, patch

import catalog
import installed_mods
import mod_sources
import prism
import runtimes
import workshop


def hashes(raw):
    return dict(sha1=hashlib.sha1(raw, usedforsecurity=False).hexdigest(), sha512=hashlib.sha512(raw).hexdigest())


class Installed(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch("socket.socket", side_effect=AssertionError("offline only")))
        self.enterContext(patch.object(mod_sources, "_KEY", ""))
        self.enterContext(patch.object(prism, "_busy", return_value="Prism is open"))
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.host = SimpleNamespace(root=root)
        self.enterContext(patch.object(prism, "INSTANCES", root / "instances"))
        self.name = "Private instance"
        self.instance = prism.INSTANCES / self.name
        self.mods = self.instance / ".minecraft/mods"
        self.index = self.mods / ".index"
        self.index.mkdir(parents=True)
        (self.instance / "instance.cfg").write_text("[General]\nname=Secret\n")
        self.loader("org.quiltmc.quilt-loader")
        self.a = self.mods / "alpha.jar"
        self.b = self.mods / "beta.jar.disabled"
        self.a.write_bytes(b"private bytes")
        self.b.write_bytes(b"h el\tlo\r\n")
        self.mr = self.index / "alpha.pw.toml"
        self.mr.write_text(f"""filename = "alpha.jar"
name = "Alpha"
x-prismlauncher-version-number = "1.1"
[download]
hash-format = "sha512"
hash = "{hashes(self.a.read_bytes())['sha512']}"
mode = "url"
url = "https://cdn.modrinth.com/data/Project1/versions/Release1/alpha.jar"
[update.modrinth]
mod-id = "Project1"
version = "Release1"
""")
        self.https = self.enterContext(patch.object(catalog.http.client, "HTTPSConnection"))

    def loader(self, uid):
        components = [dict(uid="net.minecraft", version="1.21.4"), dict(uid=uid, version="1")]
        (self.instance / "mmc-pack.json").write_text(json.dumps(dict(components=components)))

    def request(self, source="local"):
        profile, = workshop.handle(self.host, None)["instances"]
        self.ids = {m["file"]: m["id"] for m in profile["mods"]}
        return dict(action="identify", instance=self.name, source=source, confirm=source != "local",
                    revision=profile["inventoryRevision"], ids=list(self.ids.values()))

    def check(self, source="local"):
        result = workshop.handle(self.host, self.request(source))
        return {m["id"]: m for m in result["matches"]}

    def respond(self, value, status=200):
        data = json.dumps(value).encode()
        response = MagicMock(status=status, length=len(data))
        response.read.side_effect = io.BytesIO(data).read
        response.read1.side_effect = io.BytesIO(data).read
        self.https.return_value.getresponse.return_value = response

    def test_local_matching_is_read_only_and_loader_independent(self):
        (self.index / "beta.pw.toml").write_text(f"""filename = 'beta.jar'
[download]
hash-format = 'sha1'
hash = '{hashes(self.b.read_bytes())["sha1"]}'
mode = 'metadata:curseforge'
[update.curseforge]
project-id = 123
file-id = 456
""")
        snapshot = lambda: {p: p.read_bytes() for p in self.mods.rglob("*") if p.is_file()}
        before = snapshot()
        for uid in ("net.fabricmc.fabric-loader", "net.neoforged", "net.minecraftforge", "org.quiltmc.quilt-loader"):
            self.loader(uid)
            result = self.check()
            a, b = result[self.ids["alpha.jar"]], result[self.ids["beta.jar"]]
            self.assertEqual((a["source"], a["project"], a["release"], a["number"]),
                             ("modrinth", "Project1", "Release1", "1.1"))
            self.assertEqual((b["source"], b["project"], b["release"]), ("curseforge", "123", "456"))
            self.assertEqual(self.check("modrinth"), result)  # No unresolved files.
        self.https.assert_not_called()
        self.assertEqual(before, snapshot())

    def test_stale_duplicate_link_and_budget(self):
        self.a.write_bytes(b"changed")
        (self.mods / "other.jar").symlink_to(self.b)
        result = self.check()
        self.assertEqual(len(result), 2)
        self.assertEqual(result[self.ids["alpha.jar"]]["state"], "stale")
        self.assertEqual(result[self.ids["beta.jar"]]["state"], "unknown")
        (self.index / "duplicate.pw.toml").write_text(self.mr.read_text())
        self.assertEqual(self.check()[self.ids["alpha.jar"]]["state"], "ambiguous")
        self.index.rename(self.instance / "old")
        self.index.symlink_to(self.instance / "old", target_is_directory=True)
        self.assertEqual(self.check()[self.ids["alpha.jar"]]["state"], "unknown")
        with patch.object(runtimes, "MAX_TOTAL", 10):
            q = self.request("modrinth")
            q["ids"] = [self.ids["beta.jar"]]  # The first JAR still counts towards the budget.
            self.assertEqual(workshop.handle(self.host, q)["matches"][0]["state"], "skipped")
        with patch.object(runtimes, "MAX_JAR", 4):
            self.assertTrue(all(m["state"] == "skipped" for m in self.check("modrinth").values()))
        self.https.assert_not_called()

    def test_reject_bad_request_and_changed_snapshot_before_network(self):
        q = self.request("modrinth")
        for changes in (dict(confirm=False), dict(instance="../secret"), dict(source="url"), dict(ids=[]),
                        dict(ids=["alpha.jar"]), dict(ids=q["ids"]*26), dict(hashes=["a"*128]), dict(source="curseforge")):
            with self.assertRaises(ValueError):
                workshop.handle(self.host, dict(q, **changes))
        self.b.write_bytes(b"changed since listing")
        with self.assertRaisesRegex(ValueError, "changed"):
            workshop.handle(self.host, q)
        self.https.assert_not_called()

    def test_modrinth_lookup_sends_only_unknown_hashes(self):
        raw = self.b.read_bytes()
        (self.mods / "copy.jar").write_bytes(raw)
        file = dict(filename="published.jar", size=len(raw), hashes=hashes(raw), primary=False)
        digest = file["hashes"]["sha512"]
        row = dict(id="Release2", project_id="Project2", status="listed", version_number="2", files=[file])
        self.respond({digest: row})
        result = self.check("modrinth")
        self.assertEqual(result[self.ids["alpha.jar"]]["via"], "prism")
        for name in ("copy.jar", "beta.jar"):
            self.assertEqual(result[self.ids[name]]["release"], "Release2")
        self.assertEqual(self.https.call_args.args[0], "api.modrinth.com")
        call = self.https.return_value.request.call_args
        self.assertEqual(call.args, ("POST", "/v2/version_files"))
        self.assertNotIn("x-api-key", call.kwargs["headers"])
        self.assertEqual(json.loads(call.kwargs["body"]), {"algorithm": "sha512", "hashes": [digest]})
        self.assertNotIn("archived", result[self.ids["beta.jar"]])
        self.respond({digest: dict(row, status="archived")})
        archived = self.check("modrinth")[self.ids["beta.jar"]]
        self.assertEqual((archived["state"], archived["release"], archived["archived"]), ("matched", "Release2", True))
        for status in ("draft", "unlisted", "scheduled", "unknown"):
            self.respond({digest: dict(row, status=status)})
            self.assertEqual(self.check("modrinth")[self.ids["beta.jar"]]["state"], "unknown")
        for change in (dict(size=1), dict(hashes=hashes(b"other")), dict(filename="pack.mrpack")):
            self.respond({digest: dict(row, files=[dict(file, **change)])})
            self.assertEqual(self.check("modrinth")[self.ids["beta.jar"]]["state"], "unknown")
        self.respond({digest: dict(row, files=[file, file])})
        self.assertEqual(self.check("modrinth")[self.ids["beta.jar"]]["state"], "ambiguous")

    def test_curseforge_exact_fingerprint_plus_checksum_and_no_key_echo(self):
        key = "synthetic-key-for-tests"
        mod_sources._KEY = key
        raw = self.b.read_bytes()
        file = dict(id=555, modId=456, gameId=432, isAvailable=True, fileStatus=4, fileName="published.jar",
                    fileFingerprint=2788266382, fileLength=len(raw), displayName="Two",
                    hashes=[dict(algo=1, value=hashes(raw)["sha1"])])
        exact = dict(id=456, file=file)
        self.respond(dict(data=dict(exactMatches=[exact])))
        result = self.check("curseforge")
        self.assertEqual(result[self.ids["beta.jar"]]["release"], "555")
        self.assertEqual(self.https.call_args.args[0], "api.curseforge.com")
        call = self.https.return_value.request.call_args
        self.assertEqual(call.args, ("POST", "/v1/fingerprints/432"))
        self.assertEqual(call.kwargs["headers"]["x-api-key"], key)
        self.assertEqual(json.loads(call.kwargs["body"]), {"fingerprints": [2788266382]})
        self.assertNotIn(key, str(result))
        for change in (dict(fileFingerprint=1), dict(fileLength=1), dict(gameId=123),
                       dict(hashes=[dict(algo=1, value="a"*40)]), dict(hashes=[])):
            self.respond(dict(data=dict(exactMatches=[dict(exact, file=dict(file, **change))],
                                        partialMatches=[exact])))
            self.assertEqual(self.check("curseforge")[self.ids["beta.jar"]]["state"], "unknown")
        self.respond(dict(data=dict(exactMatches=[exact, exact])))
        self.assertEqual(self.check("curseforge")[self.ids["beta.jar"]]["state"], "ambiguous")
        self.respond(dict(data=dict(exactMatches=[dict(exact, file=dict(file, displayName=key))])))
        with self.assertRaisesRegex(ValueError, "incomplete"):
            self.check("curseforge")
        response = json.dumps(dict(data=dict(exactMatches=[dict(exact, file=dict(file, displayName=key))])))
        with patch.object(mod_sources, "_cf_read", return_value=response.replace("synthetic", r"\u0073ynthetic").encode()):
            with self.assertRaisesRegex(ValueError, "incomplete"):
                self.check("curseforge")

    def test_provider_failure_and_change_during_lookup(self):
        for status in (302, 403, 429, 500):
            self.respond({"private": str(self.mods)}, status)
            with self.assertRaisesRegex(ValueError, "incomplete") as err:
                self.check("modrinth")
            self.assertNotIn(str(self.mods), str(err.exception))
        self.respond({})
        self.https.return_value.request.side_effect = lambda *a, **kw: self.b.write_bytes(b"replaced")
        with self.assertRaisesRegex(ValueError, "changed"):
            self.check("modrinth")

    def test_fingerprint_vectors_including_chunk_boundary(self):
        for data, expected in ((b"hello", 2788266382), (b"h el\tlo\r\n", 2788266382), (b"hello!", 1699130272),
                               (b"hello!!", 2965434741), (b"hello!!!", 1857649207), (b"a"*1048577, 3252030658)):
            size = len(data.translate(None, b" \n\r\t"))
            self.assertEqual(installed_mods._fingerprint(io.BytesIO(data), len(data), size), expected)

    def test_descriptor_fallback_including_disabled_multiple_mods_and_loaders(self):
        with zipfile.ZipFile(self.b, "w", compression=zipfile.ZIP_DEFLATED) as jar:
            jar.writestr("fabric.mod.json", json.dumps(dict(id="example", name="Example\u202e\n Mod",
                                                        version="1", project_id="FakeProject")))
            jar.writestr("quilt.mod.json", '{"quilt_loader":{"id":"quilt","metadata":{"name":"Quilt mod"},"version":"2"}}')
            jar.writestr("META-INF/mods.toml", '''modLoader="javafml"
[[mods]]
modId = "one"
displayName = 'First' # comment
version = "1.5"
description = """
[[mods]]
modId = "decoy"
"""
[[mods]]
modId = "two"
version = "${file.jarVersion}"
[[dependencies.two]]
modId = "required"''')
            jar.writestr("META-INF/neoforge.mods.toml", "[[mods]]\nmodId = 'neo'\nversion = '3'\n")
            jar.writestr("mcmod.info", '{"modList":[{"modid":"A","name":"Legacy"},{"modid":"B","version":"1.2"}]}')
        original = self.b.read_bytes()
        result = self.check()
        row = result[self.ids["beta.jar"]]
        self.assertEqual(set(row), {"state", "id", "descriptors"})
        self.assertEqual(row["state"], "unknown")
        self.assertEqual([(d["loader"], d["modId"], d["name"], d["version"]) for d in row["descriptors"]], [
            ("Fabric", "example", "Example Mod", "1"), ("Quilt", "quilt", "Quilt mod", "2"),
            ("Forge", "one", "First", "1.5"), ("Forge", "two", "two", ""), ("NeoForge", "neo", "neo", "3"),
            ("Legacy Forge", "A", "Legacy", ""), ("Legacy Forge", "B", "B", "1.2")])
        self.assertEqual(original, self.b.read_bytes())
        self.https.assert_not_called()
        self.respond({})
        self.assertEqual(self.check("modrinth")[self.ids["beta.jar"]]["state"], "unknown")
        payload = self.https.return_value.request.call_args.kwargs["body"]
        self.assertEqual(json.loads(payload), {"algorithm": "sha512", "hashes": [hashes(original)["sha512"]]})

    def test_invalid_descriptors_are_ignored_independently(self):
        with zipfile.ZipFile(self.a, "w", compression=zipfile.ZIP_DEFLATED) as jar:
            jar.writestr("nested/fabric.mod.json", '{"id":"nested"}')
            jar.writestr("fabric.mod.json", '{"id":"duplicate"}')
            with self.assertWarns(UserWarning):
                jar.writestr("fabric.mod.json", '{"id":"again"}')
            jar.writestr("quilt.mod.json", '{"quilt_loader":{"id":"large"}}' + " "*(128<<10))
            jar.writestr("META-INF/mods.toml", "[[mods]]\nmodId = 'bad'\nmodId = 'again'")
            link = zipfile.ZipInfo("META-INF/neoforge.mods.toml")
            link.external_attr = 0o120777 << 16
            jar.writestr(link, "[[mods]]\nmodId = 'link'")
            jar.writestr("mcmod.info", json.dumps([{"modid": "../bad"}, {"modid": 123}] +
                [dict(modid=f"real{i}", name="x"*500) for i in range(20)]))
        result = self.check()[self.ids["alpha.jar"]]
        self.assertEqual(result["state"], "stale")
        self.assertEqual([d["modId"] for d in result["descriptors"]], [f"real{i}" for i in range(16)])
        self.assertEqual(result["descriptors"][0]["name"], "x"*100)
        self.https.assert_not_called()
