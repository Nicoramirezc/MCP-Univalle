package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Nicoramirezc/mcp-univalle/internal/calendario"
	"github.com/Nicoramirezc/mcp-univalle/internal/directorio"
	"github.com/Nicoramirezc/mcp-univalle/internal/docente"
	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/pagina"
	"github.com/Nicoramirezc/mcp-univalle/internal/planear"
	"github.com/Nicoramirezc/mcp-univalle/internal/reglamento"
	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
)

// Herramientas añadidas en la rama feature/calendario-planear-reglamento.
// Los esquemas siguen la misma regla que los demás: escritos a mano, un solo
// `type` por campo, sin additionalProperties ni esquema de salida.

var (
	calendarioSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"consulta": map[string]any{
				"type":        "string",
				"description": "Qué calendario buscar, en palabras ('matrícula cali 2026', 'reingreso 2027') o el número y año de una resolución ('Resolución 261 de 2020'). Vacío = los más recientes.",
			},
			"limite": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     5,
				"description": "Máximo de calendarios (por defecto 3). Solo el primero se lee del PDF.",
			},
			"sin_pdf": map[string]any{
				"type":        "boolean",
				"description": "true para no descargar los PDF y devolver solo las resoluciones y sus enlaces.",
			},
		},
	}

	planearSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"materias": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Asignaturas a cursar: códigos (recomendado, por ejemplo 111021C) o nombres. Máximo 8.",
			},
			"sede": map[string]any{
				"type":        "string",
				"description": "Código de sede de 2 dígitos (por defecto 00 = CALI).",
			},
			"programa": map[string]any{
				"type":        "string",
				"description": "Código del programa del estudiante (por ejemplo 3550-00-DIU) para contar solo los cupos que le sirven.",
			},
			"dias_libres": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Días sin clase, por ejemplo ['viernes'].",
			},
			"hora_min": map[string]any{
				"type":        "string",
				"description": "Hora más temprana aceptable (HH:MM), por ejemplo 07:00.",
			},
			"hora_max": map[string]any{
				"type":        "string",
				"description": "Hora más tarde en que puede terminar una clase (HH:MM), por ejemplo 18:00.",
			},
			"evitar_docentes": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Nombres (o parte) de docentes a evitar.",
			},
			"fijar": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Grupos que ya tiene, como CÓDIGO:GRUPO, por ejemplo ['111021C:02'].",
			},
			"bloqueos": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Franjas ya ocupadas (trabajo, otra materia): DÍA HH:MM-HH:MM, por ejemplo ['LUN 14:00-18:00', 'MIE 07:00-09:00'].",
			},
			"incluir_sin_cupo": map[string]any{
				"type":        "boolean",
				"description": "true para considerar también grupos sin cupo disponible.",
			},
			"max_resultados": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     5,
				"description": "Cuántas combinaciones mostrar (por defecto 3).",
			},
		},
		"required": []string{"materias"},
	}

	reglamentoSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"consulta": map[string]any{
				"type":        "string",
				"description": "Tema a buscar: 'cancelación de asignaturas', 'pérdida de calidad de estudiante', 'reintegro'…",
			},
			"nivel": map[string]any{
				"type":        "string",
				"enum":        []string{"pregrado", "posgrado"},
				"description": "Reglamento a consultar. Si se omite, consulta pregrado y posgrado.",
			},
			"limite": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     5,
				"description": "Máximo de artículos (por defecto 3).",
			},
		},
		"required": []string{"consulta"},
	}

	paginaSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{
				"type":        "string",
				"description": "URL https pública de *.univalle.edu.co, o enlace público de Google Drive a un PDF (como los de las resoluciones).",
			},
			"max_caracteres": map[string]any{
				"type":        "integer",
				"minimum":     300,
				"maximum":     30000,
				"description": "Máximo de caracteres del texto a devolver (por defecto 6000).",
			},
		},
		"required": []string{"url"},
	}

	imagenSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"url": map[string]any{
				"type":        "string",
				"description": "URL de una imagen pública de *.univalle.edu.co (por ejemplo un afiche listado por restaurante_menu o pagina_leer).",
			},
		},
		"required": []string{"url"},
	}

	docenteSchema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"docente": map[string]any{
				"type":        "string",
				"description": "Nombre completo (recomendado), apellido o correo del docente. Si hay homónimos, devuelve la lista para precisar.",
			},
			"unidad": map[string]any{
				"type":        "string",
				"description": "Código o nombre de la unidad académica (750 = EISC, 'sistemas'); acepta varias separadas por coma ('750,700'). Si se omite, se deduce del directorio; si no, usa 750.",
			},
			"sede": map[string]any{
				"type":        "string",
				"description": "Código de sede de 2 dígitos (por defecto 00 = CALI).",
			},
		},
		"required": []string{"docente"},
	}
)

type calendarioArgs struct {
	Consulta string `json:"consulta"`
	Limite   int    `json:"limite"`
	SinPDF   bool   `json:"sin_pdf"`
}

type planearArgs struct {
	Materias       []string `json:"materias"`
	Sede           string   `json:"sede"`
	Programa       string   `json:"programa"`
	DiasLibres     []string `json:"dias_libres"`
	HoraMin        string   `json:"hora_min"`
	HoraMax        string   `json:"hora_max"`
	EvitarDocentes []string `json:"evitar_docentes"`
	Fijar          []string `json:"fijar"`
	Bloqueos       []string `json:"bloqueos"`
	IncluirSinCupo bool     `json:"incluir_sin_cupo"`
	MaxResultados  int      `json:"max_resultados"`
}

type reglamentoArgs struct {
	Consulta string `json:"consulta"`
	Nivel    string `json:"nivel"`
	Limite   int    `json:"limite"`
}

type docenteArgs struct {
	Docente string `json:"docente"`
	Unidad  string `json:"unidad"`
	Sede    string `json:"sede"`
}

type paginaArgs struct {
	URL           string `json:"url"`
	MaxCaracteres int    `json:"max_caracteres"`
}

type imagenArgs struct {
	URL string `json:"url"`
}

func registerExtra(server *mcp.Server, httpc *httpx.Client, siraSvc *sira.Service, dirSvc *directorio.Service) {
	calSvc := &calendario.Service{HTTP: httpc}
	planSvc := planear.New(siraSvc)
	regSvc := reglamento.New(httpc)
	docSvc := docente.New(siraSvc, dirSvc)
	pagSvc := &pagina.Service{HTTP: httpc}
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

	server.AddTool(&mcp.Tool{
		Name:        "version",
		Description: "Devuelve la versión del servidor univalle-mcp en uso.",
		InputSchema: map[string]any{"type": "object"},
		Annotations: ro,
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return result("univalle-mcp "+version, false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "pagina_leer",
		Description: "Lee cualquier página o PDF público de la Universidad del Valle (*.univalle.edu.co, y PDFs públicos de Google Drive) " +
			"y devuelve el texto limpio, los enlaces útiles, las imágenes/afiches relevantes y, si el texto es escaso, los datos JSON " +
			"incrustados en la página. En PDFs separa el texto con '--- Página N de M ---' para saber con certeza en qué página está cada dato. " +
			"Úsala para abrir enlaces que devuelvan otras herramientas o para consultar páginas oficiales fuera de las herramientas " +
			"específicas. No ejecuta JavaScript ni hace OCR: avisa si la página parece un error o depende de JavaScript.",
		InputSchema: paginaSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in paginaArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := pagSvc.Leer(ctx, pagina.Input{URL: in.URL, MaxCaracteres: in.MaxCaracteres})
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "imagen_leer",
		Description: "Descarga una imagen pública de *.univalle.edu.co (por ejemplo un afiche del Restaurante Universitario) y la entrega " +
			"directamente como imagen para que la veas, sin OCR. Si pesa mucho la reduce a JPEG de hasta 1600 px por lado. " +
			"Úsala solo si puedes ver imágenes; si no, comparte el enlace con el usuario para que lo abra. No adivines el contenido de una imagen que no ves.",
		InputSchema: imagenSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in imagenArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		img, err := pagSvc.LeerImagen(ctx, in.URL)
		if err != nil {
			return result(err.Error(), true), nil
		}
		txt := fmt.Sprintf("Imagen de %s (%dx%d, %s). Abrir enlace: %s. Si no puedes ver imágenes, comparte este enlace con el usuario; no adivines su contenido.", img.URL, img.Ancho, img.Alto, img.MIME, img.URL)
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: txt},
			&mcp.ImageContent{Data: []byte(base64.StdEncoding.EncodeToString(img.Data)), MIMEType: img.MIME},
		}}, nil
	})

	server.AddTool(&mcp.Tool{
		Name: "docente_horarios",
		Description: "Qué dicta un docente de la Universidad del Valle: resuelve su nombre en el directorio (para distinguir " +
			"homónimos), lee la programación de su unidad académica en SIRA y devuelve asignatura, grupo, horario, salón y " +
			"horas semanales. Úsala para '¿qué clases dicta Raúl Gutiérrez?' o '¿a qué hora es clase de Juan Pérez?'.",
		InputSchema: docenteSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in docenteArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := docSvc.Consultar(ctx, docente.Input{Docente: in.Docente, Unidad: in.Unidad, Sede: in.Sede})
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "calendario_academico",
		Description: "Calendarios académicos de la Universidad del Valle según las resoluciones del Consejo Académico: " +
			"matrícula y desarrollo del semestre, reingreso y traslado, admisión, regionalización. Devuelve la resolución base, " +
			"las que la modifican (la más reciente prevalece) y el texto de los PDF con las fechas. También sirve para una " +
			"resolución concreta por número y año ('Resolución 261 de 2020'): devuelve qué hace, sus notas de la lista y el " +
			"texto del PDF (incluidas las notas del final). Úsala para '¿cuándo empiezan clases?', '¿hasta cuándo puedo cancelar?'.",
		InputSchema: calendarioSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in calendarioArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := calSvc.Consultar(ctx, calendario.Input{Consulta: in.Consulta, Limite: in.Limite, SinPDF: in.SinPDF})
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "planear_horario",
		Description: "Arma combinaciones de grupos SIN choques de horario para varias asignaturas (SIRA), aunque cada materia tenga " +
			"20 o más grupos. Acepta condiciones: días libres, rango de horas, docentes a evitar, grupos ya fijados, bloqueos " +
			"(trabajo u otra clase) y el programa del estudiante (para contar solo los cupos que le sirven). Ordena por menos días en el campus y menos huecos. " +
			"Si un nombre es ambiguo, devuelve los códigos para repetir la consulta.",
		InputSchema: planearSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in planearArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		out, err := planSvc.Planear(ctx, planear.Input{
			Materias: in.Materias, Sede: in.Sede, Programa: in.Programa, DiasLibres: in.DiasLibres,
			HoraMin: in.HoraMin, HoraMax: in.HoraMax, EvitarDocentes: in.EvitarDocentes, Fijar: in.Fijar,
			Bloqueos: in.Bloqueos, IncluirSinCupo: in.IncluirSinCupo, MaxResultados: in.MaxResultados,
		})
		if err != nil {
			return result(err.Error(), true), nil
		}
		return result(out.String(), false), nil
	})

	server.AddTool(&mcp.Tool{
		Name: "reglamento_consultar",
		Description: "Busca artículos en el reglamento estudiantil de la Universidad del Valle publicado por la Secretaría General. Si no " +
			"se indica nivel, consulta pregrado y posgrado (y lo dice en cada resultado); si se indica uno, solo ese. Úsala para " +
			"preguntas como cuántas veces se puede cancelar una asignatura o qué causa la pérdida de calidad de estudiante. Cita " +
			"siempre el número del artículo.",
		InputSchema: reglamentoSchema,
		Annotations: ro,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in reglamentoArgs
		if err := parseArgs(req, &in); err != nil {
			return result("argumentos inválidos: "+err.Error(), true), nil
		}
		niveles := []string{"pregrado", "posgrado"}
		if strings.TrimSpace(in.Nivel) != "" {
			niveles = []string{in.Nivel}
		}
		partes := make([]string, len(niveles))
		fallos := make([]bool, len(niveles))
		var wg sync.WaitGroup
		for i, n := range niveles {
			wg.Add(1)
			go func(i int, n string) {
				defer wg.Done()
				out, err := regSvc.Consultar(ctx, reglamento.Input{Consulta: in.Consulta, Nivel: n, Limite: in.Limite})
				if err != nil {
					fallos[i] = true
					partes[i] = fmt.Sprintf("Reglamento (%s): %v", n, err)
					return
				}
				partes[i] = out.String()
			}(i, n)
		}
		wg.Wait()
		todosFallaron := true
		for _, f := range fallos {
			if !f {
				todosFallaron = false
			}
		}
		return result(strings.Join(partes, "\n\n"), todosFallaron), nil
	})
}

// probeExtra muestra cómo se interpretan las páginas de la Secretaría General.
// Devuelve true si la URL era de esas páginas.
func probeExtra(w io.Writer, rawURL string, body []byte) bool {
	if !strings.Contains(rawURL, "secretariageneral") {
		return false
	}
	if strings.Contains(rawURL, "ca-resoluciones") {
		calendario.Probe(w, body)
	} else {
		reglamento.Probe(w, rawURL, body)
	}
	fmt.Fprintln(w)
	return true
}
