"""Provider settings and public metadata tests use an isolated home and fake network."""
import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch

import dedicated_games
import integrations
import mod_sources
import steam_workshop as steam


class ProviderSettings(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.multiple(integrations, FOLDER=self.home/"private", SOURCE=""))
        self.enterContext(patch.object(mod_sources, "_KEY", ""))
        self.key = "example-value-for-testing"
        self.body = dict(action="save",confirm=True,key=self.key)
        self.path = integrations.FOLDER/integrations.FILE

    def test_local_only_save_reload_clear(self):
        self.assertEqual(integrations.handle(None),dict(curseforge="off"))
        with patch.object(mod_sources.http.client,"HTTPSConnection") as client:
            self.assertEqual(integrations.handle(self.body),dict(curseforge="saved"))
            self.assertEqual(stat.S_IMODE(self.path.stat().st_mode),0o600)
            self.assertEqual(stat.S_IMODE(self.path.parent.stat().st_mode),0o700)
            mod_sources._KEY = ""
            integrations.load()
            self.assertEqual(mod_sources._KEY,self.key)
            self.assertNotIn(self.key,str(integrations.handle(None)))
            self.assertEqual(integrations.handle(dict(action="remove",confirm=True)),dict(curseforge="off"))
            self.assertFalse(self.path.exists())
            self.assertEqual(mod_sources._KEY,"")
            client.assert_not_called()

    def test_bad_mode_and_links_are_ignored(self):
        self.path.parent.mkdir(mode=0o700)
        target = self.home/"external"
        target.write_text(self.key)
        self.path.symlink_to(target)
        integrations.load()
        self.assertEqual(integrations.SOURCE,"unavailable")
        self.assertFalse(mod_sources._KEY)
        integrations.handle(self.body | dict(key="different"))
        self.assertEqual(target.read_text(),self.key)
        self.path.chmod(0o644)
        integrations.load()
        self.assertFalse(mod_sources._KEY)

    def test_reject_unconfirmed_changes_and_header_characters(self):
        for bad in (dict(confirm=False),dict(key=""),dict(key="test\r\nexample"),dict(other="field")):
            with self.assertRaises(ValueError):
                integrations.handle(self.body | bad)
        with patch.object(integrations,"SOURCE","environment"), self.assertRaises(ValueError):
            integrations.handle(self.body)
        self.assertFalse(self.path.exists())


class WorkshopLookup(unittest.TestCase):
    def row(self, key, **data):
        return dict(publishedfileid=key,result=1,consumer_app_id=108600,visibility=0,banned=0,
                    title="Item " + key,description="Mod ID: Editor") | data

    def call(self, details, children=None):
        root = dict(publishedfileid="42",result=9)
        if children is not None:
            root.update(result=1,children=[dict(publishedfileid=k,filetype=0) for k in children])
        with patch.object(steam,"_post",side_effect=[
                dict(collectiondetails=[root]),dict(publishedfiledetails=details)]) as api:
            result = steam.handle(dict(input=steam.SITE+"42&searchtext=test"))
            self.assertEqual(api.call_args.args[1],list(dict.fromkeys(children or ["42"])))
            return result["items"]

    def test_direct_links_and_bad_links(self):
        self.assertEqual(steam._id(" 42 "),"42")
        self.assertEqual(steam._id("https://steamcommunity.com/workshop/filedetails/?id=42"),"42")
        for value in ("https://other.invalid/?id=42","file:///tmp/42","0","42;43",
                      "https://steamcommunity.com@localhost/sharedfiles/filedetails/?id=42",
                      steam.SITE+"42&id=43",steam.SITE+"-42",None):
            with patch.object(steam,"_post") as api, self.assertRaises(ValueError):
                steam.handle({"input":value})
            api.assert_not_called()
        self.assertEqual(self.call([self.row("42")])[0]["ids"],["Editor"])

    def test_review_collection_keeps_order_and_uses_build42_config(self):
        items=self.call([self.row("12",description="[b]Mod ID:[/b] \\Town\nMod ID: Town\nMap Folder: County\nRequires library"),
                         self.row("7",description="Mod ID: Lib")], ["7","12","12"])
        self.assertEqual([item["workshop"] for item in items],["7","12"])
        self.assertEqual(items[1]["ids"],["Town"])
        self.assertEqual(items[1]["maps"],["County"])
        self.assertTrue(items[1]["warnings"])
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            template = root/"engine/media/lua/shared/Sandbox/Apocalypse.lua"
            template.parent.mkdir(parents=True)
            template.write_text("return {\nDayLength = 2,\nGlobal = 1,\nPopulationMultiplier = 1,\nZombies = 1,\n}\n")
            room = dict(game="zomboid",name="test",password="",mods=[
                dict(workshop=x["workshop"],id=x["ids"][0],map=next(iter(x["maps"]),"")) for x in items])
            room["mods"].append(dict(workshop="12",id="Other"))
            dedicated_games.validate(room)
            dedicated_games._zomboid(root/"engine",root/"world",room)
            ini = (root/"world/Server/harbor.ini").read_text()
            for line in ("WorkshopItems=7;12","Mods=\\Lib;\\Town;\\Other","Map=County;Muldraugh, KY"):
                self.assertIn(line,ini.splitlines())

    def test_missing_and_ambiguous_labels(self):
        self.assertEqual([r["workshop"] for r in self.call([self.row("42")],["21","42"])],["42"])
        item=self.call([self.row("42",description="Mod ID: wrong;bad\nMap Folder: ../elsewhere")])[0]
        self.assertEqual((item["ids"],item["maps"]),([],[]))
        self.assertTrue(item["warnings"])
        item=self.call([self.row("42",description="Mod ID: One\nMod ID: Two")])[0]
        self.assertEqual(item["ids"],["One","Two"])
        self.assertTrue(item["warnings"])

    def test_unavailable_items_and_oversized_collections_fail(self):
        for change in (dict(visibility=1),dict(banned=1),dict(consumer_app_id=2),dict(result=9)):
            with self.assertRaises(ValueError):
                self.call([self.row("42",**change)])
        for children in (["5","6"],["bad"],["7"]*101):
            with self.assertRaises(ValueError):
                self.call([],children)
