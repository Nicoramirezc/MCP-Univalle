# univalle-mcp

Servidor MCP (stdio) con información **pública** de la Universidad del Valle.
Escrito en Go: un solo binario, sin runtime ni claves de API. Las descargas
(páginas y PDF) se guardan en caché en memoria y en disco para responder rápido
y sin volver a bajar lo que no cambió.

## Instalar

### Claude Desktop (sin saber programar)

1. Entra a [Releases](https://github.com/Nicoramirezc/MCP-Univalle/releases).
2. Descarga el archivo `.mcpb` de tu sistema (el número de versión cambia; usa el del Release más reciente):
   - **Windows:** termina en `-win32-amd64.mcpb` (o `-win32-arm64.mcpb` si tu PC es ARM).
   - **macOS con chip Apple (M1/M2/M3/M4):** termina en `-darwin-arm64.mcpb`.
   - **macOS con Intel:** termina en `-darwin-amd64.mcpb`.
   - **Linux:** termina en `-linux-amd64.mcpb` (o `-linux-arm64.mcpb` si es ARM).
3. Ábrelo con doble clic. Claude Desktop lo instala y pide confirmación.
4. Reinicia Claude Desktop y prueba: *"¿Qué hay de almuerzo hoy?"*.

No necesitas instalar Go, Node ni nada más: el `.mcpb` ya trae el programa.
Si quieres comprobar la descarga, el `.sha256` publicado junto al archivo tiene
su huella.

### OpenCode

OpenCode no lee `.mcpb`: usa el binario suelto del Release.

1. Descarga y descomprime el archivo de tu sistema en una carpeta fija:
   - **Windows:** `...-win32-amd64.zip` (o `...-win32-arm64.zip`).
   - **macOS:** `...-darwin-arm64.tar.gz` (Apple Silicon) o `...-darwin-amd64.tar.gz` (Intel).
   - **Linux:** `...-linux-amd64.tar.gz` (o `...-linux-arm64.tar.gz`).
2. Registra el servidor. El binario conoce su propia ruta:
   ```sh
   /ruta/a/univalle-mcp install opencode
   ```
   Escribe `mcp.servers.univalle` en tu configuración global
   (`~/.config/opencode/opencode.json`). Si el archivo tiene comentarios JSONC,
   no lo toca y te muestra el bloque para pegarlo a mano.
   Con `--print` solo muestra el bloque, sin escribir nada.
3. OpenCode detecta el cambio al guardar. Si no aparece, ejecuta `/reload` y
   prueba: *"¿Qué hay de almuerzo hoy?"*.

También puedes registrar el servidor con el CLI de OpenCode:

```sh
opencode mcp add univalle --global -- /ruta/a/univalle-mcp
```

Config manual (OpenCode V2): va bajo `mcp.servers`, **no** bajo `mcp.univalle`,
y se usa `disabled` (no existe `enabled`):

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "univalle": {
        "type": "local",
        "command": ["C:/herramientas/univalle-mcp.exe"],
        "protocol": "legacy"
      }
    }
  }
}
```

`protocol: "legacy"` evita el sondeo al protocolo MCP más nuevo, que este
servidor todavía no habla.

### Otros clientes MCP (stdio)

Configura el comando con la ruta al binario y sin argumentos. En Windows usa
`/` o `\\` dentro del JSON: una sola `\` rompe el archivo. En macOS, si lo
descargaste con el navegador, quita la cuarentena:

```sh
xattr -d com.apple.quarantine /ruta/a/univalle-mcp
```

La caché funciona igual en cualquier cliente: `UNIVALLE_CACHE_DIR` cambia su
ubicación. Si ya tienes Go, también puedes instalarlo con
`go install github.com/Nicoramirezc/mcp-univalle@latest`; el comando queda como
`mcp-univalle` en `~/go/bin` y la versión será `dev`.

Para preguntar por un docente, pídelo por nombre completo. Si es de una escuela
distinta a Ingeniería de Sistemas (EISC), indícale la unidad (por ejemplo
`700`); si no, la herramienta usa `750` y te avisa.

| Herramienta | Para qué |
|---|---|
| `restaurante_menu(fecha?)` | Menú del almuerzo (hoy, mañana, un día de la semana o AAAA-MM-DD) |
| `directorio_buscar(consulta, tipo?, limite?)` | Ficha completa de personas, dependencias, edificios o números de urgencia |
| `horarios_buscar(consulta, sede?, docente?)` | Grupos, franjas, salón y docente de una asignatura (incluye electivas complementarias); `docente` deja solo sus grupos |
| `cupos_consultar(consulta, sede?, docente?)` | Cupos otorgados, matriculados y disponibles por grupo y programa; `docente` deja solo sus grupos |
| `docente_horarios(docente, unidad?, sede?)` | Qué dicta un docente: asignatura, grupo, horario, salón y horas semanales |
| `calendario_academico(consulta?, limite?, sin_pdf?)` | Calendarios del Consejo Académico, resolución vigente y fechas del PDF; también una resolución concreta por número y año |
| `planear_horario(materias, programa?, dias_libres?, hora_min?, hora_max?, evitar_docentes?, fijar?, bloqueos?, ...)` | Combinaciones de grupos sin choques de horario |
| `reglamento_consultar(consulta, nivel?, limite?)` | Artículos del reglamento estudiantil (sin nivel: pregrado y posgrado) |
| `pagina_leer(url, max_caracteres?)` | Lee cualquier página o PDF público de `*.univalle.edu.co` (y PDFs públicos de Drive): texto limpio, enlaces útiles, imágenes/afiches y datos incrustados; en PDF indica `--- Página N de M ---` |
| `imagen_leer(url)` | Descarga una imagen o afiche público de `*.univalle.edu.co` y la entrega como imagen al modelo (sin OCR; la reduce a JPEG de hasta 1600 px si pesa mucho). Si el modelo no tiene visión, debe compartir el enlace con el usuario |
| `version()` | Versión del servidor `univalle-mcp` en uso |

Las respuestas son **texto compacto** (no JSON): gastan pocos tokens del agente.

## Cómo funciona

| Dato | Fuente |
|---|---|
| Menú | Tabla de `vicebienestar.univalle.edu.co/restaurante-universitario` (respeta `colspan`); si no hay tabla, lista novedades y enlaces de afiches/imágenes para que el usuario los abra (sin OCR; el modelo solo los ve si tiene visión con `imagen_leer`) |
| Personas, dependencias, edificios | Buscador del propio directorio: `POST accion=Buscar&patron=<palabra>`, con paginación por cookie de sesión (hasta 5 páginas = 50 resultados). Se envía la palabra más larga y luego se filtra localmente con todas las palabras. |
| Fichas | Se descargan solo para los mejores resultados (máx. 10). Las de dependencia incluyen "Personal adjunto" (máx. 40). |
| Urgencias | `?accion=LlamadaUrgentes` |
| Horarios y cupos | SIRA, formularios públicos de programación académica (`sira1.univalle.edu.co`). Por código se consulta directo; por nombre se usa el buscador `wincombo.php` con un patrón difuso y se filtra localmente. Las electivas complementarias se descargan completas (2 MB) y también se buscan cuando el nombre ya aparece en la programación regular, para no ocultar una materia homónima. El detalle de cada asignatura se cachea 10 min. |
| Docentes | El nombre se resuelve en el directorio (para separar homónimos) y se busca en la programación de su unidad académica (por defecto la que indica el directorio; si no, 750 = EISC, con aviso). Si el nombre completo no coincide, reintenta con nombre y primer apellido. El volcado de la unidad se cachea 30 min y las descargas simultáneas se comparten. |
| Calendarios académicos | Lista de resoluciones del Consejo Académico (`secretariageneral.univalle.edu.co/ca-resoluciones`); sus PDF viven en Google Drive. Se resuelve la cadena "modificada por…" para saber cuál rige y se extrae el texto del PDF (sin OCR). El texto extraído se cachea 6 h. |
| Planear horario | La misma página pública de cupos de SIRA (trae horario, docente y cupos); se combinan los grupos con una búsqueda con poda, se guardan los mejores 200 planes y se sigue hasta el presupuesto de nodos. |
| Reglamento | Páginas `secretariageneral.univalle.edu.co/reglamento-estudiantil-pregrado` y `…-posgrado`; el documento compilado (el que más artículos tiene) es la base y se le añaden los demás PDF/Drive enlazados que aporten texto. Los escaneos sin capa de texto y la versión anterior se omiten (se avisa cuántos). |
| Página genérica | Descarga con el cliente compartido (solo `*.univalle.edu.co`; PDF también desde Drive público), quita navegación/pie/scripts, pasa el HTML a texto compacto, filtra enlaces útiles al dominio, lista enlaces de imágenes/afiches relevantes (para el usuario; sin OCR), avisa si la página parece un error o depende de JavaScript y, si el texto es escaso, rescata JSON incrustado en `<script>`. Los PDF se leen página por página y se marcan con `--- Página N de M ---` (sin OCR). Se recorta a 6000 caracteres por defecto (`max_caracteres` hasta 30000) y se cachea 30 min. |
| Imágenes | Solo `*.univalle.edu.co`; valida que el archivo sea una imagen real, rechaza más de 40 MP y reduce a JPEG (calidad 85, máx. 1600 px por lado) si supera 1 MB o 1600 px; se cachea 6 h. |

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
**Para usar (los demás):** Claude Desktop con el `.mcpb`, u OpenCode con el binario suelto. Nada más.

## Dónde va el MCP

- **Código:** `C:\dev\univalle-mcp` (evita carpetas sincronizadas con OneDrive).
- **Binario en desarrollo:** `C:\dev\univalle-mcp\dist\univalle-mcp.exe`
- **Conexión en desarrollo (Claude Desktop):** `%APPDATA%\Claude\claude_desktop_config.json`
  ```json
  { "mcpServers": { "univalle": { "command": "C:/dev/univalle-mcp/dist/univalle-mcp.exe" } } }
  ```
  Reinicia Claude Desktop.
- **Conexión en desarrollo (OpenCode):** `~/.config/opencode/opencode.json`; ejecuta
  `.\dist\univalle-mcp.exe install opencode` y OpenCode lo recarga solo.
- **Usuarios:** doble clic en el `.mcpb` (Claude Desktop) o el binario del
  `.zip`/`.tar.gz` con `install opencode`.

## Probar y depurar

```powershell
npx @modelcontextprotocol/inspector .\dist\univalle-mcp.exe          # interfaz web
.\dist\univalle-mcp.exe --probe "<url de univalle.edu.co>" --save pagina.html
```
`--probe` muestra cómo se interpreta una página real (úsalo cuando la
universidad cambie su sitio) y guarda el HTML para usarlo como fixture en `testdata/`.

## Publicar
```powershell
.\scripts\build.ps1 -Pack          # dist\univalle-mcp-win32-amd64.mcpb
git tag vX.Y.Z ; git push --tags   # el workflow prueba, compila las 6 variantes y crea el Release
```
El workflow publica, por cada variante, el `.mcpb` para Claude Desktop y el
binario suelto (`.zip` en Windows, `.tar.gz` en Linux/macOS para OpenCode), con
sus `.sha256`. Antes de crear el Release, descarga y prueba en un runner limpio
el `.mcpb` y el `.tar.gz` de Linux, incluido `install opencode --print`.

Para el Registry oficial: `mcp-publisher init` genera el `server.json`.

## Pendientes de verificar
- Fichas de edificio: solo traen "Ubicación" (sede); quizá exista más información en otra vista.
- `robots.txt` y TLS de los dos sitios; avisar a OITEL antes de distribuir ampliamente.

## Reglas del proyecto
- **Nunca escribir en stdout** en modo servidor (rompe el protocolo). Logs → stderr.
- Esquemas de herramientas escritos a mano: un `type` por campo, sin `additionalProperties` ni esquema de salida (portables entre clientes).
- Solo páginas **públicas** de `*.univalle.edu.co`, con pausa de 300 ms entre peticiones y caché en memoria y en disco (esta última se refresca al vencer el TTL y solo se reescribe si el contenido cambió). Única excepción: la descarga de PDF (nunca HTML) también acepta `drive.google.com` y `drive.usercontent.google.com`, porque las resoluciones del Consejo Académico se publican allí.
- No tocar logins ni sistemas de compra de tiquetes.
- Datos personales: solo lo que el directorio público ya muestra, con límite de 10 fichas por consulta. Ley 1581 de 2012.
- La herramienta de docentes expone **horarios y correos que SIRA ya publica**: úsalos para orientación académica, cita la fuente y no los acumules en bases propias ni los uses para contacto masivo.
- Todo resultado incluye la URL de origen y la fecha de consulta.
