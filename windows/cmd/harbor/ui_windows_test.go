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
	if e = v.Bind("harborRequest", func(_ string, r request) (any, error) { return a.handle(r) }); e != nil {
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
	timeout := time.AfterFunc(50*time.Second, func() {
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
 await wait(()=>search.elements.game.options.length);
 search.elements.game.value="26.4.1";
 search.elements.query.value="ultimate vanilla+";
 search.requestSubmit();
 const card=()=>[...el("modsPanel").querySelectorAll("[data-list=packs]>.panel")].find(c=>c.textContent.includes("Superduash"));
 await wait(()=>card());
 card().querySelector("button").click();
 await wait(()=>card().querySelector('option[value="6aL9CY00"]'));
 card().querySelector('select').value="6aL9CY00";
 card().querySelector("select+button").click();
 await wait(()=>!el("modCentre").open||el("modsPanel").querySelector("[role=alert]").textContent);
 const picked=library.packs[el("pack").selectedIndex];
 if(el("modCentre").open||picked.Mods?.length!==75||el("version").value!=="26.4.1"||el("name").value!=="Test server")throw Error("Ultimate Vanilla+ "+el("modsPanel").querySelector("[role=alert]").textContent);
 el("submit").click();
 await wait(()=>selectedWorld()?.Pack?.Game==="26.4.1");
 if(selectedWorld().Pack.Mods.length!==75||!selectedWorld().Pack.ServerDefaults)throw Error("Pack did not persist");`
	}
	v.SetHtml(html + "<script>window.onerror=m=>qaResult(String(m));</script><script>" + artwork + "\n" + script + "\n" + settingsJS + "\n" + valheimJS + "\n" + dedicatedJS + "\n" + friendsJS + "\n" + social.Script + extras + `
initializeDashboard();
(async()=>{
 const wait=async test=>{for(let n=0;n<200;n++){if(test())return;await new Promise(r=>setTimeout(r,60))}throw Error("UI wait "+el("socialAlert").textContent)};
 el('people').click();
 el('registration').value='` + svc.Code + `';el('handle').value='alextest';el('register').click();
 await wait(()=>el('communityTitle').textContent.includes('alextest'));
 if(!el('socialSecret').textContent.includes("GH7/"))throw Error("Missing recovery code");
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
 el("manageMods").click();
 if(!el("modCentre").open||!visible("modsPanel")||el("name").value!=="Test server")throw Error("Lost server settings");
 ` + modrinthCheck + `
 el("closeMods").click();
 el("backHome").click();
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
