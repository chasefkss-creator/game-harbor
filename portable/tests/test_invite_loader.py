import unittest
from app import invite_loader


class LoaderHints(unittest.TestCase):
    def test_host_loader(self):
        self.assertEqual(invite_loader(dict(modpack="vanilla")), ("vanilla", ""))
        self.assertEqual(invite_loader(dict(modpack="fabric26", loader="0.20.1")), ("fabric", "0.20.1"))
        for label, version in (("Fabric","0.20.1"), ("Forge","47.2.17"), ("NeoForge","21.1.90")):
            self.assertEqual(invite_loader(dict(modpack="catalog",loader=label+" "+version)), (label.lower(),version))
        self.assertEqual(invite_loader(dict(modpack="catalog",pack_title="Forge")), ("",""))
