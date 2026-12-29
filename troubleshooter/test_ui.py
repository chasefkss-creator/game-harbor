"""Run both launch workflows in a disposable headless Firefox profile."""
from pathlib import Path
import os
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

import engine
import helper
import test_helper

FLOW = r"""
(async()=>{
 const assert=(ok,label)=>{if(!ok)throw Error(label)};
 const settled=async()=>{for(let i=0;i<300&&working;i++)await new Promise(f=>setTimeout(f,10));assert(!working,'timeout')};
 const click=async id=>{assert(!$(id).hidden&&!$(id).disabled,'unavailable '+id);$(id).click();await settled()};
 await settled();
 assert($('games').value==='steam:892970','handoff selection');
 for(const title of ['steam:892970',$('games').options[2].value]){
  $('games').value=title;
  $('games').dispatchEvent(new Event('change'));
  await settled();
  await click('start'); await click('worked');
  assert($('cause').textContent.includes('Working run saved'),'successful run');
  await click('start'); await click('failed');
  assert($('cause').textContent.includes('Graphics problem'),'diagnosis');
  assert($('facts').textContent.includes('GE-Proton10-5')&&$('facts').textContent.includes('GE-Proton10-6'),'runner change');
  assert(!document.body.textContent.includes('HIDDEN'),'unredacted');
  assert(document.documentElement.scrollWidth<=innerWidth+2,'horizontal overflow');
 }
 await click('settings');
 $('logging').click(); await click('done');
 assert(!savedLogs,'preference');
 await click('start');await click('cancel');
 assert(!active,'cancel');
 await rpc('qa',{result:'passed'});
})().catch(err=>rpc('qa',{result:String(err)}));
"""


class Browser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required for desktop smoke")
    def test_two_sources(self):
        for width in (390, 1170):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as tmp:
                self.run_workflow(Path(tmp), width)

    def run_workflow(self, home, width):
        steam, faugus = test_helper.seed(home)
        files = home/"web"
        files.mkdir()
        for name, _ in helper.FILES.values():
            shutil.copy(helper.ROOT/name, files/name)
        with (files/"app.js").open("a") as script:
            script.write("\n;"+FLOW)
        profile = home/"browser"
        profile.mkdir()
        (profile/"user.js").write_text('user_pref("browser.shell.checkDefaultBrowser",false);\n'
                                        'user_pref("network.proxy.type",1);\n'
                                        'user_pref("network.proxy.http","127.0.0.1");\n'
                                        'user_pref("network.proxy.http_port",1);\n'
                                        'user_pref("network.proxy.no_proxies_on","127.0.0.1");\n')
        book = engine.Logbook(home)
        results = []
        act = helper.act

        def fixture(store, data, initial):
            if data.get("op") == "qa":
                results.append(data["result"])
                return {}
            if data.get("op") == "finish":
                time.sleep(.01)
                path = steam if data["game"] == test_helper.STEAM else faugus
                test_helper.put(path, ("Proton: 1780000001 GE-Proton10-5\n" if data["worked"] else
                                       "Proton: 1780000002 GE-Proton10-6\nVK_ERROR_DEVICE_LOST HIDDEN\n"))
            return act(store, data, initial)

        with patch.object(helper,"ROOT",files), patch.object(helper,"act",fixture), \
                helper.application(book,test_helper.STEAM) as service, helper.launch_page(service, home) as page:
            url = page.as_uri()
            proc = subprocess.Popen(["firefox","--no-remote","--headless","--profile",str(profile),
                                     "--width",str(width),"--height","760",url],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                    env={**os.environ, "HOME":str(home),"MOZ_HEADLESS":"1"})
            try:
                deadline = time.monotonic()+16
                while not results and proc.poll() is None and time.monotonic()<deadline:
                    service.handle_request()
                self.assertEqual(results, ["passed"])
            finally:
                proc.terminate()
                try:
                    proc.wait(timeout=4)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
                book.db.close()
