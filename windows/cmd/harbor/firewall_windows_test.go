package main

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestFirewallCommand(t *testing.T) {
	target := firewallTarget{"Game Night", `C:\Games\Boof's $(example)\Game Harbor.exe`, "TCP", 18880}
	plan := firewallPlan{"192.168.5.20", "192.168.5.0/24", []firewallTarget{target}}
	for _, apply := range []bool{false, true} {
		arg, e := firewallCommand(plan, apply)
		if e != nil {
			t.Fatal(e)
		}
		b, e := base64.StdEncoding.DecodeString(arg)
		if e != nil {
			t.Fatal(e)
		}
		units := make([]uint16, len(b)/2)
		if _, e := binary.Decode(b, binary.LittleEndian, units); e != nil {
			t.Fatal(e)
		}
		s := string(utf16.Decode(units))
		if strings.Contains(s, "$(example)") || strings.HasPrefix(s, "$apply=$true") != apply || !strings.Contains(s, "-Profile Private -Action Allow") || !strings.Contains(s, "-RemoteAddress $plan.Subnet") {
			t.Fatal("unexpected command")
		}
	}
	for _, bad := range []firewallTarget{{"Game Night", "", "TCP", 18880}, {"Game Night", target.Program, "Any", 18880}, {"Minecraft", target.Program, "TCP", 22}, {"Minecraft", "java.exe", "TCP", 25565}} {
		plan.Targets = []firewallTarget{bad}
		if _, e := firewallCommand(plan, true); e == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	plan.Targets = []firewallTarget{target}
	for _, bad := range []string{"0.0.0.0/0", "192.168.6.0/24", "10.0.0.0/8", "192.168.5.20/32"} {
		plan.Subnet = bad
		if _, e := firewallCommand(plan, true); e == nil {
			t.Fatal(bad)
		}
	}
}

// Exercise the embedded script in Windows PowerShell. Mock
// the network, process and firewall commands to avoid machine-specific results.
func TestFirewallReviewOnWindows(t *testing.T) {
	plan := firewallPlan{"192.168.5.20", "192.168.5.0/24", []firewallTarget{{"Minecraft", `C:\Games\Java.exe`, "TCP", 25565}}}
	const mocks = `
function Get-NetIPAddress { [pscustomobject]@{PrefixLength=24;InterfaceIndex=1} }
function Get-NetConnectionProfile { [pscustomobject]@{NetworkCategory='Private'} }
function Get-NetFirewallProfile { [pscustomobject]@{Enabled='True'} }
function Get-NetTCPConnection { [pscustomobject]@{LocalAddress='0.0.0.0';OwningProcess=1234} }
function Get-Process { [pscustomobject]@{Path='C:\Games\Java.exe'} }
function Get-NetFirewallApplicationFilter {}
function Get-NetFirewallRule {}
function New-NetFirewallRule {throw "No write during review"}
`
	original := firewallScript
	defer func() { firewallScript = original }()
	firewallScript = mocks + original
	b, err := runFirewall(plan, false)
	if err != nil || !strings.Contains(string(b), "25565") {
		t.Fatalf("review: %v %q", err, b)
	}
	firewallScript = mocks + "function Get-NetConnectionProfile { [pscustomobject]@{NetworkCategory='Public'} }\n" + original
	if _, e := runFirewall(plan, false); e == nil || !strings.Contains(e.Error(), "Private") {
		t.Fatalf("wrong profile: %v", e)
	}
	firewallScript = mocks + "function Get-Process { [pscustomobject]@{Path='C:\\Other.exe'} }\n" + original
	if b, e := runFirewall(plan, false); e != nil || !strings.Contains(string(b), "unverified") || strings.Contains(string(b), "25565") {
		t.Fatalf("wrong process: %v %q", e, b)
	}
	firewallScript = mocks + `
function Get-NetFirewallApplicationFilter { [pscustomobject]@{Program='C:\Games\Java.exe'} }
function Get-NetFirewallRule { [pscustomobject]@{Enabled='True';Direction='Inbound';Profile='Private';Action='Allow'} }
function Get-NetFirewallPortFilter { [pscustomobject]@{Protocol='TCP';LocalPort='25565'} }
function Get-NetFirewallAddressFilter { [pscustomobject]@{LocalAddress='192.168.5.20';RemoteAddress='192.168.5.0/255.255.255.0'} }
` + original
	if b, e := runFirewall(plan, false); e != nil || !strings.Contains(string(b), "allowed") || strings.Contains(string(b), "25565") {
		t.Fatalf("existing dotted-mask rule: %v %q", e, b)
	}

	firewallScript = strings.Replace(firewallScript, "Action='Allow'", "Action='Block'", 1)
	if b, e := runFirewall(plan, false); e != nil || !strings.Contains(string(b), "block") || strings.Contains(string(b), "25565") {
		t.Fatalf("existing block: %v %q", e, b)
	}
	firewallScript = mocks + "function Get-NetTCPConnection {}\n" + original
	if b, e := runFirewall(plan, false); e != nil || !strings.Contains(string(b), "unbound") {
		t.Fatalf("inactive port: %v %q", e, b)
	}
}
