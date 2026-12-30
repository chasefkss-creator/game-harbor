"""Bulk update review and apply against a synthetic Modrinth and a throwaway Prism tree."""
import hashlib
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import catalog
import custom_packs
import mod_library
import mod_sources
import mod_updates
import prism
import runtimes
import workshop

GAME = "26.3"


def jar(mod_id, version, depends=None, **meta):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w") as z:
        z.writestr("fabric.mod.json", json.dumps(
            dict(id=mod_id, version=version, depends={"minecraft": GAME, **(depends or {})}, **meta)))
    return data.getvalue()


def digest(data, kind="sha512"):
    return hashlib.new(kind, data).hexdigest()


class Updates(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.host = SimpleNamespace(root=root / "host")
        self.enterContext(patch.object(prism, "INSTANCES", root / "instances"))
        self.enterContext(patch.object(mod_library, "PLANS", {}))
        self.enterContext(patch.object(mod_updates, "CHECKS", {}))
        self.enterContext(patch.object(mod_sources, "_KEY", ""))
        self.enterContext(patch("socket.socket", side_effect=AssertionError("offline only")))
        self.enterContext(patch.object(prism, "_idle"))
        self.enterContext(patch.object(prism.shutil, "disk_usage", return_value=SimpleNamespace(free=2**38)))
        self.original = prism.INSTANCES / "Starter"
        self.mods = self.original / "minecraft/mods"
        (self.mods / ".index").mkdir(parents=True)
        (self.original / "instance.cfg").write_text("[General]\nname=Private name\nnotes=private\n")
        self.loader("net.fabricmc.fabric-loader")
        self.releases, self.files, self.sent = {}, {}, []
        # project, release, channel, month, mod ID
        self.publish("AlphaMod", "AlphaR01", "release", 1, "alpha")
        self.publish("AlphaMod", "AlphaR02", "release", 5, "alpha")
        self.publish("AlphaMod", "AlphaR03", "beta", 6, "alpha")
        self.publish("LibrMod1", "LibrRe01", "release", 1, "lib")
        self.publish("LibrMod1", "LibrRe02", "release", 3, "lib")
        self.publish("LibrMod1", "LibrRe03", "release", 7, "lib")
        self.publish("ExtraMod", "ExtraR01", "release", 2, "extra")
        self.depend("AlphaR02", ("LibrMod1", "LibrRe02"), ("ExtraMod", None))
        self.install("AlphaR01")
        self.install("LibrRe01")
        (self.mods / "private.jar").write_bytes(jar("private", "1"))
        (self.mods / "off.jar.disabled").write_bytes(jar("off", "1"))
        self.enterContext(patch.object(catalog, "_api", side_effect=self.api))
        self.enterContext(patch.object(catalog, "_read", side_effect=self.read))
        self.checked = ""

    def loader(self, uid):
        (self.original / "mmc-pack.json").write_text(json.dumps(dict(components=[
            dict(uid="net.minecraft", version=GAME), dict(uid=uid, version="0.20.1")])))

    def publish(self, project, release, channel, month, mod_id, loaders=("fabric",), games=(GAME,), **meta):
        data = jar(mod_id, meta.pop("version", release), **meta)
        name = release + ".jar"
        self.files[release] = data
        self.releases[release] = dict(
            id=release, project_id=project, name=release, version_number=release, version_type=channel,
            status="listed", date_published=f"2026-{month:02}-01T00:00:00Z", loaders=list(loaders),
            game_versions=list(games), dependencies=[], environment="client_and_server",
            files=[dict(primary=True, filename=name, size=len(data),
                        url=f"https://cdn.modrinth.com/data/{project}/versions/{release}/{name}",
                        hashes=dict(sha1=digest(data, "sha1"), sha512=digest(data)))])

    def depend(self, release, *wanted):
        self.releases[release]["dependencies"] = [
            dict(dependency_type="required", project_id=p, version_id=v) for p, v in wanted]

    def install(self, release):
        row, data = self.releases[release], self.files[release]
        (self.mods / (release + ".jar")).write_bytes(data)
        (self.mods / ".index" / (release + ".pw.toml")).write_text(
            f'filename = "{release}.jar"\nname = "{row["project_id"]}"\n[download]\nhash-format = "sha512"\n'
            f'hash = "{digest(data)}"\nmode = "url"\nurl = "{row["files"][0]["url"]}"\n'
            f'[update.modrinth]\nmod-id = "{row["project_id"]}"\nversion = "{release}"\n')

    def api(self, path, **params):
        kind, key, *rest = path.split("/")
        self.assertIn((kind, rest), (("version", []), ("project", []), ("project", ["version"])))
        if kind == "version":
            return self.releases[key]
        if rest:
            return [v for v in self.releases.values() if v["project_id"] == key
                    and set(v["loaders"]) & set(json.loads(params["loaders"]))
                    and set(v["game_versions"]) & set(json.loads(params["game_versions"]))]
        return dict(id=key, slug=key.lower(), title=key, status="approved", project_type="mod")

    def read(self, host, path, limit, *, sink=None, timeout=8, hashes=None, filters=None):
        if sink is not None:
            sink.write(self.files[path.split("/")[4]])
            return b""
        self.assertEqual(path, "/v2/version_files" if filters is None else "/v2/version_files/update")
        self.sent.append((path, hashes, filters))
        owner = {digest(data): release for release, data in self.files.items()}
        found = {}
        for value in hashes:
            if value not in owner:
                continue
            row = self.releases[owner[value]]
            if filters is not None:
                choices = [v for v in self.releases.values() if v["project_id"] == row["project_id"]
                           and v["version_type"] in filters["version_types"]
                           and set(v["loaders"]) & set(filters["loaders"])
                           and set(v["game_versions"]) & set(filters["game_versions"])]
                if not choices:
                    continue
                row = max(choices, key=lambda v: v["date_published"])
            found[value] = row
        return json.dumps(found).encode()

    def profile(self):
        return workshop.handle(self.host, None)["instances"][0]

    def call(self, action, **fields):
        body = dict(action=action, instance="Starter", confirm=True)
        if action != "updatecopy":
            body["revision"] = self.profile()["inventoryRevision"]
        if action == "updateplan":
            body["check"] = self.checked
        body.update(fields)
        return workshop.handle(self.host, body)

    def check(self):
        profile = self.profile()
        self.ids = {m["file"]: m["id"] for m in profile["mods"]}
        result = self.call("updates", ids=[m["id"] for m in profile["mods"] if m["enabled"]])
        self.checked = result["check"]
        return result, {m["id"]: m for m in result["updates"]}

    def snapshot(self, folder):
        return {str(f.relative_to(folder)): f.read_bytes() for f in folder.rglob("*") if f.is_file()}

    def test_check_respects_channels_and_sends_only_hashes(self):
        before = self.snapshot(self.original)
        result, rows = self.check()
        self.assertTrue(result["apply"])
        alpha = rows[self.ids["AlphaR01.jar"]]
        self.assertEqual((alpha["state"], alpha["number"], alpha["to"]), ("update", "AlphaR01", "AlphaR02"))  # Not the beta.
        self.assertEqual(rows[self.ids["LibrRe01.jar"]]["to"], "LibrRe03")
        self.assertEqual(rows[self.ids["private.jar"]]["state"], "unknown")
        current = [path for path, _, filters in self.sent if filters is None]
        self.assertEqual(current, ["/v2/version_files"])
        _, hashes, filters = self.sent[-1]
        self.assertEqual(filters, dict(loaders=["fabric"], game_versions=[GAME], version_types=["release"]))
        off = digest((self.mods / "off.jar.disabled").read_bytes())
        self.assertTrue(all(off not in sent for _, sent, _ in self.sent))
        self.assertEqual(before, self.snapshot(self.original))

    def test_apply_replaces_jars_in_a_copy_with_pins_and_new_dependencies(self):
        self.check()
        before = self.snapshot(self.original)
        # Selecting both still honours the exact library version Alpha asks for.
        review = self.call("updateplan", ids=[self.ids["AlphaR01.jar"], self.ids["LibrRe01.jar"]])
        chosen = {m["file"]: (m["old"], m["why"]) for m in review["mods"]}
        self.assertEqual(chosen, {"AlphaR02.jar": ("AlphaR01.jar", ""), "LibrRe02.jar": ("LibrRe01.jar", "Needed by AlphaMod"),
                                  "ExtraR01.jar": ("", "New, needed by AlphaMod")})
        self.assertTrue(review["plan"])
        self.assertIn("Worlds", review["message"])
        made = self.call("updatecopy", plan=review["plan"], name="Updated")
        copy = prism.INSTANCES / made["instance"] / "minecraft/mods"
        self.assertEqual(sorted(p.name for p in copy.glob("*.jar*")),
                         ["AlphaR02.jar", "ExtraR01.jar", "LibrRe02.jar", "private.jar"])
        records = "".join(p.read_text() for p in (copy / ".index").iterdir())
        self.assertNotIn("AlphaR01.jar", records)
        self.assertNotIn("LibrRe01.jar", records)
        self.assertIn("AlphaR02.jar", records)
        self.assertEqual(before, self.snapshot(self.original))
        with self.assertRaisesRegex(ValueError, "expired"):  # Each approval works once.
            self.call("updatecopy", plan=review["plan"], name="Again")

    def test_update_copy_carries_settings_but_not_links_or_oversized_files(self):
        game = self.original / "minecraft"
        (game / "config/iris").mkdir(parents=True)
        (game / "saves/World").mkdir(parents=True)
        (game / "resourcepacks").mkdir()
        (game / "options.txt").write_text("fov:1.0")
        (game / "config/sodium.json").write_text("{}")
        (game / "config/iris/shader.properties").write_text("on")
        (game / "saves/World/level.dat").write_text("world")
        (game / "resourcepacks/Night.zip").write_text("pack")
        (game / "config/linked").symlink_to(game / "saves", target_is_directory=True)
        (game / "config/huge.bin").write_bytes(b"x" * 100)
        before = self.snapshot(self.original)
        self.check()
        review = self.call("updateplan", ids=[self.ids["AlphaR01.jar"]])
        self.assertIn("mod settings and game options", review["message"])
        with patch.object(prism, "SETTINGS_FILE", 50):
            made = self.call("updatecopy", plan=review["plan"], name="Updated")
        self.assertEqual(made["skipped"], 2)
        copy = prism.INSTANCES / "Updated/minecraft"
        carried = {name: data for name, data in self.snapshot(copy).items() if not name.startswith("mods/")}
        self.assertEqual(carried, {"options.txt": b"fov:1.0", "config/sodium.json": b"{}",
                                   "config/iris/shader.properties": b"on"})
        self.assertEqual(before, self.snapshot(self.original))

    def test_settings_stop_at_the_total_limit_and_refuse_a_linked_folder(self):
        game = self.original / "minecraft"
        (game / "config").mkdir()
        (game / "config/a.txt").write_text("12345")
        (game / "config/b.txt").write_text("12345")
        with patch.object(prism, "SETTINGS_BYTES", 8):
            self.assertEqual(prism._copy_settings(game, self.original.parent / "one"), 1)
        (game / "config").rename(game / "elsewhere")
        (game / "config").symlink_to(game / "elsewhere", target_is_directory=True)
        self.assertEqual(prism._copy_settings(game, self.original.parent / "two"), 1)
        self.assertEqual(list((self.original.parent / "two").iterdir()), [])

    def test_selecting_one_update_also_moves_its_pinned_library(self):
        self.check()
        review = self.call("updateplan", ids=[self.ids["AlphaR01.jar"]])
        self.assertEqual(sorted(m["file"] for m in review["mods"]), ["AlphaR02.jar", "ExtraR01.jar", "LibrRe02.jar"])
        self.depend("AlphaR02", ("LibrMod1", "LibrRe01"))  # Already installed: nothing else to download.
        review = self.call("updateplan", ids=[self.ids["AlphaR01.jar"], self.ids["LibrRe01.jar"]])
        self.assertEqual([m["file"] for m in review["mods"]], ["AlphaR02.jar"])
        self.assertIn("LibrMod1 stays as it is, because AlphaMod needs that version.", review["message"])

    def test_conflicting_pins_and_bad_requests(self):
        self.publish("OtherMod", "OtherR01", "release", 1, "other")
        self.publish("OtherMod", "OtherR02", "release", 5, "other")
        self.depend("OtherR02", ("LibrMod1", "LibrRe03"))
        self.install("OtherR01")
        self.check()
        both = [self.ids["AlphaR01.jar"], self.ids["OtherR01.jar"]]
        with self.assertRaisesRegex(ValueError, "different versions"):
            self.call("updateplan", ids=both)
        for fields in (dict(ids=[]), dict(ids=[self.ids["private.jar"]]), dict(ids=["AlphaR01.jar"]),
                       dict(ids=both, confirm=False), dict(ids=both, revision="0" * 64), dict(ids=both, extra=1)):
            with self.assertRaises(ValueError):
                self.call("updateplan", **fields)
        calls = len(self.sent)
        with self.assertRaises(ValueError):
            self.call("updates", ids=[self.ids["off.jar"]])  # Disabled mods are never looked up.
        self.assertEqual(calls, len(self.sent))
        review = self.call("updateplan", ids=[self.ids["AlphaR01.jar"]])
        (self.mods / "private.jar").write_bytes(jar("private", "2"))
        with self.assertRaisesRegex(ValueError, "changed|expired"):
            self.call("updatecopy", plan=review["plan"], name="Stale")
        self.assertEqual([p.name for p in prism.INSTANCES.iterdir()], ["Starter"])

    def test_other_loaders_check_only_and_provider_failures_stay_private(self):
        for row in self.releases.values():
            row["loaders"] = ["fabric", "forge"]
        self.loader("net.minecraftforge")
        result, rows = self.check()
        self.assertFalse(result["apply"])
        self.assertEqual(rows[self.ids["AlphaR01.jar"]]["state"], "update")
        self.assertEqual(self.sent[-1][2]["loaders"], ["forge"])
        with self.assertRaisesRegex(ValueError, "Fabric instances only"):
            self.call("updateplan", ids=[self.ids["AlphaR01.jar"]])
        with patch.object(catalog, "_read", return_value=b'{"surprise": 1}'):
            with self.assertRaisesRegex(ValueError, "update check") as failure:
                self.check()
        self.assertNotIn(str(self.mods), str(failure.exception))

    def refused(self, pattern, call, *args, **fields):
        before = self.snapshot(self.original)
        with self.assertRaisesRegex(ValueError, pattern):
            call(*args, **fields)
        self.assertEqual(sorted(p.name for p in prism.INSTANCES.iterdir()), ["Starter"])
        self.assertEqual(before, self.snapshot(self.original))

    def review(self, *files):
        self.check()
        return self.call("updateplan", ids=[self.ids[f] for f in files or ["AlphaR01.jar"]])

    def copy(self, review, name="Updated"):
        return self.call("updatecopy", plan=review["plan"], name=name)

    def test_an_interrupted_copy_is_not_an_instance(self):
        (self.original / "minecraft/options.txt").write_text("fov:1.0")
        review = self.review()
        stages = []

        def interrupted(source, destination):
            stages.append(sorted(p.name for p in destination.parent.iterdir()))
            raise KeyboardInterrupt

        with patch.object(prism, "_copy_settings", side_effect=interrupted), self.assertRaises(KeyboardInterrupt):
            self.copy(review)
        self.assertNotIn("instance.cfg", stages[0])

    def test_files_changed_after_verification_are_not_published(self):
        real = prism._copy_mods
        for change in (lambda path: (path / "AlphaR02.jar").write_bytes(b"swapped"),
                       lambda path: (path / "extra-file.jar").write_bytes(jar("sneaky", "1"))):
            def tampered(source, destination):
                if prism.INSTANCES not in source.parents:  # The verified downloads, not the original.
                    change(source)
                real(source, destination)

            review = self.review()
            with patch.object(prism, "_copy_mods", side_effect=tampered):
                self.refused("discarded", self.copy, review)

    def test_each_check_keeps_its_own_results(self):
        self.check()
        first = self.checked
        self.loader("net.fabricmc.fabric-loader")
        self.check()
        self.assertNotEqual(first, self.checked)
        ids = [self.ids["AlphaR01.jar"]]
        for bad in ("", "0" * 32, None):
            self.refused("expired", self.call, "updateplan", ids=ids, check=bad)
        # Checking a mod again replaces what an earlier answer said about it.
        with patch.object(mod_updates, "_modrinth", return_value={}):
            self.call("updates", ids=ids, check=self.checked)
        self.refused("available updates", self.call, "updateplan", ids=ids)

    def test_obsolete_requirements_are_dropped_and_prereleases_are_shown(self):
        # The library's newest release needs something the pinned one doesn't.
        self.depend("LibrRe03", ("ExtraMod", None), ("GoneMod1", "GoneRe01"))
        self.publish("GoneMod1", "GoneRe01", "release", 1, "gone")
        self.depend("AlphaR02", ("LibrMod1", "LibrRe02"))
        review = self.review("AlphaR01.jar", "LibrRe01.jar")
        self.assertEqual(sorted(m["file"] for m in review["mods"]), ["AlphaR02.jar", "LibrRe02.jar"])
        self.publish("LibrMod1", "LibrBeta", "beta", 4, "lib")
        self.depend("AlphaR02", ("LibrMod1", "LibrBeta"))
        kinds = {m["file"]: m["type"] for m in self.review()["mods"]}
        self.assertEqual(kinds, {"AlphaR02.jar": "release", "LibrBeta.jar": "beta"})

    def test_a_release_that_turned_into_a_beta_needs_a_new_check(self):
        self.check()
        self.releases["AlphaR02"]["version_type"] = "beta"
        self.refused("expired", self.call, "updateplan", ids=[self.ids["AlphaR01.jar"]])

    def test_mod_version_conflicts_stop_the_copy(self):
        for number, meta in enumerate((dict(depends={"private": ">=2"}), dict(breaks={"private": "<2"}),
                                       dict(depends={"fabricloader": ">=0.21"}))):
            with self.subTest(meta):
                self.publish("ExtraMod", "ExtraR01", "release", 2, "extra", **meta)
                self.refused("doesn’t work with", self.copy, self.review(), f"Updated {number}")
        # Rules that can't be judged here, or about mods that aren't listed, are left to Fabric.
        self.publish("ExtraMod", "ExtraR01", "release", 2, "extra",
                     depends={"private": ">=2.0.0-beta", "bundled": ">=5"}, breaks={"private": "1.x-pre"})
        self.copy(self.review())

    def test_provider_identity_must_match_the_installed_file(self):
        real = self.read

        def lying(change):
            def read(*args, **kwargs):
                page = json.loads(real(*args, **kwargs) or b"{}")
                change(page, kwargs.get("filters"))
                return json.dumps(page).encode()
            return read

        def other_file(page, filters):
            if filters is None:
                for key in page:
                    page[key] = self.releases["ExtraR01"]

        def not_primary(page, filters):
            if filters is None:
                for key, row in page.items():
                    page[key] = dict(row, files=[dict(row["files"][0], hashes=dict(sha512="0" * 128)),
                                                 dict(row["files"][0], primary=False)])

        def wrong_game(page, filters):
            if filters is not None:
                for key, row in page.items():
                    page[key] = dict(row, game_versions=["1.0"])

        with patch.object(catalog, "_read", side_effect=lying(other_file)):
            self.refused("update check", self.check)
        for change in (not_primary, wrong_game):
            with patch.object(catalog, "_read", side_effect=lying(change)):
                _, rows = self.check()
            self.assertEqual(rows[self.ids["AlphaR01.jar"]]["state"], "unchecked")

    def test_an_update_may_not_change_which_mod_a_file_is(self):
        self.publish("AlphaMod", "AlphaR02", "release", 5, "renamed")
        self.refused("different mod", self.copy, self.review())

    def test_two_files_of_one_project_are_left_alone(self):
        self.publish("AlphaMod", "AlphaR00", "release", 1, "alphaold")
        self.install("AlphaR00")
        self.refused("Two installed files", self.review)

    def test_locked_mods_are_never_replaced(self):
        record = self.mods / ".index/LibrRe01.pw.toml"
        record.write_text("x-prismlauncher-lock-update = true\n" + record.read_text())
        _, rows = self.check()
        self.assertEqual(rows[self.ids["LibrRe01.jar"]]["state"], "locked")
        self.refused("available updates", self.call, "updateplan", ids=[self.ids["LibrRe01.jar"]])
        self.refused("locked in Prism", self.call, "updateplan", ids=[self.ids["AlphaR01.jar"]])

    def test_a_change_during_review_is_refused(self):
        self.check()
        real = mod_updates._resolve

        def changes(*args):
            (self.mods / "LibrRe01.jar").rename(self.mods / "LibrRe01.jar.disabled")
            return real(*args)

        ids = [self.ids["AlphaR01.jar"]]
        with patch.object(mod_updates, "_resolve", side_effect=changes), self.assertRaises(ValueError):
            self.call("updateplan", ids=ids)
        self.assertEqual(mod_library.PLANS, {})

    def test_approvals_only_work_for_what_was_reviewed(self):
        review = self.review()
        with self.assertRaisesRegex(ValueError, "expired"):
            revision = custom_packs._inspect("Starter", {})[0]["revision"]
            mod_library.handle(self.host, dict(action="add", instance="Starter", plan=review["plan"], name="As an add", confirm=True,
                                               revision=revision))
        with patch.object(custom_packs, "_inspect", side_effect=AssertionError("too early")):
            self.refused("expired", self.call, "updatecopy", plan="0" * 64, name="Updated")
        with mod_updates.WORK:
            self.refused("current update step", self.copy, review)

    def test_one_size_budget_covers_the_whole_profile(self):
        smallest = min(p.stat().st_size for p in self.mods.glob("*.jar"))
        with patch.object(runtimes, "MAX_TOTAL", smallest):
            _, rows = self.check()
        self.assertEqual(sum(r["state"] == "skipped" for r in rows.values()), 2)

    def test_settings_stop_reading_at_the_item_limit_and_report_real_errors(self):
        game = self.original / "minecraft"
        (game / "config").mkdir()
        for number in range(6):
            (game / f"config/{number}.txt").write_text("x")
        with patch.object(prism, "SETTINGS_ITEMS", 3):
            self.assertEqual(prism._copy_settings(game, self.original.parent / "one"), 1)
        self.assertEqual(len(list((self.original.parent / "one/config").iterdir())), 3)

    def test_curseforge_compares_against_the_exact_installed_file(self):
        match = dict(project="100", release="7", number="seven")

        def row(release, kind, month):
            return dict(release=release, number="n" + release, type=kind, published=f"2026-{month:02}-01T00:00:00Z")

        def ask(rows, old="release"):
            with patch.object(mod_sources, "resolve", return_value=row("7", old, 5)), \
                    patch.object(mod_sources, "versions", return_value=dict(versions=rows)):
                answer = mod_updates._curseforge(match, GAME)
            return answer and (answer[1]["state"], answer[0]["target"])

        # A higher file number uploaded earlier, and a beta, are not updates of a release.
        self.assertEqual(ask([row("9", "release", 4), row("8", "beta", 6)]), ("current", None))
        self.assertEqual(ask([row("6", "release", 6)]), ("update", "6"))
        self.assertEqual(ask([row("8", "beta", 6)], "beta"), ("update", "8"))
        self.assertIsNone(ask([row(str(n), "beta", 6) for n in range(100, 150)]))  # More may follow.
        with patch.object(mod_sources, "resolve", side_effect=ValueError("gone")):
            self.assertIsNone(mod_updates._curseforge(match, GAME))


if __name__ == "__main__":
    unittest.main()
