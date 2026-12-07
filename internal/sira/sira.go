// Package sira consulta la programación académica pública del SIRA
// (horarios y estado de cupos). Son las páginas públicas, sin login.
//
// Flujo (igual al de la web): se pide el formulario de la sede, se envía la
// asignatura por código y se interpreta la tabla de grupos. Para buscar por
// nombre se usa el buscador del propio formulario (wincombo.php), que solo
// entiende prefijos con tildes exactas; por eso se consulta con un patrón
// difuso (las vocales se cambian por comodines) y se filtra aquí.
package sira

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
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	// Base es el formulario público de programación académica.
	Base = "https://sira1.univalle.edu.co/sra/paquetes/programacionacademica/index_publico.php"
	// wincombo es el buscador de asignaturas que usa el formulario.
	wincombo = "https://sira1.univalle.edu.co/sra/paquetes/herramientas/wincombo.php"

	SedeCali    = "00"
	ecTTL       = 30 * time.Minute
	ecFailTTL   = 2 * time.Minute
	detTTL      = 10 * time.Minute
	unidadTTL   = 30 * time.Minute
	maxOpciones = 20
	maxGrupos   = 60
)

var (
	codeRe   = regexp.MustCompile(`^[0-9]{6}[A-Za-z]?$`)
	sedeRe   = regexp.MustCompile(`^[0-9]{2}$`)
	compRe   = regexp.MustCompile(`pasaparam_tableComp\('([^']*)','([^']*)','([^']*)'`)
	franjaRe = regexp.MustCompile(`(LUN|MAR|MIE|MIÉ|JUE|VIE|SAB|SÁB|DOM): `)
	digitsRe = regexp.MustCompile(`[0-9]+`)
)

// Opcion es una asignatura candidata cuando el nombre es ambiguo.
type Opcion struct {
	Codigo string
	Nombre string
	Grupos int
}

// Cupo es el estado de cupos de un grupo para un programa (o el genérico).
type Cupo struct {
	Programa    string
	Otorgado    int
	Matriculado int
	Disponible  int
}

// Grupo es un grupo/franja de una asignatura.
type Grupo struct {
	Numero  string
	Periodo string
	Sede    string
	Horario []string
	Docente string
	Cupos   []Cupo
}

// Curso es una asignatura con sus grupos.
type Curso struct {
	Codigo   string
	Nombre   string
	Creditos string
	Sede     string
	Grupos   []Grupo
}

// Output es la respuesta de las herramientas horarios_buscar y cupos_consultar.
type Output struct {
	Consulta     string
	Sede         string
	Cupos        bool
	Opciones     []Opcion
	Cursos       []Curso
	Advertencias []string
	Fuente       string
	ConsultadoEn string
}

type ecEntry struct {
	opciones []Opcion
	err      error
	at       time.Time
}

type ecCall struct {
	done     chan struct{}
	opciones []Opcion
	err      error
}

type detEntry struct {
	cursos []Curso
	at     time.Time
}

type unidadEntry struct {
	cursos []Curso
	at     time.Time
}

type unidadCall struct {
	done   chan struct{}
	cursos []Curso
	err    error
}

// Service consulta SIRA y cachea la lista de electivas y los detalles.
type Service struct {
	HTTP *httpx.Client
	Now  func() time.Time

	mu    sync.Mutex
	ec    map[string]ecEntry
	ecc   map[string]*ecCall
	det   map[string]detEntry
	uni   map[string]unidadEntry
	unidC map[string]*unidadCall
}

// New crea el servicio.
func New(h *httpx.Client) *Service {
	return &Service{
		HTTP:  h,
		ec:    map[string]ecEntry{},
		ecc:   map[string]*ecCall{},
		det:   map[string]detEntry{},
		uni:   map[string]unidadEntry{},
		unidC: map[string]*unidadCall{},
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Horarios busca una asignatura y devuelve sus grupos con franjas y docente.
func (s *Service) Horarios(ctx context.Context, consulta, sede string) (Output, error) {
	return s.buscar(ctx, consulta, sede, false)
}

// Cupos busca una asignatura y devuelve cupos otorgados/matriculados/disponibles.
func (s *Service) Cupos(ctx context.Context, consulta, sede string) (Output, error) {
	return s.buscar(ctx, consulta, sede, true)
}

func (s *Service) buscar(ctx context.Context, consulta, sede string, cupos bool) (Output, error) {
	sede = normalizarSede(sede)
	out := Output{
		Consulta:     textutil.Clean(consulta),
		Sede:         sede,
		Cupos:        cupos,
		Fuente:       Base,
		ConsultadoEn: s.now().In(textutil.Bogota).Format(time.RFC3339),
	}
	if out.Consulta == "" {
		return out, errors.New("indica el código o el nombre de la asignatura")
	}
	if !sedeRe.MatchString(sede) {
		return out, fmt.Errorf("sede no válida %q: usa el código de 2 dígitos (00 = CALI)", sede)
	}

	opts, avisos, err := s.resolver(ctx, out.Consulta, sede)
	if err != nil {
		return out, err
	}
	out.Advertencias = append(out.Advertencias, avisos...)
	if len(opts) == 0 {
		out.Advertencias = append(out.Advertencias,
			"No encontré la asignatura en la programación publicada; prueba con el código exacto o con otra parte del nombre.")
		return out, nil
	}
	if len(opts) > 1 {
		out.Opciones = opts
		return out, nil
	}

	cursos, err := s.detalle(ctx, opts[0].Codigo, sede, cupos)
	if err != nil {
		return out, err
	}
	if len(cursos) == 0 {
		out.Advertencias = append(out.Advertencias,
			"SIRA no devolvió grupos para esa asignatura en la sede indicada.")
		return out, nil
	}
	out.Cursos = cursos
	return out, nil
}

func normalizarSede(sede string) string {
	sede = strings.TrimSpace(sede)
	if sede == "" {
		return SedeCali
	}
	if len(sede) == 1 {
		return "0" + sede
	}
	return sede
}

// resolver convierte lo que escribió el usuario en uno o varios códigos.
func (s *Service) resolver(ctx context.Context, consulta, sede string) ([]Opcion, []string, error) {
	if codeRe.MatchString(consulta) {
		return []Opcion{{Codigo: strings.ToUpper(consulta)}}, nil, nil
	}
	opts, err := s.porNombre(ctx, consulta, sede)
	if err != nil {
		return nil, nil, err
	}
	// Las electivas también se buscan cuando el nombre ya aparece en la
	// programación regular: una materia homónima puede quedar oculta.
	elec, aviso, err := s.electivas(ctx, sede, consulta)
	var avisos []string
	if aviso != "" {
		// Las electivas son un complemento: si fallan, la búsqueda principal
		// sigue siendo válida y se avisa en vez de abortar con un error.
		avisos = append(avisos, aviso)
	}
	if err == nil {
		vistos := map[string]bool{}
		for _, op := range opts {
			vistos[op.Codigo] = true
		}
		for _, op := range elec {
			if !vistos[op.Codigo] {
				opts = append(opts, op)
				vistos[op.Codigo] = true
			}
		}
	}
	sort.Slice(opts, func(i, j int) bool { return opts[i].Nombre < opts[j].Nombre })
	if len(opts) > maxOpciones {
		avisos = append(avisos, fmt.Sprintf(
			"Hay %d materias que coinciden; muestro %d por orden alfabético. Usa una palabra más o el código exacto para no dejar fuera la que buscas.",
			len(opts), maxOpciones))
		opts = opts[:maxOpciones]
	}
	return opts, avisos, nil
}

// porNombre consulta el buscador del SIRA con un patrón difuso y filtra por
// nombre. shortcut: el buscador devuelve ~106 filas; una consulta muy amplia
// (p. ej. una sola letra) puede no incluir la materia, así que pide el código.
func (s *Service) porNombre(ctx context.Context, consulta, sede string) ([]Opcion, error) {
	patron := patronDifuso(consulta)
	if patron == "" {
		return nil, nil
	}
	u := wincombo + "?opcion=asignaturaProgramadaActualmente&patron=" +
		latin1Escape(patron) + "&variableCalculada=1&patron2=" + url.QueryEscape(sede)
	body, _, _, err := s.HTTP.Fetch(ctx, u, 10*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("no pude buscar la asignatura en SIRA: %w", err)
	}

	fold := textutil.Fold(consulta)
	agg := map[string]Opcion{}
	for _, op := range parseOpciones(body) {
		if !strings.Contains(textutil.Fold(op.Nombre), fold) {
			continue
		}
		if prev, ok := agg[op.Codigo]; ok {
			prev.Grupos += op.Grupos
			agg[op.Codigo] = prev
			continue
		}
		agg[op.Codigo] = op
	}

	out := make([]Opcion, 0, len(agg))
	for _, op := range agg {
		out = append(out, op)
	}
	return out, nil
}

// patronDifuso arma un LIKE del nombre: las vocales y la n pueden llevar tilde
// o ñ en la base, así que se reemplazan por comodines de un carácter.
func patronDifuso(consulta string) string {
	fold := textutil.Fold(consulta)
	if fold == "" {
		return ""
	}
	var b strings.Builder
	b.WriteByte('%')
	for _, r := range fold {
		switch r {
		case ' ':
			b.WriteByte('%')
		case 'a', 'e', 'i', 'o', 'u', 'n':
			b.WriteByte('_')
		default:
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	b.WriteByte('%')
	return b.String()
}

// latin1Escape codifica en ISO-8859-1, que es lo que entiende SIRA.
func latin1Escape(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 255 {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return url.QueryEscape(string(b))
}

func parseOpciones(body []byte) []Opcion {
	seen := map[string]bool{}
	var out []Opcion
	for _, m := range compRe.FindAllSubmatch(body, -1) {
		cod := strings.ToUpper(strings.TrimSpace(string(m[2])))
		desc := textutil.Clean(string(m[3]))
		key := cod + "|" + desc
		if seen[key] {
			continue
		}
		seen[key] = true

		nombre := desc
		if i := strings.Index(nombre, "->"); i >= 0 {
			nombre = strings.TrimSpace(nombre[i+2:])
		}
		if i := strings.Index(nombre, " Gr.:"); i >= 0 {
			nombre = strings.TrimSpace(nombre[:i])
		}
		if !codeRe.MatchString(cod) || nombre == "" {
			continue
		}
		out = append(out, Opcion{Codigo: cod, Nombre: nombre, Grupos: 1})
	}
	return out
}

// electivas busca por nombre en la lista de electivas complementarias de la
// sede. El aviso solo se devuelve cuando la descarga acaba de fallar: así una
// caída no repite el mismo aviso en cada búsqueda.
func (s *Service) electivas(ctx context.Context, sede, consulta string) ([]Opcion, string, error) {
	lista, err, fresco := s.listaElectivas(ctx, sede)
	if err != nil {
		if fresco {
			return nil, err.Error(), err
		}
		return nil, "", err
	}
	fold := textutil.Fold(consulta)
	var out []Opcion
	for _, op := range lista {
		if strings.Contains(textutil.Fold(op.Nombre), fold) {
			out = append(out, op)
		}
	}
	return out, "", nil
}

// listaElectivas descarga la programación de electivas complementarias (2 MB)
// y se queda solo con código y nombre. Se cachea por sede, comparte la descarga
// entre llamadas simultáneas y recuerda un fallo 2 min para no reintentarlo en
// cada búsqueda. El tercer valor indica si el error es de esta descarga.
func (s *Service) listaElectivas(ctx context.Context, sede string) ([]Opcion, error, bool) {
	s.mu.Lock()
	if e, ok := s.ec[sede]; ok {
		ttl := ecTTL
		if e.err != nil {
			ttl = ecFailTTL
		}
		if s.now().Sub(e.at) < ttl {
			s.mu.Unlock()
			return e.opciones, e.err, false
		}
	}
	if c, ok := s.ecc[sede]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.opciones, c.err, false
		case <-ctx.Done():
			return nil, ctx.Err(), false
		}
	}
	call := &ecCall{done: make(chan struct{})}
	s.ecc[sede] = call
	s.mu.Unlock()

	lista, err := s.descargarElectivas(ctx, sede)

	s.mu.Lock()
	s.ec[sede] = ecEntry{opciones: lista, err: err, at: s.now()}
	delete(s.ecc, sede)
	call.opciones, call.err = lista, err
	close(call.done)
	s.mu.Unlock()
	return lista, err, err != nil
}

func (s *Service) descargarElectivas(ctx context.Context, sede string) ([]Opcion, error) {
	form := url.Values{}
	form.Set("accion", "desplegarProgramacionECDeSede")
	form.Set("sed_codigo", sede)
	form.Set("facultad", "1")
	// El POST solo basta: el GET previo devolvía una sesión que hacía que SIRA
	// cerrara la descarga grande con EOF.
	sess := s.HTTP.NewSession()
	body, err := sess.PostFormLatin1(ctx, Base, form)
	if err != nil {
		return nil, fmt.Errorf("no pude consultar las electivas en SIRA: %w", err)
	}
	return parseElectivas(body), nil
}

func parseElectivas(body []byte) []Opcion {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Opcion
	// El nombre va en un <font> dentro de la celda; leer todo el <td> arrastra
	// la tabla completa y convierte el nombre en un texto enorme.
	doc.Find("td > font").Each(func(_ int, f *goquery.Selection) {
		cod, nombre, ok := codigoNombre(textutil.Clean(f.Text()))
		if !ok || seen[cod] {
			return
		}
		seen[cod] = true
		out = append(out, Opcion{Codigo: cod, Nombre: nombre})
	})
	return out
}

func codigoNombre(s string) (codigo, nombre string, ok bool) {
	i := strings.Index(s, "->")
	if i < 0 {
		return "", "", false
	}
	codigo = strings.ToUpper(strings.TrimSpace(s[:i]))
	nombre = strings.TrimSpace(s[i+2:])
	if !codeRe.MatchString(codigo) || nombre == "" {
		return "", "", false
	}
	return codigo, nombre, true
}

func (s *Service) detalle(ctx context.Context, codigo, sede string, cupos bool) ([]Curso, error) {
	clave := codigo + "|" + sede + "|" + strconv.FormatBool(cupos)
	s.mu.Lock()
	if e, ok := s.det[clave]; ok && s.now().Sub(e.at) < detTTL {
		cursos := e.cursos
		s.mu.Unlock()
		return cursos, nil
	}
	s.mu.Unlock()

	accion := "desplegarFormularioConsultarProgramacion"
	boton := "Consultar Programación Académica"
	if cupos {
		accion = "desplegarFormularioConsultarGeneral"
		boton = "Consultar Estado de Cupos"
	}

	form := url.Values{}
	form.Set("facultad", "1")
	form.Set("sed_codigo", sede)
	sess := s.HTTP.NewSession()
	if _, err := sess.Get(ctx, Base+"?accion="+accion+"&"+form.Encode()); err != nil {
		return nil, fmt.Errorf("no pude abrir el formulario de SIRA: %w", err)
	}

	form.Set("grupo", "")
	form.Set("agp_asi_codigo", codigo)
	form.Set("wincomboagp_asi_codigo", codigo)
	form.Set("fac_codigo", "")
	form.Set("una_codigo", "")
	form.Set("pra_codigo", "")
	form.Set("tipo_consulta", accion)
	form.Set("accion", boton)
	body, err := sess.PostFormLatin1(ctx, Base, form)
	if err != nil {
		return nil, fmt.Errorf("no pude consultar la asignatura %s en SIRA: %w", codigo, err)
	}

	var cursos []Curso
	if cupos {
		cursos, err = parseCupos(body)
	} else {
		cursos, err = parseHorarios(body)
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.det[clave] = detEntry{cursos: cursos, at: s.now()}
	s.mu.Unlock()
	return cursos, nil
}

// ProgramacionUnidad descarga la programación de una unidad académica (por
// ejemplo 750 = EISC). Se cachea 30 min y las llamadas simultáneas comparten
// la misma descarga.
func (s *Service) ProgramacionUnidad(ctx context.Context, unidad, sede string) ([]Curso, error) {
	sede = normalizarSede(sede)
	unidad = strings.ToUpper(strings.TrimSpace(unidad))
	if unidad == "" {
		return nil, errors.New("indica el código de la unidad académica (por ejemplo 750 = EISC)")
	}
	if !sedeRe.MatchString(sede) {
		return nil, fmt.Errorf("sede no válida %q: usa el código de 2 dígitos (00 = CALI)", sede)
	}
	clave := unidad + "|" + sede

	reintentado := false
	for {
		s.mu.Lock()
		if e, ok := s.uni[clave]; ok && s.now().Sub(e.at) < unidadTTL {
			cursos := e.cursos
			s.mu.Unlock()
			return cursos, nil
		}
		if c, ok := s.unidC[clave]; ok {
			s.mu.Unlock()
			select {
			case <-c.done:
				// El primero pudo fallar por su propio contexto: un reintento
				// evita heredarle el error a quien sigue esperando.
				if c.err != nil && !reintentado && ctx.Err() == nil {
					reintentado = true
					continue
				}
				return c.cursos, c.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		call := &unidadCall{done: make(chan struct{})}
		s.unidC[clave] = call
		s.mu.Unlock()

		cursos, err := s.descargarUnidad(ctx, unidad, sede)

		s.mu.Lock()
		if err == nil {
			s.uni[clave] = unidadEntry{cursos: cursos, at: s.now()}
		}
		delete(s.unidC, clave)
		call.cursos, call.err = cursos, err
		close(call.done)
		s.mu.Unlock()
		return cursos, err
	}
}

func (s *Service) descargarUnidad(ctx context.Context, unidad, sede string) ([]Curso, error) {
	form := url.Values{}
	form.Set("fac_codigo", "")
	form.Set("sed_codigo", sede)
	form.Set("grupo", "")
	form.Set("agp_asi_codigo", "")
	form.Set("wincomboagp_asi_codigo", "")
	form.Set("una_codigo", unidad)
	form.Set("pra_codigo", "")
	form.Set("tipo_consulta", "desplegarFormularioConsultarProgramacion")
	form.Set("accion", "Consultar Programación Académica")
	body, err := s.HTTP.NewSession().PostFormLatin1(ctx, Base, form)
	if err != nil {
		return nil, fmt.Errorf("no pude consultar la unidad %s en SIRA: %w", unidad, err)
	}
	return parseHorarios(body)
}

// FiltrarDocente deja solo los grupos cuyo docente (nombre o correo) contiene
// todas las palabras de q.
func FiltrarDocente(o Output, q string) Output {
	toks := strings.Fields(textutil.Fold(q))
	if len(toks) == 0 {
		return o
	}
	if len(o.Opciones) > 0 {
		o.Advertencias = append(o.Advertencias,
			"Hay varias materias que coinciden; el filtro de docente se aplicará cuando consultes el código exacto.")
		return o
	}
	if len(o.Cursos) == 0 {
		return o
	}
	var cursos []Curso
	for _, c := range o.Cursos {
		var gs []Grupo
		for _, g := range c.Grupos {
			d := textutil.Fold(g.Docente)
			ok := true
			for _, t := range toks {
				if !strings.Contains(d, t) {
					ok = false
					break
				}
			}
			if ok {
				gs = append(gs, g)
			}
		}
		if len(gs) > 0 {
			c.Grupos = gs
			cursos = append(cursos, c)
		}
	}
	o.Cursos = cursos
	if len(cursos) == 0 {
		o.Advertencias = append(o.Advertencias,
			fmt.Sprintf("Ningún grupo de esa asignatura tiene un docente que coincida con %q.", q))
	}
	return o
}

var rangoRe = regexp.MustCompile(`(?i)^(LUN|MAR|MI[EÉ]|JUE|VIE|S[ÁA]B|DOM):\s*(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})`)

// HorasSemanales suma la duración de las franjas de un grupo, en minutos.
func HorasSemanales(horario []string) int {
	total := 0
	for _, h := range horario {
		m := rangoRe.FindStringSubmatch(textutil.Clean(h))
		if m == nil {
			continue
		}
		h1, _ := strconv.Atoi(m[2])
		m1, _ := strconv.Atoi(m[3])
		h2, _ := strconv.Atoi(m[4])
		m2, _ := strconv.Atoi(m[5])
		if d := (h2*60 + m2) - (h1*60 + m1); d > 0 {
			total += d
		}
	}
	return total
}

func parseHorarios(body []byte) ([]Curso, error) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, err
	}
	var cursos []Curso
	var cur *Curso
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := rowCells(tr)
		if len(cells) == 0 {
			return
		}
		if esEncabezado(cells) {
			cod, nom, ok := codigoNombre(cells[0])
			if !ok {
				return
			}
			cursos = append(cursos, Curso{
				Codigo:   cod,
				Nombre:   nom,
				Creditos: credits(cells[1]),
				Sede:     headerSede(cells),
			})
			cur = &cursos[len(cursos)-1]
			return
		}
		if cur == nil {
			return
		}
		if len(cells) >= 9 && isDigits(cells[0]) {
			cur.Grupos = append(cur.Grupos, Grupo{
				Numero:  cells[2],
				Periodo: cells[1],
				Horario: splitFranjas(cells[4]),
				Docente: cells[5],
			})
			return
		}
		// Fila de un programa dentro del grupo: # vacío, cupo en la columna 4.
		if len(cells) >= 9 && isDigits(cells[3]) && cells[6] != "" {
			if n := len(cur.Grupos); n > 0 {
				cur.Grupos[n-1].Cupos = append(cur.Grupos[n-1].Cupos,
					Cupo{Programa: cells[6], Otorgado: atoi(cells[3])})
			}
		}
	})
	return cursos, nil
}

func parseCupos(body []byte) ([]Curso, error) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, err
	}
	var cursos []Curso
	var cur *Curso
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := rowCells(tr)
		if len(cells) == 0 {
			return
		}
		if esEncabezado(cells) {
			cod, nom, ok := codigoNombre(cells[0])
			if !ok {
				return
			}
			cursos = append(cursos, Curso{
				Codigo:   cod,
				Nombre:   nom,
				Creditos: credits(cells[1]),
				Sede:     headerSede(cells),
			})
			cur = &cursos[len(cursos)-1]
			return
		}
		if cur == nil || len(cells) < 12 {
			return
		}
		if isDigits(cells[0]) {
			cur.Grupos = append(cur.Grupos, Grupo{
				Numero:  strings.TrimSpace(strings.TrimPrefix(cells[3], "Grupo:")),
				Periodo: cells[1],
				Sede:    cells[2],
				Horario: splitFranjas(cells[8]),
				Docente: cells[9],
				Cupos: []Cupo{{
					Programa:    cells[7],
					Otorgado:    atoi(cells[4]),
					Matriculado: atoi(cells[5]),
					Disponible:  atoi(cells[6]),
				}},
			})
			return
		}
		// Fila de cupos de un programa dentro del mismo grupo.
		if cells[0] == "" && isDigits(cells[4]) && cells[7] != "" {
			if n := len(cur.Grupos); n > 0 {
				cur.Grupos[n-1].Cupos = append(cur.Grupos[n-1].Cupos, Cupo{
					Programa:    cells[7],
					Otorgado:    atoi(cells[4]),
					Matriculado: atoi(cells[5]),
					Disponible:  atoi(cells[6]),
				})
			}
		}
	})
	return cursos, nil
}

func rowCells(tr *goquery.Selection) []string {
	var cells []string
	tr.ChildrenFiltered("td, th").Each(func(_ int, td *goquery.Selection) {
		cells = append(cells, textutil.Clean(td.Text()))
	})
	return cells
}

func esEncabezado(cells []string) bool {
	if len(cells) < 2 || !strings.Contains(cells[0], "->") {
		return false
	}
	c := cells[1]
	return strings.HasPrefix(c, "Crd") || strings.HasPrefix(c, "Cred") || strings.HasPrefix(c, "Créd")
}

func headerSede(cells []string) string {
	if len(cells) < 3 {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(cells[2], "Sede:"))
}

func credits(s string) string {
	if m := digitsRe.FindString(s); m != "" {
		return m
	}
	return ""
}

func splitFranjas(s string) []string {
	s = textutil.Clean(s)
	if s == "" {
		return nil
	}
	locs := franjaRe.FindAllStringIndex(s, -1)
	if len(locs) <= 1 {
		return []string{s}
	}
	out := make([]string, 0, len(locs))
	for i, loc := range locs {
		end := len(s)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		out = append(out, strings.TrimSpace(s[loc[0]:end]))
	}
	return out
}

func isDigits(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// String es la respuesta que ve el agente: texto compacto.
func (o Output) String() string {
	var b strings.Builder
	titulo := "Horarios SIRA"
	if o.Cupos {
		titulo = "Estado de cupos SIRA"
	}
	fmt.Fprintf(&b, "%s (sede %s)", titulo, o.Sede)
	if o.Consulta != "" {
		fmt.Fprintf(&b, ", consulta %q", o.Consulta)
	}
	b.WriteString(":\n")

	if len(o.Opciones) > 0 {
		fmt.Fprintf(&b, "Varias materias coinciden (%d):\n", len(o.Opciones))
		for _, op := range o.Opciones {
			fmt.Fprintf(&b, "- %s %s", op.Codigo, op.Nombre)
			if op.Grupos > 1 {
				fmt.Fprintf(&b, " (%d grupos)", op.Grupos)
			}
			b.WriteString("\n")
		}
		b.WriteString("Llama de nuevo la herramienta con el código exacto para ver el detalle.\n")
	}

	for _, c := range o.Cursos {
		fmt.Fprintf(&b, "%s %s", c.Codigo, c.Nombre)
		if c.Creditos != "" {
			fmt.Fprintf(&b, " (%s créditos)", c.Creditos)
		}
		b.WriteString("\n")
		grupos := c.Grupos
		if len(grupos) > maxGrupos {
			grupos = grupos[:maxGrupos]
		}
		for _, g := range grupos {
			fmt.Fprintf(&b, "  Grupo %s", g.Numero)
			if g.Periodo != "" {
				fmt.Fprintf(&b, " — %s", g.Periodo)
			}
			b.WriteString("\n")
			for _, f := range g.Horario {
				fmt.Fprintf(&b, "    %s\n", f)
			}
			if g.Docente != "" {
				fmt.Fprintf(&b, "    Docente: %s\n", g.Docente)
			}
			if o.Cupos {
				renderCupos(&b, g)
			}
		}
		if len(c.Grupos) > maxGrupos {
			fmt.Fprintf(&b, "  (muestro %d de %d grupos)\n", maxGrupos, len(c.Grupos))
		}
	}

	if len(o.Opciones) == 0 && len(o.Cursos) == 0 {
		b.WriteString("Sin resultados.\n")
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

func renderCupos(b *strings.Builder, g Grupo) {
	cupos := g.Cupos
	if len(cupos) > 1 {
		var real []Cupo
		for _, c := range cupos {
			// SIRA escribe "Cupo Genrico" (sin tilde) y suele dejar la fila
			// genérica en cero; si hay filas por programa, esa no aporta.
			if strings.HasPrefix(c.Programa, "Cupo Gen") && c.Otorgado == 0 && c.Matriculado == 0 && c.Disponible == 0 {
				continue
			}
			real = append(real, c)
		}
		if len(real) > 0 {
			cupos = real
		}
	}
	for _, c := range cupos {
		prog := c.Programa
		if prog == "" {
			prog = "general"
		}
		if strings.HasPrefix(prog, "Cupo Gen") {
			prog = "Cupo Genérico"
		}
		fmt.Fprintf(b, "    Cupos %s: %d otorgados, %d matriculados, %d disponibles\n",
			prog, c.Otorgado, c.Matriculado, c.Disponible)
	}
}
