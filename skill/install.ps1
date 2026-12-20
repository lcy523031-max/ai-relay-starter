$ErrorActionPreference = "Stop"
$ServerUrl = if ($env:RELAY_SERVER) { $env:RELAY_SERVER } else { "https://relay.example.com" }

Write-Host "=== AI Relay Windows Installer ===" -ForegroundColor Cyan

# 1. Ensure Git is installed
if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
    Write-Host "Git not found. Installing Git via winget..." -ForegroundColor Yellow
    if (Get-Command winget -ErrorAction SilentlyContinue) {
        winget install --id Git.Git -e --source winget --accept-package-agreements --accept-source-agreements
        $env:Path = [System.Environment]::GetEnvironmentVariable("Path","Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path","User")
    } else {
        Write-Host "winget not found. Please install Git from https://git-scm.com/download/win" -ForegroundColor Red
    }
} else {
    Write-Host "Git found: $(git --version)" -ForegroundColor Green
}

# 2. Download relay.exe
$BinDir = Join-Path $env:USERPROFILE ".relay\bin"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
$ExePath = Join-Path $BinDir "relay.exe"
Write-Host "Downloading relay.exe from $ServerUrl/dl/relay-windows-amd64.exe ..."
Invoke-WebRequest -Uri "$ServerUrl/dl/relay-windows-amd64.exe" -OutFile $ExePath -UseBasicParsing

# 3. Add to User PATH if missing
$UserPath = [System.Environment]::GetEnvironmentVariable("Path", "User")
if ($UserPath -notlike "*$BinDir*") {
    $NewPath = if ($UserPath) { "$UserPath;$BinDir" } else { $BinDir }
    [System.Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    $env:Path = "$env:Path;$BinDir"
    Write-Host "Added $BinDir to User PATH." -ForegroundColor Green
}

# 4. Install universal SKILL.md into Antigravity, Claude Code, Codex, and .agents
$SkillTargets = @(
    (Join-Path $env:USERPROFILE ".gemini\config\skills\ai-relay\SKILL.md"),
    (Join-Path $env:USERPROFILE ".claude\skills\ai-relay\SKILL.md"),
    (Join-Path $env:USERPROFILE ".codex\skills\ai-relay\SKILL.md"),
    (Join-Path $env:USERPROFILE ".agents\skills\ai-relay\SKILL.md")
)
$TmpSkill = Join-Path $env:TEMP "relay-SKILL.md"
Invoke-WebRequest -Uri "$ServerUrl/dl/SKILL.md" -OutFile $TmpSkill -UseBasicParsing
foreach ($t in $SkillTargets) {
    New-Item -ItemType Directory -Force -Path (Split-Path $t) | Out-Null
    Copy-Item -Force $TmpSkill $t
}
Remove-Item -Force $TmpSkill -ErrorAction SilentlyContinue
Write-Host "Installed ai-relay SKILL.md for Antigravity, Claude Code, Codex, and .agents." -ForegroundColor Green

Write-Host ""
Write-Host "Installation complete!" -ForegroundColor Cyan
Write-Host "Next step: run 'relay join --server $ServerUrl' in this terminal (enter master passphrase once)." -ForegroundColor Yellow
