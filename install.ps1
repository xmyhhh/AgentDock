# Install a prebuilt AgentDock binary from GitHub Releases.
#
#   powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/xmyhhh/AgentDock/main/install.ps1 | iex"
#
# Options:
#   -Version  release tag (default: latest)
#   -Dir      install directory (default: %LOCALAPPDATA%\AgentDock)
param(
    [string]$Version = $env:AGENTDOCK_VERSION,
    [string]$Dir = (Join-Path $env:LOCALAPPDATA 'AgentDock')
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repo = 'xmyhhh/AgentDock'

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
if (-not $Version) {
    $release = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest"
    $Version = $release.tag_name
    if (-not $Version) { throw 'no published release found; pass -Version' }
}

$asset = "agentdock_windows_$arch.exe"
$url = "https://github.com/$repo/releases/download/$Version/$asset"
New-Item -ItemType Directory -Force -Path $Dir | Out-Null
$target = Join-Path $Dir 'agentdock.exe'

Write-Host "downloading $asset ($Version)"
Invoke-WebRequest $url -OutFile $target

try {
    $sums = (Invoke-WebRequest "https://github.com/$repo/releases/download/$Version/SHA256SUMS").Content
    $line = ($sums -split "`n") | Where-Object { $_ -match "^[0-9a-f]+  agentdock_windows_${arch}.exe$" } | Select-Object -First 1
    if ($line) {
        $expected = ($line -split '  ')[0]
        $actual = (Get-FileHash $target -Algorithm SHA256).Hash.ToLower()
        if ($actual -ne $expected) { throw 'checksum mismatch' }
        Write-Host 'checksum ok'
    }
} catch {
    if ($_.Exception.Message -eq 'checksum mismatch') { throw }
}

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $Dir) {
    [Environment]::SetEnvironmentVariable('Path', "$userPath;$Dir", 'User')
    Write-Host "added $Dir to the user PATH; restart OpenCode to pick it up"
}

Write-Host ""
Write-Host "installed: $target"
Write-Host 'OpenCode MCP config (opencode.json / V1):'
Write-Host ('  "agentdock": {{ "type": "local", "command": ["{0}"], "enabled": true }}' -f $target.Replace('\', '\\'))
