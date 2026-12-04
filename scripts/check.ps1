# Revisión completa antes de publicar: formato, análisis, pruebas, dependencias
# y esquemas de las herramientas (Inspector en modo estricto).
# Uso:  .\scripts\check.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

go mod tidy
$sinFormato = gofmt -l .
if ($sinFormato) { Write-Host "Sin formato (ejecuta gofmt -w .):`n$sinFormato"; exit 1 }
go vet ./...
go test ./...
go build -o dist/univalle-mcp.exe .

Write-Host "`n== Dependencias con actualización disponible =="
go list -m -u all | Select-String "\["

Write-Host "`n== Vulnerabilidades conocidas (govulncheck) =="
go run golang.org/x/vuln/cmd/govulncheck@latest ./...

Write-Host "`n== Uso de APIs obsoletas (staticcheck) =="
go run honnef.co/go/tools/cmd/staticcheck@latest ./...

Write-Host "`n== Esquemas de las herramientas (Inspector --strict) =="
$salida = npx -y @modelcontextprotocol/inspector --cli .\dist\univalle-mcp.exe --method tools/list --strict 2>&1 | Out-String
if ($salida -match "Schema portability") { Write-Host $salida; Write-Host "PROBLEMAS DE PORTABILIDAD"; exit 1 }
Write-Host "Esquemas limpios. Todo en orden."
