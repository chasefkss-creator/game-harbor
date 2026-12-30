package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"gameharbor/windows/internal/preflight"
	"golang.org/x/sys/windows"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

type firewallTarget struct {
	Label, Program, Protocol string
	Port                     int
}
type firewallPlan struct {
	Address, Subnet string
	Targets         []firewallTarget
}

//go:embed firewall.ps1
var firewallScript string

// Never interpolate paths, adapter names or other host data as script text.
func firewallCommand(plan firewallPlan, apply bool) (string, error) {
	ip, ipErr := netip.ParseAddr(plan.Address)
	subnet, prefixErr := netip.ParsePrefix(plan.Subnet)
	if ipErr != nil || prefixErr != nil || !ip.Is4() || !ip.IsPrivate() || !subnet.Contains(ip) || subnet != subnet.Masked() || !subnet.Addr().IsPrivate() || subnet.Bits() < 16 || subnet.Bits() > 30 {
		return "", errors.New("Select a trusted private IPv4 network with a /16 to /30 subnet.")
	}
	if len(plan.Targets) == 0 || len(plan.Targets) > 24 {
		return "", errors.New("Start a supported LAN server or turn on home sharing first.")
	}
	for _, t := range plan.Targets {
		if t.Port < 1024 || t.Port > 65535 || (t.Protocol != "TCP" && t.Protocol != "UDP") ||
			(t.Program == "" && t.Label != "Valheim") || (t.Program != "" && (!filepath.IsAbs(t.Program) || strings.HasPrefix(t.Program, `\\`) || !strings.EqualFold(filepath.Ext(t.Program), ".exe"))) ||
			strings.ContainsAny(t.Program+t.Label, "\r\n\x00*?") {
			return "", errors.New("Cannot verify this server program or port. Check your game settings.")
		}
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf("$apply=$%t\n$payload='%s'\n", apply, base64.StdEncoding.EncodeToString(data)) + firewallScript
	raw, _ := binary.Append(nil, binary.LittleEndian, utf16.Encode([]rune(script)))
	arg := base64.StdEncoding.EncodeToString(raw)
	if len(arg) > 29500 {
		return "", errors.New("Too many server details for one review. Stop unused servers first.")
	}
	return arg, nil
}

func runFirewall(plan firewallPlan, apply bool) ([]byte, error) {
	arg, err := firewallCommand(plan, apply)
	if err != nil {
		return nil, err
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	exe := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	args := []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", arg}
	timeout := 30 * time.Second
	if apply {
		// The only elevated process runs the same embedded checker with the
		// reviewed subset. It reads no script or config from a writable directory.
		timeout = 3 * time.Minute
		args = []string{"-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'; $p=Start-Process -FilePath (Join-Path $PSHOME 'powershell.exe') -ArgumentList '-NoProfile -NonInteractive -EncodedCommand ` + arg + `' -WorkingDirectory $PSHOME -Verb RunAs -Wait -PassThru; exit $p.ExitCode`}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		if apply {
			return nil, errors.New("Windows did not finish the firewall changes. Review again to see which rules are still missing.")
		}
		if cmd.ProcessState == nil {
			return nil, errors.New("Could not start Windows PowerShell.")
		}
		switch cmd.ProcessState.ExitCode() {
		case 10:
			return nil, errors.New("Use a trusted Private network with Windows Firewall active. Game Harbor will not change the network profile.")
		case 11:
			return nil, errors.New("The selected home network changed. Check network settings first.")
		case 12:
			return nil, errors.New("A Windows Firewall block or conflicting rule needs manual review. No rules changed.")
		}
		return nil, errors.New("Could not check Windows Firewall. Check Windows Security manually.")
	}
	return out, nil
}

// Called only by the host dashboard under a.gate, never by guest requests.
func (a *app) reviewFirewall() error {
	settings, e := preflight.Load(a.home)
	if e != nil || preflight.ValidateNetwork(settings.Network) != nil {
		return errors.New("Choose a trusted home network first.")
	}
	plan := firewallPlan{settings.Network.Address.String(), settings.Network.Subnet.String(), a.firewallTargets()}
	out, e := runFirewall(plan, false)
	if e != nil {
		return e
	}
	var result struct {
		Missing []firewallTarget
		Checks  []string
	}
	if json.Unmarshal(out, &result) != nil || len(result.Checks) != len(plan.Targets) {
		return errors.New("Could not read the Windows Firewall check. No changes made.")
	}
	var msg strings.Builder
	for i, status := range result.Checks {
		t := plan.Targets[i]
		var detail string
		switch status {
		case "unbound":
			detail = "No local listener found. Wait for startup and check the server log."
		case "unverified":
			detail = "Could not verify the program using this port. Check for a second server."
		case "block":
			detail = "Potential blocking rule. Review this program in Windows Firewall."
		case "allowed":
			detail = "Listening with a matching allow rule."
		case "missing":
			continue
		default:
			return errors.New("Unknown firewall check result. No changes made.")
		}
		fmt.Fprintf(&msg, "%s · %s %d — %s\n", t.Label, t.Protocol, t.Port, detail)
	}
	if len(result.Missing) == 0 {
		msg.WriteString("\nNo changes proposed. Test from another home device to confirm access.")
		a.window.Message("Windows Firewall", msg.String(), 0x40)
		return nil
	}
	fmt.Fprintf(&msg, "\nAllow inbound connections from %s to %s on Private networks only?\n", plan.Subnet, plan.Address)
	for _, t := range result.Missing {
		fmt.Fprintf(&msg, "\n%s · %s %d\n%s\n", t.Label, t.Protocol, t.Port, t.Program)
	}
	msg.WriteString("\nThese rules stay until removed under Game Harbor in Windows Firewall with Advanced Security. Windows will ask for administrator approval.")
	if a.window.Message("Review Windows Firewall", msg.String(), 0x134) != 6 {
		return nil
	}
	plan.Targets = result.Missing
	if _, err := runFirewall(plan, true); err != nil {
		return err
	}
	a.window.Message("Windows Firewall", "Rules checked. Test from another device on your home network. Existing blocks and network isolation may still prevent access.", 0x40)
	return nil
}
