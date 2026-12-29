// Keep one workspace visible. Changing pages never stops a running world.
const pages = ["serverHome","editor","paired","nightPanel","storyPanel","trialsPanel"];
const home = () => !el("serverHome").hidden;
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
      const content=panel.querySelector("details");
      if(content)content.open=!panel.hidden;
    }
  }
  for(const [id,current] of [["myServers",home()||page==="editor"],["communityNav",page==="paired"],["toolNav",el(page).classList.contains("workArea")]]){
    if(current)el(id).setAttribute("aria-current","page");
    else el(id).removeAttribute("aria-current");
  }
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
  if(!dialog.open)dialog.showModal();
  dialog.scrollTop=0;
}
function finishPack(result) {
  if(active || selectedWorld()){
    if(library)library.packs[result.index]=result.pack;
    return "Pack prepared. Choose New world to use it. Existing worlds keep their original packs.";
  }
  const {index,pack}=result;
  library.packs[index]=pack;
  populatePacks(library.packs);
  el("pack").selectedIndex=index;
  describePack();
  el("modCentre").close();
  el("pack").focus();
  el("profileStatus").textContent=pack.Name+" selected for this new server.";
  return "Pack selected.";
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
  el("manageMods").onclick=()=>showMods("packs");
  el("closeMods").onclick=()=>el("modCentre").close();
  for(const button of document.querySelectorAll("[data-tab]"))button.onclick=()=>showMods(button.dataset.tab);
  setInterval(()=>{if(home()&&!document.hidden)refreshSaved()},10000);
}
