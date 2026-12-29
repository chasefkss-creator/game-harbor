"use strict";
const $=id=>document.getElementById(id);
const token=location.hash.slice(1)||sessionStorage.getItem("session")||"";
history.replaceState(null,"","/");
sessionStorage.setItem("session",token);
let game="", working=false, active=false, savedLogs=true;
const status=message=>$("status").textContent=message;
async function rpc(op,args={}){
  const response=await fetch("/check",{method:"POST",headers:{"Content-Type":"application/json","X-Check":token},
    body:JSON.stringify({op,...args})});
  const result=await response.json();
  if(!response.ok)throw Error(result.error||"Session expired. Reopen the troubleshooter.");
  return result;
}
async function act(fn){
  if(working)return;
  working=true;
  status("");
  document.querySelectorAll("button,select").forEach(b=>b.disabled=true);
  try{await fn()}
  catch(error){status(error instanceof TypeError?"Reopen the troubleshooter. This session has closed.":error.message)}
  finally{
    working=false;
    document.querySelectorAll("button,select").forEach(b=>b.disabled=false);
    $("games").disabled=active;
    $("start").disabled=!game;
  }
}
function show({pending,history}){
  active=pending;
  $("record").hidden=!pending;
  $("start").hidden=$("hint").hidden=pending;
  $("heading").textContent=pending?"Check in progress":history?"Your latest check":"Which game needs help?";
  $("report").hidden=pending||!history;
  if(pending||!history)return;
  const {last,reference,diagnosis}=history;
  $("when").textContent=(last.worked?"Played":"Failed")+" · "+new Date(last.at*1000).toLocaleString();
  $("cause").textContent=diagnosis.title;
  $("reason").textContent=diagnosis.reason;
  $("step").textContent=diagnosis.step;
  $("difference").textContent=!reference?(last.worked?"Future checks can compare against this run.":
    "No earlier working run saved. Mark a successful run when you can play.") :
    (diagnosis.changed.length?"Changed since the last working run · "+diagnosis.changed.map(d=>d[0]).join(", "):
    "No confirmed changes in the available details.");
  $("facts").replaceChildren();
  for(const [id,label] of [["runner","Runner"],["build","Game build"],["options","Launch options"],["profile","Mod set"],["prefix","Prefix version"]]){
    if(id==="prefix"&&!last.prefix&&!reference?.prefix)continue;
    const row=document.createElement("tr");
    if(reference?.[id]&&last[id]&&reference[id]!==last[id])row.className="changed";
    for(const [tag,value] of [["th",label],["td",reference?.[id]||(reference?"Unknown":"—")],["td",last[id]||"Unknown"]]){
      const cell=document.createElement(tag);cell.textContent=value;row.append(cell);
    }
    $("facts").append(row);
  }
  $("evidence").textContent=last.findings.length?"Log clues · "+last.findings.join(", "):
    last.logs?"No recognized error appeared in the new log entries.":"No new log entries were checked.";
}
const review=async()=>show(game?await rpc("review",{game}):{});
$("games").onchange=()=>act(async()=>{game=$("games").value;await review()});
for(const op of ["start","cancel","clear","worked","failed"]){
  $(op).onclick=()=>act(async()=>{
    if(op==="clear"&&!confirm("Delete every saved check for this game?"))return;
    const result=await rpc(["worked","failed"].includes(op)?"finish":op,{game,worked:op==="worked"});
    show(result);
    if(op==="clear")status("History deleted for this game.");
  });
}
$("settings").onclick=()=>{$("logging").checked=savedLogs;$("dialog").showModal()};
$("done").onclick=()=>act(async()=>{
  $("dialog").close();
  if(savedLogs!==$("logging").checked){
    savedLogs=(await rpc("logging",{value:$("logging").checked})).logging;
    if(game)await review();
  }
});
$("forget").onclick=()=>act(async()=>{
  if(!confirm("Delete saved checks for every game?"))return;
  $("dialog").close();
  await rpc("forget");
  if(game)await review();
  status("History deleted for all games.");
});
const ping=setInterval(()=>rpc("alive").catch(()=>{clearInterval(ping);status("Session closed. Reopen the troubleshooter.")}),30000);
$("exit").onclick=()=>act(async()=>{
  if(active&&!confirm("End this check without saving it?"))return;
  clearInterval(ping);
  await rpc("exit");
  sessionStorage.removeItem("session");
  $("tools").hidden=true;
  document.querySelector("nav").hidden=true;
  status("Troubleshooter closed. You can close this tab.");
});
act(async()=>{
  const {games,initial,logging}=await rpc("open");
  savedLogs=logging;
  $("tools").hidden=false;
  const entries=Object.entries(games).sort((a,b)=>a[1].localeCompare(b[1]));
  if(!entries.length){
    $("heading").textContent="No installed games found";
    status("Open Steam or Faugus to check your library, then reopen this tool. You can still play as usual.");
    return;
  }
  $("selector").hidden=false;
  $("games").add(new Option("Choose a game…",""));
  for(const [key,title] of entries)$("games").add(new Option(title+(key.startsWith("steam:")?" · Steam":" · Faugus"),key));
  if(initial&&Object.hasOwn(games,initial)){
    $("games").value=game=initial;
    await review();
  }else if(initial)status("That game isn’t in the local library. Choose another game or return to Game Harbor.");
});
