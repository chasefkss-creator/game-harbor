function initNights(){
const panel=el("nightPanel")
panel.innerHTML=`<details class="panel"><summary>Game Night &amp; Open Door</summary>
<p>Keep Game Harbor open on a trusted home network. Private links use unencrypted local HTTP. Only invite players you know. Links expire after one use or 24 hours. Access lasts 30 days.</p>
<div class="row"><button class="nightButton" id="lanSwitch"></button><button class="nightButton" id="lanReload">Refresh</button></div>
<label>Saved Minecraft world<select id="planWorld"></select></label>
<label>Game Night date &amp; time · leave blank for Open Door<input type="datetime-local" id="planWhen"></label>
<p>Game Night starts up to 10 minutes early with a Going reply. Open Door lets trusted friends start this world. Automatic starts back up your world first and stop after 20 minutes plus 10 empty minutes.</p>
<label><input type="checkbox" id="planConsent"> I accept the Minecraft EULA and allow these automatic starts.</label>
<button class="nightButton primary" id="makePlan">Create plan</button>
<p role="status" id="planNote"></p><input id="planLink" hidden readonly aria-label="Private invitation"><div id="planList"></div></details>`
const note=el("planNote"),world=el("planWorld"),date=el("planWhen"),link=el("planLink")
const node=(box,tag,text)=>{const x=document.createElement(tag);x.textContent=text||"";box.append(x);return x}
async function run(op,q={}){
 try{
 const d=await call("nights",{ID:op,Players:JSON.stringify(q)})
 note.textContent=d.notice||"";link.hidden=true;link.value=""
 const toggle=el("lanSwitch");toggle.textContent=d.url?"Pause sharing":"Turn on home sharing";toggle.onclick=()=>run(d.url?"pause":"enable")
 const id=world.value;world.replaceChildren(...library.worlds.map(w=>new Option(w.Name,w.ID)));world.value=id||el("world").value||library.worlds[0]?.ID||""
 const list=el("planList");list.replaceChildren()
 for(const p of d.plans||[]){
 const box=node(list,"section");box.className="panel";node(box,"h3",p.Title+" · "+(p.When?new Date(p.When*1000).toLocaleString():"Open Door"))
 node(box,"p",p.Status)
 const row=()=>{const x=node(box,"div");x.className="row";return x}
 const button=(parent,label,action)=>{const b=node(parent,"button",label);b.className="nightButton";b.onclick=action}
 for(const g of p.Guests||[]){
 const line=row();node(line,"span",g.Name+" · "+(g.Reply||(g.Session?"Connected":"Invited")))
 if(!p.When&&g.Session)button(line,g.Trusted?"Disable starts":"Trust to start",()=>run("trust",{ID:p.ID,Name:g.Name}))
 button(line,"Revoke",()=>run("revoke",{ID:p.ID,Name:g.Name}))
 }
 const line=row(),player=node(line,"select");player.setAttribute("aria-label","Invite player")
 for(const name of library.worlds.find(w=>w.ID===p.World)?.Players||[])player.add(new Option(name,name))
 button(line,"Make private link",()=>run("invite",{ID:p.ID,Name:player.value}))
 for(const msg of p.Chat||[])node(box,"p",msg)
 const chat=row(),input=node(chat,"input");input.placeholder="Message your group"
 button(chat,"Send",()=>run("chat",{ID:p.ID,Text:input.value}))
 button(chat,"End plan",()=>run("remove",{ID:p.ID}))
 }
 if(d.link){link.hidden=false;link.value=d.link;link.select();note.textContent="Copy this private invitation.";copyText(d.link);note.textContent="Private invitation copied."}
 }catch(e){note.textContent=String(e)}
}
el("lanReload").onclick=()=>run("get")
el("makePlan").onclick=()=>run("create",{World:world.value,When:date.value?Math.floor(new Date(date.value).getTime()/1000):0,Accept:el("planConsent").checked})
panel.firstChild.ontoggle=()=>{if(panel.firstChild.open)run("get")}
return run("get")
}
