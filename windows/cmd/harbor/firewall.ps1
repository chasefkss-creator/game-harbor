# Embedded in the host. $payload contains JSON data only.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$env:PSModulePath = Join-Path $PSHOME 'Modules'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$plan = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($payload)) | ConvertFrom-Json
$ip = @(Get-NetIPAddress -AddressFamily IPv4 -IPAddress $plan.Address -ErrorAction SilentlyContinue)
if ($ip.Count -ne 1 -or $ip[0].PrefixLength -ne [int]$plan.Subnet.Split('/')[1]) {exit 11}
# NetSecurity can return a dotted IPv4 mask for a CIDR rule we added.
$bits = [int]$plan.Subnet.Split('/')[1]
$mask = (0..3 | ForEach-Object { 256 - [math]::Pow(2, 8 - [math]::Max(0, [math]::Min(8, $bits - 8*$_))) }) -join '.'
$subnetMask = $plan.Subnet.Split('/')[0] + '/' + $mask
$network = Get-NetConnectionProfile -InterfaceIndex $ip[0].InterfaceIndex
if ($network.NetworkCategory -ne 'Private' -or (Get-NetFirewallProfile -Name Private -PolicyStore ActiveStore).Enabled -ne 'True') {exit 10}
$missing = @()
$checks = @()
foreach ($t in $plan.Targets) {
    if ($t.Protocol -eq 'TCP') {
        $ports = Get-NetTCPConnection -LocalPort $t.Port -State Listen -ErrorAction SilentlyContinue
    } else {
        $ports = Get-NetUDPEndpoint -LocalPort $t.Port -ErrorAction SilentlyContinue
    }
    $owners = @($ports | Where-Object { $_.LocalAddress -in @('0.0.0.0','::',$plan.Address) } | Select-Object -ExpandProperty OwningProcess -Unique)
    $path = $null
    if ($owners.Count -eq 1) { $path = (Get-Process -Id $owners[0] -ErrorAction SilentlyContinue).Path }
    if (!$path -or ($t.Program -and $path -ne $t.Program) -or (!$t.Program -and [IO.Path]::GetFileName($path) -ne 'valheim_server.exe')) {
        if ($apply) {exit 11}
        if ($owners.Count -eq 0) { $checks += 'unbound' } else { $checks += 'unverified' }
        continue
    }
    $t.Program = $path
    $key = "$path|$($t.Protocol)|$($t.Port)|$($plan.Address)|$($plan.Subnet)"
    $id = 'GameHarbor-' + [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes($key))).Replace('-','')
    $allowed = $false
    $blocked = $false
    $apps = Get-NetFirewallApplicationFilter -PolicyStore ActiveStore -Program $path -ErrorAction SilentlyContinue
    foreach ($app in $apps) {
        if ($app.Program -ne $path) {continue}
        foreach ($r in @($app | Get-NetFirewallRule)) {
            if ($r.Enabled -ne 'True' -or $r.Direction -ne 'Inbound' -or "$($r.Profile)" -notmatch 'Private|Any') {continue}
            $f = $r | Get-NetFirewallPortFilter
            if ($f.Protocol -notin @('Any',$t.Protocol) -or ('Any' -notin $f.LocalPort -and "$($t.Port)" -notin $f.LocalPort)) {continue}
            if ($r.Action -eq 'Block') { $blocked = $true; continue }
            $a = $r | Get-NetFirewallAddressFilter
            if (($a.LocalAddress -contains 'Any' -or $a.LocalAddress -contains $plan.Address) -and
                ($a.RemoteAddress -contains 'Any' -or $a.RemoteAddress -contains 'LocalSubnet' -or $a.RemoteAddress -contains $plan.Subnet -or $a.RemoteAddress -contains $subnetMask)) {$allowed = $true}
        }
    }
    if ($blocked) {
        if ($apply) {exit 12}
        $checks += 'block'
        continue
    }
    if ($allowed) { $checks += 'allowed'; continue }
    if (Get-NetFirewallRule -Name $id -PolicyStore ActiveStore -ErrorAction SilentlyContinue) {exit 12}
    if (!$apply) { $checks += 'missing'; $missing += $t; continue }
    New-NetFirewallRule -Name $id -Group 'Game Harbor' -DisplayName "Game Harbor - $($t.Label) $($t.Protocol) $($t.Port)" -Direction Inbound -Profile Private -Action Allow -Program $path -Protocol $t.Protocol -LocalPort $t.Port -LocalAddress $plan.Address -RemoteAddress $plan.Subnet -EdgeTraversalPolicy Block | Out-Null
}
@{Missing=$missing;Checks=$checks} | ConvertTo-Json -Compress
