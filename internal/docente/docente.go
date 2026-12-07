// Package docente responde "¿qué dicta este profesor?". Resuelve el nombre en
// el directorio (para distinguir homónimos), descarga la programación de su
// unidad académica desde SIRA y deja solo los grupos donde aparece.
package docente

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/directorio"
	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	unidadesTTL = 30 * time.Minute
	// Si no se puede deducir la unidad, EISC es la más consultada.
	unidadPorDefecto = "750"
)

var facultades = []string{"1", "2", "3", "4", "4A", "5", "6", "7", "8", "9", "9A", "9B", "D"}

var unidadRe = regexp.MustCompile(`^[0-9]{2,4}[A-Z]?$`)

// Input de la herramienta docente_horarios.
type Input struct {
	Docente string
	Unidad  string
	Sede    string
}

// Opcion es un docente que coincide cuando el nombre es ambiguo.
type Opcion struct {
	Nombre      string
	Correo      string
	Dependencia string
}

// Grupo es una clase que dicta el docente.
type Grupo struct {
	Codigo, Nombre, Numero, Docente string
	Horario                         []string
	Minutos                         int
}

// Output de la herramienta.
type Output struct {
	Consulta     string
	Docente      string
	Correo       string
	Unidad       string
	UnidadNombre string
	Sede         string
	Opciones     []Opcion
	Grupos       []Grupo
	Advertencias []string
	Fuente       string
	ConsultadoEn string
}

// Service consulta el directorio y SIRA.
type Service struct {
	SIRA       *sira.Service
	Directorio *directorio.Service
	Now        func() time.Time

	mu           sync.Mutex
	unidades     []sira.Opcion
	unidadesSede string
	unidadesAt   time.Time
}

// New crea el servicio.
func New(s *sira.Service, d *directorio.Service) *Service {
	return &Service{SIRA: s, Directorio: d}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func normSede(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return sira.SedeCali
	}
	if len(s) == 1 {
		return "0" + s
	}
	return s
}

// Consultar busca la carga académica de un docente.
func (s *Service) Consultar(ctx context.Context, in Input) (Output, error) {
	out := Output{
		Consulta:     textutil.Clean(in.Docente),
		Sede:         normSede(in.Sede),
		Fuente:       sira.Base,
		ConsultadoEn: s.now().In(textutil.Bogota).Format(time.RFC3339),
	}
	if out.Consulta == "" {
		return out, errors.New("indica el nombre, apellido o correo del docente")
	}

	nombre, correo, dependencia := out.Consulta, "", ""
	if strings.Contains(out.Consulta, "@") {
		correo, nombre = out.Consulta, ""
	} else {
		dir, err := s.Directorio.Buscar(ctx, directorio.Input{
			Consulta: out.Consulta, Tipo: "persona", Limite: 5,
		})
		switch {
		case err != nil:
			out.Advertencias = append(out.Advertencias,
				"No pude consultar el directorio: "+err.Error()+". Busco por nombre en SIRA.")
		case dir.Total > 1:
			out.Docente = out.Consulta
			out.Opciones = opcionesDe(dir.Resultados)
			out.Advertencias = append(out.Advertencias, fmt.Sprintf(
				"El directorio tiene %d coincidencias; repite la consulta con el nombre completo o el correo de la persona.", dir.Total))
			return out, nil
		case len(dir.Resultados) == 1:
			r := dir.Resultados[0]
			nombre = r.Nombre
			correo = correoDe(r)
			dependencia = dependenciaDe(r)
			out.Docente, out.Correo = nombre, correo
		default:
			out.Advertencias = append(out.Advertencias,
				"No encontré ese nombre en el directorio; busco por nombre en SIRA.")
		}
	}
	if out.Docente == "" {
		out.Docente = nombre
	}

	var pedidas []string
	for _, p := range strings.Split(in.Unidad, ",") {
		if p = textutil.Clean(p); p != "" {
			pedidas = append(pedidas, p)
		}
	}
	deducida := false
	if len(pedidas) == 0 && dependencia != "" {
		pedidas, deducida = []string{dependencia}, true
	}
	if len(pedidas) == 0 {
		pedidas = []string{unidadPorDefecto}
		out.Advertencias = append(out.Advertencias,
			"No pude deducir la unidad académica; usé 750 (EISC). Si es de otra, pásala en 'unidad'.")
	}
	var codigos, nombres []string
	for _, p := range pedidas {
		codigo, nombreUnidad, err := s.resolverUnidad(ctx, p, out.Sede)
		if err != nil && deducida && len(pedidas) == 1 {
			// La dependencia del directorio no siempre es la unidad de SIRA.
			codigo, nombreUnidad, err = s.resolverUnidad(ctx, unidadPorDefecto, out.Sede)
			if err == nil {
				out.Advertencias = append(out.Advertencias,
					"No pude ubicar la unidad del directorio; usé 750 (EISC). Pásala en 'unidad' si es otra.")
			}
		}
		if err != nil {
			if len(pedidas) == 1 {
				return out, err
			}
			out.Advertencias = append(out.Advertencias, err.Error())
			continue
		}
		codigos = append(codigos, codigo)
		if nombreUnidad != "" {
			nombres = append(nombres, nombreUnidad)
		}
	}
	if len(codigos) == 0 {
		return out, errors.New("no pude ubicar ninguna de las unidades indicadas")
	}
	out.Unidad, out.UnidadNombre = strings.Join(codigos, ", "), strings.Join(nombres, " | ")
	if len(codigos) == 1 {
		out.Advertencias = append(out.Advertencias, fmt.Sprintf(
			"Solo revisé la unidad %s; si el docente también dicta en otra (por ejemplo 700), pásala en 'unidad' separada por coma.", codigos[0]))
	}

	var cursos []sira.Curso
	for _, codigo := range codigos {
		cs, err := s.SIRA.ProgramacionUnidad(ctx, codigo, out.Sede)
		if err != nil {
			if len(codigos) == 1 {
				return out, err
			}
			out.Advertencias = append(out.Advertencias, err.Error())
			continue
		}
		cursos = append(cursos, cs...)
	}

	var aviso string
	out.Grupos, aviso = buscarGrupos(cursos, nombre, correo)
	if aviso != "" {
		out.Advertencias = append(out.Advertencias, aviso)
	}
	if len(out.Grupos) == 0 {
		out.Advertencias = append(out.Advertencias, fmt.Sprintf(
			"No encontré grupos de %q en la unidad %s. Puede ser de otra: pásala en 'unidad' (por ejemplo 700, 710, 750).",
			out.Docente, out.Unidad))
	}
	return out, nil
}

// buscarGrupos deja los grupos donde aparece el docente. Primero exige todas
// las palabras del nombre (o el correo); si no hay nada, reintenta con nombre y
// primer apellido, porque SIRA y el directorio no siempre escriben igual.
func buscarGrupos(cursos []sira.Curso, nombre, correo string) ([]Grupo, string) {
	toks := strings.Fields(textutil.Fold(nombre))
	correoFold := textutil.Fold(correo)
	coincide := func(docente string, ts []string) bool {
		d := textutil.Fold(docente)
		if correoFold != "" && strings.Contains(d, correoFold) {
			return true
		}
		if len(ts) == 0 {
			return false
		}
		for _, t := range ts {
			if !strings.Contains(d, t) {
				return false
			}
		}
		return true
	}
	recoger := func(ts []string) []Grupo {
		var out []Grupo
		for _, c := range cursos {
			for _, g := range c.Grupos {
				if !coincide(g.Docente, ts) {
					continue
				}
				out = append(out, Grupo{
					Codigo: c.Codigo, Nombre: c.Nombre, Numero: g.Numero,
					Docente: g.Docente, Horario: g.Horario, Minutos: sira.HorasSemanales(g.Horario),
				})
			}
		}
		return out
	}

	grupos := recoger(toks)
	aviso := ""
	if len(grupos) == 0 && len(toks) >= 3 {
		// No sabemos si el nombre trae uno o dos apellidos: prueba el primero
		// con el último y con el penúltimo.
		for _, alt := range [][]string{
			{toks[0], toks[len(toks)-1]},
			{toks[0], toks[len(toks)-2]},
		} {
			if grupos = recoger(alt); len(grupos) > 0 {
				aviso = fmt.Sprintf(
					"El nombre completo no coincidía; busqué por %q. Verifica que sea la misma persona.",
					strings.Join(alt, " "))
				break
			}
		}
	}
	sort.Slice(grupos, func(i, j int) bool {
		if grupos[i].Codigo != grupos[j].Codigo {
			return grupos[i].Codigo < grupos[j].Codigo
		}
		return numeroMenor(grupos[i].Numero, grupos[j].Numero)
	})
	return grupos, aviso
}

// numeroMenor compara números de grupo como números ("2" antes que "10").
func numeroMenor(a, b string) bool {
	na, ea := strconv.Atoi(a)
	nb, eb := strconv.Atoi(b)
	if ea == nil && eb == nil && na != nb {
		return na < nb
	}
	return a < b
}

func opcionesDe(rs []directorio.Resultado) []Opcion {
	out := make([]Opcion, 0, len(rs))
	for _, r := range rs {
		if r.Nombre == "" {
			continue
		}
		out = append(out, Opcion{Nombre: r.Nombre, Correo: correoDe(r), Dependencia: dependenciaDe(r)})
	}
	return out
}

func correoDe(r directorio.Resultado) string {
	for _, c := range r.Datos {
		if strings.Contains(textutil.Fold(c.Etiqueta), "correo") || strings.Contains(c.Valor, "@") {
			return strings.TrimSpace(c.Valor)
		}
	}
	return ""
}

func dependenciaDe(r directorio.Resultado) string {
	for _, c := range r.Datos {
		f := textutil.Fold(c.Etiqueta)
		if strings.Contains(f, "cargo") || strings.Contains(f, "dependencia") {
			if i := strings.Index(c.Valor, "·"); i >= 0 {
				return strings.TrimSpace(c.Valor[:i])
			}
			return strings.TrimSpace(c.Valor)
		}
	}
	return ""
}

// resolverUnidad acepta el código (750) o el nombre (EISC, "sistemas").
func (s *Service) resolverUnidad(ctx context.Context, q, sede string) (codigo, nombre string, err error) {
	q = textutil.Clean(q)
	if unidadRe.MatchString(strings.ToUpper(q)) {
		return strings.ToUpper(q), "", nil
	}
	opciones, err := s.unidadesDeSede(ctx, sede)
	if err != nil {
		return "", "", err
	}
	fold := textutil.Fold(q)
	var matches []sira.Opcion
	for _, op := range opciones {
		if strings.Contains(textutil.Fold(op.Nombre), fold) || iniciales(op.Nombre) == strings.ReplaceAll(fold, " ", "") {
			matches = append(matches, op)
		}
	}
	switch len(matches) {
	case 0:
		return "", "", fmt.Errorf("no encontré la unidad %q; usa su código (por ejemplo 750 = EISC)", q)
	case 1:
		return matches[0].Codigo, matches[0].Nombre, nil
	}
	var lista []string
	for i, m := range matches {
		if i == 8 {
			lista = append(lista, "…")
			break
		}
		lista = append(lista, m.Codigo+" "+m.Nombre)
	}
	return "", "", fmt.Errorf("la unidad %q coincide con varias: %s. Usa el código.", q, strings.Join(lista, "; "))
}

func iniciales(s string) string {
	stop := map[string]bool{
		"de": true, "del": true, "la": true, "las": true, "el": true, "los": true,
		"y": true, "en": true, "para": true, "e": true,
	}
	var b strings.Builder
	for _, w := range strings.Fields(textutil.Fold(s)) {
		if stop[w] {
			continue
		}
		if r := []rune(w); len(r) > 0 {
			b.WriteRune(r[0])
		}
	}
	return b.String()
}

// unidadesDeSede junta las unidades de todas las facultades (el formulario de
// SIRA solo muestra las de la facultad seleccionada).
func (s *Service) unidadesDeSede(ctx context.Context, sede string) ([]sira.Opcion, error) {
	s.mu.Lock()
	if len(s.unidades) > 0 && s.unidadesSede == sede && s.now().Sub(s.unidadesAt) < unidadesTTL {
		out := s.unidades
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()

	seen := map[string]bool{}
	var out []sira.Opcion
	var ultimo error
	for _, fac := range facultades {
		u := sira.Base + "?accion=desplegarFormularioConsultarProgramacion&facultad=" +
			url.QueryEscape(fac) + "&sed_codigo=" + url.QueryEscape(sede)
		body, _, _, err := s.SIRA.HTTP.Fetch(ctx, u, unidadesTTL)
		if err != nil {
			ultimo = err
			continue
		}
		doc, err := httpx.Doc(body)
		if err != nil {
			ultimo = err
			continue
		}
		doc.Find("select[name=una_codigo] option").Each(func(_ int, op *goquery.Selection) {
			cod := strings.ToUpper(strings.TrimSpace(attr(op, "value")))
			nombre := textutil.Clean(op.Text())
			if i := strings.Index(nombre, "->"); i >= 0 {
				nombre = strings.TrimSpace(nombre[i+2:])
			}
			if cod == "" || nombre == "" || seen[cod] {
				return
			}
			seen[cod] = true
			out = append(out, sira.Opcion{Codigo: cod, Nombre: nombre})
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no pude leer las unidades académicas de SIRA: %v", ultimo)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nombre < out[j].Nombre })
	s.mu.Lock()
	s.unidades, s.unidadesSede, s.unidadesAt = out, sede, s.now()
	s.mu.Unlock()
	return out, nil
}

func attr(s *goquery.Selection, name string) string {
	v, _ := s.Attr(name)
	return v
}

// String es la respuesta que ve el agente: texto compacto.
func (o Output) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Docente %s", o.Docente)
	if o.Correo != "" {
		fmt.Fprintf(&b, " <%s>", o.Correo)
	}
	fmt.Fprintf(&b, " — programación SIRA (unidad %s", o.Unidad)
	if o.UnidadNombre != "" {
		fmt.Fprintf(&b, " %s", o.UnidadNombre)
	}
	fmt.Fprintf(&b, ", sede %s):\n", o.Sede)

	for _, op := range o.Opciones {
		fmt.Fprintf(&b, "- %s", op.Nombre)
		if op.Correo != "" {
			fmt.Fprintf(&b, " <%s>", op.Correo)
		}
		if op.Dependencia != "" {
			fmt.Fprintf(&b, " — %s", op.Dependencia)
		}
		b.WriteString("\n")
	}
	if len(o.Opciones) > 0 {
		b.WriteString("Repite la consulta con el nombre completo o el correo para elegir uno.\n")
	}

	horas := 0
	for _, g := range o.Grupos {
		fmt.Fprintf(&b, "\n%s %s — grupo %s", g.Codigo, g.Nombre, g.Numero)
		if g.Minutos > 0 {
			fmt.Fprintf(&b, " — %.1f h/semana", float64(g.Minutos)/60)
		}
		b.WriteString("\n")
		for _, h := range g.Horario {
			fmt.Fprintf(&b, "    %s\n", h)
		}
		if g.Docente != "" {
			fmt.Fprintf(&b, "    Docente: %s\n", g.Docente)
		}
		horas += g.Minutos
	}
	if len(o.Grupos) > 0 {
		fmt.Fprintf(&b, "\nTotal: %d grupo(s), %.1f h/semana.\n", len(o.Grupos), float64(horas)/60)
	}
	for _, w := range o.Advertencias {
		fmt.Fprintf(&b, "Aviso: %s\n", w)
	}
	fmt.Fprintf(&b, "Fuente: %s", o.Fuente)
	if o.ConsultadoEn != "" {
		fmt.Fprintf(&b, " (consultado %s)", o.ConsultadoEn)
	}
	return b.String()
}
