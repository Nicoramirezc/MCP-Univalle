// Package directorio busca personas, dependencias, edificios y números de
// urgencia en el directorio público de la Universidad del Valle.
//
// Personas, dependencias y edificios se buscan con el buscador del propio
// sitio (ver search.go): una petición en vez de rastrear cientos de páginas.
// Solo para los mejores resultados se descarga la ficha completa.
package directorio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	host       = "swebse25.univalle.edu.co"
	Base       = "https://" + host + "/directorio/paquetes/publico/index.php"
	detailTTL  = 6 * time.Hour
	maxDetalle = 10
	maxOtras   = 30
)

// Kind es el tipo de registro del directorio.
type Kind string

const (
	Persona     Kind = "persona"
	Dependencia Kind = "dependencia"
	Edificio    Kind = "edificio"
)

// Entry es un resultado del buscador: nombre y dónde está su ficha.
type Entry struct {
	Kind Kind
	Name string
	URL  string
	Fold string
}

// Resultado es una coincidencia con su ficha completa.
type Resultado struct {
	Tipo   string
	Nombre string
	Datos  []Campo
	Fuente string
	Error  string
}

// Input de la herramienta.
type Input struct {
	Consulta string
	Tipo     string
	Limite   int
}

// Output de la herramienta directorio_buscar.
type Output struct {
	Consulta     string
	Total        int
	Resultados   []Resultado
	Otras        []string
	Advertencias []string
	ConsultadoEn string
}

// spec describe cómo reconocer, por sus parámetros, el enlace a una ficha.
type spec struct {
	kind     Kind
	isDetail func(q url.Values) bool
}

func pasoNum(q url.Values) int {
	n, _ := strconv.Atoi(q.Get("paso"))
	return n
}

// Las fichas aparecen con distintas combinaciones de parámetros según de dónde
// venga el enlace (listas, buscador o "Personal adjunto"):
//   - persona:      accion=Persona|Personal & paso=4 & id=N
//   - dependencia:  accion=Dependencias & paso=3|4 & depend=N
//   - edificio:     accion=Edificios & paso>=3 & edif=N
var specs = []spec{
	{Persona, func(q url.Values) bool {
		a := q.Get("accion")
		return (a == "Personal" || a == "Persona") && q.Get("paso") == "4" && q.Get("id") != ""
	}},
	{Dependencia, func(q url.Values) bool {
		p := q.Get("paso")
		return q.Get("accion") == "Dependencias" && q.Get("depend") != "" && (p == "3" || p == "4")
	}},
	{Edificio, func(q url.Values) bool {
		return q.Get("accion") == "Edificios" && q.Get("edif") != "" && pasoNum(q) >= 3
	}},
}

// extract devuelve las fichas enlazadas desde una página.
func (sp spec) extract(doc *goquery.Document, pageURL string) []Entry {
	var entries []Entry
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		canon, q, ok := resolve(pageURL, href)
		if !ok || !sp.isDetail(q) {
			return
		}
		if name := textutil.Clean(a.Text()); name != "" {
			entries = append(entries, Entry{Kind: sp.kind, Name: name, URL: canon})
		}
	})
	return entries
}

// Probe imprime qué fichas detectaría el programa en una página
// (la usa la opción --probe para depurar).
func Probe(w io.Writer, pageURL string, body []byte) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return
	}
	for _, sp := range specs {
		entries := sp.extract(doc, pageURL)
		fmt.Fprintf(w, "[%s] fichas detectadas: %d\n", sp.kind, len(entries))
		for i, e := range entries {
			if i >= 10 {
				break
			}
			fmt.Fprintf(w, "    %-40.40s -> %s\n", e.Name, e.URL)
		}
	}
	fmt.Fprintf(w, "Filas de contenido (2+ celdas): %d\n", len(ParseRows(doc)))
}

// Service es el servicio del directorio.
type Service struct {
	http *httpx.Client

	searchMu sync.Mutex
	searches map[string]siteResult
}

// New crea el servicio.
func New(h *httpx.Client) *Service {
	return &Service{http: h, searches: map[string]siteResult{}}
}

func prepare(entries []Entry) {
	for i := range entries {
		entries[i].Fold = textutil.Fold(entries[i].Name)
	}
}

// ---------- búsqueda local sobre los resultados del sitio ----------

type scored struct {
	e     Entry
	score int
}

func containsAll(s string, toks []string) bool {
	for _, t := range toks {
		if !strings.Contains(s, t) {
			return false
		}
	}
	return true
}

func hasWordPrefix(words []string, tok string) bool {
	for _, w := range words {
		if strings.HasPrefix(w, tok) {
			return true
		}
	}
	return false
}

func search(entries []Entry, query string) []scored {
	toks := strings.Fields(textutil.Fold(query))
	if len(toks) == 0 {
		return nil
	}
	joined := strings.Join(toks, " ")
	var out []scored
	for _, e := range entries {
		if !containsAll(e.Fold, toks) {
			continue
		}
		words := strings.Fields(e.Fold)
		score := 0
		for _, t := range toks {
			if hasWordPrefix(words, t) {
				score += 3
			} else {
				score++
			}
		}
		if e.Fold == joined {
			score += 10
		}
		out = append(out, scored{e, score})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].e.Name < out[j].e.Name
	})
	return out
}

// ---------- fichas y urgencias ----------

func (s *Service) detalle(ctx context.Context, e Entry) Resultado {
	r := Resultado{Tipo: string(e.Kind), Nombre: e.Name, Fuente: e.URL}
	body, _, _, err := s.http.Fetch(ctx, e.URL, detailTTL)
	if err != nil {
		r.Error = "No pude abrir la ficha: " + err.Error()
		return r
	}
	title, campos := ParseDetail(body)
	if title != "" {
		r.Nombre = title
	}
	r.Datos = campos
	if len(campos) == 0 {
		r.Error = "No encontré campos en la ficha; abre la fuente."
	}
	return r
}

var urgStop = map[string]bool{
	"urgencia": true, "urgencias": true, "emergencia": true, "emergencias": true,
	"llamadas": true, "urgentes": true, "telefono": true, "telefonos": true,
	"numero": true, "numeros": true, "de": true, "los": true, "las": true,
}

func (s *Service) urgencias(ctx context.Context, consulta string) ([]Resultado, []string) {
	u := Base + "?accion=LlamadaUrgentes"
	body, _, _, err := s.http.Fetch(ctx, u, detailTTL)
	if err != nil {
		return nil, []string{"No pude consultar las llamadas urgentes: " + err.Error()}
	}
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, []string{"No pude leer la página de llamadas urgentes."}
	}
	var toks []string
	for _, t := range strings.Fields(textutil.Fold(consulta)) {
		if !urgStop[t] {
			toks = append(toks, t)
		}
	}
	rows := ParseRows(doc)
	if len(rows) == 0 {
		return []Resultado{{Tipo: "urgencias", Nombre: "Llamadas urgentes", Fuente: u,
			Error: "No pude leer la tabla; abre la fuente."}}, nil
	}
	var res []Resultado
	for _, r := range rows {
		if !containsAll(textutil.Fold(strings.Join(r, " ")), toks) {
			continue
		}
		res = append(res, Resultado{
			Tipo:   "urgencias",
			Nombre: r[0],
			Datos:  []Campo{{Etiqueta: "contacto", Valor: strings.Join(r[1:], " · ")}},
			Fuente: u,
		})
	}
	return res, nil
}

func normTipo(t string) string {
	f := textutil.Fold(t)
	switch {
	case strings.HasPrefix(f, "pers"):
		return "persona"
	case strings.HasPrefix(f, "depen"):
		return "dependencia"
	case strings.HasPrefix(f, "edif"), strings.HasPrefix(f, "sede"):
		return "edificio"
	case strings.HasPrefix(f, "urg"), strings.HasPrefix(f, "emerg"):
		return "urgencias"
	}
	return "todos"
}

func mentionsUrgent(folded string) bool {
	return strings.Contains(folded, "urgen") || strings.Contains(folded, "emergen") ||
		strings.Contains(folded, "ambulancia") || strings.Contains(folded, "vigilancia")
}

// soloUrgencia: la consulta son solo palabras como "urgencias" o "llamadas urgentes".
func soloUrgencia(folded string) bool {
	toks := strings.Fields(folded)
	if len(toks) == 0 {
		return false
	}
	for _, t := range toks {
		if !urgStop[t] {
			return false
		}
	}
	return mentionsUrgent(folded)
}

// Buscar es la herramienta única del directorio.
func (s *Service) Buscar(ctx context.Context, in Input) (Output, error) {
	out := Output{Consulta: in.Consulta, ConsultadoEn: time.Now().In(textutil.Bogota).Format(time.RFC3339)}
	tipo := normTipo(in.Tipo)
	limite := in.Limite
	if limite <= 0 {
		limite = 5
	}
	if limite > maxDetalle {
		limite = maxDetalle
	}

	q := textutil.Fold(in.Consulta)
	if tipo == "todos" && soloUrgencia(q) {
		tipo = "urgencias"
	}
	if tipo == "urgencias" {
		out.Resultados, out.Advertencias = s.urgencias(ctx, in.Consulta)
		out.Total = len(out.Resultados)
		return out, nil
	}

	if q == "" {
		return out, errors.New("falta la consulta: indica un nombre, apellido, dependencia o edificio")
	}
	patron := longestToken(strings.Fields(q))
	if len(patron) < minPatronLen {
		return out, errors.New("el buscador del sitio necesita una palabra de al menos 3 letras (nombre, apellido o parte del nombre)")
	}

	res, err := s.buscarEnSitio(ctx, patron)
	if err != nil {
		return out, fmt.Errorf("no pude usar el buscador del directorio: %w", err)
	}
	out.Advertencias = append(out.Advertencias, res.warns...)

	entries := filterKind(res.hits, tipo)
	prepare(entries)
	hits := search(entries, q)
	out.Total = len(hits)
	for i, h := range hits {
		if i < limite {
			out.Resultados = append(out.Resultados, s.detalle(ctx, h.e))
		} else if len(out.Otras) < maxOtras {
			out.Otras = append(out.Otras, fmt.Sprintf("%s (%s)", h.e.Name, h.e.Kind))
		}
	}

	if tipo == "todos" && mentionsUrgent(q) {
		urg, warns := s.urgencias(ctx, in.Consulta)
		out.Resultados = append(out.Resultados, urg...)
		out.Total += len(urg)
		out.Advertencias = append(out.Advertencias, warns...)
	}
	if len(out.Resultados) == 0 {
		out.Advertencias = append(out.Advertencias,
			"Sin coincidencias. Prueba solo con el apellido, o con menos palabras.")
	}
	return out, nil
}

// String es la respuesta que ve el agente: texto compacto (gasta pocos tokens).
func (o Output) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Directorio Univalle, consulta %q: %d coincidencia(s)", o.Consulta, o.Total)

	var urg []Resultado
	n := 0
	for _, r := range o.Resultados {
		if r.Tipo == "urgencias" {
			urg = append(urg, r)
			continue
		}
		n++
	}
	if n > 0 && o.Total > n {
		fmt.Fprintf(&b, "; detalle de las primeras %d", n)
	}
	b.WriteString("\n")

	i := 0
	for _, r := range o.Resultados {
		if r.Tipo == "urgencias" {
			continue
		}
		i++
		fmt.Fprintf(&b, "\n%d. %s [%s]\n", i, r.Nombre, r.Tipo)
		for _, c := range r.Datos {
			fmt.Fprintf(&b, "   %s: %s\n", c.Etiqueta, c.Valor)
		}
		if r.Error != "" {
			fmt.Fprintf(&b, "   (!) %s\n", r.Error)
		}
		fmt.Fprintf(&b, "   Fuente: %s\n", r.Fuente)
	}

	if len(urg) > 0 {
		b.WriteString("\nLlamadas urgentes:\n")
		for _, r := range urg {
			switch {
			case r.Error != "":
				fmt.Fprintf(&b, "- %s: (!) %s\n", r.Nombre, r.Error)
			case len(r.Datos) > 0:
				fmt.Fprintf(&b, "- %s: %s\n", r.Nombre, r.Datos[0].Valor)
			}
		}
		fmt.Fprintf(&b, "Fuente: %s\n", urg[0].Fuente)
	}

	if len(o.Otras) > 0 {
		fmt.Fprintf(&b, "\nOtras coincidencias sin detalle (%d): %s\n", len(o.Otras), strings.Join(o.Otras, "; "))
	}
	if len(o.Advertencias) > 0 {
		b.WriteString("\nAvisos:\n")
		for _, w := range o.Advertencias {
			b.WriteString("- " + w + "\n")
		}
	}
	fmt.Fprintf(&b, "\nConsultado: %s", o.ConsultadoEn)
	return b.String()
}
