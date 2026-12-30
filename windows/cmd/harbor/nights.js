function initNights(){
const panel=el("nightPanel")
panel.innerHTML=`<details class="panel"><summary>Game Night &amp; Open Door</summary>
<p>Keep Game Harbor open on a trusted home network. Private links use unencrypted local HTTP. Only invite players you know. Links expire after one use or 24 hours. Access lasts 30 days.</p>
<p>Friends can play as guests or save a profile and add more worlds with new invitations. Online status appears only if they share it. A new private link signs out their old browser, resets trust and disconnects Discord. Revoke removes their profile and access. Worlds and saves stay on this PC.</p>
<div class="row"><button class="nightButton" id="lanSwitch"></button><button class="nightButton" id="lanReload">Refresh</button></div>
<p id="lanHelp" hidden></p>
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
 firewallButton(el("lanReload"),!!d.url)
 const help=el("lanHelp");help.hidden=!d.url
 help.textContent=d.url?"On a second device on your home network, open "+d.url+"/ to check access before sending a private link. If it times out, choose Review firewall, confirm the home address and check Wi-Fi guest isolation. For internet play, use Friends & chat.":""
 const toggle=el("lanSwitch");toggle.textContent=d.url?"Pause sharing":"Turn on home sharing";toggle.onclick=()=>run(d.url?"pause":"enable")
 const id=world.value;world.replaceChildren(...library.worlds.map(w=>new Option(w.Name,w.ID)));world.value=id||el("world").value||library.worlds[0]?.ID||""
 const list=el("planList"),drafts=new Map()
 for(const input of list.querySelectorAll("input[data-chat]")){
 if(op!=="chat"||input.dataset.chat!==q.ID||input.value!==q.Text)drafts.set(input.dataset.chat,input.value)
 }
 list.replaceChildren()
 for(const p of d.plans||[]){
 const box=node(list,"section");box.className="panel";node(box,"h3",p.Title+" · "+(p.When?new Date(p.When*1000).toLocaleString():"Open Door"))
 node(box,"p",p.Status)
 const row=()=>{const x=node(box,"div");x.className="row";return x}
 const button=(parent,label,action)=>{const b=node(parent,"button",label);b.className="nightButton";b.onclick=action}
 const invite=Name=>{
 if(!Name){note.textContent="Save at least one player on this world first.";return}
 if(p.Guests?.some(g=>g.Name===Name)&&!confirm("Replace the private link for "+Name+"? Their old link and access to this plan will stop working. They will need to reconnect and be trusted again."))return
 run("invite",{ID:p.ID,Name})
 }
 for(const g of p.Guests||[]){
 const line=row();node(line,"span",[g.Name,g.Access,g.Saved?"Saved profile":"Guest",g.Online?"Online":"",g.Reply].filter(Boolean).join(" · "))
 if(!p.When&&(g.Access==="Connected"||g.Trusted))button(line,g.Trusted?"Disable starts":"Trust to start",()=>run("trust",{ID:p.ID,Name:g.Name}))
 button(line,"Invite again",()=>invite(g.Name))
 button(line,"Revoke",()=>confirm("Remove "+g.Name+" from this plan? Their access will end. Your world will stay on this PC.")&&run("revoke",{ID:p.ID,Name:g.Name}))
 }
 const line=row(),player=node(line,"select");player.setAttribute("aria-label","Invite player")
 for(const name of library.worlds.find(w=>w.ID===p.World)?.Players||[])player.add(new Option(name,name))
 button(line,"Make private link",()=>invite(player.value))
 for(const msg of p.Chat||[])node(box,"p",msg)
 const chat=row(),input=node(chat,"input");input.placeholder="Message your group";input.dataset.chat=p.ID;input.value=drafts.get(p.ID)||""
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
