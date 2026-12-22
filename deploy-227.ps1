<#
.SYNOPSIS
    TunnelDeck 227 one-click deploy/update script.
.DESCRIPTION
    Cross-compiles Go binaries, syncs changed files to 227, rebuilds
    Docker images, restarts services and verifies health.
.PARAMETER Full
    Force full sync (first deploy or when remote state is suspect).
.PARAMETER SkipBuild
    Skip local cross-compile; reuse binaries under .build/.
.PARAMETER SkipVerify
    Skip post-deploy health verification.
.PARAMETER DryRun
    Pack only; do not touch the remote host.
.EXAMPLE
    .\deploy-227.ps1
    .\deploy-227.ps1 -Full
    .\deploy-227.ps1 -DryRun
#>
[CmdletBinding()]
param(
    [switch]$Full,
    [switch]$SkipBuild,
    [switch]$SkipVerify,
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# -- constants ------------------------------------------------------------
$RemoteHost   = 'app227'
$RemoteDir    = '/opt/docker-data/TunnelDeck'
$ComposeFile  = 'docker-compose.tunneldeck.yml'
$ApiService   = 'tunneldeck-api'
$HealthUrl    = 'http://127.0.0.1:18084/health/live'
$HealthUrlExt = 'http://172.16.30.227:18084/health/live'

$SyncPaths = @(
    'cmd'
    'internal'
    'migrations'
    'deploy/conf'
    'deploy/hooks'
    $ComposeFile
    'Dockerfile.tunneldeck'
    'Dockerfile.tunneldeck-agent'
    'go.mod'
    'go.sum'
    'frontend/src'
    'frontend/public'
    'frontend/static'
    'frontend/index.html'
    'frontend/package.json'
    'frontend/pnpm-lock.yaml'
    'frontend/tsconfig.json'
    'frontend/vite.config.ts'
    'frontend/vitest.config.ts'
    'frontend/playwright.config.ts'
    'frontend/e2e'
)

$ExcludePatterns = @('node_modules', '.git', 'dist', '.turbo')

# -- helpers --------------------------------------------------------------
function Write-Step { param([string]$Msg) Write-Host "==> $Msg" -ForegroundColor Cyan }
function Write-Ok   { param([string]$Msg) Write-Host "    [OK] $Msg" -ForegroundColor Green }
function Write-Warn { param([string]$Msg) Write-Host "    [!!] $Msg" -ForegroundColor Yellow }

function Invoke-Remote {
    param([string]$Cmd, [switch]$IgnoreError)
    $out = ssh $RemoteHost $Cmd 2>&1
    if ($LASTEXITCODE -ne 0 -and -not $IgnoreError) {
        throw "remote command failed (exit=$LASTEXITCODE): $Cmd"
    }
    return $out
}

function Test-RemoteReachable {
    $null = ssh -o BatchMode=yes -o ConnectTimeout=5 $RemoteHost 'echo ok' 2>&1
    return $LASTEXITCODE -eq 0
}

function Get-RemoteExistingPaths {
    $joined = ($SyncPaths | ForEach-Object { "'$_'" }) -join ' '
    $cmd = "cd $RemoteDir && for p in $joined; do [ -e `$p ] && echo `$p; done"
    $out = Invoke-Remote $cmd -IgnoreError
    return @($out | Where-Object { $_ -ne '' })
}

# -- 0. preflight ---------------------------------------------------------
Write-Step 'Preflight'

$repoRoot = $PSScriptRoot
if (-not $repoRoot) { $repoRoot = Split-Path -Parent $MyInvocation.MyCommand.Path }
Set-Location $repoRoot

$goBin = Join-Path $repoRoot '.tools-go1.24.12\go\bin'
if (-not $SkipBuild) {
    if (-not (Test-Path $goBin)) {
        throw "Go toolchain not found: $goBin (use -SkipBuild or restore .tools-go1.24.12)"
    }
    $env:Path = "$goBin;$env:Path"
    $env:GOPATH = Join-Path $repoRoot '.gopath'
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    Write-Ok "Go toolchain: $(go version)"
} else {
    Write-Warn 'SkipBuild: reusing existing binaries under .build/'
}

if (-not $SkipBuild) {
    Write-Step 'Cross-compile Go binaries (linux/amd64)'
    $buildDir = Join-Path $repoRoot '.build'
    if (-not (Test-Path $buildDir)) { New-Item -ItemType Directory -Path $buildDir | Out-Null }
    Push-Location $repoRoot
    try {
        go build -o (Join-Path $buildDir 'tunneldeck-api') './cmd/tunneldeck-api'
        if ($LASTEXITCODE -ne 0) { throw 'tunneldeck-api build failed' }
        Write-Ok 'tunneldeck-api built'
        go build -o (Join-Path $buildDir 'tunneldeck-agent') './cmd/tunneldeck-agent'
        if ($LASTEXITCODE -ne 0) { throw 'tunneldeck-agent build failed' }
        Write-Ok 'tunneldeck-agent built'
    } finally { Pop-Location }
} else {
    $apiBin = Join-Path $repoRoot '.build\tunneldeck-api'
    if (-not (Test-Path $apiBin)) { throw '.build/tunneldeck-api missing; cannot use -SkipBuild' }
    Write-Ok "Reusing binary: $apiBin"
}

if (-not $DryRun) {
    Write-Step "Check remote reachability ($RemoteHost)"
    if (-not (Test-RemoteReachable)) { throw "Cannot SSH to $RemoteHost; check ~/.ssh/config and network" }
    Write-Ok 'SSH OK'
    $dirCheck = Invoke-Remote "test -d $RemoteDir && echo exists || echo missing"
    if ($dirCheck -match 'missing') { throw "Remote dir missing: $RemoteDir" }
    Write-Ok "Remote dir: $RemoteDir"
}

# -- 1. pack --------------------------------------------------------------
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$tarName = "td-deploy-$stamp.tar.gz"
$tarPath = Join-Path $repoRoot ".build\$tarName"

Write-Step 'Pack sync files'

if ($Full) {
    $actualPaths = $SyncPaths | Where-Object { Test-Path (Join-Path $repoRoot $_) }
    Write-Ok "Full mode: $($actualPaths.Count) paths"
} else {
    $remoteExisting = @()
    if (-not $DryRun) { $remoteExisting = Get-RemoteExistingPaths }
    $actualPaths = $SyncPaths | Where-Object {
        $p = Join-Path $repoRoot $_
        (Test-Path $p) -and ($Full -or ($remoteExisting.Count -eq 0) -or ($remoteExisting -contains $_))
    }
    Write-Ok "Incremental mode: $($actualPaths.Count) paths"
}

$tarExcludeArgs = @()
foreach ($pat in $ExcludePatterns) { $tarExcludeArgs += "--exclude=$pat" }

& tar (@('-czf', $tarPath) + $tarExcludeArgs + @('--') + $actualPaths) 2>&1 | Out-Null
if ($LASTEXITCODE -ne 0) {
    foreach ($item in $actualPaths) {
        if (Test-Path (Join-Path $repoRoot $item)) {
            & tar -rf $tarPath --exclude='node_modules' --exclude='.git' -- $item 2>&1 | Out-Null
        }
    }
}

$tarSize = [math]::Round((Get-Item $tarPath).Length / 1KB, 1)
Write-Ok "Packed: $tarName ($tarSize KB)"

if ($DryRun) {
    Write-Step 'DryRun: summary only'
    $fileCount = (& tar -tzf $tarPath 2>&1 | Measure-Object).Count
    Write-Host "    $fileCount files/entries; no remote operations performed"
    Write-Ok 'DryRun done'
    return
}

# -- 2. upload -------------------------------------------------------------
Write-Step "Upload to $RemoteHost"
$remoteTar = "/tmp/$tarName"
scp $tarPath "${RemoteHost}:$remoteTar"
if ($LASTEXITCODE -ne 0) { throw 'upload failed' }
Write-Ok 'Uploaded'

if (-not $SkipBuild) {
    Write-Step 'Upload binaries'
    scp (Join-Path $repoRoot '.build\tunneldeck-api') "${RemoteHost}:$RemoteDir/.build/tunneldeck-api"
    scp (Join-Path $repoRoot '.build\tunneldeck-agent') "${RemoteHost}:$RemoteDir/.build/tunneldeck-agent"
    Write-Ok 'Binaries uploaded'
}

# -- 3. backup + extract ---------------------------------------------------
Write-Step 'Remote backup'
$backupDir = "$RemoteDir/.backup-$stamp"
Invoke-Remote "mkdir -p $backupDir && cp -a $RemoteDir/migrations $RemoteDir/internal $RemoteDir/cmd $RemoteDir/.env $RemoteDir/$ComposeFile $RemoteDir/Dockerfile.tunneldeck $RemoteDir/frontend $backupDir/ 2>/dev/null; echo backup_done" | Out-Null
Write-Ok "Backup at $backupDir"

Write-Step 'Remote extract'
Invoke-Remote "cd $RemoteDir && tar -xzf $remoteTar && rm -f $remoteTar && echo extract_done" | Out-Null
Write-Ok 'Extracted'

# -- 4. build image --------------------------------------------------------
Write-Step "Build Docker image ($ApiService)"
$buildScript = @"
#!/bin/bash
set -euo pipefail
cd $RemoteDir
export TUNNELDECK_DOCKER_GID=`$(stat -c '%g' /var/run/docker.sock)
export DOCKER_BUILDKIT=1
docker compose -f $ComposeFile build $ApiService
"@
$buildScriptPath = Join-Path $repoRoot ".build\remote-build-$stamp.sh"
$buildScript | Set-Content -Encoding ascii -NoNewline $buildScriptPath
scp $buildScriptPath "${RemoteHost}:/tmp/remote-build.sh" | Out-Null
$buildOutput = Invoke-Remote "bash /tmp/remote-build.sh 2>&1 | tail -10; rm -f /tmp/remote-build.sh"
Write-Host $buildOutput
Write-Ok 'Image built'

# -- 5. restart -------------------------------------------------------------
Write-Step "Restart service ($ApiService)"
$restartScript = @"
#!/bin/bash
set -euo pipefail
cd $RemoteDir
export TUNNELDECK_DOCKER_GID=`$(stat -c '%g' /var/run/docker.sock)
docker compose -f $ComposeFile up -d --force-recreate $ApiService
"@
$restartScriptPath = Join-Path $repoRoot ".build\remote-restart-$stamp.sh"
$restartScript | Set-Content -Encoding ascii -NoNewline $restartScriptPath
scp $restartScriptPath "${RemoteHost}:/tmp/remote-restart.sh" | Out-Null
$restartOutput = Invoke-Remote "bash /tmp/remote-restart.sh 2>&1; rm -f /tmp/remote-restart.sh"
Write-Host $restartOutput
Write-Ok 'Service restarted'

# -- 6. verify --------------------------------------------------------------
if (-not $SkipVerify) {
    Write-Step 'Health verification'
    Start-Sleep -Seconds 8
    $verifyScript = @"
#!/bin/bash
echo '=== containers ==='
docker ps --filter name=tunneldeck --format '{{.Names}}: {{.Status}}'
echo '=== health ==='
for i in 1 2 3 4 5; do
    if curl -sf $HealthUrl > /dev/null 2>&1; then
        echo "API health OK (try `$i/5)"; break
    fi
    [ `$i = 5 ] && echo 'WARN: health check timeout'
    sleep 3
done
echo '=== external ==='
curl -sf -o /dev/null -w 'HTTP %{http_code}' $HealthUrlExt && echo ' OK' || echo ' FAIL'
echo '=== migration ==='
docker exec tunneldeck-postgres psql -U tunneldeck -d tunneldeck -tA -c 'select max(version) from schema_migrations'
echo '=== api log tail ==='
docker logs $ApiService 2>&1 | tail -5
"@
    $verifyScriptPath = Join-Path $repoRoot ".build\remote-verify-$stamp.sh"
    $verifyScript | Set-Content -Encoding ascii -NoNewline $verifyScriptPath
    scp $verifyScriptPath "${RemoteHost}:/tmp/remote-verify.sh" | Out-Null
    $verifyOutput = Invoke-Remote "bash /tmp/remote-verify.sh 2>&1; rm -f /tmp/remote-verify.sh"
    Write-Host $verifyOutput
    if ($verifyOutput -match 'HTTP 200') { Write-Ok 'External health OK' }
    else { Write-Warn 'External health check failed; verify manually' }
}

# -- 7. cleanup -------------------------------------------------------------
Write-Step 'Cleanup temp files'
Remove-Item $tarPath -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-build-$stamp.sh") -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-restart-$stamp.sh") -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-verify-$stamp.sh") -Force -ErrorAction SilentlyContinue
Write-Ok 'Cleanup done'

Write-Host ''
Write-Host '============================================' -ForegroundColor Green
Write-Host '  Deploy complete!' -ForegroundColor Green
Write-Host '  API:  http://172.16.30.227:18084' -ForegroundColor Green
Write-Host "  Backup: $backupDir" -ForegroundColor Green
Write-Host "  Rollback: ssh $RemoteHost `"cp -a $backupDir/* $RemoteDir/ && cd $RemoteDir && docker compose -f $ComposeFile up -d --force-recreate $ApiService`"" -ForegroundColor Yellow
Write-Host '============================================' -ForegroundColor Green