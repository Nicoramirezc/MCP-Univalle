# Rama `feature/calendario-planear-reglamento`

**Estado: código escrito sin compilar ni ejecutar.** No tuve acceso al repo ni al compilador de Go, así que nada se ha probado. Espera algún error de compilación en el primer `go vet`: pégame la salida y lo arreglo.

## Qué trae

| Herramienta | Archivos nuevos |
|---|---|
| `calendario_academico` | `internal/calendario/`, `internal/pdftext/`, `internal/httpx/files.go` |
| `planear_horario` | `internal/planear/` (usa `sira.Service.Cupos`, sin cambiar `sira`) |
| `reglamento_consultar` | `internal/reglamento/` |
| Novedades en `restaurante_menu` | `internal/menu/novedades.go` |
| Registro de las herramientas | `tools_extra.go`, `manifest.json` (completo) |

Cambios en archivos existentes (los hace `scripts/aplicar-rama.ps1`, 4 líneas en `main.go` y 3 en `internal/menu/menu.go`).

## Cómo aplicarla

```powershell
git checkout -b feature/calendario-planear-reglamento
# copia el contenido de este zip encima de la raíz del repo (respeta las carpetas)
.\scripts\aplicar-rama.ps1      # edita main.go y menu.go, hace go get del lector de PDF, go mod tidy y gofmt -w
go vet ./... ; go test ./...
.\scripts\check.ps1
```

## Qué probar primero (en este orden)

1. `go test ./...` (los tests no usan red; los fixtures de calendario y reglamento son reconstruidos).
2. Guardar HTML real para reemplazar los fixtures:
   ```powershell
   .\dist\univalle-mcp.exe --probe https://secretariageneral.univalle.edu.co/ca-resoluciones --save internal\calendario\testdata\lista.html
   .\dist\univalle-mcp.exe --probe https://secretariageneral.univalle.edu.co/reglamento-estudiantil-pregrado --save internal\reglamento\testdata\pregrado.html
   ```
   El `--probe` ahora imprime cuántas resoluciones y cadenas de modificación detecta, y cuántos artículos o PDF encuentra en el reglamento.
3. En Claude Desktop: "¿cuándo es la matrícula de reingreso 2027 en Cali?", "plan de horario con 111021C, 111022C y 507013C sin clases los viernes, programa 3550-00-DIU", "¿cuántas veces puedo cancelar una asignatura?".

## Supuestos sin verificar (primeros sospechosos si algo falla)

- **PDF de Drive:** que `drive.google.com/uc?export=download&id=…` entregue el PDF directo y redirija solo a `drive.usercontent.google.com`. Si no, el error dirá "la descarga no devolvió un PDF".
- **Lector de PDF:** uso `github.com/ledongthuc/pdf` (`NewReader` + `GetPlainText`). Si la API difiere o los PDF son escaneos, `pdftext.Text` es el único archivo a cambiar.
- **Lista de resoluciones:** parseo por el texto del enlace "RESOLUCIÓN No.NNN" y por frases ("Por la cual se modifica…", "Modificada por…"). El fixture se basó en cómo se veía la página convertida a texto, no en su HTML.
- **Reglamento:** no abrí esas páginas. Asumo que el texto está en `.item-page` o que hay un PDF/Drive enlazado dentro del contenido; si no, el error indica cuántos caracteres y enlaces vio.
- **Planear:** usa la página de cupos de SIRA (trae horario, docente y cupos). No sé si hay materias con teoría y laboratorio atados entre sí; hoy se tratan como grupos independientes.

## Regla de seguridad que cambia

El README dice "solo `*.univalle.edu.co`". `FetchFile`/`FetchPDF` (solo descarga de PDF, nunca HTML) además permiten `drive.google.com` y `drive.usercontent.google.com`. Actualiza esa regla en el README.

## Texto para el README

Filas para la tabla de herramientas:

```
| `calendario_academico(consulta?, limite?, sin_pdf?)` | Calendarios del Consejo Académico, resolución vigente y fechas del PDF |
| `planear_horario(materias, programa?, dias_libres?, hora_min?, hora_max?, evitar_docentes?, fijar?, ...)` | Combinaciones de grupos sin choques de horario |
| `reglamento_consultar(consulta, nivel?, limite?)` | Artículos del reglamento estudiantil (sin nivel: pregrado y posgrado) |
```

Fuentes: lista `secretariageneral.univalle.edu.co/ca-resoluciones` (PDF en Drive), página de cupos de SIRA y `secretariageneral.univalle.edu.co/reglamento-estudiantil-{pregrado,posgrado}`.

## Pendiente

- `ubicar_edificio` (cuando pases la tabla de coordenadas) y biblioteca.
