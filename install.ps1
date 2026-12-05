# NullCode Windows installer: downloads the latest setup.exe from releases
# and runs it — installs into %LOCALAPPDATA%\Programs\NullCode and adds it
# to your user PATH. Optional -Version pins a tag (e.g. v0.2.0).
#
#	irm https://raw.githubusercontent.com/Nullabby-Studios/NullCode/main/install.ps1 | iex
param([string]$Version = "latest")

$ErrorActionPreference = "Stop"
$repo = "Nullabby-Studios/NullCode"
if ($Version -eq "latest") {
	$url = "https://github.com/$repo/releases/latest/download/setup.exe"
} else {
	$url = "https://github.com/$repo/releases/download/$Version/setup.exe"
}

$tmp = Join-Path $env:TEMP "nullcode-setup.exe"
Write-Host "downloading $url"
Invoke-WebRequest -Uri $url -OutFile $tmp -UseBasicParsing

Write-Host "running installer (installs into %LOCALAPPDATA%\Programs\NullCode)"
& $tmp
Write-Host "done — open a new terminal, then run: nullcode"
