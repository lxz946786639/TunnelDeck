<#
.SYNOPSIS
    TunnelDeck 227 one-click deploy/update script.
.DESCRIPTION
    Cross-compiles Go binaries, syncs changed files to 227, rebuilds
    Docker images, restarts services, verifies health and prunes old
    deployment backups (latest 3 are kept).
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
$HealthUrl    = 'http://127.0.0.1:1196/health/live'
$HealthUrlExt = 'http://172.16.30.227:1196/health/live'

$SyncPaths = @(
    'cmd'
    'internal'
    'migrations'
    'client-packages'
    'conf'
    'deploy'
    $ComposeFile
    'Dockerfile.tunneldeck'
    'Dockerfile.tunneldeck-agent'
    'Dockerfile.tunneldeck-hostguard'
    '.dockerignore'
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
    'frontend/.figma'
    'frontend/.env.production'
)

$ExcludePatterns = @('node_modules', '.git', 'dist', '.turbo')

# -- helpers --------------------------------------------------------------
function Write-Step { param([string]$Msg) Write-Host "==> $Msg" -ForegroundColor Cyan }
function Write-Ok   { param([string]$Msg) Write-Host "    [OK] $Msg" -ForegroundColor Green }
function Write-Warn { param([string]$Msg) Write-Host "    [!!] $Msg" -ForegroundColor Yellow }
function Write-LfScript { param([string]$Text, [string]$Path)
    # Remote bash scripts must use LF line endings. Set-Content on Windows PowerShell
    # writes CRLF even with -NoNewline, and bash then fails on every line with
    # CR + ": command not found" or "set: pipefail: invalid option name". Write raw LF bytes.
    $normalized = $Text.Replace("`r`n", "`n")
    [System.IO.File]::WriteAllText($Path, $normalized, [System.Text.Encoding]::ASCII)
}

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
# 安装包二进制不入库：部署打包跳过，由部署人员另行提供下载包放入部署目录
foreach ($pat in @('client-packages/*.msi', 'client-packages/*.pkg', 'client-packages/*.exe', 'client-packages/*.dmg', 'client-packages/*.apk', 'client-packages/*.xapk', 'client-packages/*.zip')) { $tarExcludeArgs += "--exclude=$pat" }

& tar (@('-czf', $tarPath) + $tarExcludeArgs + @('--') + $actualPaths) 2>&1 | Out-Null
if ($LASTEXITCODE -ne 0) {
    foreach ($item in $actualPaths) {
        if (Test-Path (Join-Path $repoRoot $item)) {
            & tar -rf $tarPath --exclude='node_modules' --exclude='.git' --exclude='client-packages/*.msi' --exclude='client-packages/*.pkg' --exclude='client-packages/*.exe' --exclude='client-packages/*.dmg' --exclude='client-packages/*.apk' --exclude='client-packages/*.xapk' --exclude='client-packages/*.zip' -- $item 2>&1 | Out-Null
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
    Invoke-Remote "mkdir -p $RemoteDir/.build" | Out-Null
    scp (Join-Path $repoRoot '.build\tunneldeck-api') "${RemoteHost}:$RemoteDir/.build/tunneldeck-api"
    if ($LASTEXITCODE -ne 0) { throw 'binary upload failed: tunneldeck-api' }
    scp (Join-Path $repoRoot '.build\tunneldeck-agent') "${RemoteHost}:$RemoteDir/.build/tunneldeck-agent"
    if ($LASTEXITCODE -ne 0) { throw 'binary upload failed: tunneldeck-agent' }
    Write-Ok 'Binaries uploaded'
}

# -- 3. backup + extract ---------------------------------------------------
Write-Step 'Remote backup'
$backupDir = "$RemoteDir/.backup-$stamp"
# 备份只针对"已存在的上一次部署"：全新/清理后的环境没有旧源码、也没有运行中的
# 容器，此时跳过对应备份项而不是报错。增量更新时旧部署仍在，备份行为不变。
$backupScript = @'
#!/bin/bash
set -euo pipefail
cd __REMOTE_DIR__
mkdir -p __BACKUP_DIR__
# 仅复制存在的源码/配置路径（清理后的全新部署可能只有 .env）
for p in migrations internal cmd .env __COMPOSE__ Dockerfile.tunneldeck Dockerfile.tunneldeck-agent frontend; do
  if [ -e "$p" ]; then cp -a "$p" __BACKUP_DIR__/; fi
done
# 仅当旧容器仍在运行时才备份数据库与 PKI/CCD
if docker ps --format '{{.Names}}' | grep -q '^tunneldeck-postgres$'; then
  docker exec tunneldeck-postgres pg_dump -U tunneldeck -d tunneldeck -Fc > __BACKUP_DIR__/tunneldeck.dump
fi
if docker ps --format '{{.Names}}' | grep -q '^tunneldeck-agent$'; then
  docker cp tunneldeck-agent:/var/lib/tunneldeck/pki __BACKUP_DIR__/pki
  docker cp tunneldeck-agent:/var/lib/tunneldeck/ccd __BACKUP_DIR__/ccd
fi
echo backup_done
'@
$backupScript = $backupScript.Replace('__REMOTE_DIR__', $RemoteDir).Replace('__COMPOSE__', $ComposeFile).Replace('__BACKUP_DIR__', $backupDir)
$backupScriptPath = Join-Path $repoRoot ".build\remote-backup-$stamp.sh"
Write-LfScript $backupScript $backupScriptPath
scp $backupScriptPath "${RemoteHost}:/tmp/remote-backup.sh" | Out-Null
$backupOutput = Invoke-Remote 'bash /tmp/remote-backup.sh'
Invoke-Remote 'rm -f /tmp/remote-backup.sh' | Out-Null
Write-Host $backupOutput
Write-Ok "Backup at $backupDir"

# 备份保留策略：只保留最近 3 份部署备份，自动清理更旧的，避免长期堆积占用磁盘。
Write-Step 'Prune old backups (keep latest 3)'
$pruneScript = @'
#!/bin/bash
set -euo pipefail
cd __REMOTE_DIR__
keep=3
mapfile -t backups < <(ls -1d .backup-2* 2>/dev/null | sort)
total=${#backups[@]}
removed=0
if [ "$total" -gt "$keep" ]; then
  for d in "${backups[@]:0:$((total - keep))}"; do
    rm -rf -- "$d"
    removed=$((removed + 1))
    echo "removed old backup: $d"
  done
fi
echo "backup retention: keep=$keep total_before=$total removed=$removed"
'@
$pruneScript = $pruneScript.Replace('__REMOTE_DIR__', $RemoteDir)
$pruneScriptPath = Join-Path $repoRoot ".build\remote-prune-$stamp.sh"
Write-LfScript $pruneScript $pruneScriptPath
scp $pruneScriptPath "${RemoteHost}:/tmp/remote-prune.sh" | Out-Null
$pruneOutput = Invoke-Remote 'bash /tmp/remote-prune.sh'
Invoke-Remote 'rm -f /tmp/remote-prune.sh' | Out-Null
Write-Host $pruneOutput
Write-Ok 'Backup pruning done'

Write-Step 'Remote extract'
# Windows-created tars don't carry the exec bit; restore it for scripts the
# remote runs directly (deploy-tunneldeck.sh, openvpn hooks).
Invoke-Remote "cd $RemoteDir && tar -xzf $remoteTar && rm -f $remoteTar && chmod +x deploy/*.sh deploy/hooks/*.sh 2>/dev/null; echo extract_done" | Out-Null
Write-Ok 'Extracted'

# -- 4. build image --------------------------------------------------------
Write-Step "Build Docker images ($ApiService + netprobe collector)"
$buildScript = @"
#!/bin/bash
set -euo pipefail
cd $RemoteDir
export TUNNELDECK_DOCKER_GID=`$(stat -c '%g' /var/run/docker.sock)
export DOCKER_BUILDKIT=1
# netprobe 采集器镜像与 api 一并构建：netprobe.sh/natprobe.sh 变更必须反映到
# 镜像里，否则宿主机 IP 探测/NAT 探测仍运行旧脚本（与 deploy-tunneldeck.sh
# 的 "api 一并构建 netprobe" 行为保持一致）。
# hostguard 一并构建：其路由守护逻辑（虚拟网段解析）随平台演进，旧镜像会
# 继续按硬编码网段维护宿主机路由。
docker compose -f $ComposeFile build $ApiService tunneldeck-agent tunneldeck-openvpn tunneldeck-hostguard tunneldeck-netprobe
"@
$buildScriptPath = Join-Path $repoRoot ".build\remote-build-$stamp.sh"
Write-LfScript $buildScript $buildScriptPath
scp $buildScriptPath "${RemoteHost}:/tmp/remote-build.sh" | Out-Null
# 构建失败时也要打印远端构建日志，否则 throw 会吞掉错误输出、难以排查。
$buildOutput = Invoke-Remote 'bash /tmp/remote-build.sh 2>&1' -IgnoreError
$buildExit = $LASTEXITCODE
Invoke-Remote 'rm -f /tmp/remote-build.sh' | Out-Null
Write-Host $buildOutput
if ($buildExit -ne 0) { throw "docker image build failed (exit=$buildExit)" }
Write-Ok 'Image built'

# Retire old client identities only after taking DB, PKI and CCD snapshots,
# and before the replacement API starts migration 020.
Write-Step 'Retire legacy client certificates and CCD'
$retireScript = @'
#!/bin/bash
set -euo pipefail
cd __REMOTE_DIR__
# 全新/清理后的环境没有运行中的旧 postgres，无需退役旧证书；增量更新时照常执行。
if ! docker ps --format '{{.Names}}' | grep -q '^tunneldeck-postgres$'; then
  echo 'no running tunneldeck-postgres (fresh/clean environment); skipping legacy certificate retirement'
  exit 0
fi
version=$(docker exec tunneldeck-postgres psql -U tunneldeck -d tunneldeck -tA -c 'select coalesce(max(version),0) from schema_migrations')
if [ "$version" -ge 20 ]; then
  echo "migration 020 already applied (schema v$version); skipping legacy certificate retirement"
  exit 0
fi
active=$(docker exec tunneldeck-postgres psql -U tunneldeck -d tunneldeck -tA -c "select count(*) from operations where state in ('queued','running','rollback_running')")
if [ "$active" != 0 ]; then
  echo "refusing PKI cutover with $active active operation(s)"
  exit 1
fi
docker compose -f __COMPOSE__ stop tunneldeck-api
docker exec tunneldeck-agent sh -lc 'mkdir -p /var/lib/tunneldeck/pki/tmp'
server_cn=$(docker exec tunneldeck-agent sh -lc 'openssl x509 -in /var/lib/tunneldeck/pki/issued/server.crt -noout -subject -nameopt RFC2253 | sed -n "s/^subject=CN=\([^,]*\).*$/\1/p"')
if [ -z "$server_cn" ]; then echo 'could not identify the OpenVPN server certificate CN' >&2; exit 1; fi
cat > /tmp/remote-retire.awk <<'AWK'
BEGIN { FS="\t"; OFS="\t" }
$1 == "V" && $6 != ("/CN=" server_cn) { $1 = "R"; $3 = now }
{ print }
AWK
docker cp /tmp/remote-retire.awk tunneldeck-agent:/tmp/remote-retire.awk
docker exec tunneldeck-agent sh -lc 'now=$(date -u +%y%m%d%H%M%SZ); server_cn=$(openssl x509 -in /var/lib/tunneldeck/pki/issued/server.crt -noout -subject -nameopt RFC2253 | sed -n "s/^subject=CN=\([^,]*\).*$/\1/p"); test -n "$server_cn"; awk -v now="$now" -v server_cn="$server_cn" -f /tmp/remote-retire.awk /var/lib/tunneldeck/pki/index.txt > /var/lib/tunneldeck/pki/index.txt.tmp && mv /var/lib/tunneldeck/pki/index.txt.tmp /var/lib/tunneldeck/pki/index.txt && rm -f /tmp/remote-retire.awk' -u root
rm -f /tmp/remote-retire.awk
docker exec tunneldeck-agent sh -lc 'EASYRSA_BATCH=1 EASYRSA=/var/lib/tunneldeck EASYRSA_PKI=/var/lib/tunneldeck/pki EASYRSA_TEMP_DIR=/var/lib/tunneldeck/pki/tmp /usr/local/bin/easyrsa --pki-dir=/var/lib/tunneldeck/pki --tmp-dir=/var/lib/tunneldeck/pki/tmp gen-crl'
docker exec tunneldeck-agent sh -lc 'find /var/lib/tunneldeck/ccd -maxdepth 1 -type f -delete'
docker compose -f __COMPOSE__ restart tunneldeck-openvpn
echo 'legacy certificates revoked, CRL regenerated, OpenVPN restarted, and CCD files removed'
touch /tmp/remote-retire.done
'@
$retireScript = $retireScript.Replace('__REMOTE_DIR__', $RemoteDir).Replace('__COMPOSE__', $ComposeFile)
$retireScriptPath = Join-Path $repoRoot ('.build/remote-retire-' + $stamp + '.sh')
Write-LfScript $retireScript $retireScriptPath
scp $retireScriptPath ($RemoteHost + ':/tmp/remote-retire.sh') | Out-Null
# Run the retire script synchronously and capture its exit code. The previous
# nohup + polling approach left the background process holding files in /tmp,
# so the follow-up rm failed under SELinux ("Operation not permitted") and the
# step falsely reported failure even when the retirement had succeeded.
$retireOutput = Invoke-Remote 'setsid bash /tmp/remote-retire.sh 2>&1; echo __RETIRE_EXIT__$?'
$retireExitLine = $retireOutput | Select-String -Pattern '__RETIRE_EXIT__([0-9]+)$' | Select-Object -Last 1
if (-not $retireExitLine) {
    Invoke-Remote 'rm -f /tmp/remote-retire.sh /tmp/remote-retire.awk /tmp/remote-retire.log /tmp/remote-retire.done /tmp/remote-retire.pid' | Out-Null
    throw "remote certificate retirement produced no exit marker: $($retireOutput -join [Environment]::NewLine)"
}
$retireExit = [int]$retireExitLine.Matches[0].Groups[1].Value
$retireLog = ($retireOutput | Where-Object { $_ -notmatch '__RETIRE_EXIT__' }) -join [Environment]::NewLine
Invoke-Remote 'rm -f /tmp/remote-retire.sh /tmp/remote-retire.awk /tmp/remote-retire.log /tmp/remote-retire.done /tmp/remote-retire.pid' | Out-Null
if ($retireExit -ne 0) { throw "remote certificate retirement failed (exit=$retireExit): $retireLog" }
Write-Host $retireLog
Write-Ok 'Legacy PKI and CCD retired'

# -- 5. restart -------------------------------------------------------------
Write-Step "Restart service ($ApiService)"
$restartScript = @"
#!/bin/bash
set -euo pipefail
cd $RemoteDir
export TUNNELDECK_DOCKER_GID=`$(stat -c '%g' /var/run/docker.sock)
docker compose -f $ComposeFile up -d --force-recreate $ApiService tunneldeck-agent tunneldeck-openvpn tunneldeck-hostguard
# 绑定挂载的 client-packages 需容器用户可写（上传安装包）；best-effort，失败不阻断重启
api_uid=`$(docker exec $ApiService id -u 2>/dev/null || echo 999)
api_gid=`$(docker exec $ApiService id -g 2>/dev/null || echo 999)
chown -R "${api_uid}:${api_gid}" $RemoteDir/client-packages 2>/dev/null || true
touch /tmp/remote-restart.done
"@
$restartScriptPath = Join-Path $repoRoot ".build\remote-restart-$stamp.sh"
Write-LfScript $restartScript $restartScriptPath
scp $restartScriptPath "${RemoteHost}:/tmp/remote-restart.sh" | Out-Null
# Run the restart detached on the remote host and poll its log. The deploy SSH
# session can drop mid-restart (container churn, network resets); with output
# persisted remotely the step still reports the true result afterwards.
Invoke-Remote 'rm -f /tmp/remote-restart.log' | Out-Null
Invoke-Remote 'setsid bash /tmp/remote-restart.sh > /tmp/remote-restart.log 2>&1 < /dev/null & echo started' | Out-Null
$restartOutput = $null
$restartDeadline = (Get-Date).AddSeconds(240)
while ((Get-Date) -lt $restartDeadline) {
    Start-Sleep -Seconds 3
    # 完成标记存在 = 成功；否则只要重启脚本进程还在跑就继续等待
    # （此前依赖从未写入的 pid 文件，导致重启超过一个轮询周期即被误判为失败）。
    # 模式中的 [.] 写法避免 pgrep -f 匹配到执行检查的 shell 自身。
    $restartStatus = Invoke-Remote "if [ -f /tmp/remote-restart.done ]; then cat /tmp/remote-restart.log; echo __RESTART_DONE__; elif pgrep -f 'bash /tmp/remote-restart[.]sh' > /dev/null 2>&1; then echo __RESTART_RUNNING__; else cat /tmp/remote-restart.log 2>/dev/null || true; echo __RESTART_FAILED__; fi" -IgnoreError
    if ($restartStatus -match "__RESTART_DONE__") {
        $restartOutput = $restartStatus
        break
    }
    if ($restartStatus -match "__RESTART_FAILED__") {
        Invoke-Remote 'rm -f /tmp/remote-restart.sh /tmp/remote-restart.log /tmp/remote-restart.done /tmp/remote-restart.pid' | Out-Null
        throw "remote service restart failed: $($restartStatus -join [Environment]::NewLine)"
    }
}
if (-not $restartOutput) { throw "remote service restart timed out; inspect /tmp/remote-restart.log on 227" }
Write-Host $restartOutput
# Cleanup is best-effort: SELinux may refuse to remove files the detached
# restart process touched, and a failed rm must not fail a successful restart
# or skip health verification.
Invoke-Remote 'rm -f /tmp/remote-restart.sh /tmp/remote-restart.log /tmp/remote-restart.done /tmp/remote-restart.pid' -IgnoreError | Out-Null
Write-Ok 'Service restarted'# -- 6. verify --------------------------------------------------------------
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
echo '=== active legacy issuances ==='
docker exec tunneldeck-postgres psql -U tunneldeck -d tunneldeck -tA -c "select count(*) from certificate_versions where state in ('valid','expiring','revoking')"
echo '=== api log tail ==='
docker logs $ApiService 2>&1 | tail -5
"@
    $verifyScriptPath = Join-Path $repoRoot ".build\remote-verify-$stamp.sh"
    Write-LfScript $verifyScript $verifyScriptPath
    scp $verifyScriptPath "${RemoteHost}:/tmp/remote-verify.sh" | Out-Null
    $verifyOutput = Invoke-Remote "bash /tmp/remote-verify.sh 2>&1; rm -f /tmp/remote-verify.sh"
    Write-Host $verifyOutput
    if ($verifyOutput -match 'HTTP 200') { Write-Ok 'External health OK' }
    else { throw 'Post-deploy API health verification failed' }
}

# -- 7. cleanup -------------------------------------------------------------
Write-Step 'Cleanup temp files'
Remove-Item $tarPath -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-build-$stamp.sh") -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-restart-$stamp.sh") -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ".build\remote-verify-$stamp.sh") -Force -ErrorAction SilentlyContinue
Remove-Item (Join-Path $repoRoot ('.build/remote-retire-' + $stamp + '.sh')) -Force -ErrorAction SilentlyContinue
Write-Ok 'Cleanup done'

Write-Host ''
Write-Host '============================================' -ForegroundColor Green
Write-Host '  Deploy complete!' -ForegroundColor Green
Write-Host '  API:  http://172.16.30.227:1196' -ForegroundColor Green
Write-Host "  Backup: $backupDir" -ForegroundColor Green
Write-Host "  Rollback: ssh $RemoteHost `"cp -a $backupDir/* $RemoteDir/ && cd $RemoteDir && docker compose -f $ComposeFile up -d --force-recreate $ApiService`"" -ForegroundColor Yellow
Write-Host '============================================' -ForegroundColor Green
