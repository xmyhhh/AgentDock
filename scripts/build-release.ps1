# Build AgentDock for every release target and write checksums.
$ErrorActionPreference = 'Stop'
$out = if ($env:OUT_DIR) { $env:OUT_DIR } else { 'dist' }
New-Item -ItemType Directory -Force -Path $out | Out-Null

$targets = @(
    @{ os = 'linux'; arch = 'amd64' },
    @{ os = 'linux'; arch = 'arm64' },
    @{ os = 'darwin'; arch = 'amd64' },
    @{ os = 'darwin'; arch = 'arm64' },
    @{ os = 'windows'; arch = 'amd64' },
    @{ os = 'windows'; arch = 'arm64' }
)

foreach ($target in $targets) {
    $name = "agentdock_$($target.os)_$($target.arch)"
    if ($target.os -eq 'windows') { $name = "$name.exe" }
    Write-Host "building $name"
    $env:CGO_ENABLED = '0'
    $env:GOOS = $target.os
    $env:GOARCH = $target.arch
    go build -trimpath -ldflags '-s -w' -o (Join-Path $out $name) ./cmd/agentdock
    if ($LASTEXITCODE -ne 0) { throw "build failed: $name" }
}

$checksumPath = Join-Path $out 'SHA256SUMS'
$lines = Get-ChildItem -Path $out -Filter 'agentdock_*' | Sort-Object Name | ForEach-Object {
    $hash = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$hash  $($_.Name)"
}
Set-Content -Path $checksumPath -Value $lines -Encoding ascii
Write-Host "checksums written to $checksumPath"
