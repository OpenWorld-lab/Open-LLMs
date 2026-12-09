# Instala o Open-LLMs no Windows (o programa do terminal e o app de janela):
#   irm https://raw.githubusercontent.com/OpenWorld-lab/Open-LLMs/main/install.ps1 | iex
# Os dois se atualizam sozinhos depois: cada mudanca no codigo vira uma versao.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$dir = if ($env:OPEN_LLMS_INSTALL_DIR) { $env:OPEN_LLMS_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\open-llms' }
$base = 'https://github.com/OpenWorld-lab/Open-LLMs/releases/latest/download'
New-Item -ItemType Directory -Force $dir | Out-Null

# Baixa para um arquivo novo e troca; funciona mesmo com o programa aberto.
function Get-OpenLlmsFile($name, $dest) {
    $new = "$dest.new"
    Invoke-WebRequest -UseBasicParsing "$base/$name" -OutFile $new
    if (Test-Path $dest) {
        Remove-Item "$dest.old" -Force -ErrorAction SilentlyContinue
        Move-Item $dest "$dest.old" -Force
    }
    Move-Item $new $dest -Force
    # a copia velha sai agora, ou na proxima vez se o programa estiver aberto
    Remove-Item "$dest.old" -Force -ErrorAction SilentlyContinue
}

Write-Host "Baixando o Open-LLMs ($arch)..."
Get-OpenLlmsFile "open-llms-windows-$arch.exe" (Join-Path $dir 'open-llms.exe')

$app = Join-Path $dir 'open-llms-app.exe'
$hasApp = $false
if ($arch -eq 'amd64') {
    Write-Host 'Baixando o app de janela...'
    Get-OpenLlmsFile 'open-llms-app-windows-amd64.exe' $app
    $hasApp = $true
    # atalhos no Menu Iniciar e na area de trabalho
    $shell = New-Object -ComObject WScript.Shell
    $places = if ($env:OPEN_LLMS_SHORTCUTS_DIR) {
        @(Join-Path $env:OPEN_LLMS_SHORTCUTS_DIR 'Open-LLMs.lnk')
    } else {
        @(
            (Join-Path ([Environment]::GetFolderPath('Programs')) 'Open-LLMs.lnk'),
            (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Open-LLMs.lnk')
        )
    }
    foreach ($lnk in $places) {
        $s = $shell.CreateShortcut($lnk)
        $s.TargetPath = $app
        $s.WorkingDirectory = $dir
        $s.Description = 'Open-LLMs'
        $s.Save()
    }
} else {
    Write-Host 'O app de janela ainda nao tem versao para ARM no Windows; use o open-llms no terminal.'
}

$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not $env:OPEN_LLMS_NO_PATH -and ($path -split ';') -notcontains $dir) {
    [Environment]::SetEnvironmentVariable('Path', ($path.TrimEnd(';') + ';' + $dir), 'User')
    $env:Path += ";$dir"
}
if ($hasApp) {
    Write-Host 'Pronto. Abra o Open-LLMs pelo Menu Iniciar ou pela area de trabalho.'
    Write-Host 'No terminal (abra um novo), digite: open-llms'
} else {
    Write-Host 'Pronto. Abra um terminal novo e digite: open-llms'
}
