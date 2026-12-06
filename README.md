# univalle-mcp

Servidor MCP (stdio) con información **pública** de la Universidad del Valle.
Escrito en Go: un solo binario, sin runtime ni claves de API. Las descargas
(páginas y PDF) se guardan en una caché local para responder rápido y sin
volver a bajar lo que no cambió.

| Herramienta | Para qué |
|---|---|
| `restaurante_menu(fecha?)` | Menú del almuerzo (hoy, mañana, un día de la semana o AAAA-MM-DD) |
| `directorio_buscar(consulta, tipo?, limite?)` | Ficha completa de personas, dependencias, edificios o números de urgencia |
| `horarios_buscar(consulta, sede?)` | Grupos, franjas, salón y docente de una asignatura (incluye electivas complementarias) |
| `cupos_consultar(consulta, sede?)` | Cupos otorgados, matriculados y disponibles por grupo y programa |
| `calendario_academico(consulta?, limite?, sin_pdf?)` | Calendarios del Consejo Académico, resolución vigente y fechas del PDF; también una resolución concreta por número y año |
| `planear_horario(materias, programa?, dias_libres?, hora_min?, hora_max?, evitar_docentes?, fijar?, ...)` | Combinaciones de grupos sin choques de horario |
| `reglamento_consultar(consulta, nivel?, limite?)` | Artículos del reglamento estudiantil (sin nivel: pregrado y posgrado) |

Las respuestas son **texto compacto** (no JSON): gastan pocos tokens del agente.

## Cómo funciona

| Dato | Fuente |
|---|---|
| Menú | Tabla de `vicebienestar.univalle.edu.co/restaurante-universitario` (respeta `colspan`) |
| Personas, dependencias, edificios | Buscador del propio directorio: `POST accion=Buscar&patron=<palabra>`, con paginación por cookie de sesión (hasta 5 páginas = 50 resultados). Se envía la palabra más larga y luego se filtra localmente con todas las palabras. |
| Fichas | Se descargan solo para los mejores resultados (máx. 10). Las de dependencia incluyen "Personal adjunto" (máx. 40). |
| Urgencias | `?accion=LlamadaUrgentes` |
| Horarios y cupos | SIRA, formularios públicos de programación académica (`sira1.univalle.edu.co`). Por código se consulta directo; por nombre se usa el buscador `wincombo.php` con un patrón difuso y se filtra localmente. Las electivas complementarias se descargan completas (2 MB, caché en memoria 30 min) y se filtran aquí. |
| Calendarios académicos | Lista de resoluciones del Consejo Académico (`secretariageneral.univalle.edu.co/ca-resoluciones`); sus PDF viven en Google Drive. Se resuelve la cadena "modificada por…" para saber cuál rige y se extrae el texto del PDF (sin OCR). |
| Planear horario | La misma página pública de cupos de SIRA (trae horario, docente y cupos); se combinan los grupos con una búsqueda con poda. |
| Reglamento | Páginas `secretariageneral.univalle.edu.co/reglamento-estudiantil-pregrado` y `…-posgrado`; el documento compilado (el que más artículos tiene) es la base y se le añaden los demás PDF/Drive enlazados que aporten texto. Los escaneos sin capa de texto y la versión anterior se omiten (se avisa cuántos). |

### Caché local

Lo descargado (HTML y PDF) se guarda en `%LocalAppData%\univalle-mcp`
(`~/.cache/univalle-mcp` en Linux/macOS; `UNIVALLE_CACHE_DIR` lo cambia) junto
con su URL, fecha y hash SHA-256. Se usa mientras no venza el TTL (6 h para el
reglamento y los PDF, 30 min para la lista de resoluciones); al vencer se vuelve
a descargar y **solo se reescribe si el contenido cambió**, así que el texto
servido siempre corresponde al documento publicado. Si la universidad no
responde, se usa la copia guardada (se avisa). Los escaneos sin capa de texto no
se pueden leer: no hay OCR.

## Verificación (todo en un comando)

```powershell
.\scripts\check.ps1
```
Ejecuta: `go mod tidy`, `gofmt`, `go vet`, `go test`, compilación, dependencias
desactualizadas (`go list -m -u`), vulnerabilidades (`govulncheck`), APIs
obsoletas (`staticcheck`) y el **Inspector en modo estricto**, que debe dar cero
avisos de "Schema portability".

Para actualizar dependencias a lo último: `go get -u ./... ; go mod tidy`.
Dependabot (`.github/dependabot.yml`) lo hace semanalmente en GitHub.

## Requisitos

**Para compilar (tú):** Go ≥ 1.24, Git. Node.js solo para empaquetar `.mcpb` y para el Inspector.
**Para usar (los demás):** Claude Desktop con el `.mcpb`. Nada más.

## Dónde va el MCP

- **Código:** `C:\dev\univalle-mcp` (evita carpetas sincronizadas con OneDrive).
- **Binario en desarrollo:** `C:\dev\univalle-mcp\dist\univalle-mcp.exe`
- **Conexión en desarrollo:** `%APPDATA%\Claude\claude_desktop_config.json`
  ```json
  { "mcpServers": { "univalle": { "command": "C:/dev/univalle-mcp/dist/univalle-mcp.exe" } } }
  ```
  Reinicia Claude Desktop.
- **Usuarios:** doble clic en el `.mcpb` (Claude Desktop lo instala solo).

## Probar y depurar

```powershell
npx @modelcontextprotocol/inspector .\dist\univalle-mcp.exe          # interfaz web
.\dist\univalle-mcp.exe --probe "<url de univalle.edu.co>" --save pagina.html
```
`--probe` muestra cómo se interpreta una página real (úsalo cuando la
universidad cambie su sitio) y guarda el HTML para usarlo como fixture en `testdata/`.

## Publicar
```powershell
.\scripts\build.ps1 -Pack          # dist\univalle-mcp-win32-x64.mcpb
git tag v0.1.0 ; git push --tags   # el workflow prueba, compila Windows/Linux/macOS y crea el Release
```
Para el Registry oficial: `mcp-publisher init` genera el `server.json`.

## Pendientes de verificar
- `npx @anthropic-ai/mcpb validate manifest.json` y la versión de `manifest_version`.
- Fichas de edificio: solo traen "Ubicación" (sede); quizá exista más información en otra vista.
- `robots.txt` y TLS de los dos sitios; avisar a OITEL antes de distribuir ampliamente.

## Reglas del proyecto
- **Nunca escribir en stdout** en modo servidor (rompe el protocolo). Logs → stderr.
- Esquemas de herramientas escritos a mano: un `type` por campo, sin `additionalProperties` ni esquema de salida (portables entre clientes).
- Solo páginas **públicas** de `*.univalle.edu.co`, con pausa de 300 ms entre peticiones y caché en memoria y en disco (esta última se refresca al vencer el TTL y solo se reescribe si el contenido cambió). Única excepción: la descarga de PDF (nunca HTML) también acepta `drive.google.com` y `drive.usercontent.google.com`, porque las resoluciones del Consejo Académico se publican allí.
- No tocar logins ni sistemas de compra de tiquetes.
- Datos personales: solo lo que el directorio público ya muestra, con límite de 10 fichas por consulta. Ley 1581 de 2012.
- Todo resultado incluye la URL de origen y la fecha de consulta.
