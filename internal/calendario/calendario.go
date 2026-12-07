// Package calendario lee la lista de resoluciones del Consejo Académico
// (secretariageneral.univalle.edu.co/ca-resoluciones), encuentra los
// calendarios académicos, sigue la cadena "modificada por…" para saber cuál
// está vigente y, si se pide, lee el texto de los PDF (publicados en Drive).
package calendario

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/pdftext"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	// Fuente es la lista oficial de resoluciones del Consejo Académico.
	Fuente         = "https://secretariageneral.univalle.edu.co/ca-resoluciones"
	listTTL        = 30 * time.Minute
	pdfTTL         = 6 * time.Hour
	maxFamilias    = 5
	maxPDFs        = 4
	maxCharsPDF    = 3500
	maxCharsExacta = 12000
	colaExacta     = 4000
)

var errNoLista = errors.New("no encontré resoluciones en la página")

var months = map[string]time.Month{
	"enero": time.January, "febrero": time.February, "marzo": time.March,
	"abril": time.April, "mayo": time.May, "junio": time.June,
	"julio": time.July, "agosto": time.August, "septiembre": time.September,
	"setiembre": time.September, "octubre": time.October,
	"noviembre": time.November, "diciembre": time.December,
}

// ref identifica una resolución (los números se repiten cada año).
type ref struct{ Num, Anio int }

// Resolucion es una entrada de la lista.
type Resolucion struct {
	Clave    ref
	Fecha    time.Time
	SinFecha bool
	Titulo   string
	URL      string   // PDF en Drive
	Notas    []string // notas de la lista: "Modificada por…", "Derogada por…"

	modifica      []ref
	deroga        []ref
	modificadaPor []ref
	derogadaPor   []ref
}

func (r *Resolucion) nombre() string {
	if r.SinFecha {
		return fmt.Sprintf("Resolución %03d de %d (fecha ilegible)", r.Clave.Num, r.Clave.Anio)
	}
	return fmt.Sprintf("Resolución %03d del %s", r.Clave.Num, r.Fecha.Format("2006-01-02"))
}

const (
	refMid  = `resoluci[oó]n\s+(?:del\s+consejo\s+acad[eé]mico\s+)?`
	refTail = `(?:n[º°o]\.?\s*)?(\d+)\s+del?\s+\d{1,2}\s+de\s+[a-záéíóúñ]+\s+de\s+(\d{4})`
)

var (
	anchorRe   = regexp.MustCompile(`(?i)^RESOLUCI[ÓO]N\s+N[º°o]?\.?\s*(\d+)\s*$`)
	markerRe   = regexp.MustCompile(`\[\[RES\|(\d+)\|([^\]|]*)\]\]`)
	junkRe     = regexp.MustCompile(`(?i)https?:/{1,2}[a-z.]*google\.com/file/d/[A-Za-z0-9_-]+/view(?:\?usp=sharing)?|/%20`)
	fechaRe    = regexp.MustCompile(`(?i)^\s*(enero|febrero|marzo|abril|mayo|junio|julio|agosto|septiembre|setiembre|octubre|noviembre|diciembre)\s+(\d{1,2})\s+de\s+(\d{4})`)
	tituloRe   = regexp.MustCompile(`(?i)(Por la cual.*?)(?:\s+(?:Modificad[oa]|Derogad[oa]|Aclarad[oa]|Adicionad[oa]|Corregid[oa]|Sustituid[oa])\s+por\b|$)`)
	notaRe     = regexp.MustCompile(`(?i)\b(?:modificad[oa]|derogad[oa]|aclarad[oa]|adicionad[oa]|corregid[oa]|sustituid[oa]|ampliad[oa])\s+por\b`)
	modificaRe = regexp.MustCompile(`(?i)modifica(?:\s+parcialmente)?\s+(?:la\s+)?` + refMid + refTail)
	medianteRe = regexp.MustCompile(`(?i)aprobad[oa]\s+(?:mediante|por)\s+(?:la\s+)?` + refMid + refTail)
	derogaRe   = regexp.MustCompile(`(?i)deroga\s+la\s+` + refMid + refTail)
	modPorRe   = regexp.MustCompile(`(?i)(modificada|derogada)\s+por\s+(?:la\s+)?` + refMid + refTail)
)

func extraer(re *regexp.Regexp, s string) []ref {
	var out []ref
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(m[len(m)-2])
		y, _ := strconv.Atoi(m[len(m)-1])
		if n > 0 && y > 0 {
			out = append(out, ref{n, y})
		}
	}
	return out
}

func cleanSeg(s string) string {
	return textutil.Clean(junkRe.ReplaceAllString(s, " "))
}

// notas devuelve los avisos que la lista pone después de una resolución
// ("Modificada por la Res.117 de 2021.", "Derogada por…"), separados.
func notas(seg string) []string {
	locs := notaRe.FindAllStringIndex(seg, -1)
	var out []string
	for i, loc := range locs {
		end := len(seg)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if n := strings.TrimSpace(seg[loc[0]:end]); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func parseSeg(num int, href, seg string, prevYear int) *Resolucion {
	r := &Resolucion{URL: href}
	r.Clave = ref{Num: num}
	rest := seg
	if m := fechaRe.FindStringSubmatch(seg); m != nil {
		d, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		r.Fecha = time.Date(y, months[strings.ToLower(m[1])], d, 0, 0, 0, 0, textutil.Bogota)
		r.Clave.Anio = y
		rest = seg[len(m[0]):]
	} else {
		r.SinFecha = true
		r.Clave.Anio = prevYear
	}
	if m := tituloRe.FindStringSubmatch(rest); m != nil {
		r.Titulo = textutil.Truncate(strings.Trim(m[1], "“” \""), 500)
	}
	r.modifica = extraer(modificaRe, r.Titulo)
	if strings.Contains(textutil.Fold(r.Titulo), "modifica") {
		r.modifica = append(r.modifica, extraer(medianteRe, r.Titulo)...)
	}
	r.deroga = extraer(derogaRe, r.Titulo)
	r.Notas = notas(rest)
	for _, m := range modPorRe.FindAllStringSubmatch(rest, -1) {
		n, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		if n == 0 || y == 0 {
			continue
		}
		if strings.EqualFold(m[1], "derogada") {
			r.derogadaPor = append(r.derogadaPor, ref{n, y})
		} else {
			r.modificadaPor = append(r.modificadaPor, ref{n, y})
		}
	}
	return r
}

// ParseLista interpreta la página de resoluciones. Cada resolución es un
// enlace con el texto "RESOLUCIÓN No.NNN"; se marca en el texto y se corta
// la página en tramos, uno por resolución (más robusto que depender del HTML).
func ParseLista(body []byte) ([]*Resolucion, error) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, err
	}
	doc.Find("script,style,noscript").Remove()
	n := 0
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		m := anchorRe.FindStringSubmatch(textutil.Clean(a.Text()))
		if m == nil {
			return
		}
		href, _ := a.Attr("href")
		a.ReplaceWithHtml(html.EscapeString(fmt.Sprintf(" [[RES|%s|%s]] ", m[1], strings.TrimSpace(href))))
		n++
	})
	if n == 0 {
		return nil, errNoLista
	}
	text := doc.Find("body").Text()

	locs := markerRe.FindAllStringSubmatchIndex(text, -1)
	var out []*Resolucion
	lastYear := 0
	for i, loc := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		num, _ := strconv.Atoi(text[loc[2]:loc[3]])
		href := text[loc[4]:loc[5]]
		r := parseSeg(num, href, cleanSeg(text[loc[1]:end]), lastYear)
		if r.Clave.Anio != 0 {
			lastYear = r.Clave.Anio
		}
		out = append(out, r)
	}
	return out, nil
}

func esCalendario(r *Resolucion) bool {
	return strings.Contains(textutil.Fold(r.Titulo), "calendario")
}

// ---------- índice, cadenas de modificación y búsqueda ----------

type indice struct {
	por         map[ref]*Resolucion // solo calendarios
	mods        map[ref][]ref       // calendario -> quienes lo modifican
	derogadaPor map[ref]ref
}

func indexar(rs []*Resolucion) *indice {
	ix := &indice{por: map[ref]*Resolucion{}, mods: map[ref][]ref{}, derogadaPor: map[ref]ref{}}
	for _, r := range rs {
		if esCalendario(r) {
			ix.por[r.Clave] = r
		}
	}
	add := func(target, src ref) {
		for _, x := range ix.mods[target] {
			if x == src {
				return
			}
		}
		ix.mods[target] = append(ix.mods[target], src)
	}
	for _, r := range ix.por {
		for _, t := range r.modifica {
			if _, ok := ix.por[t]; ok && t != r.Clave {
				add(t, r.Clave)
			}
		}
		for _, d := range r.deroga {
			if _, ok := ix.por[d]; ok {
				ix.derogadaPor[d] = r.Clave
			}
		}
		for _, m := range r.modificadaPor {
			if _, ok := ix.por[m]; ok && m != r.Clave {
				add(r.Clave, m)
			}
		}
		for _, m := range r.derogadaPor {
			if _, ok := ix.por[m]; ok {
				ix.derogadaPor[r.Clave] = m
			}
		}
	}
	return ix
}

// raiz sube por "modifica" hasta el calendario base.
func (ix *indice) raiz(r *Resolucion) *Resolucion {
	for i := 0; i < 6; i++ {
		var next *Resolucion
		for _, t := range r.modifica {
			if x, ok := ix.por[t]; ok && x != r {
				next = x
				break
			}
		}
		if next == nil {
			return r
		}
		r = next
	}
	return r
}

func antes(a, b *Resolucion) bool {
	if !a.Fecha.Equal(b.Fecha) {
		return a.Fecha.Before(b.Fecha)
	}
	if a.Clave.Anio != b.Clave.Anio {
		return a.Clave.Anio < b.Clave.Anio
	}
	return a.Clave.Num < b.Clave.Num
}

// descendientes devuelve todo lo que modifica (directa o indirectamente) a root, en orden cronológico.
func (ix *indice) descendientes(root *Resolucion) []*Resolucion {
	seen := map[ref]bool{root.Clave: true}
	queue := []ref{root.Clave}
	var out []*Resolucion
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, m := range ix.mods[cur] {
			if seen[m] {
				continue
			}
			seen[m] = true
			if r := ix.por[m]; r != nil {
				out = append(out, r)
				queue = append(queue, m)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return antes(out[i], out[j]) })
	return out
}

var stop = map[string]bool{
	"de": true, "del": true, "la": true, "las": true, "el": true, "los": true, "para": true,
	"y": true, "en": true, "un": true, "una": true, "cuando": true, "cual": true, "cuales": true,
	"que": true, "fecha": true, "fechas": true, "calendario": true, "academico": true, "es": true, "son": true,
}

func tokens(q string) []string {
	var out []string
	for _, t := range strings.Fields(textutil.Fold(q)) {
		if stop[t] {
			continue
		}
		switch t {
		case "1", "i":
			t = "primer"
		case "2", "ii":
			t = "segundo"
		}
		out = append(out, t)
	}
	return out
}

var (
	refQueryRe = regexp.MustCompile(`(?i)resoluci[oó]n\s+(?:n[º°o]\.?\s*)?(\d{1,3})`)
	yearRe     = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
)

// refBuscada reconoce "Resolución 261 de 2020" o "RESOLUCIÓN No. 261
// Diciembre 17 de 2020" para ir directo a esa resolución.
func refBuscada(q string) (ref, bool) {
	m := refQueryRe.FindStringSubmatch(q)
	if m == nil {
		return ref{}, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n == 0 {
		return ref{}, false
	}
	y := yearRe.FindStringSubmatch(q)
	if y == nil {
		return ref{}, false
	}
	anio, _ := strconv.Atoi(y[1])
	return ref{n, anio}, true
}

func buscarRef(rs []*Resolucion, want ref) *Resolucion {
	for _, r := range rs {
		if r.Clave == want {
			return r
		}
	}
	return nil
}

// recortarExtremos deja el inicio y el final (las notas suelen estar al final).
func recortarExtremos(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-colaExacta]) + "\n[...]\n" + string(r[len(r)-colaExacta:])
}

// etiquetas añade palabras que la gente usa pero los títulos oficiales no
// ("matrícula", "reingreso"…), según el tipo de calendario.
func etiquetas(f string) string {
	var t []string
	switch {
	case strings.Contains(f, "reingreso"), strings.Contains(f, "traslado"), strings.Contains(f, "cambio de sede"):
		t = append(t, "reingreso traslado cambio sede")
	case strings.Contains(f, "inscripcion y admision"):
		t = append(t, "inscripcion admision aspirantes nuevos primer semestre")
	case strings.Contains(f, "transferencia"):
		t = append(t, "transferencia")
	case strings.Contains(f, "practica clinica"):
		t = append(t, "medicina practica clinica internado")
	case strings.Contains(f, "periodo academico"):
		t = append(t, "matricula desarrollo semestre clases inicio cancelacion adicion")
	}
	if strings.Contains(f, "sede cali") || strings.Contains(f, "en cali") {
		t = append(t, "cali")
	}
	if strings.Contains(f, "regionalizacion") {
		t = append(t, "regionalizacion regionales sedes")
	}
	return strings.Join(t, " ")
}

func palabras(r *Resolucion) []string {
	f := textutil.Fold(r.Titulo)
	return strings.Fields(f + " " + etiquetas(f) + " " + strconv.Itoa(r.Clave.Anio))
}

func puntuar(words, toks []string) int {
	n := 0
	for _, t := range toks {
		for _, w := range words {
			if w == t || (len(t) >= 4 && strings.HasPrefix(w, t)) {
				n++
				break
			}
		}
	}
	return n
}

// Familia es un calendario base con las resoluciones que lo modifican.
type Familia struct {
	Raiz *Resolucion
	Mods []*Resolucion // cronológico; la última prevalece
}

func (ix *indice) familias(q string, limite int) []Familia {
	toks := tokens(q)
	type cand struct {
		fam   Familia
		score int
		act   time.Time
	}
	cands := map[ref]*cand{}
	for _, r := range ix.por {
		root := ix.raiz(r)
		if _, muerta := ix.derogadaPor[root.Clave]; muerta {
			continue
		}
		sc := 0
		if len(toks) > 0 {
			if sc = puntuar(palabras(r), toks); sc == 0 {
				continue
			}
		}
		c := cands[root.Clave]
		if c == nil {
			c = &cand{fam: Familia{Raiz: root}}
			cands[root.Clave] = c
		}
		if sc > c.score {
			c.score = sc
		}
	}
	best := 0
	for _, c := range cands {
		if c.score > best {
			best = c.score
		}
	}
	var keep []*cand
	for _, c := range cands {
		if c.score < best {
			continue
		}
		c.fam.Mods = ix.descendientes(c.fam.Raiz)
		c.act = c.fam.Raiz.Fecha
		for _, m := range c.fam.Mods {
			if m.Fecha.After(c.act) {
				c.act = m.Fecha
			}
		}
		keep = append(keep, c)
	}
	sort.Slice(keep, func(i, j int) bool {
		if !keep[i].act.Equal(keep[j].act) {
			return keep[i].act.After(keep[j].act)
		}
		return keep[i].fam.Raiz.Clave.Num > keep[j].fam.Raiz.Clave.Num
	})
	if limite <= 0 || limite > maxFamilias {
		limite = 3
	}
	if len(keep) > limite {
		keep = keep[:limite]
	}
	out := make([]Familia, len(keep))
	for i, c := range keep {
		out[i] = c.fam
	}
	return out
}

// ---------- servicio ----------

// Input de la herramienta calendario_academico.
type Input struct {
	Consulta string
	Limite   int
	SinPDF   bool
}

// Texto es el contenido extraído de un PDF.
type Texto struct {
	Etiqueta  string
	URL       string
	Contenido string
	Error     string
}

// Output de la herramienta.
type Output struct {
	Consulta     string
	Exacta       bool // se pidió una resolución concreta por número y año
	Familias     []Familia
	Textos       []Texto
	Advertencias []string
	Fuente       string
	ConsultadoEn string
}

type pdfEntry struct {
	texto string
	at    time.Time
}

// Service consulta la lista y los PDF.
type Service struct {
	HTTP *httpx.Client

	mu   sync.Mutex
	pdfs map[string]pdfEntry
}

// textoPDF extrae el texto una sola vez por URL y lo cachea.
func (s *Service) textoPDF(ctx context.Context, rawURL string) (string, error) {
	s.mu.Lock()
	if s.pdfs == nil {
		s.pdfs = map[string]pdfEntry{}
	}
	if e, ok := s.pdfs[rawURL]; ok && time.Since(e.at) < pdfTTL {
		s.mu.Unlock()
		return e.texto, nil
	}
	s.mu.Unlock()

	b, err := s.HTTP.FetchPDF(ctx, rawURL)
	if err != nil {
		return "", err
	}
	txt, err := pdftext.Text(b)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.pdfs[rawURL] = pdfEntry{texto: txt, at: time.Now()}
	s.mu.Unlock()
	return txt, nil
}

// Consultar busca calendarios que coincidan con la consulta.
func (s *Service) Consultar(ctx context.Context, in Input) (Output, error) {
	out := Output{Consulta: textutil.Clean(in.Consulta), Fuente: Fuente}
	body, at, stale, err := s.HTTP.Fetch(ctx, Fuente, listTTL)
	if err != nil {
		return out, fmt.Errorf("no pude consultar la lista de resoluciones: %w", err)
	}
	out.ConsultadoEn = at.In(textutil.Bogota).Format(time.RFC3339)
	if stale {
		out.Advertencias = append(out.Advertencias, "No pude actualizar la página; estos datos son de una consulta anterior.")
	}
	rs, err := ParseLista(body)
	if err != nil {
		out.Advertencias = append(out.Advertencias, "No pude interpretar la lista de resoluciones (la página pudo cambiar). Abre la fuente.")
		return out, nil
	}
	ix := indexar(rs)
	if want, ok := refBuscada(out.Consulta); ok {
		r := buscarRef(rs, want)
		if r == nil {
			out.Advertencias = append(out.Advertencias, fmt.Sprintf(
				"No encontré la Resolución %d de %d en la lista del Consejo Académico; revisa el número o el año, o abre la fuente.", want.Num, want.Anio))
			return out, nil
		}
		out.Exacta = true
		out.Familias = []Familia{{Raiz: r}}
	} else {
		out.Familias = ix.familias(out.Consulta, in.Limite)
		if len(out.Familias) == 0 {
			out.Advertencias = append(out.Advertencias, "No encontré calendarios para esa consulta; prueba con menos palabras (p. ej. 'cali 2026' o 'reingreso').")
			return out, nil
		}
	}

	if !in.SinPDF {
		f := out.Familias[0]
		docs := []*Resolucion{f.Raiz}
		mods := f.Mods
		if len(mods) > maxPDFs-1 {
			mods = mods[len(mods)-(maxPDFs-1):]
		}
		docs = append(docs, mods...)
		for i, r := range docs {
			t := Texto{Etiqueta: r.nombre(), URL: r.URL}
			if i == 0 {
				t.Etiqueta += " (base)"
			}
			if txt, err := s.textoPDF(ctx, r.URL); err == nil {
				if out.Exacta {
					t.Contenido = recortarExtremos(txt, maxCharsExacta)
				} else {
					t.Contenido = textutil.Truncate(txt, maxCharsPDF)
				}
			} else {
				t.Error = err.Error()
			}
			out.Textos = append(out.Textos, t)
		}
	}
	return out, nil
}

// String es la respuesta que ve el agente: texto compacto.
func (o Output) String() string {
	var b strings.Builder
	if o.Exacta {
		b.WriteString("Resolución del Consejo Académico")
	} else {
		b.WriteString("Calendarios académicos (Consejo Académico)")
	}
	if o.Consulta != "" {
		fmt.Fprintf(&b, ", consulta %q", o.Consulta)
	}
	b.WriteString(":\n")
	if len(o.Familias) == 0 {
		b.WriteString("Sin resultados.\n")
	}
	for i, f := range o.Familias {
		if o.Exacta {
			r := f.Raiz
			fmt.Fprintf(&b, "\n%s\n   %s\n   PDF: %s\n", textutil.Truncate(r.Titulo, 800), r.nombre(), r.URL)
			for _, n := range r.Notas {
				fmt.Fprintf(&b, "   Nota de la lista: %s\n", n)
			}
			continue
		}
		fmt.Fprintf(&b, "\n%d. %s\n   Base: %s\n   PDF: %s\n", i+1, textutil.Truncate(f.Raiz.Titulo, 260), f.Raiz.nombre(), f.Raiz.URL)
		for _, m := range f.Mods {
			fmt.Fprintf(&b, "   Modificada por %s\n   PDF: %s\n", m.nombre(), m.URL)
		}
		if len(f.Mods) > 0 {
			b.WriteString("   Las fechas de las modificaciones (la más reciente al final) prevalecen sobre las de la base.\n")
		}
	}
	for _, t := range o.Textos {
		fmt.Fprintf(&b, "\n--- Texto del PDF: %s ---\n", t.Etiqueta)
		if t.Error != "" {
			fmt.Fprintf(&b, "(!) %s Enlace: %s\n", t.Error, t.URL)
			continue
		}
		b.WriteString(t.Contenido + "\n")
	}
	for _, w := range o.Advertencias {
		b.WriteString("Aviso: " + w + "\n")
	}
	if len(o.Textos) > 0 {
		b.WriteString("Aviso: el texto de los PDF se extrae automáticamente (las tablas pueden salir desordenadas); confirma las fechas en el PDF.\n")
	}
	fmt.Fprintf(&b, "Fuente: %s", o.Fuente)
	if o.ConsultadoEn != "" {
		fmt.Fprintf(&b, " (consultado %s)", o.ConsultadoEn)
	}
	return b.String()
}

// Probe muestra cómo se interpreta la lista (opción --probe).
func Probe(w io.Writer, body []byte) {
	rs, err := ParseLista(body)
	if err != nil {
		fmt.Fprintln(w, "Resoluciones: NO se pudo interpretar:", err)
		return
	}
	ix := indexar(rs)
	fmt.Fprintf(w, "Resoluciones detectadas: %d (calendarios: %d)\n", len(rs), len(ix.por))
	n := 0
	for _, r := range rs {
		if !esCalendario(r) {
			continue
		}
		if n++; n > 8 {
			break
		}
		fmt.Fprintf(w, "  %s | %s\n     modifica=%v deroga=%v modificadaPor=%v\n     %s\n",
			r.nombre(), textutil.Truncate(r.Titulo, 80), r.modifica, r.deroga, r.modificadaPor, r.URL)
	}
}
