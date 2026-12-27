# Safe one-line installer for Windows (PowerShell).
# Verifies SHA-256 checksum against the official GitHub Release before installing.
$ErrorActionPreference = "Stop"

$Repo = "gk1212-cloud/docfit"
$Version = if ($env:DOCFIT_VERSION) { $env:DOCFIT_VERSION } else { "latest" }
$InstallDir = if ($env:DOCFIT_INSTALL_DIR) { $env:DOCFIT_INSTALL_DIR } else { "$env:LOCALAPPDATA\Programs\docfit" }
$Bin = "docfit-windows-amd64.exe"
$BaseUrl = if ($Version -eq "latest") {
  "https://github.com/$Repo/releases/latest/download"
} else {
  "https://github.com/$Repo/releases/download/$Version"
}

$Tmp = Join-Path $env:TEMP ("docfit-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $Tmp | Out-Null
try {
  $BinPath = Join-Path $Tmp $Bin
  $SumPath = Join-Path $Tmp "SHA256SUMS.txt"
  Write-Host "Downloading $Bin and SHA256SUMS.txt..."
  Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Bin" -OutFile $BinPath
  Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/SHA256SUMS.txt" -OutFile $SumPath

  Write-Host "Verifying SHA-256 checksum..."
  $ExpectedLine = Get-Content $SumPath | Where-Object { $_ -match "\s+$Bin$" } | Select-Object -First 1
  if (-not $ExpectedLine) { throw "Checksum entry for $Bin not found." }
  $Expected = ($ExpectedLine -split "\s+")[0].ToLower()
  $Actual = (Get-FileHash -Algorithm SHA256 -Path $BinPath).Hash.ToLower()
  if ($Expected -ne $Actual) { throw "Checksum mismatch! Refusing to install." }

  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  $Target = Join-Path $InstallDir "docfit.exe"
  Move-Item -Force -Path $BinPath -Destination $Target

  $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
  if ($UserPath -notlike "*$InstallDir*") {
    [Environment]::SetEnvironmentVariable("Path", "$UserPath;$InstallDir", "User")
    Write-Host "Added $InstallDir to your user PATH (restart terminal to use 'docfit')."
  }
  Write-Host "Installed docfit successfully -> $Target"
  & $Target version
} finally {
  Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $Tmp
}
