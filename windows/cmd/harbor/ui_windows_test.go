package main

import (
	"gameharbor/windows/internal/minecraft"
	"gameharbor/windows/internal/social"
	webview "github.com/jchv/go-webview2"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Opt-in as the WebView creates a real window. Only uses temporary data.
func TestSocialUI(t *testing.T) {
	if os.Getenv("GH_UI_TEST") != "1" {
		t.Skip()
	}
	// WebView2 may retain files until the native test process exits.
	if os.Getenv("GH_UI_DATA") == "" {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestSocialUI$")
		cmd.Env = append(os.Environ(), "GH_UI_DATA="+dir)
		output, e := cmd.CombinedOutput()
		time.Sleep(1200 * time.Millisecond)
		if e != nil {
			t.Fatalf("UI failed %s: %v", output, e)
		}
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	home := os.Getenv("GH_UI_DATA")
	useTempPackDownloads(t)
	svc, e := social.Start(t.TempDir(), "127.0.0.1:0", "")
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	a := &app{home: home, host: minecraft.New(), packs: append([]minecraft.Pack{minecraft.Vanilla("")}, minecraft.Presets()...)}
	a.community.Home = home
	defer a.community.Close()
	v := webview.NewWithOptions(webview.WebViewOptions{DataPath: home, WindowOptions: dashboardSize()})
	if v == nil {
		t.Fatal("webview")
	}

	defer v.Destroy()
	done := make(chan string, 1)
	if e = v.Bind("harborRequest", func(_ string, r request) (any, error) {
		if r.Action == "community" {
			return nil, a.communityCall(r, func(js string) { v.Dispatch(func() { v.Eval(js) }) })
		}
		return a.handle(r)
	}); e != nil {
		t.Fatal(e)
	}
	if e = v.Bind("qaResult", func(s string) {
		select {
		case done <- s:
		default:
		}
		v.Dispatch(func() { v.Terminate() })
	}); e != nil {
		t.Fatal(e)
	}
	timeout := time.AfterFunc(90*time.Second, func() {
		select {
		case done <- "timeout":
		default:
		}
		v.Dispatch(func() { v.Terminate() })
	})
	defer timeout.Stop()
	html := strings.Replace(dashboard, "<!--COMMUNITY-->", social.Panel, 1)
	var modrinthCheck string
	if os.Getenv("GH_MODRINTH_UI_TEST") == "1" {
		modrinthCheck = ` const search=el("modsPanel").querySelector("form[data-form=search]");
 await wait(()=>search.elements.game.options.length>1);
 if(search.elements.game.value!=="")throw Error("Expected all Minecraft versions");
 search.elements.game.value="26.3";
 search.elements.query.value="dreamcraft";
 search.requestSubmit();
 const packResults=()=>[...el("modsPanel").querySelectorAll("[data-list=packs]>.panel")];
 const dream=()=>packResults().find(c=>c.textContent.includes("DreamcraftRPG"));
 await wait(()=>dream());
 if(!el("modsPanel").querySelector("[data-pack-notice]").textContent.includes("26.3"))throw Error("Missing version fallback");
 dream().querySelector("button").click();
 await wait(()=>dream().querySelector('option[value="oGMvaNza"]'));
 const dreamButtons=[...dream().querySelectorAll("button")].filter(b=>!b.hidden).map(b=>b.textContent);
 if(!dreamButtons.includes("Save for launcher only")||dreamButtons.includes("Use this pack")||!dream().textContent.includes("1.20.1")||!dream().textContent.toLowerCase().includes("forge"))throw Error("Dreamcraft download or compatibility");
 if(!el("modsPanel").textContent.includes("Browse CurseForge"))throw Error("Missing CurseForge option");
 for(const [Project,Version,title,game,loader,java] of [["DrK7FwQ7","rQYtNAVI","Magic and rituals","1.20.1","Forge 47.2.17","17"],["lO7bEBIc","Mp1gCapq","Iron's Magic","1.21.1","NeoForge 21.1.90","21"],["XwZZEnUI","3GU7BA0G","Crazy Craft 5.0","1.16.5","Forge 36.2.39","8"]]){
   await packRequest("download",{Project,Version});
   el("closeMods").click();
   await refreshPackDownloads();
   const option=[...el("pack").options].find(o=>o.downloadInfo?.Version===Version);
   if(!option||!option.textContent.includes(title))throw Error("Missing saved "+title);
   setPack(option.value);
   if(!visible("verifyDownload")||!el("submit").disabled||!el("profileSave").disabled)throw Error("Unverified selection not blocked");
   el("verifyDownload").click();
   await wait(()=>!pending);
   if(!el("requirements").textContent.includes(loader)||!el("requirements").textContent.includes("Java "+java)||el("version").value!==game||!el("version").disabled||el("submit").disabled||el("name").value!=="Test server")throw Error("Failed to select "+title+" "+el("downloadHint").textContent);
   el("findPack").click();
   search.elements.game.value="";
   search.elements.query.value=title;
   search.requestSubmit();
   const result=()=>packResults().find(c=>c.querySelector("strong")?.textContent===title);
   await wait(()=>result());
   result().querySelector("button").click();
   await wait(()=>result().querySelector("select"));
   const select=result().querySelector("select"), apply=result().querySelector("select+button");
   if(select.value!==Version||apply.hidden||apply.textContent!=="Use this pack")throw Error("Missing preferred hostable release for "+title);
   apply.click();
   await wait(()=>!el("modCentre").open||el("modsPanel").querySelector("[role=alert]").textContent);
   if(el("modCentre").open||library.packs.filter(p=>p.SyncCode?.startsWith("GH1."+Project+"."+Version+".")).length!==1||el("version").value!==game)throw Error("Failed to reuse "+title);
   el("findPack").click();
 }
 search.elements.game.value="";
 search.elements.query.value="Light Craft";
 search.requestSubmit();
 const light=()=>packResults().find(c=>c.querySelector("strong")?.textContent==="Light Craft - FPS Boost Max"&&c.textContent.includes("26.4.1"));
 await wait(()=>light());
 light().querySelector("button").click();
 await wait(()=>light().querySelector('option[value="vexk1awM"]'));
 const lightVersion=light().querySelector("select");
 lightVersion.value="vexk1awM";
 lightVersion.dispatchEvent(new Event("change"));
 const lightUse=light().querySelector("select+button");
 if(lightUse.hidden||lightUse.textContent!=="Use matching vanilla server")throw Error("Light Craft hosting unavailable");
 lightUse.click();
 await wait(()=>!el("modCentre").open||el("modsPanel").querySelector("[role=alert]").textContent);
 if(el("modCentre").open||library.packs[el("pack").selectedIndex]?.ClientRelease!=="dbISuLXJ.vexk1awM"||el("version").value!=="26.4.1"||el("submit").disabled)throw Error("Light Craft did not select its server");
 el("findPack").click();
 search.elements.game.value="26.4.1";
 search.elements.query.value="ultimate vanilla+";
 search.requestSubmit();
 const card=()=>[...el("modsPanel").querySelectorAll("[data-list=packs]>.panel")].find(c=>c.textContent.includes("Superduash"));
 await wait(()=>card());
 card().querySelector("button").click();
 await wait(()=>card().querySelector('option[value="6aL9CY00"]'));
 card().querySelector('select').value="6aL9CY00";
 card().querySelector("select").dispatchEvent(new Event("change"));
 const use=card().querySelector("select+button");
 if(use.hidden||use.textContent!=="Use this pack"||!card().querySelector("select").selectedOptions[0].textContent.includes("Minecraft 26.4.1"))throw Error("Missing server selection");
 use.click();
 await wait(()=>!el("modCentre").open||el("modsPanel").querySelector("[role=alert]").textContent);
 const picked=library.packs[el("pack").selectedIndex];
 if(el("modCentre").open||!picked.SyncCode?.startsWith("GH1.kUSmramu.6aL9CY00.26.4.1.0.20.1.")||picked.Mods?.length!==75||el("version").value!=="26.4.1"||el("name").value!=="Test server")throw Error("Ultimate Vanilla+ "+el("modsPanel").querySelector("[role=alert]").textContent);
 el("submit").click();
 await wait(()=>selectedWorld()?.Pack?.Game==="26.4.1");
 if(selectedWorld().Pack.Mods.length!==75||!selectedWorld().Pack.ServerDefaults)throw Error("Pack did not persist");
 if(visible("pack")||!visible("savedPackTitle"))throw Error("Unclear saved pack");
 el("manageMods").click();
 finishPack({pack:library.packs[fo],index:fo});
 if(!visible("packReady")||!selectedWorld())throw Error("Existing world changed silently");
 el("packReady").querySelector("button").click();
 if(selectedWorld()||el("pack").selectedIndex!==fo||el("version").value!=="26.3"||!visible("chosenVersion")||visible("version")||!visible("packResult"))throw Error("Start new world from the saved pack");`
	}
	v.SetHtml(html + "<script>window.onerror=m=>qaResult(String(m));</script><script>" + artwork + "\n" + script + "\n" + settingsJS + "\n" + valheimJS + "\n" + dedicatedJS + "\n" + friendsJS + "\n" + social.Script + extras + `
// Keep this local WebView fixture off the public service.
const testStartup=startCommunity;
startCommunity=(rpc,...rest)=>testStartup(q=>q.Op==='testConnection'&&q.ID==='startup'
 ?Promise.resolve({Connection:'signedout',Public:true}):rpc(q),...rest);
initializeDashboard();
(async()=>{
 const wait=async test=>{for(let n=0;n<200;n++){if(test())return;await new Promise(r=>setTimeout(r,60))}throw Error("UI wait "+el("socialAlert").textContent)};
 el('people').click();
 el('registration').value='` + svc.Code + `';el('handle').value='alextest';el('register').click();
 await wait(()=>el('communityTitle').textContent.includes('alextest'));
 if(!el('socialSecret').textContent.includes("GH7/"))throw Error("Missing recovery code");
 if(!el("connectionChoice").textContent.includes("Home network only")||el("friendCode").hidden)throw Error("Expected home and friend signup choices");
 el("friendCode").click();
 await wait(()=>el("socialSecret").textContent.includes("/friend-"));
 el("revokeFriendCode").click();
 await wait(()=>el("socialStatus").textContent.includes("cancelled"));
 el("connectionChoice").querySelector("button").click();
 await wait(()=>!el("welcome").hidden&&el("connectionChoice").textContent.includes("Back to home account"));
 if(!el("hostCommunity").hidden||el("register").textContent!=="Create online account")throw Error("Expected online registration");
 el("connectionChoice").querySelector("button").click();
 await wait(()=>el("communityTitle").textContent.includes("alextest"));
 el("socialTabs").lastChild.click();el("mcName").value="HarborTest";el('savePerson').click();
 await wait(()=>el("socialStatus").textContent==="Profile saved.");
 el("getDevice").click();await wait(()=>el("socialSecret").textContent.includes("GH7/"));
 await wait(()=>["nightPanel","modsPanel","trialsPanel","storyPanel","prismTools","exportPanel","sourcesPanel"].every(id=>el(id).children.length));
 el("myServers").click();
 const visible=id=>!!el(id).getClientRects().length;
 if(!home()||document.querySelectorAll(".games .game").length!==5||["modCentre","editor","nightPanel","trialsPanel","storyPanel","paired"].some(visible))throw Error("Unexpected home panels");
 document.querySelector('.game[data-id=minecraft]').click();
 if(!visible("pack")||!el("pack").closest("#minecraft")||visible("serverHome"))throw Error("Missing modpack in game settings");
 const setPack=value=>{el("pack").value=value;el("pack").dispatchEvent(new Event("change"))};
 const fo=library.packs.findIndex(p=>p.Name.includes("Fabulously Optimized")&&p.Game==="26.3");
 if(fo<0)throw Error("Missing 26.3 preset");
 el("name").value="Test server";
 setPack(String(fo));
 if(el("version").value!=="26.3"||!el("version").disabled)throw Error("Wrong pack version");
 for(const [action,id] of [["browse","modsPanel"],["mods","sourcesPanel"]]){
   setPack(action);
   if(!el("modCentre").open||!visible(id)||el("pack").selectedIndex!==fo)throw Error("Modpack menu "+action);
   el("closeMods").click();
 }
 el("findPack").click();
 if(!el("modCentre").open||!visible("modsPanel")||el("name").value!=="Test server")throw Error("Lost server settings");
 el("closeMods").click();
 el("manageMods").click();
 if(!el("modCentre").open)throw Error("Manage mods did not open");
 ` + modrinthCheck + `
 el("closeMods").click();
 el("backHome").click();
 el("openPrism").click();
 const stuck=el("prismTools").querySelector("[data-recovery] button");
 if(stuck?.textContent!=="Find a stuck game"||!stuck.getClientRects().length)throw Error("Stuck game recovery unavailable");
 el("closeMods").click();
 for(const button of document.querySelectorAll("[data-tool]")){
   button.click();
   if(!visible(button.dataset.tool)||visible("serverHome"))throw Error("Tool navigation "+button.dataset.tool);
   el("backHome").click();
 }
 for(const game of ["zomboid","palworld","valheim","terraria","minecraft"])selectGame(game);
await wait(()=>el("terraWorld")&&el("mcPanel").textContent.includes("Make it rain"));
qaResult("ok");
})().catch(e=>qaResult(String(e)));
</script></body></html>`)
	v.Run()
	if result := <-done; result != "ok" {
		t.Fatal(result)
	}
}
