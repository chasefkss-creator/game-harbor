function initStory() {
  createStory(document.getElementById("storyPanel"),
    (operation, data) => call("story",{ID:operation,Players:JSON.stringify(data)}), true);
}
function initGuestStory(panel, request) {
  createStory(panel, request, false);
}
function createStory(panel, request, host) {
  if (!panel) return;
  const MAX_URL = 11 * 1024 * 1024 / 2;
  const node = (tag, text = "", className = "") => {
    const item = document.createElement(tag);
    if (text) item.textContent = text;
    if (className) item.className = className;
    return item;
  };
  const row = (...items) => {
    const item = node("div","","row");
    item.style.cssText = "display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin:10px 0";
    item.append(...items);
    return item;
  };
  const plural = (n, word) => n + " " + word + (n === 1 ? "" : "s");
  const duration = seconds => {
    const minutes = Math.floor(seconds / 60);
    if (seconds > 0 && !minutes) return "Under 1 min";
    return (minutes >= 60 ? Math.floor(minutes / 60) + " h " : "") + minutes % 60 + " min";
  };
  const when = at => new Date(at * 1000).toLocaleString([], {dateStyle:"medium",timeStyle:"short"});

  const details = node("details","","panel");
  const summary = node("summary","World Story");
  summary.style.justifyContent = "flex-start";
  const world = node("select");
  world.setAttribute("aria-label","World");
  world.hidden = !host;
  const notice = node("p");
  notice.setAttribute("role","status");
  const stats = node("p");
  const access = node("p");
  const controls = row();
  const composer = node("details");
  const feed = node("div");
  const more = button("Show earlier", () => load(true));
  more.hidden = true;
  details.append(summary,world,stats,access,controls,notice,composer,feed,more);
  panel.replaceChildren(details);

  let current = null, preview = false, pending = false, busy = false, turn = 0;
  const base = () => host ? {world:current?.selected || ""} : {};

  function button(text, action, primary) {
    const item = node("button",text,"nightButton" + (primary ? " primary" : ""));
    item.type = "button";
    item.onclick = async () => {
      if (busy) return;
      busy = true;
      item.disabled = true;
      notice.textContent = "";
      try { await action(item); }
      catch (error) { fail(error); }
      finally { busy = false; item.disabled = false; }
    };
    return item;
  }
  function fail(error) {
    notice.textContent = String(error?.message || error);
  }
  // Deleting needs a second click on the same button.
  function removal(id) {
    let armed = false;
    return button("Delete", async item => {
      if (!armed) {
        armed = true;
        item.textContent = "Confirm delete";
        setTimeout(() => { armed = false; item.textContent = "Delete"; },5000);
        return;
      }
      await change("remove",{id});
    });
  }
  async function change(operation, data) {
    turn++;
    await request(operation,{...base(),...data});
    await load();
  }
  async function load(earlier = false) {
    const mine = ++turn;
    const query = base();
    if (preview) query.preview = true;
    if (pending) query.pending = true;
    if (earlier && current?.story?.next) query.before = current.story.next;
    let result;
    try { result = await request("view",query); }
    catch (error) {
      if (mine === turn && !host) {
        // Access may have ended, so stop showing earlier entries.
        current = null;
        for (const item of [stats,access,controls,feed]) item.replaceChildren();
        composer.hidden = more.hidden = true;
      }
      if (mine === turn) throw error;
      return;
    }
    if (mine !== turn) return;
    current = result;
    render(earlier);
  }
  function render(earlier) {
    const chosen = current.worlds.find(item => item.id === current.selected);
    if (host && !preview) {
      world.replaceChildren(...current.worlds.map(item =>
        new Option(item.name + " · " + item.version + (item.pending ? " · " + item.pending + " to review" : ""),item.id)));
      world.value = current.selected;
    }
    world.disabled = preview;
    if (!chosen) {
      stats.textContent = "Create a Minecraft world to start its story.";
      access.textContent = "";
      controls.replaceChildren();
      feed.replaceChildren();
      composer.hidden = more.hidden = true;
      return;
    }
    const total = current.story.stats;
    stats.textContent = [plural(total.sessions,"session"),duration(total.seconds) + " hosted",
      plural(total.milestones,"milestone"),"peak " + plural(total.peak,"player")].join(" · ") +
      (total.partial ? ". Some sessions have missing details." : "");
    access.textContent = preview
      ? (chosen.shared ? "This is what a friend with access sees." : "Sharing is off. Friends would see this if you turned it on.")
      : host
        ? (chosen.shared ? "Shared with friends who have access to this world. They see session summaries, selected milestones and shared memories."
          : "Private. Only this PC can see this story.")
        : "Your notes and photos go to the host for review.";
    controls.replaceChildren(button("Refresh",() => load()));
    if (host) {
      if (!preview) {
        controls.append(button(chosen.shared ? "Turn off sharing" : "Turn on sharing",
          () => change("sharing",{allow:!chosen.shared})));
        controls.append(button(pending ? "Show full story" : "Review" + (chosen.pending ? " (" + chosen.pending + ")" : ""),
          () => { pending = !pending; return load(); }));
      }
      controls.append(button(preview ? "Exit preview" : "Preview as friend",
        () => { preview = !preview; pending = false; return load(); }));
    }
    composer.hidden = preview || pending;
    shareRow.hidden = !host || !chosen.shared;
    if (shareRow.hidden) share.checked = false;
    const cards = current.story.entries.map(entry => entry.kind === "session" ? session(entry) : memory(entry,chosen));
    if (earlier) feed.append(...cards);
    else feed.replaceChildren(...cards);
    if (!feed.childElementCount) feed.append(node("p",pending ? "Nothing to review." : "Nothing here yet. Sessions appear after the server stops."));
    more.hidden = !current.story.next;
  }
  function card() {
    const item = node("article");
    item.style.cssText = "border-top:1px solid #393d5d;padding:14px 0;overflow-wrap:anywhere";
    return item;
  }
  function session(entry) {
    const item = card();
    item.append(node("b","Session · " + when(entry.at)));
    item.append(node("p",[entry.ended ? duration(entry.seconds || 0) : "End not recorded",
      plural(entry.players || 0,"player") + " seen","peak " + (entry.peak || 0),
      plural(entry.milestoneCount || 0,"milestone"),"Minecraft " + entry.version].join(" · ")));
    if (entry.partial) item.append(node("p","Some details are missing from the server log."));
    const awards = entry.milestones || [];
    if (awards.length) {
      const list = node("ul");
      list.append(...awards.map(award => node("li",award.title + (award.player ? " · " + award.player : ""))));
      item.append(list);
    }
    if (entry.names?.length) {
      const names = node("details");
      names.append(node("summary","Player details"),node("p",entry.names.join(", ")));
      item.append(names);
    }
    return item;
  }
  function memory(entry, chosen) {
    const item = card();
    const state = {private:"Private",pending:"Waiting for review",shared:"Shared"}[entry.visibility];
    item.append(node("b",entry.author + " · " + when(entry.at)));
    if (!preview && (host || entry.visibility !== "shared")) item.append(node("p",state));
    if (entry.photo) {
      const holder = node("div");
      const show = button("Show photo",async () => {
        const result = await request("photo",{...base(),id:entry.id});
        const picture = node("img");
        picture.alt = entry.caption || "Photo from " + entry.author;
        picture.style.cssText = "display:block;max-width:100%;max-height:70vh;border-radius:12px;margin:10px 0";
        picture.src = result.photo;
        holder.replaceChildren(picture);
      });
      holder.append(row(show));
      item.append(holder);
    }
    if (entry.caption) {
      const text = node("p",entry.caption);
      text.style.whiteSpace = "pre-wrap";
      item.append(text);
    }
    const actions = row();
    if (host && !preview) {
      if (entry.visibility === "shared") actions.append(button("Stop sharing",() => change("publish",{id:entry.id,allow:false})));
      else if (chosen.shared) actions.append(button(entry.mine ? "Share" : "Approve",() => change("publish",{id:entry.id,allow:true}),true));
      else if (!entry.mine) actions.append(node("span","Turn on sharing to approve."));
    }
    if (!preview && (host || entry.mine)) actions.append(removal(entry.id));
    if (actions.childElementCount) item.append(actions);
    return item;
  }

  // The preview canvas contains exactly the pixels that will be sent.
  const caption = node("textarea");
  caption.maxLength = 400;
  caption.rows = 3;
  caption.placeholder = "What happened?";
  caption.setAttribute("aria-label","Note");
  caption.style.cssText = "display:block;width:100%;box-sizing:border-box;margin:10px 0;padding:10px;border-radius:12px;font:inherit;background:#191d37;color:#f6f4ff;border:1px solid #393d5d";
  const file = node("input");
  file.type = "file";
  file.accept = "image/png,image/jpeg";
  file.setAttribute("aria-label","Screenshot");
  const canvas = node("canvas");
  canvas.setAttribute("role","img");
  canvas.setAttribute("aria-label","Photo preview");
  // The dashboard positions its game canvases absolutely.
  canvas.style.cssText = "position:static;display:block;width:auto;height:auto;max-width:100%;max-height:50vh;border-radius:12px;margin:10px 0";
  const slider = (name, min, max, value) => {
    const label = node("label",name + " ");
    const input = node("input");
    Object.assign(input,{type:"range",min,max,step:.01,value});
    input.oninput = () => draw();
    label.append(input);
    return {label,input};
  };
  const zoom = slider("Zoom",1,5,1), across = slider("Left / right",0,1,.5), down = slider("Up / down",0,1,.5);
  const clear = button("Remove photo",() => reset());
  const crop = node("div");
  crop.append(canvas,row(zoom.label,across.label,down.label,clear),
    node("p","Crop out private chat, names or coordinates before saving."));
  crop.hidden = true;
  const share = node("input");
  share.type = "checkbox";
  const shareRow = node("label");
  shareRow.append(share," Share with friends now");
  shareRow.hidden = true;
  let bitmap = null, picking = 0;

  function reset() {
    picking++;
    bitmap?.close();
    bitmap = null;
    file.value = "";
    crop.hidden = true;
  }
  function draw(limit = 1280) {
    if (!bitmap) return;
    const width = bitmap.width / zoom.input.value, height = bitmap.height / zoom.input.value;
    const scale = Math.min(1,limit / Math.max(width,height));
    canvas.width = Math.max(1,Math.round(width * scale));
    canvas.height = Math.max(1,Math.round(height * scale));
    canvas.getContext("2d").drawImage(bitmap,(bitmap.width - width) * across.input.value,
      (bitmap.height - height) * down.input.value,width,height,0,0,canvas.width,canvas.height);
  }
  function encode() {
    if (!bitmap) return "";
    for (let limit = 1280; limit >= 320; limit = Math.floor(limit * .8)) {
      draw(limit);
      const url = canvas.toDataURL("image/png");
      if (url.length <= MAX_URL) return url;
    }
    throw Error("Choose a smaller screenshot or crop it and try again.");
  }
  file.onchange = async () => {
    const chosen = file.files[0];
    if (!chosen) return reset();
    const mine = ++picking;
    notice.textContent = "";
    try {
      if (!["image/png","image/jpeg"].includes(chosen.type)) throw Error("Choose a PNG or JPEG screenshot.");
      if (chosen.size > 16 * 1024 * 1024) throw Error("Choose a screenshot up to 16 MiB.");
      let next;
      try { next = await createImageBitmap(chosen); }
      catch { throw Error("Choose the screenshot again. Harbor couldn’t read this image."); }
      if (mine !== picking) return next.close();
      bitmap?.close();
      bitmap = next;
      zoom.input.value = 1;
      across.input.value = down.input.value = .5;
      crop.hidden = false;
      draw();
    } catch (error) {
      if (mine === picking) { reset(); fail(error); }
    }
  };
  const heading = node("summary","Add a memory");
  heading.style.justifyContent = "flex-start";
  composer.append(heading,caption,file,crop,shareRow,row(button(host ? "Save memory" : "Send for review",async () => {
    const photo = encode();
    if (!photo && !caption.value.trim()) throw Error("Write a note or choose a screenshot.");
    await request("add",{...base(),photo,caption:caption.value,share:host && share.checked});
    caption.value = "";
    share.checked = false;
    reset();
    composer.open = false;
    await load();
    notice.textContent = host ? "Memory saved." : "Sent to the host for review.";
  },true)));

  world.onchange = () => {
    current = {...current,selected:world.value};
    pending = false;
    share.checked = false;
    notice.textContent = "";
    load().catch(fail);
  };
  details.ontoggle = () => {
    if (details.open) load().catch(fail);
  };
}
