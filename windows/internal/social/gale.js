// Read an exported Gale profile locally. No files are unpacked into the game,
// no profile data is sent to the server, and selecting a file never installs mods.
window.harborGale = (() => {
  "use strict";
  const maxList = 256 * 1024;
  const invalid = "Choose a Valheim profile exported as a file in Gale, or its export.r2x list.";
  function requireValue(condition, message = invalid) {
    if (!condition) throw new Error(message);
  }
  function crc32(bytes) {
    let crc = -1;
    for (const byte of bytes) {
      crc ^= byte;
      for (let n=0; n<8; n++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0);
    }
    return (crc ^ -1) >>> 0;
  }
  async function inflate(bytes, size) {
    let decoder;
    try { decoder = new DecompressionStream("deflate-raw"); }
    catch { throw Error("This browser cannot open ZIP files. Choose export.r2x from inside the file."); }
    // Bound work per decoder write, even if the declared size is dishonest.
    let offset=0;
    const source = new ReadableStream({pull(controller){
      if(offset>=bytes.length){controller.close();return;}
      controller.enqueue(bytes.subarray(offset,offset+1024));
      offset+=1024;
    }});
    const reader = source.pipeThrough(decoder).getReader();
    const out = new Uint8Array(size);
    let pos = 0;
    try {
      for (;;) {
        const {done,value} = await reader.read();
        if (done) break;
        requireValue(value.length <= out.length-pos);
        out.set(value,pos);
        pos += value.length;
      }
    } finally { await reader.cancel().catch(()=>{}); }
    requireValue(pos===size);
    return out;
  }
  async function readExport(file) {
    requireValue(file.size > 0);
    requireValue(file.size <= 32*1024*1024,"Choose the export.r2x file inside this large profile. ZIP limit is 32 MB.");
    const bytes = new Uint8Array(await file.arrayBuffer());
    const decode = raw => new TextDecoder("utf-8",{fatal:true}).decode(raw);
    if (bytes[0]!==80 || bytes[1]!==75) {
      requireValue(bytes.length<=maxList);
      return decode(bytes);
    }
    // Only the root manifest can be read. Cap both declared and streamed sizes.
    const view = new DataView(bytes.buffer);
    const u16 = i=>view.getUint16(i,true), u32 = i=>view.getUint32(i,true);
    let end = bytes.length-22;
    while(end>=Math.max(0,bytes.length-65557) && (u32(end)!==0x06054b50 || end+22+u16(end+20)!==bytes.length)) end--;
    requireValue(end>=0 && u32(end)===0x06054b50 && !u32(end+4));
    const count=u16(end+10), dir=u32(end+16);
    requireValue(count<=2048 && u16(end+8)===count && dir+u32(end+12)===end);
    let p=dir, entry;
    for(let i=0; i<count; i++) {
      requireValue(p+46<=end && u32(p)===0x02014b50 && !u16(p+34));
      const len=u16(p+28), next=p+46+len+u16(p+30)+u16(p+32);
      requireValue(next<=end);
      const name=decode(bytes.subarray(p+46,p+46+len));
      requireValue(!name.includes("\0") && !/^(?:[\\/]|[A-Za-z]:)/.test(name) && !name.split(/[\\/]/).includes(".."));
      if(name.toLowerCase()==="export.r2x") {
        requireValue(!entry && name==="export.r2x");
        const header=u32(p+42), flags=u16(p+8), method=u16(p+10);
        const compressed=u32(p+20), size=u32(p+24), crc=u32(p+16);
        requireValue(!(flags & ~0x080e) && [0,8].includes(method) && (u32(p+38)>>>28)!==10);
        requireValue(size>0 && size<=maxList && compressed<=maxList+1024);
        requireValue(header+30<=dir && u32(header)===0x04034b50 && u16(header+6)===flags &&
          u16(header+8)===method && u16(header+26)===len);
        requireValue(flags & 8 || (u32(header+14)===crc && u32(header+18)===compressed && u32(header+22)===size));
        const start=header+30+len+u16(header+28);
        requireValue(start+compressed<=dir && decode(bytes.subarray(header+30,header+30+len))===name);
        entry={data:bytes.subarray(start,start+compressed),method,size,crc};
      }
      p=next;
    }
    requireValue(p===end && entry);
    const list=entry.method===0 ? entry.data : await inflate(entry.data,entry.size);
    requireValue(list.length===entry.size && crc32(list)===entry.crc);
    return decode(list);
  }

  // Deliberately small subset of Gale's YAML. Reject ambiguous records,
  // duplicate keys and aliases rather than guessing at the required versions.
  function scalar(raw) {
    if (raw.startsWith('"')) {
      const value=JSON.parse(raw);
      requireValue(typeof value==="string");
      return value;
    }
    if(raw.startsWith("'")) {
      requireValue(/^'(?:[^']|'')*'$/.test(raw));
      return raw.slice(1,-1).replaceAll("''","'");
    }
    requireValue(!/^[&*!>|{\[]/.test(raw));
    return raw;
  }
  function parse(text) {
    const seen = new Set(), mods = new Map();
    let section="", name="", community="", item, indentation, versionFields=false, empty=false;
    function put(key,value) {
      requireValue(!Object.hasOwn(item,key));
      item[key]=value;
    }
    function finish() {
      if(!item)return;
      const id=item.name;
      requireValue(typeof id==="string" && /^[\w]{1,128}-[\w]{1,128}$/.test(id));
      requireValue(!mods.has(id) && mods.size<512);
      const version=["major","minor","patch"].map(k=>item[k]);
      requireValue(item.version && version.every(n=>typeof n==="string" && /^(?:0|[1-9]\d{0,12})$/.test(n)));
      requireValue(!Object.hasOwn(item,"pre") || /^[A-Za-z0-9.-]{1,64}$/.test(item.pre));
      requireValue(["true","false"].includes(item.enabled));
      mods.set(id,{version:version.join(".")+(item.pre?"-"+item.pre:""),enabled:item.enabled==="true",
                   source:item.source??"Thunderstore"});
      item=null;
    }
    const lines=text.split(/\r?\n/);
    requireValue(lines.length<=10000);
    for (const line of lines) {
      if (!line.trim() || line==="---" && !seen.size) continue;
      requireValue(line.length<=1024 && !/[\x00-\x1f]/.test(line));
      const top=/^([A-Za-z]\w*):(?: +(.*))?$/.exec(line);
      if(top) {
        finish();
        section=top[1];
        requireValue(!seen.has(section));
        seen.add(section);
        const value=(top[2]||"").trim();
        if(section==="profileName")name=scalar(value);
        else if(section==="community")community=scalar(value);
        else if(section==="mods"){
          requireValue(value==="" || value==="[]");
          empty=value==="[]";
        }else requireValue(["ignoredUpdates","ignoredPackageUpdates","excludedFiles"].includes(section));
        continue;
      }
      if(section!=="mods"){
        requireValue(["ignoredUpdates","ignoredPackageUpdates","excludedFiles"].includes(section) && /^ *- /.test(line));
        continue;
      }
      requireValue(!empty);
      const match=/^( *)(- )?([A-Za-z]+):(?: +(.*))?$/.exec(line);
      requireValue(match);
      const depth=match[1].length, key=match[3], raw=(match[4]||"").trim();
      if(match[2]){
        finish();
        if(indentation===undefined)indentation=depth;
        requireValue(depth===indentation && depth<=2);
        item=Object.create(null);
      }
      requireValue(item);
      if(!match[2] && depth===indentation+4){
        requireValue(versionFields && ["major","minor","patch","pre"].includes(key));
        put(key,scalar(raw));
      }else{
        requireValue(match[2] || depth===indentation+2);
        versionFields=key==="version" || key==="versionNumber";
        if(versionFields){requireValue(!raw);put("version",true);}
        else{
          requireValue(["name","enabled","source"].includes(key));
          put(key,scalar(raw));
        }
      }
    }
    finish();
    requireValue(name && name.length<=160 && !/[\x00-\x1f\u202a-\u202e\u2066-\u2069]/.test(name));
    requireValue(seen.has("mods") && (empty || mods.size>0));
    requireValue(community.toLowerCase()==="valheim",community?
      "This export is for a different game. Choose a Valheim profile.":
      "The game is unknown. Export your Valheim profile again in Gale.");
    return {name,mods};
  }

  const loader=["denikson-BepInExPack_Valheim","5.4.2360"];
  const repair=["Azumatt-AzuAreaRepair","1.1.7"];
  const boxes=["Azumatt-AzuCraftyBoxes","1.8.19"];
  const bedtime=["AugusDogus-Bedtime","1.1.0"];
  const packs={
    vanilla:{name:"Vanilla", player:[], server:[]},
    bedtime:{name:"Bedtime", player:[], server:[loader,bedtime]},
    repair:{name:"Village upkeep", player:[loader,repair], server:[bedtime]},
    builder:{name:"Builders", player:[loader,repair,boxes], server:[bedtime]}
  };
  function element(tag,text) {
    const el=document.createElement(tag);
    el.textContent=text;
    return el;
  }
  function render(out,profile,pack) {
    out.replaceChildren();
    if(!pack) {
      out.append(element("p","The server’s mod list is unknown. Ask the host which setup to compare."));
      return;
    }
    if(!profile)return;
    out.append(element("p",profile.name+" · "+pack.name));
    const list=element("ul","");
    list.style.cssText="padding-left:1.2em;line-height:1.6";
    const extras=new Map(profile.mods);
    let actions=0;
    for(const [id,want] of pack.player) {
      const got=extras.get(id);
      const name=id.split("-")[1];
      extras.delete(id);
      let status;
      if(!got)status="Missing · Add "+name+" "+want;
      else if(got.source!=="Thunderstore")status="Unknown source · Check "+id+" "+want+" on Thunderstore";
      else if(!got.enabled)status="Disabled · Enable "+name+" "+want+(got.version===want?"":" instead of "+got.version);
      else if(got.version!==want)status="Changed · "+name+" needs "+want+" (found "+got.version+")";
      else {
        list.append(element("li","Listed · "+name+" "+want));
        continue;
      }
      actions++;
      list.append(element("li",status));
    }
    for(const [id] of pack.server)extras.delete(id);
    const extra=[...extras].filter(([,mod])=>mod.enabled);
    const heading=element("strong",actions?"Check "+actions+" player "+(actions===1?"mod":"mods")+" in Gale":
      pack.player.length?"Required versions listed and enabled":"No player mods required");
    heading.style.color=actions?"#ffccad":"#a8e4d3";
    out.append(heading);
    if(list.childElementCount)out.append(list);
    if(actions)out.append(element("p","Make changes in a copy of your Gale profile. Export it again to recheck."));
    if(pack.server.length)out.append(element("p","Server only · "+pack.server.map(([id,v])=>id.split("-")[1]+" "+v).join(", ")));
    if(extra.length){
      const more=element("details","");
      more.append(element("summary","Other enabled mods · "+extra.length+" unchecked"));
      more.append(element("p","Ask the host if these extras are supported."));
      const names=element("ul","");
      for(const [id,{version}] of extra.slice(0,40)) names.append(element("li",id+" "+version));
      if(extra.length>40)names.append(element("li","See the remaining "+(extra.length-40)+" in Gale."));
      more.append(names);
      out.append(more);
    }
    out.append(element("small","This checks the exported list only. Installed files and game builds still need checking."));
  }

  return function mount(parent) {
    const details=element("details","");
    details.style.cssText="margin:10px 0;overflow-wrap:anywhere;min-width:0";
    details.dataset.gale="";
    const select=element("select","");
    const label=element("label","Compare player mods with");
    label.append(select);
    const input=element("input","");
    input.type="file";
    input.accept=".r2z,.zip,.r2x";
    input.hidden=true;
    const button=element("button","Choose Gale export");
    const clear=element("button","Clear");
    button.type=clear.type="button";
    button.className=clear.className="nightButton";
    button.onclick=()=>input.click();
    clear.hidden=true;
    const out=element("div","");
    out.setAttribute("role","status");
    const actions=element("div","");
    actions.style.cssText="display:flex;flex-wrap:wrap;gap:6px 10px;margin:6px 0";
    actions.append(button,clear);
    details.append(element("summary","Check my Gale profile"),label,
      element("p","In Gale, export your Valheim profile to a file. Game Harbor reads it on this PC without uploading or installing anything."),
      input,actions,out);
    parent.append(details);
    let target,profile,pending=false,number=0;
    function show(){
      if(!pending)render(out,profile,packs[select.value]);
    }
    select.onchange=show;
    clear.onclick=()=>{
      number++;
      profile=null;
      pending=false;
      clear.hidden=true;
      input.value="";
      show();
      button.focus();
    };
    input.onchange=async()=>{
      const file=input.files[0];
      if(!file)return;
      input.value="";
      const token=++number;
      pending=true;
      profile=null;
      clear.hidden=false;
      out.textContent="Checking the export…";
      try {
        const data=await readExport(file);
        if(token!==number)return;
        profile=parse(data);
        pending=false;
        show();
      }catch(error){
        if(token!==number)return;
        pending=false;
        out.textContent=error instanceof RangeError || error instanceof TypeError || error instanceof DOMException || error instanceof SyntaxError ?
          invalid : error.message;
      }
    };
    return key=>{
      key=Object.hasOwn(packs,key)?key:"unknown";
      if(target===key)return;
      target=key;
      select.replaceChildren();
      if(key==="unknown")select.add(new Option("Current server · unknown","unknown"));
      for(const [id,pack] of Object.entries(packs))
        select.add(new Option(pack.name+(key===id?" · selected server":""),id));
      select.value=key;
      show();
    };
  };
})();
