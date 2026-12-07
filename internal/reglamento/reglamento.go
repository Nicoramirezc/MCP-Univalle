// Package reglamento busca artículos en el reglamento estudiantil publicado
// por la Secretaría General (secretariageneral.univalle.edu.co). El documento
// puede estar como texto en la página o como PDF enlazado; se prueban ambos.
package reglamento

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/pdftext"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	URLPregrado = "https://secretariageneral.univalle.edu.co/reglamento-estudiantil-pregrado"
	URLPosgrado = "https://secretariageneral.univalle.edu.co/reglamento-estudiantil-posgrado"

	docTTL      = 6 * time.Hour
	minArticulo = 40
	maxCharsArt = 1800
	trozoChars  = 1200
)

// artRe tolera el PDF real: "A\nRTÍCULO 49o.", "ARTÍCULO l lo." (OCR de 11) y
// letras separadas ("A R T Í C U L O").
var artRe = regexp.MustCompile(`(?i)(?:^|\n)\s*A\s*R\s*T\s*[IÍ]\s*C\s*U\s*L\s*O\s*((?:[0-9lIi|]\s*){1,4})(?:[oO°º]\s*)?[.\-–:]`)

// artNumRe busca "artículo 96" en la consulta del usuario (texto ya en fold).
var artNumRe = regexp.MustCompile(`art(?:iculo)?\.?\s*(\d{1,3})\b`)

// numArticulo convierte el número tal como lo extrae el PDF ("l l", "1O", "96").
func numArticulo(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'l' || r == 'L' || r == 'i' || r == 'I' || r == '|':
			b.WriteByte('1')
		case r == 'o' || r == 'O':
			b.WriteByte('0')
		}
	}
	return b.String()
}

// Trozo es un artículo (o un fragmento si el texto no se pudo dividir por artículos).
type Trozo struct {
	Etiqueta string
	Texto    string
	Fuente   string // documento del que salió (URL); vacío = documento principal
	fold     string
}

type docCache struct {
	trozos []Trozo
	origen string
	avisos []string
	at     time.Time
}

// Service busca en el reglamento y guarda el documento procesado en memoria.
type Service struct {
	HTTP *httpx.Client

	mu    sync.Mutex
	cache map[string]docCache
}

// New crea el servicio.
func New(h *httpx.Client) *Service {
	return &Service{HTTP: h, cache: map[string]docCache{}}
}

// Input de la herramienta reglamento_consultar.
type Input struct {
	Consulta string
	Nivel    string // pregrado (por defecto) o posgrado
	Limite   int
}

// Resultado es un artículo encontrado.
type Resultado struct {
	Etiqueta string
	Texto    string
	Fuente   string
}

// Output de la herramienta.
type Output struct {
	Consulta     string
	Nivel        string
	Resultados   []Resultado
	Origen       string
	Advertencias []string
	Fuente       string
	ConsultadoEn string
}

func normNivel(s string) (string, bool) {
	f := textutil.Fold(s)
	switch {
	case f == "":
		return "pregrado", true
	case strings.HasPrefix(f, "pos"):
		return "posgrado", true
	case strings.HasPrefix(f, "pre"):
		return "pregrado", true
	}
	return "pregrado", false
}

func urlNivel(n string) string {
	if n == "posgrado" {
		return URLPosgrado
	}
	return URLPregrado
}

// blockText devuelve el texto del contenido principal conservando un renglón por bloque.
func blockText(doc *goquery.Document) string {
	doc.Find("script,style,noscript,nav,header,footer").Remove()
	doc.Find("br").ReplaceWithHtml("\n")
	doc.Find("p,div,li,tr,h1,h2,h3,h4,h5,h6,table").AfterHtml("\n")
	root := doc.Find(".item-page").First()
	if root.Length() == 0 {
		root = doc.Find("body")
	}
	return pdftext.Normalize(root.Text())
}

func resolveURL(base, raw string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ""
	}
	r, err := b.Parse(strings.TrimSpace(raw))
	if err != nil || r.Scheme != "https" {
		return ""
	}
	return r.String()
}

// esVersionAnterior detecta la carpeta de la versión derogada del reglamento.
func esVersionAnterior(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && strings.Contains(strings.ToLower(u.Path), "estudiantil anterior")
}

// enlacesDocumento busca PDFs del reglamento dentro del contenido principal.
func enlacesDocumento(doc *goquery.Document, base string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		abs := resolveURL(base, raw)
		if abs == "" || seen[abs] {
			return
		}
		seen[abs] = true
		out = append(out, abs)
	}
	doc.Find("iframe[src],embed[src],object[data]").Each(func(_ int, s *goquery.Selection) {
		raw, ok := s.Attr("src")
		if !ok {
			raw, _ = s.Attr("data")
		}
		if abs := resolveURL(base, raw); httpx.DriveID(abs) != "" || strings.Contains(strings.ToLower(abs), ".pdf") {
			add(raw)
		}
	})
	scope := doc.Find(".item-page, .contenido-interna, article")
	if scope.Length() == 0 {
		scope = doc.Find("body")
	}
	scope.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		abs := resolveURL(base, href)
		if abs == "" {
			return
		}
		// La versión anterior (Acuerdo 002/1994) pesa más de 12 MB y el
		// documento compilado ya la reemplaza.
		if esVersionAnterior(abs) {
			return
		}
		t := textutil.Fold(a.Text())
		kw := strings.Contains(t, "reglamento") || strings.Contains(t, "acuerdo") || strings.Contains(t, "descarg") ||
			strings.Contains(t, "pdf") || strings.Contains(t, "documento")
		if strings.Contains(strings.ToLower(abs), ".pdf") || (httpx.DriveID(abs) != "" && kw) {
			add(href)
		}
	})
	return out
}

// dividir parte el texto en artículos; si hay pocos, en fragmentos de tamaño fijo.
func dividir(text string) []Trozo {
	locs := artRe.FindAllStringSubmatchIndex(text, -1)
	var out []Trozo
	if len(locs) >= 8 {
		// Un artículo citado dentro de una frase ("… del ARTÍCULO 18o. del
		// Estatuto…") también coincide. Si el número se repite, se prefiere la
		// aparición cuyo texto sigue en mayúscula (el artículo real).
		nums := make([]string, len(locs))
		continuacion := make([]bool, len(locs))
		for i, loc := range locs {
			nums[i] = numArticulo(text[loc[2]:loc[3]])
			rest := strings.TrimLeft(text[loc[1]:], " \t\n")
			if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLower(r) {
				continuacion[i] = true
			}
		}
		elegido := map[string]int{}
		for i, n := range nums {
			if j, ok := elegido[n]; !ok || (continuacion[j] && !continuacion[i]) {
				elegido[n] = i
			}
		}
		var idx []int
		for _, i := range elegido {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for k, i := range idx {
			end := len(text)
			if k+1 < len(idx) {
				end = locs[idx[k+1]][0]
			}
			body := strings.TrimSpace(text[locs[i][0]:end])
			if len(body) < minArticulo {
				continue
			}
			out = append(out, Trozo{Etiqueta: "Artículo " + nums[i], Texto: body})
		}
		if len(out) >= 8 {
			return conFold(out)
		}
		out = nil
	}
	var cur []string
	n, k := 0, 0
	flush := func() {
		if len(cur) > 0 {
			k++
			out = append(out, Trozo{Etiqueta: fmt.Sprintf("Fragmento %d", k), Texto: strings.Join(cur, "\n")})
			cur, n = nil, 0
		}
	}
	for _, line := range strings.Split(text, "\n") {
		cur = append(cur, line)
		if n += len(line); n >= trozoChars {
			flush()
		}
	}
	flush()
	return conFold(out)
}

func conFold(ts []Trozo) []Trozo {
	for i := range ts {
		ts[i].fold = textutil.Fold(ts[i].Texto)
	}
	return ts
}

type documento struct {
	url    string
	trozos []Trozo
}

// legible descarta texto que salió sin separación de palabras (algunos PDF
// viejos): el Acuerdo 009 original, por ejemplo, llega con 0 espacios.
func legible(t string) bool {
	return len(t) > 0 && strings.Count(t, " ") >= len(t)/20
}

func contarArticulos(ts []Trozo) int {
	n := 0
	for _, t := range ts {
		if !strings.HasPrefix(t.Etiqueta, "Fragmento") {
			n++
		}
	}
	return n
}

// combinar usa como base el documento con más artículos (el compilado) y
// añade los demás sin repetir artículos ni fragmentos idénticos. El compilado
// ya trae incorporadas las modificaciones, así que sus artículos mandan.
func combinar(docs []documento) ([]Trozo, string) {
	if len(docs) == 0 {
		return nil, ""
	}
	prim := 0
	for i := 1; i < len(docs); i++ {
		if contarArticulos(docs[i].trozos) > contarArticulos(docs[prim].trozos) {
			prim = i
		}
	}
	var trozos []Trozo
	vistos := map[string]bool{}
	add := func(d documento, base bool) {
		for _, t := range d.trozos {
			t.Fuente = d.url
			if strings.HasPrefix(t.Etiqueta, "Fragmento") {
				if base || !vistos["frag:"+t.fold] {
					vistos["frag:"+t.fold] = true
					trozos = append(trozos, t)
				}
				continue
			}
			if vistos[t.Etiqueta] {
				continue
			}
			vistos[t.Etiqueta] = true
			trozos = append(trozos, t)
		}
	}
	add(docs[prim], true)
	for i, d := range docs {
		if i != prim {
			add(d, false)
		}
	}
	return trozos, docs[prim].url
}

func (s *Service) cargar(ctx context.Context, nivel string) ([]Trozo, string, []string, error) {
	s.mu.Lock()
	if c, ok := s.cache[nivel]; ok && time.Since(c.at) < docTTL {
		s.mu.Unlock()
		return c.trozos, c.origen, c.avisos, nil
	}
	s.mu.Unlock()

	page := urlNivel(nivel)
	body, _, _, err := s.HTTP.Fetch(ctx, page, docTTL)
	if err != nil {
		return nil, "", nil, fmt.Errorf("no pude abrir la página del reglamento: %w", err)
	}
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, "", nil, err
	}
	links := enlacesDocumento(doc, page)
	text := blockText(doc)

	var docs []documento
	if len(artRe.FindAllStringIndex(text, -1)) >= 8 {
		docs = append(docs, documento{url: page, trozos: dividir(text)})
	}
	noLeidos := 0
	for _, l := range links {
		b, err := s.HTTP.FetchPDF(ctx, l)
		if err != nil {
			noLeidos++
			continue
		}
		t, err := pdftext.Text(b)
		if err != nil || !legible(t) {
			noLeidos++
			continue
		}
		docs = append(docs, documento{url: l, trozos: dividir(t)})
	}
	if len(docs) == 0 {
		return nil, "", nil, fmt.Errorf("no encontré el texto del reglamento en %s (texto en la página: %d caracteres; enlaces a documentos: %d); usa --probe para revisar", page, len(text), len(links))
	}

	trozos, origen := combinar(docs)
	var avisos []string
	if noLeidos > 0 {
		avisos = append(avisos, fmt.Sprintf("No pude leer %d de %d documentos enlazados (escaneos sin texto, enlaces privados o archivos demasiado grandes).", noLeidos, len(links)))
	}
	s.mu.Lock()
	s.cache[nivel] = docCache{trozos: trozos, origen: origen, avisos: avisos, at: time.Now()}
	s.mu.Unlock()
	return trozos, origen, avisos, nil
}

var stop = map[string]bool{
	"de": true, "del": true, "la": true, "las": true, "el": true, "los": true, "para": true, "y": true,
	"en": true, "un": true, "una": true, "que": true, "es": true, "se": true, "por": true, "con": true,
	"puedo": true, "puede": true, "como": true, "cuantas": true, "cuantos": true, "veces": true, "mi": true,
}

func tokens(q string) []string {
	var out []string
	for _, t := range strings.Fields(textutil.Fold(q)) {
		if stop[t] || len(t) < 3 {
			continue
		}
		out = append(out, t)
	}
	return out
}

// numeroArticulo reconoce "artículo 96" para devolver ese artículo de primero.
func numeroArticulo(q string) string {
	m := artNumRe.FindStringSubmatch(textutil.Fold(q))
	if m == nil {
		return ""
	}
	return m[1]
}

func stem(t string) string {
	if len(t) >= 6 {
		return t[:len(t)-3]
	}
	return t
}

// buscar ordena los trozos por cuántas palabras de la consulta contienen; si
// la consulta nombra un artículo ("artículo 96"), ese va primero.
func buscar(ts []Trozo, toks []string, limite int, exacto string) []Trozo {
	type sc struct {
		t     Trozo
		score float64
	}
	// IDF: una palabra que aparece en pocos artículos ("reintegro") pesa más
	// que una común ("estudiante").
	total := float64(len(ts))
	idf := map[string]float64{}
	for _, k := range toks {
		st := stem(k)
		df := 0
		for _, t := range ts {
			if strings.Contains(t.fold, st) {
				df++
			}
		}
		idf[st] = math.Log((total+1)/float64(df+1)) + 1
	}
	var res []sc
	for _, t := range ts {
		if exacto != "" && t.Etiqueta == exacto {
			res = append(res, sc{t, 1 << 20})
			continue
		}
		presentes := 0
		score := 0.0
		head := t.fold
		if len(head) > 120 {
			head = head[:120]
		}
		for _, k := range toks {
			st := stem(k)
			n := strings.Count(t.fold, st)
			if n == 0 {
				continue
			}
			presentes++
			score += idf[st]
			if n > 1 {
				extra := n - 1
				if extra > 3 {
					extra = 3
				}
				score += idf[st] * 0.15 * float64(extra)
			}
			if strings.Contains(head, st) {
				score += idf[st] * 2
			}
		}
		if presentes > 0 {
			res = append(res, sc{t, float64(presentes)*5 + score})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].score > res[j].score })
	if limite <= 0 || limite > 5 {
		limite = 3
	}
	if len(res) > limite {
		res = res[:limite]
	}
	out := make([]Trozo, len(res))
	for i, r := range res {
		out[i] = r.t
	}
	return out
}

// Consultar busca artículos relacionados con la consulta.
func (s *Service) Consultar(ctx context.Context, in Input) (Output, error) {
	nivel, valido := normNivel(in.Nivel)
	out := Output{Consulta: textutil.Clean(in.Consulta), Nivel: nivel, Fuente: urlNivel(nivel)}
	if !valido {
		out.Advertencias = append(out.Advertencias, fmt.Sprintf(
			"Nivel %q no reconocido; consulté pregrado. Usa 'pregrado' o 'posgrado'.", textutil.Clean(in.Nivel)))
	}
	toks := tokens(out.Consulta)
	exacto := ""
	if n := numeroArticulo(out.Consulta); n != "" {
		exacto = "Artículo " + n
	}
	if len(toks) == 0 && exacto == "" {
		return out, errors.New("indica qué quieres buscar en el reglamento (por ejemplo: 'cancelación de asignaturas' o 'pérdida de calidad de estudiante')")
	}
	trozos, origen, avisos, err := s.cargar(ctx, nivel)
	if err != nil {
		return out, err
	}
	out.Origen = origen
	out.Advertencias = append(out.Advertencias, avisos...)
	out.ConsultadoEn = time.Now().In(textutil.Bogota).Format(time.RFC3339)
	for _, t := range buscar(trozos, toks, in.Limite, exacto) {
		out.Resultados = append(out.Resultados, Resultado{Etiqueta: t.Etiqueta, Texto: textutil.Truncate(t.Texto, maxCharsArt), Fuente: t.Fuente})
	}
	if len(out.Resultados) == 0 {
		out.Advertencias = append(out.Advertencias, "No encontré artículos con esas palabras; prueba con otros términos.")
	}
	if exacto != "" && (len(out.Resultados) == 0 || out.Resultados[0].Etiqueta != exacto) {
		out.Advertencias = append(out.Advertencias, "No encontré el "+strings.ToLower(exacto)+" en el documento (puede estar en otra norma); revisa el número.")
	}
	if len(trozos) > 0 && strings.HasPrefix(trozos[0].Etiqueta, "Fragmento") {
		out.Advertencias = append(out.Advertencias, "No pude separar el texto por artículos; muestro fragmentos del documento.")
	}
	return out, nil
}

// String es la respuesta que ve el agente: texto compacto.
func (o Output) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Reglamento estudiantil (%s), consulta %q:\n", o.Nivel, o.Consulta)
	for _, r := range o.Resultados {
		fmt.Fprintf(&b, "\n[%s]\n%s\n", r.Etiqueta, r.Texto)
		if r.Fuente != "" && r.Fuente != o.Origen {
			fmt.Fprintf(&b, "(documento: %s)\n", r.Fuente)
		}
	}
	if len(o.Resultados) == 0 {
		b.WriteString("Sin resultados.\n")
	}
	for _, w := range o.Advertencias {
		b.WriteString("Aviso: " + w + "\n")
	}
	b.WriteString("Aviso: texto extraído automáticamente; cita el artículo y confirma en el documento oficial.\n")
	fmt.Fprintf(&b, "Fuente: %s", o.Origen)
	if o.Origen != o.Fuente {
		fmt.Fprintf(&b, " (publicado en %s)", o.Fuente)
	}
	if o.ConsultadoEn != "" {
		fmt.Fprintf(&b, " (consultado %s)", o.ConsultadoEn)
	}
	return b.String()
}

// Probe muestra qué encuentra el programa en la página (opción --probe).
func Probe(w io.Writer, rawURL string, body []byte) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return
	}
	links := enlacesDocumento(doc, rawURL)
	text := blockText(doc)
	n := len(artRe.FindAllStringIndex(text, -1))
	fmt.Fprintf(w, "Texto del contenido principal: %d caracteres; encabezados de artículo detectados: %d\n", len(text), n)
	fmt.Fprintf(w, "Enlaces a documentos (PDF/Drive): %d\n", len(links))
	for i, l := range links {
		if i >= 8 {
			break
		}
		fmt.Fprintln(w, "   ", l)
	}
	fmt.Fprintf(w, "Trozos tras dividir el texto de la página: %d\n", len(dividir(text)))
}
