# Aplica a main.go y internal/menu/menu.go los pocos cambios que esta rama
# necesita en archivos existentes (el resto son archivos nuevos).
# Cada cambio busca una línea exacta; si no la encuentra, se detiene sin tocar nada.
# Uso (desde la raíz del repo):  .\scripts\aplicar-rama.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)
$utf8 = New-Object System.Text.UTF8Encoding($false)

function Aplicar($archivo, $cambios) {
    $txt = [System.IO.File]::ReadAllText($archivo, $utf8)
    foreach ($c in $cambios) {
        if ($txt.Contains($c.Nuevo)) { Write-Host "  (ya aplicado) $($c.Nombre)"; continue }
        if (-not $txt.Contains($c.Ancla)) { throw "No encontré la línea de anclaje de '$($c.Nombre)' en $archivo`n  Ancla: $($c.Ancla)" }
        $txt = $txt.Replace($c.Ancla, $c.Nuevo)
        Write-Host "  ok: $($c.Nombre)"
    }
    [System.IO.File]::WriteAllText($archivo, $txt, $utf8)
}

Write-Host "main.go"
Aplicar "main.go" @(
    @{ Nombre = "instrucciones"; Ancla = 'Instructions: instructions},'; Nuevo = 'Instructions: instructions + extraInstructions},' },
    @{ Nombre = "registrar herramientas"; Ancla = 'logger.Printf("iniciado (versión %s)", version)'; Nuevo = "registerExtra(server, httpc, siraSvc)`n`tlogger.Printf(`"iniciado (versión %s)`", version)" },
    @{ Nombre = "probe de secretaría general"; Ancla = 'title, campos := directorio.ParseDetail(body)'; Nuevo = "if probeExtra(os.Stdout, rawURL, body) {`n`t`treturn nil`n`t}`n`ttitle, campos := directorio.ParseDetail(body)" },
    @{ Nombre = "probe de novedades"; Ancla = 'fmt.Printf("Menú: semana %s a %s\n", sem.Desde, sem.Hasta)'; Nuevo = "fmt.Printf(`"Menú: semana %s a %s\n`", sem.Desde, sem.Hasta)`n`t`tfor _, n := range menu.ParseNovedades(body) {`n`t`t`tfmt.Printf(`"  Novedad: %s -> %s\n`", n.Titulo, n.URL)`n`t`t}" }
)

Write-Host "internal/menu/menu.go"
Aplicar "internal/menu/menu.go" @(
    @{ Nombre = "campo Novedades"; Ancla = 'type Output struct {'; Nuevo = "type Output struct {`n`tNovedades []Novedad ``json:`"novedades,omitempty`"```n" },
    @{ Nombre = "leer novedades"; Ancla = 'sem, perr := Parse(body)'; Nuevo = "out.Novedades = ParseNovedades(body)`n`tsem, perr := Parse(body)" },
    @{ Nombre = "imprimir novedades"; Ancla = 'fmt.Fprintf(&b, "Fuente: %s", o.Fuente)'; Nuevo = "if len(o.Novedades) > 0 {`n`t`tb.WriteString(`"Novedades publicadas en la página (pueden ser antiguas; revisa el título):\n`")`n`t`tfor _, n := range o.Novedades {`n`t`t`tfmt.Fprintf(&b, `"- %s`", n.Titulo)`n`t`t`tif n.Resumen != `"`" {`n`t`t`t`tfmt.Fprintf(&b, `": %s`", n.Resumen)`n`t`t`t}`n`t`t`tif n.URL != `"`" {`n`t`t`t`tfmt.Fprintf(&b, `" (%s)`", n.URL)`n`t`t`t}`n`t`t`tb.WriteString(`"\n`")`n`t`t}`n`t}`n`tfmt.Fprintf(&b, `"Fuente: %s`", o.Fuente)" }
)

Write-Host "`nDependencias (PDF)"
go get github.com/ledongthuc/pdf@latest
go mod tidy
gofmt -w .
Write-Host "`nListo. Ahora: go vet ./... ; go test ./..."
