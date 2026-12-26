[CmdletBinding()]
param(
  [switch]$NoPush, [switch]$NoBump, [switch]$DryRun, [switch]$AllowOverwrite,
  [string]$Platform
)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot

function Die([string]$m) { Write-Host "[error] $m" -ForegroundColor Red; exit 1 }

$envFile = '.env'
if (-not (Test-Path $envFile)) { Die "缺少 $envFile" }

$cfg = @{}
Get-Content -Encoding UTF8 $envFile | ForEach-Object {
  if ($_ -match '^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$') { $cfg[$Matches[1]] = $Matches[2].Trim('"').Trim("'") }
}
$DockerUser = $cfg['DOCKER_USER']; $ImageName = $cfg['IMAGE_NAME']; $Version = $cfg['VERSION']
$Dockerfile = if ($cfg['DOCKERFILE']) { $cfg['DOCKERFILE'] } else { 'Dockerfile' }
if (-not $Platform) { $Platform = if ($cfg['PLATFORM']) { $cfg['PLATFORM'] } else { 'linux/amd64' } }
foreach ($v in @($DockerUser, $ImageName, $Version)) { if (-not $v) { Die '.env 缺少 DOCKER_USER/IMAGE_NAME/VERSION' } }
if ($DockerUser -eq 'CHANGE_ME' -or $ImageName -eq 'CHANGE_ME') { Die '.env 仍是占位值 CHANGE_ME' }
if ($Version -notmatch '^\d+\.\d+\.\d+$') { Die "VERSION 必须是 X.Y.Z，当前: $Version" }
if (-not (Test-Path $Dockerfile)) { Die "缺少 $Dockerfile" }

$Image = "$DockerUser/$ImageName"
if ($NoBump) { $NewVer = $Version } else {
  $p = $Version.Split('.'); $NewVer = "$($p[0]).$($p[1]).$([int]$p[2] + 1)"
}
$Multi = $Platform.Contains(',')
if ($Multi -and $NoPush) { Die '多架构构建必须推送，不支持 --no-push' }
Write-Host "[build] $Image $Version -> $NewVer ($Platform)"

function Invoke-Cmd([string]$exe, [string[]]$argv) {
  if ($DryRun) { Write-Host "[dry-run] $exe $($argv -join ' ')"; return 0 }
  & $exe @argv
  return $LASTEXITCODE
}

if (-not $NoPush -and -not $DryRun) {
  $out = & docker manifest inspect "${Image}:${NewVer}" 2>&1
  if ($LASTEXITCODE -eq 0) {
    if (-not $AllowOverwrite) { Die "版本 $NewVer 已存在，覆盖请加 -AllowOverwrite" }
    Write-Host '[warn] 版本已存在，按 -AllowOverwrite 覆盖'
  } elseif ("$out" -notmatch 'no such manifest|manifest unknown|not found|name unknown') {
    Die 'Registry 查询失败或鉴权异常，状态不确定，已阻断发布'
  }
}

if ($Multi) {
  $rc = Invoke-Cmd 'docker' @('buildx','build','--platform',$Platform,'--build-arg',"APP_VERSION=$NewVer",'-f',$Dockerfile,'-t',"${Image}:${NewVer}",'-t',"${Image}:latest",'--push','.')
  if ($rc -ne 0) { Die 'buildx 构建/推送失败' }
} else {
  $rc = Invoke-Cmd 'docker' @('build','--platform',$Platform,'--build-arg',"APP_VERSION=$NewVer",'-f',$Dockerfile,'-t',"${Image}:${NewVer}",'-t',"${Image}:latest",'.')
  if ($rc -ne 0) { Die '构建失败' }
  if (-not $NoPush) {
    foreach ($tag in @($NewVer, 'latest')) {
      $rc = Invoke-Cmd 'docker' @('push', "${Image}:${tag}")
      if ($rc -ne 0) { Die "推送 ${Image}:${tag} 失败（.env 不回写）" }
    }
  }
}

if (-not $NoPush -and -not $DryRun) {
  $c = (Get-Content -Raw -Encoding UTF8 $envFile) -replace '(?m)^VERSION=.*', "VERSION=$NewVer"
  [IO.File]::WriteAllText((Resolve-Path $envFile), $c, (New-Object Text.UTF8Encoding $false))
  Write-Host "[build] .env 已回写 VERSION=$NewVer"
} else { Write-Host '[warn] 未推送或 dry-run：.env 不变' }
Write-Host "[build] 完成：${Image}:${NewVer} 与 ${Image}:latest"
exit 0
