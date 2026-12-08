# Instala o Open-LLMs no Windows:
#   irm https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.ps1 | iex
$ErrorActionPreference = 'Stop'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$dir = Join-Path $env:LOCALAPPDATA 'Programs\open-llms'
New-Item -ItemType Directory -Force $dir | Out-Null
$url = "https://github.com/OpenWorld-lab/Open-LLMs/releases/latest/download/open-llms-windows-$arch.exe"
Write-Host "Baixando o Open-LLMs ($arch)..."
Invoke-WebRequest -UseBasicParsing $url -OutFile (Join-Path $dir 'open-llms.exe')
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($path -split ';') -notcontains $dir) {
    [Environment]::SetEnvironmentVariable('Path', ($path.TrimEnd(';') + ';' + $dir), 'User')
    $env:Path += ";$dir"
}
Write-Host "Pronto. Abra um terminal novo e digite: open-llms"
