// univalle-mcp: servidor MCP (stdio) con información pública de la
// Universidad del Valle: menú del restaurante y directorio.
//
// IMPORTANTE: en modo servidor, stdout es el canal del protocolo MCP.
// Todo log va a stderr; nunca imprimas en stdout fuera de --version/--probe.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Nicoramirezc/mcp-univalle/internal/directorio"
	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/menu"
	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
)

var version = "dev"

const instructions = `Información pública de la Universidad del Valle (Cali, Colombia).

REGLA: para cualquier pregunta sobre la Universidad del Valle (menú, directorio, personas, dependencias, edificios, urgencias, horarios, cupos, docentes, calendario académico, reglamento estudiantil, fechas de matrícula o de clases) usa SIEMPRE estas herramientas. No abras los enlaces que devuelven: el MCP ya descarga e interpreta las páginas y los PDF. Si una herramienta devuelve un enlace que necesitas leer, usa pagina_leer en vez del navegador. Si una herramienta falla, reintenta cambiando la consulta (código en vez de nombre, otra sede, sin_pdf, otro nivel) y explica el error. Solo si todas fallan, puedes buscar en la web como último recurso, citando claramente la fuente.

- restaurante_menu: almuerzo del Restaurante Universitario.
- directorio_buscar: contacto de personas, dependencias, edificios y números de urgencia.
- horarios_buscar: horarios de una asignatura (incluye electivas complementarias); acepta un docente para filtrar grupos.
- cupos_consultar: cupos otorgados, matriculados y disponibles por grupo; acepta un docente para filtrar grupos.
- docente_horarios: qué dicta un docente, con grupo, horario, salón y horas semanales.
- calendario_academico: calendarios y fechas oficiales (resolución vigente y texto de los PDF); también una resolución concreta por número y año.
- planear_horario: combinaciones de grupos sin choques para varias materias; acepta bloqueos (otra materia o trabajo).
- reglamento_consultar: artículos del reglamento estudiantil (pregrado y posgrado; si no indicas nivel, consulta ambos).
- pagina_leer: cualquier página o PDF público de *.univalle.edu.co (texto limpio con páginas numeradas en PDF, enlaces, imágenes y datos incrustados).
- imagen_leer: muestra una imagen o afiche público de *.univalle.edu.co (sin OCR). Si no puedes ver imágenes, comparte su enlace con el usuario; no adivines su contenido.
- version: versión del servidor univalle-mcp en uso.
Los datos vienen de páginas oficiales y pueden estar desactualizados: cita la fuente y los avisos que devuelva la herramienta.`

// Los esquemas de entrada se escriben a mano (en vez de generarlos desde los
// tipos de Go) para que sean mínimos y portables: un solo `type` por campo,
// sin `additionalProperties` ni esquemas de salida. Así el Inspector en modo
// estricto no reporta nada y las herramientas ocupan pocos tokens.
var (
	menuSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"fecha": map[string]any{
				"type":        "string",
				"description": "Día a consultar: 'hoy' (por defecto), 'mañana', un día de la semana ('lunes') o una fecha AAAA-MM-DD.",
			},
		},
	}

	buscarSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"consulta": map[string]any{
				"type":        "string",
				"description": "Nombre, apellido o parte del nombre de una persona, dependencia o edificio. Opcional si tipo es urgencias.",
			},
			"tipo": map[string]any{
				"type":        "string",
				"enum":        []string{"todos", "persona", "dependencia", "edificio", "urgencias"},
				"description": "Qué buscar (por defecto todos).",
			},
			"limite": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     10,
				"description": "Máximo de resultados con ficha completa (por defecto 5).",
			},
		},
	}

	siraSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"consulta": map[string]any{
				"type":        "string",
				"description": "Código de la asignatura (por ejemplo 111021C) o parte del nombre (por ejemplo 'cálculo').",
			},
			"sede": map[string]any{
				"type":        "string",
				"description": "Código de sede de 2 dígitos (por defecto 00 = CALI).",
			},
			"docente": map[string]any{
				"type":        "string",
				"description": "Opcional: nombre, apellido o correo del docente para dejar solo sus grupos.",
			},
		},
		"required": []string{"consulta"},
	}
)

type menuArgs struct {
	Fecha string `json:"fecha"`
}

type buscarArgs struct {
	Consulta string `json:"consulta"`
	Tipo     string `json:"tipo"`
	Limite   int    `json:"limite"`
}

type siraArgs struct {
	Consulta string `json:"consulta"`
	Sede     string `json:"sede"`
	Docente  string `json:"docente"`
}

func parseArgs(req *mcp.CallToolRequest, v any) error {
	if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
		return nil
	}
	return json.Unmarshal(req.Params.Arguments, v)
}

// result arma la respuesta de una herramienta. Los errores de ejecución se
// devuelven dentro del resultado (IsError) para que el agente los lea y pueda
// reintentar, en vez de como error de protocolo.
func result(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: isError,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "install" {
		os.Exit(runInstall(os.Args[2:]))
	}

	showVersion := flag.Bool("version", false, "muestra la versión y termina")
	probeURL := flag.String("probe", "", "depuración: descarga una URL de univalle.edu.co y muestra cómo la interpreta")
	savePath := flag.String("save", "", "con --probe: guarda el HTML descargado en este archivo")
	flag.Parse()

	if *showVersion {
		fmt.Println("univalle-mcp", version)
		return
	}

	logger := log.New(os.Stderr, "univalle-mcp: ", log.LstdFlags)
	httpc := httpx.New("univalle-mcp/"+version+" (consulta de solo lectura)", logger.Printf)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *probeURL != "" {
		if err := probe(ctx, httpc, *probeURL, *savePath); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}

	menuSvc := &menu.Service{HTTP: httpc}
	dirSvc := directorio.New(httpc)
	siraSvc := sira.New(httpc)

	server := mcp.NewServer(
		&mcp.Implementation{Name: "univalle-mcp", Version: version},
		&mcp.ServerOptions{Instructions: instructions},
	)

	server.AddTool(&mcp.Tool{
		Name: "restaurante_menu",
		Description: "Menú del almuerzo del Restaurante Universitario de la Universidad del Valle " +
			"(sopa, arroz, carne, principio, ensalada, jugo). Úsala para '¿qué hay de almuerzo hoy?'. " +
			"Si no hay menú para la fecha, devuelve la semana publicada.",
		InputSchema: menuSchema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in menuArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := menuSvc.Menu(ctx, in.Fecha)
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "directorio_buscar",
		Description: "Busca en el directorio telefónico de la Universidad del Valle y devuelve la ficha completa " +
			"(cargo, dependencia, correo, web, extensión o teléfono, ubicación, personal adjunto) de personas, " +
			"dependencias y edificios, o los números de urgencia (tipo=urgencias). Acepta nombre o apellido, sin " +
			"importar tildes. Si hay muchas coincidencias da el detalle de las mejores y lista el resto.",
		InputSchema: buscarSchema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in buscarArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := dirSvc.Buscar(ctx, directorio.Input{Consulta: in.Consulta, Tipo: in.Tipo, Limite: in.Limite})
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "horarios_buscar",
		Description: "Horarios de una asignatura de la Universidad del Valle en la programación académica pública (SIRA): " +
			"grupos, franjas, salón y docente. Busca por código (por ejemplo 111021C) o por nombre ('cálculo'), e incluye " +
			"electivas complementarias. Si varias materias coinciden, devuelve los códigos para precisar la consulta. " +
			"Puedes pasar 'docente' para dejar solo los grupos de esa persona.",
		InputSchema: siraSchema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in siraArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := siraSvc.Horarios(ctx, in.Consulta, in.Sede)
		if err != nil {
			return result(err.Error(), true), nil
		}
		out = sira.FiltrarDocente(out, in.Docente)
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "cupos_consultar",
		Description: "Estado de cupos de una asignatura de la Universidad del Valle (SIRA): otorgados, matriculados y " +
			"disponibles por grupo y programa. Busca por código o por nombre. Si varias materias coinciden, devuelve los " +
			"códigos para precisar la consulta. Puedes pasar 'docente' para dejar solo los grupos de esa persona.",
		InputSchema: siraSchema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in siraArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := siraSvc.Cupos(ctx, in.Consulta, in.Sede)
		if err != nil {
			return result(err.Error(), true), nil
		}
		out = sira.FiltrarDocente(out, in.Docente)
		return result(out.String(), false), nil
	})

	registerExtra(server, httpc, siraSvc, dirSvc)
	logger.Printf("iniciado (versión %s)", version)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		logger.Printf("el servidor terminó con error: %v", err)
		os.Exit(1)
	}
}

// probe muestra cómo interpreta el programa una página real. Sirve para
// ajustar los parsers cuando la universidad cambie su sitio.
func probe(ctx context.Context, h *httpx.Client, rawURL, savePath string) error {
	body, _, _, err := h.Fetch(ctx, rawURL, 0)
	if err != nil {
		return err
	}
	fmt.Printf("Descargados %d bytes de %s\n", len(body), rawURL)
	if savePath != "" {
		if err := os.MkdirAll(filepath.Dir(savePath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(savePath, body, 0o644); err != nil {
			return err
		}
		fmt.Println("HTML (ya en UTF-8) guardado en", savePath)
	}

	if strings.Contains(rawURL, "vicebienestar") {
		sem, err := menu.Parse(body)
		if err != nil {
			fmt.Println("Menú: NO se pudo interpretar:", err)
			return nil
		}
		fmt.Printf("Menú: semana %s a %s\n", sem.Desde, sem.Hasta)
		for _, n := range menu.ParseNovedades(body) {
			fmt.Printf("  Novedad: %s -> %s\n", n.Titulo, n.URL)
		}
		for _, d := range sem.Dias {
			fmt.Printf("  %-14s %-10s %v\n", d.Dia, d.Fecha, d.Menu)
		}
		return nil
	}

	if probeExtra(os.Stdout, rawURL, body) {
		return nil
	}
	title, campos := directorio.ParseDetail(body)
	fmt.Printf("Título: %q\nCampos (%d):\n", title, len(campos))
	for _, c := range campos {
		fmt.Printf("  %s: %s\n", c.Etiqueta, c.Valor)
	}
	directorio.Probe(os.Stdout, rawURL, body)
	return nil
}
