# univalle-mcp

Servidor MCP (stdio) con información **pública** de la Universidad del Valle.
Escrito en Go: un solo binario, sin runtime, sin claves de API, sin caché en disco.

| Herramienta | Para qué |
|---|---|
| `restaurante_menu(fecha?)` | Menú del almuerzo (hoy, mañana, un día de la semana o AAAA-MM-DD) |
| `directorio_buscar(consulta, tipo?, limite?)` | Ficha completa de personas, dependencias, edificios o números de urgencia |
| `horarios_buscar(consulta, sede?)` | Grupos, franjas, salón y docente de una asignatura (incluye electivas complementarias) |
| `cupos_consultar(consulta, sede?)` | Cupos otorgados, matriculados y disponibles por grupo y programa |

Las respuestas son **texto compacto** (no JSON): gastan pocos tokens del agente.

## Cómo funciona

| Dato | Fuente |
|---|---|
| Menú | Tabla de `vicebienestar.univalle.edu.co/restaurante-universitario` (respeta `colspan`) |
| Personas, dependencias, edificios | Buscador del propio directorio: `POST accion=Buscar&patron=<palabra>`, con paginación por cookie de sesión (hasta 5 páginas = 50 resultados). Se envía la palabra más larga y luego se filtra localmente con todas las palabras. |
| Fichas | Se descargan solo para los mejores resultados (máx. 10). Las de dependencia incluyen "Personal adjunto" (máx. 40). |
| Urgencias | `?accion=LlamadaUrgentes` |
| Horarios y cupos | SIRA, formularios públicos de programación académica (`sira1.univalle.edu.co`). Por código se consulta directo; por nombre se usa el buscador `wincombo.php` con un patrón difuso y se filtra localmente. Las electivas complementarias se descargan completas (2 MB, caché en memoria 30 min) y se filtran aquí. |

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
- Solo páginas **públicas** de `*.univalle.edu.co`, con pausa de 300 ms entre peticiones y caché en memoria.
- No tocar logins ni sistemas de compra de tiquetes.
- Datos personales: solo lo que el directorio público ya muestra, con límite de 10 fichas por consulta. Ley 1581 de 2012.
- Todo resultado incluye la URL de origen y la fecha de consulta.
