# Creates .env from .env.example and generates its secrets: what
# scripts/setup-env.sh does on Linux. Values already set are never changed, so it can run at every start.
#
#   powershell -ExecutionPolicy Bypass -File windows\setup-env.ps1

[CmdletBinding()]
param(
    [string]$Path = (Join-Path (Join-Path $PSScriptRoot "..") ".env")
)

$ErrorActionPreference = "Stop"
$Example = Join-Path (Join-Path $PSScriptRoot "..") ".env.example"

function New-Hex([int]$Bytes) {
    $b = New-Object byte[] $Bytes
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($b)
    -join ($b | ForEach-Object { $_.ToString("x2") })
}

if (-not (Test-Path $Path)) {
    Copy-Item $Example $Path
    Write-Host "[setup] Created .env from .env.example"
}
$lines = @([System.IO.File]::ReadAllLines((Resolve-Path $Path).Path))

# Key, bytes, and whether a missing key is added too (the others have a default
# in docker-compose.yml, or belong to a database that may already exist).
$secrets = @(
    @("JWT_SECRET", 32, $true),
    @("POSTGRES_PASSWORD", 16, $false),
    @("MQTT_ADMIN_PASSWORD", 16, $false),
    @("REDIS_PASSWORD", 24, $true),
    @("GRAFANA_ADMIN_PASSWORD", 12, $true),
    @("ENCRYPTION_KEY", 16, $true),
    @("OPENEDGE_INITIAL_ADMIN_PASSWORD", 10, $true)
)
foreach ($s in $secrets) {
    $key, $bytes, $addMissing = $s
    $current = @($lines | Where-Object { $_ -match "^$key=" })
    # Redis without a password was the default: an empty one is made too.
    $placeholder = @($current | Where-Object { $_ -match "^$key=CHANGE_ME" -or $_ -match "^REDIS_PASSWORD=\s*$" })
    if ($placeholder.Count -gt 0 -or ($current.Count -eq 0 -and $addMissing)) {
        $lines = @($lines | Where-Object { $_ -notmatch "^$key=" }) + "$key=$(New-Hex $bytes)"
        Write-Host "[setup] Generated $key"
    }
}

# No BOM and LF: docker compose and the shell scripts read this file too.
$utf8 = New-Object System.Text.UTF8Encoding $false
[System.IO.File]::WriteAllText((Resolve-Path $Path).Path, (($lines -join "`n") + "`n"), $utf8)
Write-Host "[setup] .env is ready"
