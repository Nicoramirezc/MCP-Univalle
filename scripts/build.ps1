# Compila el binario para Windows y, con -Pack, genera el .mcpb
# Uso:   .\scripts\build.ps1            -> dist\univalle-mcp.exe
#        .\scripts\build.ps1 -Pack      -> además dist\univalle-mcp-win32-amd64.mcpb (requiere Node.js)
param(
    [string]$Version = "0.1.0",
    [switch]$Pack
)
$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags "-s -w -X main.version=$Version" -o dist/univalle-mcp.exe .
Write-Host "Binario listo: dist\univalle-mcp.exe"

if ($Pack) {
    $bundle = "dist\bundle"
    Remove-Item -Recurse -Force $bundle -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force "$bundle\server" | Out-Null
    Copy-Item dist\univalle-mcp.exe "$bundle\server\univalle-mcp.exe"

    $m = Get-Content manifest.json -Raw | ConvertFrom-Json
    $m.version = $Version
    $m.compatibility.platforms = @("win32")
    $m.server.entry_point = "server/univalle-mcp.exe"
    $m.server.mcp_config.command = '${__dirname}/server/univalle-mcp.exe'
    $m | ConvertTo-Json -Depth 10 | Set-Content "$bundle\manifest.json" -Encoding utf8

    npx -y @anthropic-ai/mcpb pack $bundle "dist\univalle-mcp-win32-amd64.mcpb"
    Write-Host "Paquete listo: dist\univalle-mcp-win32-amd64.mcpb"
}
