const numericSettings = {
  Players:[2,4,6,8,10,12], Hours:[0,1,2,4], RAM:[3,4,6,8],
  View:[6,8,10,12], Simulation:[4,6,8,10]
};
for (const [id,choices] of Object.entries(numericSettings)) {
  for (const n of choices) {
    let text = String(n);
    if (id==="RAM") text+=" GB";
    if (id==="View" || id==="Simulation") text+=" chunks";
    if (id==="Hours") text = n ? n+" hour"+(n===1?"":"s") : "Until stopped";
    el(id).add(new Option(text,n));
  }
}
function readSettings(){
  const values = {};
  for (const id of Object.keys(library.defaults)) {
    const field = el(id);
    if (field.type==="checkbox") values[id]=field.checked;
    else if (id in numericSettings) values[id]=Number(field.value);
    else values[id]=field.value;
  }
  return values;
}
function fillSettings(options){
  for (const [id,value] of Object.entries(options)) {
    const field=el(id);
    if (field.disabled && (id==="Mode" || id==="Seed")) continue;
    if (field.type==="checkbox") field.checked=value;
    else field.value=value;
  }
}
function profileChoices(){
  el("presetPicker").hidden=!library.profiles.length;
  el("serverProfile").replaceChildren(new Option(selectedWorld()?"Original settings for this world":"Default rules and performance",""),
    ...library.profiles.map(p=>new Option(p.Name,p.Name)));
  el("profileRemove").hidden=true;
  el("profileName").value="";
}
function showSettings(world){
  const generated=!!library.generated[world?.ID];
  el("Mode").disabled=el("Seed").disabled=false;
  fillSettings(world?.Options || library.defaults);
  el("Mode").disabled=el("Seed").disabled=generated;
  el("generatedHelp").hidden=!generated;
  el("worldActions").hidden=el("rollbackHelp").hidden=!generated;
  el("rollbackText").textContent=generated ? "Something went wrong? Restore an earlier save with "+world.Pack.Name+" as a new world. This one stays as it is. Open" : "";
  el("copyName").value="";
  el("saveSettings").hidden=!world;
  el("profileStatus").textContent="";
  profileChoices();
}
function selectProfile(){
  const name=el("serverProfile").value;
  const profile=library.profiles.find(p=>p.Name===name);
  const world=selectedWorld();
  el("profileRemove").hidden=!profile;
  el("profileName").value=name;
  fillSettings(profile?.Options || world?.Options || library.defaults);
  el("profileStatus").textContent="";
  if (!profile) return;
  if (world) {
    el("profileStatus").textContent="Applied settings. This world keeps its own version and pack.";
    return;
  }
  const index=library.packs.findIndex(p=>JSON.stringify(p)===JSON.stringify(profile.Pack));
  if(index<0 && (profile.Pack.Name!=="Vanilla" || profile.Pack.Loader)){
    el("profileStatus").textContent="This profile’s pack is missing. Choose a pack before creating a server.";
    el("pack").selectedIndex=-1;
    el("submit").disabled=el("profileSave").disabled=true;
    return;
  }
  el("pack").selectedIndex=index<0?0:index;
  el("version").value=profile.Pack.Game;
  describePack();
}
el("serverProfile").onchange=selectProfile;
el("resetSettings").onclick=()=>{
  fillSettings(library.defaults);
  profileChoices();
  el("profileStatus").textContent="Defaults loaded.";
};
on("profileSave",async()=>{
  const name=el("profileName").value.trim();
  const existing=library.profiles.find(p=>p.Name.toLowerCase()===name.toLowerCase());
  if (existing && !confirm("Replace the saved settings for "+existing.Name+"?")) return;
  await call("saveProfile",{Profile:name,ID:el("world").value,Options:readSettings(),
    Pack:el("pack").selectedIndex,Version:el("version").value});
  const data=await call("library");
  library.profiles=data.profiles || [];
  library.packs=data.packs;
  if (!selectedWorld()) {
    const current=el("pack").selectedIndex;
    populatePacks(library.packs);
    el("pack").selectedIndex=current;
    describePack();
  }
  profileChoices();
  el("serverProfile").value=name;
  el("profileName").value=name;
  el("profileRemove").hidden=false;
  el("profileStatus").textContent="Settings saved on this PC for future servers.";
});
on("profileRemove",async()=>{
  const name=el("serverProfile").value;
  if(!name || !confirm("Remove the profile "+name+"? Your worlds will be kept.")) return;
  await call("removeProfile",{Profile:name});
  library.profiles=library.profiles.filter(p=>p.Name!==name);
  profileChoices();
  el("profileStatus").textContent="Profile removed.";
});
on("saveSettings",async()=>{
  const world=selectedWorld();
  const anyone=el("joinMode").value==="anyone";
  const players=el("players").value;
  const options=readSettings();
  await call("settings",{ID:world.ID,Options:options,Anyone:anyone,Players:players});
  world.Options=options;
  world.Anyone=anyone;
  if (!anyone) world.Players=players.split(",").map(n=>n.trim()).filter(Boolean);
  el("profileStatus").textContent="Settings saved for "+world.Name+".";
});
on("copyWorld",async()=>{
  const copy=await call("copyWorld",{ID:el("world").value,Name:el("copyName").value.trim()});
  await load(copy.ID);
  el("profileStatus").textContent="World copied. Review who can join before starting.";
});
