// Keep one workspace visible. Changing pages never stops a running world.
const pages = ["serverHome","editor","paired","nightPanel","storyPanel","trialsPanel","backupsPanel"];
const home = () => !el("serverHome").hidden;
let backupsPage;
function initBackups(){
  backupsPage=mountBackups(el("backupsPanel"),(action,fields)=>call("backups",{ID:action,Players:JSON.stringify(fields)}),
    ()=>{if(!active)load(el("world").value).catch(report)});
}
function visit(page,title=""){
  cancelSavedSelection();
  if(el("modCentre").open)el("modCentre").close();
  el("toolNav").open=false;
  if(page!=="paired"){
    el("friendLink").value="";
    el("socialSecret").replaceChildren();
  }
  for(const id of pages){
    const panel=el(id);
    panel.hidden=page!==id;
    if(panel.classList.contains("workArea")){
      const content=panel.querySelector(":scope>details");
      if(content)content.open=!panel.hidden;
    }
  }
  for(const [id,current] of [["myServers",home()||page==="editor"],["communityNav",page==="paired"],["toolNav",el(page).classList.contains("workArea")]]){
    if(current)el(id).setAttribute("aria-current","page");
    else el(id).removeAttribute("aria-current");
  }
  if(page==="backupsPanel")backupsPage?.load();
  el("subhead").hidden=home();
  el("pageTitle").textContent=title;
  report("");
  if(home()){
    el("myServers").focus({preventScroll:true});
    refreshSaved();
  }else el("pageTitle").focus({preventScroll:true});
  window.scrollTo(0,0);
}
function showMods(tab){
  const dialog=el("modCentre");
  const workshop=tab==="workshop";
  el("packReady").hidden=true;
  el("modTitle").textContent=workshop?"Steam Workshop · Project Zomboid":"Minecraft mods & packs";
  dialog.querySelector(".modTabs").hidden=workshop;
  for(const button of dialog.querySelectorAll("[data-tab]")){
    button.setAttribute("aria-pressed",button.dataset.tab===tab);
  }
  for(const [id,visible] of [["modsPanel",workshop||tab==="packs"||tab==="inspect"],["prismTools",tab==="prism"],["sourcesPanel",tab==="sources"],["exportPanel",tab==="export"],["helperPanel",tab==="helper"]]){
    const section=el(id);
    section.hidden=!visible;
    const details=section.querySelector("details");
    if(details)details.open=visible;
  }
  for(const detail of el("modsPanel").querySelectorAll("details[data-part]:not([data-part=all])")){
    detail.hidden=detail.dataset.part!==(tab==="inspect"?"prism":tab);
    detail.open=!detail.hidden;
  }
  const compare=el("profileCheck");
  if(compare&&window.harborProfileCheck){
    compare.hidden=!(tab==="inspect"||tab==="prism");
    if(!compare.hidden&&!compare.childElementCount)window.harborProfileCheck(compare,data=>communityRequest(data,"profileCheck"));
  }
  if(!dialog.open)dialog.showModal();
  dialog.scrollTop=0;
}
function finishPack({index,pack}) {
  library.packs[index]=pack;
  const saved=pack.Name+" is saved in Game settings → Modpack.";
  if(active)return saved+" Stop the running server before creating another world.";
  function use(){
    if(active){report("Stop the running server before creating another world.");return}
    if(selectedWorld()){
      el("world").value="";
      el("name").value="";
      showWorld();
    }
    populatePacks(library.packs);
    el("pack").selectedIndex=index;
    describePack();
    if(el("modCentre").open)el("modCentre").close();
    el("packResult").hidden=false;
    el("packResult").textContent=pack.ClientRelease?"Matching vanilla server selected. This pack is optional on each player’s PC.":"Saved to your library. "+(el("name").value.trim()?"Ready to create your server.":"Give your server a name to continue.");
    if(!el("name").value.trim())el("name").focus();else el("submit").focus();
  }
  if(selectedWorld()){
    const target=el("packReady");
    target.replaceChildren();
    const detail=document.createElement("p");
    detail.textContent=saved+" Your current world stays unchanged.";
    const next=document.createElement("button");
    next.className="nightButton primary";
    next.textContent="Create new world with this pack";
    next.onclick=use;
    target.append(detail,next);target.hidden=false;next.focus();
    return saved;
  }
  use();
  return saved;
}
function findPack(){
  showMods("packs");
  const query=el("modsPanel").querySelector("[name=query]");
  if(query){query.focus();query.select()}
}
function setupNavigation(){
  el("myServers").onclick=el("backHome").onclick=()=>visit("serverHome");
  el("communityNav").onclick=()=>visit("paired","Friends & chat");
  for(const button of document.querySelectorAll("[data-tool]"))button.onclick=()=>visit(button.dataset.tool,button.querySelector("span").firstChild.textContent);
  document.addEventListener("click",event=>{if(!el("toolNav").contains(event.target))el("toolNav").open=false});
  document.addEventListener("keydown",event=>{
    if(event.key==="Escape"&&el("toolNav").open){
      el("toolNav").open=false;
      el("toolNav").querySelector("summary").focus();
    }
  });
  el("openPrism").onclick=()=>{
    el("toolNav").open=false;
    el("toolNav").querySelector("summary").focus();
    showMods("prism");
  };
  el("manageMods").onclick=el("findPack").onclick=findPack;
  el("differentPack").onclick=()=>{if(active)return;el("world").value="";el("name").value="";showWorld();findPack()};
  el("closeMods").onclick=()=>el("modCentre").close();
  for(const button of document.querySelectorAll("[data-tab]"))button.onclick=()=>showMods(button.dataset.tab);
  setInterval(()=>{if(home()&&!document.hidden)refreshSaved()},10000);
}
