"""Synthetic provider records and HTTPS transports. Never contact a catalog."""
import io
import json
import unittest
from unittest.mock import patch, MagicMock
from urllib.parse import parse_qs, urlsplit

import mod_sources as api


MR, CF, GAME = "modrinth", "curseforge", "26.3"
KEY = "synthetic-key-for-tests-only"
DATE = "2026-09-01T04:45:00Z"
MR_URL = "https://cdn.modrinth.com/data/Project1/versions/Release1/My%20Mod%2B1.jar"
CF_URL = "https://edge.forgecdn.net/files/1234/56/My%20Mod%2B1.jar"


class Sources(unittest.TestCase):
    def test_unidentified_file_is_not_a_required_project(self):
        dep = dict(dependency_type="incompatible", file_name="old.jar", project_id=None, version_id=None)
        self.assertEqual(api._relations("modrinth", dict(dependencies=[dep])), ([], []))
        with self.assertRaises(ValueError):
            api._relations("modrinth", dict(dependencies=[dict(dep, dependency_type="required")]))

    def setUp(self):
        self.enterContext(patch("socket.socket", side_effect=AssertionError("offline only")))
        self.enterContext(patch.object(api, "_KEY", KEY))
        self.mod = dict(id="Project1", project_id="Project1", slug="my-mod", project_type="mod",
                        title="A mod", description="Description", author="Test", status="approved",
                        versions=[GAME], categories=["fabric"])
        self.file = dict(filename="My Mod+1.jar", size=3, primary=True, url=MR_URL,
                         hashes=dict(sha1="AB" * 20, sha512="AB" * 64))
        self.release = dict(id="Release1", project_id="Project1", version_number="1", name="One",
                            version_type="release", status="listed", loaders=["fabric"], files=[self.file],
                            date_published=DATE, game_versions=[GAME], environment="client_only",
                            dependencies=[dict(project_id="Lib00001", version_id=None, dependency_type="required"),
                                          dict(project_id="Lib00002", version_id="Release2", dependency_type="required"),
                                          dict(project_id="Lib00003", dependency_type="optional")])
        self.cf_mod = dict(id=112233, classId=6, gameId=432, name="A mod", slug="my-mod", summary="Hello",
                           status=4, isAvailable=True, authors=[dict(name="Someone")], allowModDistribution=True)
        self.cf_file = dict(id=1234056, modId=112233, gameId=432, isAvailable=True, fileStatus=4,
                            fileName="My Mod+1.jar", fileLength=3, downloadUrl=CF_URL, displayName="One",
                            gameVersions=[GAME, "Fabric"], releaseType=1, fileDate=DATE,
                            hashes=[dict(algo=1, value="AB" * 20), dict(algo=2, value="00" * 16)],
                            dependencies=[dict(modId=222222, relationType=3), dict(modId=333333, relationType=2)])

    def mr_resolve(self, info=None, row=None):
        with patch.object(api.catalog, "_api", side_effect=[info or self.mod, row or self.release]):
            return api.resolve(MR, GAME, "Project1", "Release1")

    def cf_resolve(self, info=None, row=None):
        with patch.object(api, "_cf", side_effect=[info or self.cf_mod, row or self.cf_file]):
            return api.resolve(CF, GAME, "112233", "1234056")

    def transport(self, raw=b"", status=200):
        response = MagicMock(status=status, length=len(raw))
        response.read1.side_effect = io.BytesIO(raw).read
        factory = self.enterContext(patch.object(api.http.client, "HTTPSConnection"))
        conn = factory.return_value
        conn.getresponse.return_value = response
        return factory, conn

    def test_input_validation_before_network(self):
        for source, game, query in [("unknown", GAME, ""), (MR, "", ""), (CF, "26.3?", ""),
                                    (MR, GAME, None), (CF, GAME, "a\nb")]:
            with self.assertRaises(ValueError):
                api.search(source, game, query)
        for source, project in [(CF, "0"), (CF, "2147483648"), (CF, "12/345"),
                                (MR, "../test"), (MR, None), (CF, True)]:
            with self.assertRaises(ValueError):
                api.versions(source, GAME, project)
            with self.assertRaises(ValueError):
                api.resolve(source, GAME, "Project1" if source == MR else "123", project)

    def test_search_filters_popular_and_short_queries(self):
        hits = [dict(self.mod, project_type="modpack"), dict(self.mod, categories=["forge"]),
                dict(self.mod, versions=["1.21.4"]), self.mod]
        with patch.object(api.catalog, "_api", return_value={"hits": hits}) as call:
            data = api.search(MR, GAME, "")
            self.assertEqual([r["project"] for r in data["results"]], ["Project1"])
            self.assertEqual(call.call_args.kwargs["index"], "downloads")
            self.assertIn(["versions:26.3"], json.loads(call.call_args.kwargs["facets"]))
            api.search(MR, GAME, "z" * 120)
            self.assertEqual(call.call_args.kwargs["query"], "z" * 60)
        with patch.object(api, "_cf", return_value=[dict(self.cf_mod, classId=4471), self.cf_mod]) as call:
            data = api.search(CF, GAME, "")
            self.assertEqual([r["project"] for r in data["results"]], ["112233"])
            self.assertEqual(call.call_args.kwargs["sortField"], 2)
            self.assertEqual(call.call_args.kwargs["modLoaderType"], 4)
            self.assertEqual(call.call_args.kwargs["gameVersion"], GAME)

    def test_keyless_requires_browser_without_contacting_any_host(self):
        with patch.object(api, "_KEY", ""), patch.object(api.http.client, "HTTPSConnection") as factory:
            data = api.search(CF, GAME, "A & B")
            self.assertIn("browser", data["message"])
            self.assertEqual(data["results"], [])
            parts = urlsplit(data["url"])
            self.assertEqual(parts.hostname, "www.curseforge.com")
            self.assertEqual(parse_qs(parts.query)["search"], ["A & B"])
            self.assertEqual(api.versions(CF, GAME, "112233")["versions"], [])
            with self.assertRaises(ValueError):
                api.resolve(CF, GAME, "112233", "1234056")
            factory.assert_not_called()

    def test_curseforge_key_stays_on_official_endpoints(self):
        raw = json.dumps(dict(data=[self.cf_mod])).encode()
        factory, conn = self.transport(raw)
        result = api.search(CF, GAME, "quality")
        self.assertEqual(len(result["results"]), 1)
        self.assertNotIn(KEY, repr(result))
        self.assertEqual(factory.call_args.args[0], "api.curseforge.com")
        args = conn.request.call_args
        self.assertIn("/v1/mods/search?", args.args[1])
        self.assertNotIn(KEY, args.args[1])
        self.assertEqual(args.kwargs["headers"]["x-api-key"], KEY)
        for host, path in [("api.curseforge.com.evil", "/v1/mods/search"), ("edge.forgecdn.net", "/v1/mods/"),
                           ("cdn.modrinth.com", "/files/demo"), ("api.curseforge.com", "/anything")]:
            with self.assertRaises(ValueError):
                api._cf_read(host, path, 100)
        factory.assert_called_once()

    def test_access_denied_redirects_and_error_bodies_are_private(self):
        for status in (401, 403, 302, 429, 500, 200):
            factory, conn = self.transport(json.dumps(dict(data=[dict(self.cf_mod, name=KEY)])).encode(), status)
            result = api.search(CF, GAME, "")
            self.assertEqual(result["results"], [])
            self.assertNotIn(KEY, repr(result))
            self.assertIn("browser", result["message"])
            factory.assert_called_once()
            conn.request.assert_called_once()
            conn.close.assert_called_once()

    def test_versions_sorted_newest_first_and_exact_matches(self):
        newer = dict(self.release, date_published="2026-09-01T04:30:00-02:00", version_type="beta")
        rows = [self.release, newer, dict(self.release, loaders=["quilt"]),
                dict(self.release, game_versions=["1.21"]), dict(self.release, status="unlisted")]
        with patch.object(api.catalog, "_api", side_effect=[self.mod, rows]):
            data = api.versions(MR, GAME, "Project1")
            self.assertEqual([r["type"] for r in data["versions"]], ["beta", "release"])
        with patch.object(api, "_cf", side_effect=[dict(self.cf_mod, allowModDistribution=False),
                                                   [self.cf_file, dict(self.cf_file, modId=9999)]]):
            row, = api.versions(CF, GAME, "112233")["versions"]
            self.assertTrue(row["manual"])
            self.assertEqual(row["type"], "release")
            self.assertEqual(row["url"], "https://www.curseforge.com/minecraft/mc-mods/my-mod/files/1234056")

    def test_modrinth_metadata_and_dependency_selection(self):
        item = self.mr_resolve()
        self.assertEqual(item["download"], MR_URL)
        self.assertEqual(item["file"], "My Mod+1.jar")
        self.assertEqual(item["sha1"], "ab" * 20)
        self.assertEqual(item["sha512"], "ab" * 64)
        self.assertEqual(item["side"], "client")
        self.assertEqual(item["dependencies"], [dict(project="Lib00001", release=""),
                                                dict(project="Lib00002", release="Release2")])
        self.assertEqual(self.mr_resolve(row=dict(self.release, environment="dedicated_server_only"))["side"], "server")
        for change in [dict(id="Project2"), dict(status="hidden"), dict(project_type="modpack")]:
            with self.assertRaises(ValueError):
                self.mr_resolve(info=dict(self.mod, **change))
        for change in [dict(project_id="Project2"), dict(id="Release2"), dict(loaders=["forge"]),
                       dict(game_versions=["26.3.1"]), dict(files=[self.file, self.file]),
                       dict(files=[dict(self.file, primary=1)]), dict(status="unlisted")]:
            with self.assertRaises(ValueError):
                self.mr_resolve(row=dict(self.release, **change))

    def test_primary_fallback_legacy_links_and_version_only_dependencies(self):
        no_primary = dict(self.release, files=[dict(self.file, primary=False)])
        self.assertEqual(self.mr_resolve(row=no_primary)["download"], MR_URL)
        legacy = dict(self.release, files=[dict(self.file, url=MR_URL.replace("Release1", "1"))])
        self.assertTrue(self.mr_resolve(row=legacy)["manual"])
        dep = dict(dependency_type="required", version_id="Release2", project_id=None)
        version = dict(self.release, dependencies=[dep])
        with patch.object(api.catalog, "_api", side_effect=[
                self.mod, version, [dict(id="Release2", project_id="Lib00002")]]) as call:
            item = api.resolve(MR, GAME, "Project1", "Release1")
            self.assertEqual(item["dependencies"], [dict(project="Lib00002", release="Release2")])
            self.assertEqual(call.call_args.args, ("versions",))
        with patch.object(api.catalog, "_api", side_effect=[
                self.mod, version, [dict(id="Release3", project_id="Lib00002")]]):
            with self.assertRaises(ValueError):
                api.resolve(MR, GAME, "Project1", "Release1")

    def test_manual_display_version_checks_decoded_filename(self):
        def resolve(url):
            row = dict(self.release, version_number="old+1", files=[dict(self.file, url=url)])
            return self.mr_resolve(row=row)
        url = MR_URL.replace("Release1", "old%2B1")
        for leaf in ("My%20Mod+1.jar", "My%20Mod%2B1.jar", "My%20Mod%2b1.jar"):
            item = resolve(url.rsplit("/", 1)[0] + "/" + leaf)
            self.assertTrue(item["manual"])
            self.assertEqual(item["download"], "")
            with self.assertRaises(ValueError):
                api.download(item, io.BytesIO())
        for bad in (url.replace("Project1", "Project2"), url.replace("old%2B1", "old%2B2"),
                    url.replace(".com/", ".com.evil/"), url.replace("My", "Other"),
                    url.replace("My", "%2E%2E%2FMy"), url.replace("My", "../My"),
                    url.replace("My", "%5cMy"), url.replace("%20", "%252f"),
                    url + "#fragment", url + "?query", url.replace("%20", "%ff")):
            with self.subTest(url=bad), self.assertRaises(ValueError):
                resolve(bad)

    def test_unsafe_modrinth_file_and_source_rejected(self):
        for change in [dict(filename="CON.jar"), dict(filename="../bad.jar"), dict(size=2**32),
                       dict(url=MR_URL + "#fragment"), dict(url=MR_URL.replace("Project1", "Project2")),
                       dict(url=MR_URL.replace("Release1", "Release2")), dict(url=MR_URL.replace(".com", ".com.evil")),
                       dict(url=MR_URL.replace("%20", "%2F")), dict(hashes=dict(sha1="0", sha512="a"*128))]:
            with self.assertRaises(ValueError):
                self.mr_resolve(row=dict(self.release, files=[dict(self.file, **change)]))

    def test_curseforge_rechecks_project_file_and_permissions(self):
        item = self.cf_resolve()
        self.assertEqual(item["download"], CF_URL)
        self.assertEqual(item["sha512"], "")
        self.assertEqual(item["sha1"], "ab"*20)
        self.assertEqual(item["dependencies"], [dict(project="222222", release="")])
        self.cf_file["dependencies"].append(dict(modId=999999, relationType=5))
        self.assertEqual(self.cf_resolve()["conflicts"], [dict(project="999999", release="")])
        for change in [dict(classId=4471), dict(gameId=1), dict(id=112234), dict(slug="bad/path"),
                       dict(status=9), dict(isAvailable=False)]:
            with self.assertRaises(ValueError):
                self.cf_resolve(info=dict(self.cf_mod, **change))
        for change in [dict(id=1234055), dict(modId=1), dict(isAvailable=False), dict(fileStatus=5),
                       dict(isEarlyAccessContent=True), dict(isServerPack=True), dict(gameVersions=[GAME, "Forge"]),
                       dict(gameVersions=["26.2", "Fabric"]), dict(fileName="bad\\name.jar")]:
            with self.assertRaises(ValueError):
                self.cf_resolve(row=dict(self.cf_file, **change))
        for flag in (False, None, 1):
            item = self.cf_resolve(info=dict(self.cf_mod, allowModDistribution=flag))
            self.assertTrue(item["manual"])
            self.assertEqual(item["download"], "")
        for change in [dict(downloadUrl=None), dict(downloadUrl=CF_URL.replace("/56/", "/57/")),
                       dict(downloadUrl=CF_URL.replace("edge.", "other.")), dict(downloadUrl=CF_URL + "?query"),
                       dict(hashes=[]), dict(hashes=[{"algo": 1, "value": "bad"}])]:
            item = self.cf_resolve(row=dict(self.cf_file, **change))
            self.assertTrue(item["manual"])
            self.assertEqual(item["download"], "")
            with self.assertRaises(ValueError):
                api.download(item, io.BytesIO())

    def test_stream_pinned_hosts_only_and_no_redirects(self):
        item = self.cf_resolve()
        factory, conn = self.transport(b"abc")
        buf = io.BytesIO()
        api.download(item, buf)
        self.assertEqual(buf.getvalue(), b"abc")
        self.assertEqual(factory.call_args.args[0], "edge.forgecdn.net")
        self.assertEqual(conn.request.call_args.kwargs["headers"]["x-api-key"], KEY)
        self.assertNotIn(KEY, conn.request.call_args.args[1])
        for addr in [MR_URL, CF_URL.replace("/56/", "/43/"), CF_URL.replace(".net", ".net.evil")]:
            with self.assertRaises(ValueError):
                api.download(dict(item, download=addr), io.BytesIO())
        factory.assert_called_once()
        for status, body in [(302, b""), (200, b"a"), (200, b"abcd")]:
            factory, conn = self.transport(body, status)
            with self.assertRaises(ValueError):
                api.download(item, io.BytesIO())
            conn.request.assert_called_once()
        item = self.mr_resolve()
        with patch.object(api.catalog, "_read", side_effect=lambda *a, **kw: kw["sink"].write(b"abc")) as get:
            buf = io.BytesIO()
            api.download(item, buf)
            self.assertEqual(buf.getvalue(), b"abc")
            self.assertEqual(get.call_args.args[:2], ("cdn.modrinth.com", urlsplit(MR_URL).path))
            self.assertNotIn(KEY, repr(get.call_args))
        with patch.object(api.catalog, "_read") as get:
            with self.assertRaisesRegex(ValueError, "incomplete"):
                api.download(item, io.BytesIO())
