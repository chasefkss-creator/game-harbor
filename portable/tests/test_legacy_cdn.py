"""Synthetic Modrinth metadata and mock transfers only."""
import io
import unittest
from unittest.mock import patch
from urllib.parse import urlsplit

import catalog
import custom_packs
import mod_library
import mod_sources
import runtimes

VERSION = "1.1.1+1.17"
PROJECT, RELEASE = "sGmHWmeL", "LGYOH4RN"
FILE = "mixintrace-1.1.1+1.17.jar"
LINK = "https://cdn.modrinth.com/data/sGmHWmeL/versions/1.1.1%2B1.17/mixintrace-1.1.1%2B1.17.jar"
HASH = "a"*128


def plan(url):
    entry = dict(path="mods/"+FILE, downloads=[url], hashes={"sha512":HASH}, fileSize=12)
    return runtimes._plan(dict(minecraft=["1.21.1"], loaders=["fabric"], index={
        "dependencies":{"minecraft":"1.21.1","fabric-loader":"0.16.10"}, "files":[entry]}))[2]


class LegacyCDN(unittest.TestCase):
    def test_release_and_filename_must_match(self):
        for segment in ("1.1.1+1.17", "1.1.1%2B1.17", "1.1.1%2b1.17"):
            url = LINK.replace("1.1.1%2B1.17/", segment+"/")
            self.assertEqual(plan(url), {HASH:(urlsplit(url).path, 12)})
            self.assertEqual(mod_sources._cdn("modrinth",PROJECT,RELEASE,FILE,url,VERSION),url)
            self.assertFalse(mod_sources._cdn("modrinth",PROJECT,RELEASE,"other.jar",url,VERSION))
            self.assertFalse(catalog.cdn_release(url, PROJECT, RELEASE, "1.1.2"))
            self.assertFalse(catalog.cdn_release(url, "Other123", RELEASE, VERSION))
            self.assertFalse(catalog.cdn_release(url, PROJECT, "../bad", VERSION))

    def test_malformed_or_unsafe_sources_rejected(self):
        urls = [LINK.replace("1.1.1%2B1.17/", segment+"/") for segment in (
            ".", "..", "...", "1..2", "1.2.", "1.2+../", "1.2%2f3", "1.2%5C3", "1%2e2",
            "..%2f", "%2e%2e", "1.2%252B3", "1.2%00", "1.2?x", "1.2#x", "1.2/../3.4")]
        urls += [LINK.replace("https:", "http:"), LINK.replace(".com/", ".com.invalid/"),
                 LINK.replace(PROJECT, "bad"), LINK.replace("mixintrace-", "bad%2F"),
                 LINK.replace("mixintrace-", "bad%5C"), LINK.replace("mixintrace-", "%252F"),
                 LINK+"?x", LINK+"#test", LINK[:-4]+".zip", LINK.rsplit("/",1)[0]+"/.jar"]
        for url in urls:
            with self.subTest(url=url), self.assertRaises(ValueError):
                plan(url)

    def test_prism_reexport_keeps_provider_release_id(self):
        record = {"x-prismlauncher-version-number":VERSION,
                  "download":{"url":LINK, "mode":"url", "hash-format":"sha512", "hash":HASH},
                  "update":{"modrinth":{"mod-id":PROJECT, "version":RELEASE}}}
        _, source = custom_packs._source(record, {"sha512":HASH})
        self.assertEqual(source["url"], LINK)
        self.assertEqual(mod_library._known({"mod":({},source,{})}), {("modrinth",PROJECT):RELEASE})
        self.assertEqual(custom_packs._source(record, {"sha512":"b"*128}), ({},{}))
        record["x-prismlauncher-version-number"]="2.0.1"
        self.assertEqual(custom_packs._source(record, {"sha512":HASH}), ({},{}))

    def test_download_rechecks_legacy_link_before_transfer(self):
        record=dict(source="modrinth",project=PROJECT,release=RELEASE,file=FILE,number=VERSION,
                    size=3,sha1="a"*40,sha512=HASH,manual=False,download=LINK)
        with patch.object(catalog,"_read",side_effect=lambda *a, sink, **k:sink.write(b"abc")) as read:
            mod_sources.download(record, io.BytesIO())
            self.assertEqual(read.call_args.args, (catalog.CDN,urlsplit(LINK).path,3))
            with self.assertRaises(ValueError):
                mod_sources.download(dict(record,number="2.1"),io.BytesIO())
            read.assert_called_once()
