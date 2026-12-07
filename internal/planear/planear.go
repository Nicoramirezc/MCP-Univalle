// Package planear arma combinaciones de grupos sin choques de horario para
// varias asignaturas. Usa la programación pública de SIRA (la misma página de
// cupos, que ya trae horario, docente y cupos) y prueba las combinaciones con
// una búsqueda con poda: una materia puede tener 20 o más grupos.
package planear

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	maxMaterias   = 8
	maxNodos      = 3_000_000
	topPlanes     = 200 // solo se muestran 5, pero guardamos margen para ordenar
	defResultados = 3
)

var diaNombre = []string{"LUN", "MAR", "MIE", "JUE", "VIE", "SAB", "DOM"}

var (
	franjaRe  = regexp.MustCompile(`(?i)^(LUN|MAR|MI[EÉ]|JUE|VIE|S[AÁ]B|DOM):\s*(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})`)
	bloqueoRe = regexp.MustCompile(`(?i)^([a-záéíóúñ]+)\s*:?\s*(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})$`)
)

// Fuente es lo que el planificador necesita de SIRA (lo cumple *sira.Service).
type Fuente interface {
	Cupos(ctx context.Context, consulta, sede string) (sira.Output, error)
}

// Service arma los planes.
type Service struct {
	SIRA Fuente
	Now  func() time.Time
}

// New crea el servicio.
func New(f Fuente) *Service { return &Service{SIRA: f} }

// Input de la herramienta planear_horario.
type Input struct {
	Materias       []string // códigos (recomendado) o nombres
	Sede           string
	Programa       string // p. ej. 3550-00-DIU: para contar solo cupos de tu programa
	DiasLibres     []string
	HoraMin        string // HH:MM
	HoraMax        string
	EvitarDocentes []string
	Fijar          []string // "111021C:02" = ya tengo ese grupo
	Bloqueos       []string // "LUN 14:00-18:00" = trabajo u otra clase
	IncluirSinCupo bool
	MaxResultados  int
}

type franja struct{ dia, ini, fin int }

type grupo struct {
	numero  string
	docente string
	textos  []string
	franjas []franja
	cupo    int
}

type curso struct {
	codigo, nombre string
	pos            int
	grupos         []*grupo
	total          int
	sinHorario     int
	descartes      map[string]int
}

// Eleccion es el grupo escogido para una materia.
type Eleccion struct {
	Codigo, Nombre, Grupo, Docente string
	Horario                        []string
	Cupo                           int
}

// Plan es una combinación sin choques.
type Plan struct {
	Elecciones []Eleccion
	Dias       []string
	HuecosMin  int
	key        string
	score      int
}

// Ambigua: un nombre que coincide con varias materias.
type Ambigua struct {
	Consulta string
	Opciones []sira.Opcion
}

// Output de la herramienta.
type Output struct {
	Sede, Programa string
	Planes         []Plan
	Total          int
	Truncado       bool
	Resumen        []string
	Ambiguas       []Ambigua
	Diagnostico    []string
	Advertencias   []string
	Fuente         string
	ConsultadoEn   string
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func diaIdx(s string) int {
	f := textutil.Fold(s)
	if len(f) < 3 {
		return -1
	}
	switch f[:3] {
	case "lun":
		return 0
	case "mar":
		return 1
	case "mie":
		return 2
	case "jue":
		return 3
	case "vie":
		return 4
	case "sab":
		return 5
	case "dom":
		return 6
	}
	return -1
}

func parseHora(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	h, m, hasM := strings.Cut(s, ":")
	if !hasM {
		m = "0"
	}
	hh, err1 := strconv.Atoi(strings.TrimSpace(h))
	mm, err2 := strconv.Atoi(strings.TrimSpace(m))
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// parseFranjas lee textos como "MAR: 10:00-12:00 , Edf. E12 (E12) -> ...".
func parseFranjas(horarios []string) (fs []franja, sinParsear int) {
	for _, h := range horarios {
		m := franjaRe.FindStringSubmatch(strings.TrimSpace(h))
		if m == nil {
			sinParsear++
			continue
		}
		h1, _ := strconv.Atoi(m[2])
		m1, _ := strconv.Atoi(m[3])
		h2, _ := strconv.Atoi(m[4])
		m2, _ := strconv.Atoi(m[5])
		d := diaIdx(m[1])
		if d < 0 || h2*60+m2 <= h1*60+m1 {
			sinParsear++
			continue
		}
		fs = append(fs, franja{dia: d, ini: h1*60 + m1, fin: h2*60 + m2})
	}
	return fs, sinParsear
}

// parseBloqueo acepta "lunes 14:00-18:00" o "LUN:14:00-18:00".
func parseBloqueo(s string) (franja, error) {
	m := bloqueoRe.FindStringSubmatch(textutil.Clean(s))
	if m == nil {
		return franja{}, fmt.Errorf("bloqueo no válido %q: usa DÍA HH:MM-HH:MM (por ejemplo 'LUN 14:00-18:00')", s)
	}
	d := diaIdx(m[1])
	h1, _ := strconv.Atoi(m[2])
	m1, _ := strconv.Atoi(m[3])
	h2, _ := strconv.Atoi(m[4])
	m2, _ := strconv.Atoi(m[5])
	ini, fin := h1*60+m1, h2*60+m2
	if d < 0 || h1 > 23 || m1 > 59 || h2 > 23 || m2 > 59 || fin <= ini {
		return franja{}, fmt.Errorf("bloqueo no válido %q: revisa el día y las horas", s)
	}
	return franja{dia: d, ini: ini, fin: fin}, nil
}

func normNum(s string) string {
	s = strings.TrimLeft(strings.TrimSpace(s), "0")
	if s == "" {
		return "0"
	}
	return strings.ToUpper(s)
}

// cupoDisponible suma los cupos libres que le sirven al estudiante: los de su
// programa y los genéricos (sin programa, cuenta todas las filas).
func cupoDisponible(g sira.Grupo, programa string) int {
	pf := textutil.Fold(programa)
	n := 0
	for _, c := range g.Cupos {
		f := textutil.Fold(c.Programa)
		gen := strings.HasPrefix(f, "cupo gen")
		if pf == "" || gen || strings.Contains(f, pf) {
			if c.Disponible > 0 {
				n += c.Disponible
			}
		}
	}
	return n
}

type filtros struct {
	diasLibres     map[int]bool
	horaMin        int
	horaMax        int
	tieneMin       bool
	tieneMax       bool
	evitar         []string
	fijar          map[string]string
	bloqueos       []franja
	incluirSinCupo bool
	programa       string
}

func construir(c sira.Curso, pos int, f filtros) *curso {
	ci := &curso{codigo: c.Codigo, nombre: c.Nombre, pos: pos, descartes: map[string]int{}}
	fija, tieneFija := f.fijar[strings.ToUpper(c.Codigo)]
	for _, g := range c.Grupos {
		ci.total++
		og := &grupo{numero: g.Numero, docente: g.Docente, textos: g.Horario, cupo: cupoDisponible(g, f.programa)}
		var sinParsear int
		og.franjas, sinParsear = parseFranjas(g.Horario)
		if sinParsear > 0 || len(g.Horario) == 0 {
			ci.sinHorario++
		}
		switch {
		case tieneFija && normNum(g.Numero) != fija:
			ci.descartes["no es el grupo fijado"]++
			continue
		case !tieneFija && !f.incluirSinCupo && og.cupo <= 0:
			ci.descartes["sin cupo"]++
			continue
		}
		if descarta(og, f, ci) {
			continue
		}
		ci.grupos = append(ci.grupos, og)
	}
	return ci
}

func descarta(g *grupo, f filtros, ci *curso) bool {
	for _, fr := range g.franjas {
		for _, b := range f.bloqueos {
			if fr.dia == b.dia && fr.ini < b.fin && b.ini < fr.fin {
				ci.descartes["cae en un bloqueo"]++
				return true
			}
		}
		if f.diasLibres[fr.dia] {
			ci.descartes["cae en un día libre"]++
			return true
		}
		if (f.tieneMin && fr.ini < f.horaMin) || (f.tieneMax && fr.fin > f.horaMax) {
			ci.descartes["fuera del rango de horas"]++
			return true
		}
	}
	d := textutil.Fold(g.docente)
	for _, e := range f.evitar {
		if e != "" && strings.Contains(d, e) {
			ci.descartes["docente evitado"]++
			return true
		}
	}
	return false
}

func chocan(a, b []franja) bool {
	for _, x := range a {
		for _, y := range b {
			if x.dia == y.dia && x.ini < y.fin && y.ini < x.fin {
				return true
			}
		}
	}
	return false
}

type solver struct {
	cursos   []*curso
	sel      []*grupo
	mejores  planHeap
	total    int
	nodos    int
	truncado bool
}

// planHeap guarda los mejores planes: la raíz es el peor del top-K.
type planHeap []Plan

func (h planHeap) Len() int { return len(h) }
func (h planHeap) Less(i, j int) bool {
	if h[i].score != h[j].score {
		return h[i].score > h[j].score
	}
	return h[i].key > h[j].key
}
func (h planHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *planHeap) Push(x any)   { *h = append(*h, x.(Plan)) }
func (h *planHeap) Pop() any {
	old := *h
	n := len(old)
	p := old[n-1]
	*h = old[:n-1]
	return p
}

func mejor(a, b Plan) bool {
	if a.score != b.score {
		return a.score < b.score
	}
	return a.key < b.key
}

func (sv *solver) dfs(i int) {
	if i == len(sv.cursos) {
		sv.guardar()
		return
	}
	for _, g := range sv.cursos[i].grupos {
		if sv.nodos++; sv.nodos > maxNodos {
			sv.truncado = true
			return
		}
		ok := true
		for _, s := range sv.sel {
			if chocan(g.franjas, s.franjas) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		sv.sel = append(sv.sel, g)
		sv.dfs(i + 1)
		sv.sel = sv.sel[:len(sv.sel)-1]
		if sv.truncado {
			return
		}
	}
}

func (sv *solver) guardar() {
	byPos := make([]Eleccion, len(sv.cursos))
	keys := make([]string, len(sv.cursos))
	var porDia [7][]franja
	for i, g := range sv.sel {
		c := sv.cursos[i]
		byPos[c.pos] = Eleccion{Codigo: c.codigo, Nombre: c.nombre, Grupo: g.numero, Docente: g.docente, Horario: g.textos, Cupo: g.cupo}
		keys[c.pos] = g.numero
		for _, f := range g.franjas {
			porDia[f.dia] = append(porDia[f.dia], f)
		}
	}
	var dias []string
	huecos := 0
	for d := 0; d < 7; d++ {
		fs := porDia[d]
		if len(fs) == 0 {
			continue
		}
		dias = append(dias, diaNombre[d])
		sort.Slice(fs, func(a, b int) bool { return fs[a].ini < fs[b].ini })
		for k := 1; k < len(fs); k++ {
			if gap := fs[k].ini - fs[k-1].fin; gap > 0 {
				huecos += gap
			}
		}
	}
	p := Plan{
		Elecciones: byPos,
		Dias:       dias,
		HuecosMin:  huecos,
		key:        strings.Join(keys, "-"),
		score:      len(dias)*1000 + huecos,
	}
	sv.total++
	if len(sv.mejores) < topPlanes {
		heap.Push(&sv.mejores, p)
		return
	}
	if mejor(p, sv.mejores[0]) {
		sv.mejores[0] = p
		heap.Fix(&sv.mejores, 0)
	}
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

func limpiarLista(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = textutil.Clean(s)
		k := strings.ToUpper(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

func armarFiltros(in Input) (filtros, error) {
	f := filtros{
		diasLibres:     map[int]bool{},
		fijar:          map[string]string{},
		incluirSinCupo: in.IncluirSinCupo,
		programa:       textutil.Clean(in.Programa),
	}
	for _, d := range in.DiasLibres {
		i := diaIdx(d)
		if i < 0 {
			return f, fmt.Errorf("día libre no válido %q: usa lunes, martes, miércoles, jueves, viernes, sábado o domingo", d)
		}
		f.diasLibres[i] = true
	}
	if strings.TrimSpace(in.HoraMin) != "" {
		v, ok := parseHora(in.HoraMin)
		if !ok {
			return f, fmt.Errorf("hora_min no válida %q: usa HH:MM (por ejemplo 07:00)", in.HoraMin)
		}
		f.horaMin, f.tieneMin = v, true
	}
	if strings.TrimSpace(in.HoraMax) != "" {
		v, ok := parseHora(in.HoraMax)
		if !ok {
			return f, fmt.Errorf("hora_max no válida %q: usa HH:MM (por ejemplo 18:00)", in.HoraMax)
		}
		f.horaMax, f.tieneMax = v, true
	}
	for _, d := range in.EvitarDocentes {
		if t := textutil.Fold(d); t != "" {
			f.evitar = append(f.evitar, t)
		}
	}
	for _, b := range in.Bloqueos {
		fr, err := parseBloqueo(b)
		if err != nil {
			return f, err
		}
		f.bloqueos = append(f.bloqueos, fr)
	}
	for _, x := range in.Fijar {
		cod, num, ok := strings.Cut(x, ":")
		if !ok || strings.TrimSpace(cod) == "" || strings.TrimSpace(num) == "" {
			return f, fmt.Errorf("fijar no válido %q: usa CÓDIGO:GRUPO (por ejemplo 111021C:02)", x)
		}
		f.fijar[strings.ToUpper(strings.TrimSpace(cod))] = normNum(num)
	}
	return f, nil
}

// Planear arma los planes.
func (s *Service) Planear(ctx context.Context, in Input) (Output, error) {
	sede := normSede(in.Sede)
	out := Output{Sede: sede, Programa: textutil.Clean(in.Programa), Fuente: sira.Base}
	materias := limpiarLista(in.Materias)
	if len(materias) == 0 {
		return out, errors.New("indica al menos una asignatura (código o nombre) en 'materias'")
	}
	if len(materias) > maxMaterias {
		return out, fmt.Errorf("máximo %d asignaturas por consulta", maxMaterias)
	}
	f, err := armarFiltros(in)
	if err != nil {
		return out, err
	}
	if f.tieneMin && f.tieneMax && f.horaMin >= f.horaMax {
		return out, errors.New("hora_min debe ser menor que hora_max")
	}
	if f.programa == "" && !in.IncluirSinCupo {
		out.Advertencias = append(out.Advertencias,
			"No indicaste 'programa': conté como disponible cualquier cupo de cualquier programa. Pásalo (p. ej. 3550-00-DIU) para filtrar bien.")
	}

	var cursos []*curso
	vistos := map[string]bool{}
	fallos := 0
	for _, q := range materias {
		o, err := s.SIRA.Cupos(ctx, q, sede)
		switch {
		case err != nil:
			out.Advertencias = append(out.Advertencias, fmt.Sprintf("%s: %v", q, err))
			fallos++
			continue
		case len(o.Opciones) > 0:
			out.Ambiguas = append(out.Ambiguas, Ambigua{Consulta: q, Opciones: o.Opciones})
			continue
		case len(o.Cursos) == 0:
			out.Advertencias = append(out.Advertencias, fmt.Sprintf("%s: no encontré la asignatura en la programación publicada.", q))
			fallos++
			continue
		}
		c := o.Cursos[0]
		if vistos[c.Codigo] {
			out.Advertencias = append(out.Advertencias, fmt.Sprintf("%s repite la asignatura %s; la conté una sola vez.", q, c.Codigo))
			continue
		}
		vistos[c.Codigo] = true
		cursos = append(cursos, construir(c, len(cursos), f))
	}
	for cod := range f.fijar {
		if vistos[cod] {
			continue
		}
		pedida := false
		for _, q := range materias {
			if strings.EqualFold(q, cod) {
				pedida = true
				break
			}
		}
		if !pedida {
			out.Advertencias = append(out.Advertencias, fmt.Sprintf(
				"fijar %s: esa asignatura no está en 'materias'; se ignoró.", cod))
		}
	}
	out.ConsultadoEn = s.now().In(textutil.Bogota).Format(time.RFC3339)
	if fallos > 0 || len(out.Ambiguas) > 0 {
		return out, nil
	}
	for _, c := range cursos {
		out.Resumen = append(out.Resumen, resumenCurso(c))
		if c.sinHorario > 0 {
			out.Advertencias = append(out.Advertencias, fmt.Sprintf(
				"%s: %d grupo(s) sin horario interpretable; no puedo detectar choques con ellos (revisa la fuente).", c.codigo, c.sinHorario))
		}
	}

	var activos []*curso
	for _, c := range cursos {
		if len(c.grupos) == 0 {
			out.Diagnostico = append(out.Diagnostico, fmt.Sprintf("%s %s: ningún grupo cumple tus condiciones (%s).", c.codigo, c.nombre, motivos(c)))
			continue
		}
		activos = append(activos, c)
	}
	if len(out.Diagnostico) > 0 {
		return out, nil
	}

	sort.SliceStable(activos, func(i, j int) bool { return len(activos[i].grupos) < len(activos[j].grupos) })
	sv := &solver{cursos: activos}
	sv.dfs(0)
	out.Total = sv.total
	out.Truncado = sv.truncado
	if out.Total == 0 {
		out.Diagnostico = diagnosticar(activos)
		return out, nil
	}
	planes := make([]Plan, len(sv.mejores))
	copy(planes, sv.mejores)
	sort.Slice(planes, func(i, j int) bool { return mejor(planes[i], planes[j]) })
	n := in.MaxResultados
	if n <= 0 {
		n = defResultados
	}
	if n > 5 {
		n = 5
	}
	if n > len(planes) {
		n = len(planes)
	}
	out.Planes = planes[:n]
	return out, nil
}

func motivos(c *curso) string {
	if len(c.descartes) == 0 {
		return fmt.Sprintf("%d grupos en total", c.total)
	}
	keys := make([]string, 0, len(c.descartes))
	for k := range c.descartes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", c.descartes[k], k))
	}
	return fmt.Sprintf("%d grupos en total; descartados: %s", c.total, strings.Join(parts, ", "))
}

func resumenCurso(c *curso) string {
	return fmt.Sprintf("%s %s: %d grupos, %d candidatos tras los filtros", c.codigo, c.nombre, c.total, len(c.grupos))
}

// diagnosticar explica por qué no hay combinación: qué pares de materias chocan siempre.
func diagnosticar(cs []*curso) []string {
	var out []string
	for i := 0; i < len(cs); i++ {
		for j := i + 1; j < len(cs); j++ {
			todos := true
		pares:
			for _, a := range cs[i].grupos {
				for _, b := range cs[j].grupos {
					if !chocan(a.franjas, b.franjas) {
						todos = false
						break pares
					}
				}
			}
			if todos {
				out = append(out, fmt.Sprintf("%s y %s chocan en todas las combinaciones de grupos disponibles.", cs[i].codigo, cs[j].codigo))
			}
		}
	}
	if len(out) == 0 {
		out = append(out, "Ningún par de materias choca siempre, pero no existe una combinación completa sin choques; prueba quitando una materia, incluyendo grupos sin cupo o relajando las condiciones.")
	}
	return out
}

// String es la respuesta que ve el agente: texto compacto.
func (o Output) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan de horario SIRA (sede %s", o.Sede)
	if o.Programa != "" {
		fmt.Fprintf(&b, ", programa %s", o.Programa)
	}
	b.WriteString("):\n")

	for _, a := range o.Ambiguas {
		fmt.Fprintf(&b, "%q coincide con varias materias; vuelve a llamar con el código exacto:\n", a.Consulta)
		for _, op := range a.Opciones {
			fmt.Fprintf(&b, "- %s %s\n", op.Codigo, op.Nombre)
		}
	}
	for _, r := range o.Resumen {
		b.WriteString("· " + r + "\n")
	}
	if len(o.Planes) > 0 {
		mas := ""
		if o.Truncado {
			mas = "al menos "
		}
		fmt.Fprintf(&b, "Combinaciones sin choques: %s%d. Muestro las %d mejores (menos días en el campus, menos huecos).\n", mas, o.Total, len(o.Planes))
	}
	for i, p := range o.Planes {
		fmt.Fprintf(&b, "\nOpción %d — %d día(s): %s; huecos entre clases: %d min\n", i+1, len(p.Dias), strings.Join(p.Dias, ", "), p.HuecosMin)
		for _, e := range p.Elecciones {
			fmt.Fprintf(&b, "  %s %s — grupo %s", e.Codigo, e.Nombre, e.Grupo)
			if e.Docente != "" {
				fmt.Fprintf(&b, " — %s", e.Docente)
			}
			fmt.Fprintf(&b, " — cupos libres: %d\n", e.Cupo)
			for _, h := range e.Horario {
				fmt.Fprintf(&b, "    %s\n", h)
			}
		}
	}
	for _, d := range o.Diagnostico {
		b.WriteString("Sin plan: " + d + "\n")
	}
	for _, w := range o.Advertencias {
		b.WriteString("Aviso: " + w + "\n")
	}
	fmt.Fprintf(&b, "Fuente: %s", o.Fuente)
	if o.ConsultadoEn != "" {
		fmt.Fprintf(&b, " (consultado %s)", o.ConsultadoEn)
	}
	return b.String()
}
