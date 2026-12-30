"""Exercise both server profile forms using the local Firefox Steam harness."""
from pathlib import Path
from unittest.mock import patch
import unittest
import test_steam_ui as browser

WINDOWS = Path(__file__).resolve().parents[1]/'windows/cmd/harbor/dedicated.js'
FIXTURE = r"""
const statusText = value=>String(value);
const esc = value => String(value);
const when = value => String(value);
const inviteButton = ()=>{};
const inviteActions = ()=>'<button data-invite>Copy invite</button>';
const gameCalls = [];
async function call(name, params) {
  const data = JSON.parse(params.Players);
  gameCalls.push([params.ID,data]);
  if(params.ID==='start')return {profiles:[],active:'one',installed:true,busy:true,status:'Running locally',endpoint:'127.0.0.1:8211',password:'ABCDEF23456789'};
  if(params.ID==='stop')return {profiles:[],active:'one',installed:true,busy:true,status:'Stopping and saving'};
  if(params.ID==='workshop')return [
    {Workshop:'123',ID:'Feature',Name:'<img> Feature',Requires:['Library'],Build:'42.13',Maps:['City']},
    {Workshop:'456',ID:'Library',Name:'Library',Build:'42'}];
  if(params.ID==='copies')return [{Label:'Yesterday',Key:'yesterday'}];
  return {profiles:params.ID==='status'?[]:[{...data,ID:'one'}],installed:true,busy:false,id:'one',status:''};
}
"""
CHECK = r"""
(async()=>{
  const assert=(ok,why)=>{if(!ok)throw Error(why)};
  const flush=async()=>{for(let i=0;i<20;i++)await Promise.resolve()};
  for(const id of ['palworld','zomboid']){
    const box=document.createElement('div');
    document.body.append(box);
    renderDedicated(box,id);
    const field=name=>box.querySelector('[name="'+name+'"]');
    await flush();
    assert(!field('start').disabled,'status request');
    field('room').value='Weekend';
    if(id==='zomboid'){
      field('installedMods').click();
      await flush();
      assert(!box.querySelector('img'),'untrusted mod labels');
      box.querySelector('[data-workshop] button').click();
      assert(field('mods').value==='456 | Library\n123 | Feature | City','dependency order');
      field('mods').value='456 | \\Library\n123 | \\Feature | City';
      field('pvp').value='0';
    }else{
      field('raids').value='1';
      field('spawn').value='1.5';
    }
    field('save').click();
    await flush();
    const [action,body]=gameCalls.at(-1);
    assert(action==='save' && body.Name==='Weekend','saved');
    assert(id==='zomboid'?body.Settings.pvp===0 && body.Mods[0].ID==='Library' && body.Mods[1].ID==='Feature' && body.Mods[1].Map==='City':body.Settings.raids===1 && body.Settings.spawn===1.5,'settings');
    field('listCopies').click();
    await flush();
    field('restoredName').value='New weekend';
    field('restore').click();
    await flush();
    assert(gameCalls.at(-1)[0]==='restore' && gameCalls.at(-1)[1].Backup==='yesterday','restore');
    field('template').click();
    assert(!field('profile').value && !field('room').value,'template');
    field('room').value='Test launch';
    window.confirm=()=>true;
    field('start').click();
    await flush();
    assert(gameCalls.at(-1)[0]==='start' && field('room').disabled,'running state');
    const password=box.querySelector('[data-password]');
    assert(!password.hidden && !password.open && password.querySelector('code').textContent==='ABCDEF23456789','private password');
    assert(!field('stop').hidden && !field('stop').disabled,'stop remains available');
    field('stop').click();
    await flush();
    assert(password.hidden && !password.querySelector('code').textContent,'cleared password');
    assert(gameCalls.at(-1)[0]==='stop'  && field('stop').disabled,'stop request accepted once');
    box.remove();
  }
  for(const id of ['palworld','zomboid']){
    const box=document.createElement('div');
    document.body.append(box);
    renderDedicated(box,id);
    await flush();
    const draft=box.querySelector(id==='zomboid'?'[name=mods]':'[name=room]');
    draft.value=id==='zomboid'?'123 | Other':'Old';
    draft.dispatchEvent(new Event('input',{bubbles:true}));
    const count=gameCalls.length;
    box.querySelector('[data-recommended]').click();
    await flush();
    assert(gameCalls.length===count && draft.value && box.querySelector('[data-recommended]').parentElement.hidden,'Windows draft retained');
    draft.value='';
    draft.dispatchEvent(new Event('input',{bubbles:true}));
    box.querySelector('[data-recommended]').click();
    await flush();
    const [save,start]=gameCalls.slice(-2);
    assert(save[0]==='save' && !save[1].ID && save[1].Name!=='Old' && save[1].Preset==='standard' &&
      !save[1].Mods.length && save[1].Settings.players===8 && start[0]==='start' && start[1].ID==='one','Windows defaults '+id);
    box.remove();
    feed.games.find(g=>g.id===id).presets=['standard','hard'];
    dedicatedPanel.show(id);
    await flush();
    const selection=id==='zomboid'?$('dsMods'):$('dsNetwork');
    selection.value=id==='zomboid'?'123 | Other':'online';
    selection.dispatchEvent(new Event('input',{bubbles:true}));
    const prior=calls.length;
    $('dsRecommended').click();
    await flush();
    assert(calls.length===prior && selection.value && $('dsQuick').hidden,'Linux draft retained');
    selection.value=id==='zomboid'?'':'lan';
    selection.dispatchEvent(new Event('input',{bubbles:true}));
    $('dsRecommended').click();
    await flush();
    const body=calls.at(-1).body;
    assert(body.action==='start' && body.game===id && !body.id && !body.host && body.network==='lan' &&
      body.preset==='standard' && !body.mods.length,'Linux defaults '+id);
    const room={game:id,location:'local',name:body.name,id:'fresh',status:'running',hours:0,preset:'standard',network:'lan'};
    feed.rooms=[room];
    $('dsRetry').click();
    await flush();
    assert(!$('dsInviteStep').hidden && $('dsRecommended').hidden,'invite step');
    $('dsInviteStep').click();
    assert(document.activeElement.hasAttribute('data-invite'),'invite focus');
    room.status='failed';
    room.message='No memory';
    $('dsRetry').click();
    await flush();
    assert($('dsQuickNote').textContent.includes('No memory'),'failed start');
    feed.rooms=[];
    feed.games.find(g=>g.id===id).installed=false;
    $('dsRetry').click();
    await flush();
    assert($('dsRecommended').disabled && !$('dsInstall').hidden,'missing install');
    feed.games.find(g=>g.id===id).installed=true;
  }
  dedicatedPanel.show('');
  feed.games[0].presets=['normal','hard'];
  feed.games[0].settings={startMonth:['Start month',1,12,7],pvp:['PVP',0,1,0]};
  feed.rooms=[{game:'zomboid',id:'one',status:'stopped',name:'Weekend',hours:1,preset:'normal',network:'lan',
    settings:{startMonth:5,pvp:0},mods:[{workshop:'123',id:'Demo'}]}];
  dedicatedPanel.show('zomboid');
  await flush();
  const edit=$('dsRooms').querySelector('[data-action=edit]');
  assert(edit,'edit button '+$('dsProblem').textContent+' '+$('dsRooms').textContent);
  edit.click();
  await flush();
  assert($('dsName').value==='Weekend' && $('dsMods').value==='123 | Demo','load existing');
  assert($('dsOverrides').querySelector('[name=pvp]').value==='0','explicit off');
  $('dsName').value='Weekend two';
  $('dsCreate').querySelector('button[type=submit]').click();
  await flush();
  const draft=calls.at(-1).body;
  assert(draft.action==='profile' && draft.id==='one' && draft.settings.pvp===0 && draft.settings.startMonth===5,'profile body');
  assert(gameCalls.filter(([key])=>key==='start').length===4,'only explicit startup');
})().then(()=>report('ok'),err=>report(String(err)+' at '+err.lineNumber));
function report(verdict) {
  const xhr=new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(verdict);
}
"""


class CreatorForms(browser.SteamBrowser):
    def test_steam(self):
        fixture = browser.FIXTURE.replace("if(path==='/api/dedicated' && !body)", "if(path==='/api/dedicated')")
        with patch.object(browser, 'FIXTURE', fixture+FIXTURE+WINDOWS.read_text()), patch.object(browser, 'CHECK', CHECK):
            super().test_steam()


if __name__ == '__main__':
    unittest.main()
