"""Offline channel selection using intentionally out-of-order GitHub tags."""
from pathlib import Path
import test_steam_ui as browser


class Channels(browser.SteamBrowser):
    def page(self):
        app = (browser.WEB / "host.html").read_text()
        win = (Path(__file__).resolve().parents[1] / "windows/cmd/harbor/navigation.js").read_text()
        marker = "function setupHarborReleases"
        source = lambda s: marker + s.split(marker)[1].split("// End release metadata")[0]
        self.assertEqual(source(app), source(win))
        guide = '<details open id="startGuide">' + app.split('<details id="startGuide" hidden>')[1].split('</details>')[0] + '</details>'
        return ('<!DOCTYPE html><style>' + app.split('<style>')[1].split('</style>')[0] +
                '</style><main>' + guide + '</main><script>' + source(app) + r"""
const report=result=>{const r=new XMLHttpRequest();r.open('POST','/result',false);r.send(result)};
(async()=>{
 let calls=0,opened='';
 const panel=document.querySelector('#releaseCheck'), find=s=>panel.querySelector(s);
 setupHarborReleases(panel,async()=>{calls++;return {tags:['v0.1.0-preview.9','windows-host-v0.1.0-preview.18',
   'v0.1.0-preview.17','v0.1.0-preview.99/untrusted','v1.0.0']}},t=>opened=t);
 if(calls)throw Error('unexpected network');
 await find('[data-release=check]').onclick();
 if(!find('[data-release=open]').hidden||!panel.textContent.includes('Preview 18')||
     !panel.textContent.includes('older than'))throw Error('downgrade offered');
 const select=find('select');select.value='stable';select.onchange();
 find('[data-release=open]').click();
 if(opened!=='v1.0.0'||calls!==1)throw Error('incorrect stable');
 let saved='off',automatic=0;
 const pref=async channel=>{if(channel)saved=channel;return {channel:saved}};
 let preview='v0.1.0-preview.26';
 const init=()=>setupHarborReleases(panel,async()=>{automatic++;return {tags:[preview]}},()=>{},pref);
 const first=init(); await first();
 if(automatic)throw Error('checked before opt-in');
 const notify=find('[data-release=notify]');
 select.value='preview';notify.checked=true;await notify.onchange();
 if(saved!=='preview')throw Error('channel not saved');
 const again=init(); await again();await again();
 if(automatic!==1||document.getElementById('releaseBadge').textContent||!panel.textContent.includes('already have'))throw Error('current release offered');
 preview='v0.1.0-preview.27';await init()();
 if(automatic!==2||!document.getElementById('releaseBadge').textContent)throw Error('notification missing');
 notify.checked=false;await notify.onchange();await init()();
 if(automatic!==2||saved!=='off')throw Error('failed to disable checks');
 if(document.documentElement.scrollWidth>innerWidth)throw Error('overflow');
 report('ok');
})().catch(e=>report(String(e)));
</script>""")
