// Package pagina lee cualquier página o PDF público de *.univalle.edu.co y lo
// devuelve como texto compacto con sus enlaces útiles. La idea de limpiar el
// HTML, filtrar enlaces, rescatar JSON incrustado en <script> y avisar de
// páginas de error se tomó de Scrapegraph-ai, pero sin LLM ni navegador.
package pagina

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/pdftext"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	ttlHTML      = 30 * time.Minute
	maxCharsDef  = 6000
	maxCharsTop  = 30000
	maxEnlaces   = 15
	maxDatos     = 2000
	maxTextoLink = 80
)

var (
	unsupportedExt = map[string]bool{
		".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
		".zip": true, ".rar": true, ".7z": true, ".gz": true,
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true, ".svg": true, ".webp": true, ".ico": true,
		".mp3": true, ".mp4": true, ".wav": true, ".avi": true, ".mov": true, ".exe": true,
	}
	linkImgExt = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true, ".svg": true, ".webp": true, ".ico": true,
	}
	// Etiquetas de estructura que se conservan; el resto se recorre sin más.
	bloque = map[string]bool{
		"p": true, "div": true, "section": true, "article": true, "main": true, "table": true,
		"tr": true, "ul": true, "ol": true, "blockquote": true, "pre": true, "hr": true,
		"dt": true, "dd": true, "figure": true, "figcaption": true, "dl": true,
	}
	// Avisos de páginas de error "silenciosas" (HTTP 200 pero sin el contenido).
	avisosError = []string{
		"pagina no encontrada", "no se encontro la pagina", "no se encontro", "404 not found", "error 404",
		"pagina no existe", "acceso denegado", "error 403", "forbidden", "sitio en mantenimiento",
		"enable javascript", "habilita javascript", "activa javascript", "debes activar javascript",
		"javascript is required", "requires javascript",
	}
	// Enlaces de navegación que no aportan al agente.
	enlacesBasura = []string{
		"/login", "/signup", "/register", "/registro", "/ingresar", "/iniciar-sesion",
		"facebook.com", "twitter.com", "instagram.com", "linkedin.com", "youtube.com", "tiktok.com",
	}
	scriptAsigRe = regexp.MustCompile(`^(?:(?:const|let|var)\s+)?(?:window\.)?[A-Za-z_$][\w$.]*$`)
)

// Enlace es un enlace relevante dentro de la página.
type Enlace struct {
	Texto string
	URL   string
}

// Documento es el resultado de limpiar un HTML.
type Documento struct {
	Titulo   string
	Texto    string
	Datos    string // JSON incrustado en <script>, solo cuando el texto es escaso
	Enlaces  []Enlace
	Imagenes []Imagen
	Avisos   []string
}

// Input es lo que pide el agente.
type Input struct {
	URL           string
	MaxCaracteres int
}

// Output es la respuesta que ve el agente.
type Output struct {
	URL          string
	Titulo       string
	Texto        string
	Datos        string
	Enlaces      []Enlace
	Imagenes     []Imagen
	Avisos       []string
	EsPDF        bool
	Paginas      int
	ConsultadoEn string
}

// String devuelve la respuesta en texto compacto.
func (o Output) String() string {
	var b strings.Builder
	if o.Titulo != "" {
		fmt.Fprintf(&b, "Página: %s\n", o.Titulo)
	}
	if o.EsPDF {
		fmt.Fprintf(&b, "PDF: %s", o.URL)
		if o.Paginas > 0 {
			fmt.Fprintf(&b, " (%d páginas)", o.Paginas)
		}
		b.WriteString("\n")
	} else {
		fmt.Fprintf(&b, "URL: %s\n", o.URL)
	}
	for _, a := range o.Avisos {
		fmt.Fprintf(&b, "Aviso: %s\n", a)
	}
	if o.Texto != "" {
		b.WriteString(o.Texto)
		b.WriteString("\n")
	}
	if o.Datos != "" {
		fmt.Fprintf(&b, "\nDatos incrustados en la página:\n%s\n", o.Datos)
	}
	if len(o.Imagenes) > 0 {
		b.WriteString("\nImágenes/afiches (enlaces para que el usuario los abra; sin OCR, el modelo solo los ve si tiene visión y usa imagen_leer):\n")
		for _, im := range o.Imagenes {
			fmt.Fprintf(&b, "- Abrir: %s", im.URL)
			if im.Ancho > 0 && im.Alto > 0 {
				fmt.Fprintf(&b, " (%dx%d)", im.Ancho, im.Alto)
			}
			if im.Alt != "" {
				fmt.Fprintf(&b, " — %s", im.Alt)
			}
			b.WriteString("\n")
		}
	}
	if len(o.Enlaces) > 0 {
		fmt.Fprintf(&b, "\nEnlaces (%d):\n", len(o.Enlaces))
		for _, e := range o.Enlaces {
			fmt.Fprintf(&b, "- %s: %s\n", e.Texto, e.URL)
		}
	}
	fmt.Fprintf(&b, "\nFuente: %s (consultado %s)", o.URL, o.ConsultadoEn)
	return b.String()
}

// Service lee páginas con el cliente HTTP compartido.
type Service struct {
	HTTP *httpx.Client
	Now  func() time.Time
}

// Leer descarga y resume una página HTML o un PDF público.
func (s *Service) Leer(ctx context.Context, in Input) (Output, error) {
	raw := strings.TrimSpace(in.URL)
	if raw == "" {
		return Output{}, errors.New("falta la url")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return Output{}, fmt.Errorf("URL inválida: %q", in.URL)
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}

	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	out := Output{ConsultadoEn: now().In(textutil.Bogota).Format(time.RFC3339)}

	esPDF := httpx.DriveID(u.String()) != "" || strings.HasSuffix(strings.ToLower(u.Path), ".pdf")
	if !esPDF {
		ext := strings.ToLower(path.Ext(u.Path))
		if unsupportedExt[ext] {
			return Output{}, fmt.Errorf("solo leo páginas HTML y PDF (recibí %s)", ext)
		}
	}
	if esPDF {
		return s.leerPDF(ctx, u.String(), in.MaxCaracteres, out)
	}

	body, _, stale, err := s.HTTP.Fetch(ctx, u.String(), ttlHTML)
	if err != nil {
		return Output{}, err
	}
	out.URL = u.String()
	if stale {
		out.Avisos = append(out.Avisos, "no pude actualizar la página; uso una copia guardada")
	}
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("%PDF-")) {
		return s.parsePDF(body, u, in.MaxCaracteres, out)
	}
	doc, err := httpx.Doc(body)
	if err != nil {
		return Output{}, fmt.Errorf("no pude interpretar el HTML: %w", err)
	}
	d := Extraer(doc, u)
	out.Titulo, out.Texto, out.Datos = d.Titulo, d.Texto, d.Datos
	out.Enlaces, out.Imagenes = d.Enlaces, d.Imagenes
	out.Avisos = append(out.Avisos, d.Avisos...)
	recortar(&out, in.MaxCaracteres)
	return out, nil
}

func (s *Service) leerPDF(ctx context.Context, raw string, maxChars int, out Output) (Output, error) {
	b, err := s.HTTP.FetchPDF(ctx, raw)
	if err != nil {
		return Output{}, err
	}
	u, _ := url.Parse(raw)
	return s.parsePDF(b, u, maxChars, out)
}

func (s *Service) parsePDF(b []byte, u *url.URL, maxChars int, out Output) (Output, error) {
	paginas, err := pdftext.Paginas(b)
	if err != nil {
		if errors.Is(err, pdftext.ErrSinTexto) {
			return Output{}, errors.New("el PDF no tiene texto legible (parece un escaneo) y no hay OCR; descárgalo desde el enlace")
		}
		return Output{}, err
	}
	out.EsPDF = true
	out.URL = u.String()
	out.Paginas = len(paginas)
	if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
		if unesc, err := url.PathUnescape(base); err == nil {
			out.Titulo = unesc
		}
	}
	out.Texto = marcarPaginas(paginas)
	recortar(&out, maxChars)
	return out, nil
}

// marcarPaginas antepone el número real de cada página para que el agente no
// tenga que deducir en qué página está un dato.
func marcarPaginas(paginas []string) string {
	var b strings.Builder
	for i, p := range paginas {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "--- Página %d de %d ---\n", i+1, len(paginas))
		if p == "" {
			b.WriteString("(sin texto en esta página)")
		} else {
			b.WriteString(p)
		}
	}
	return b.String()
}

func recortar(out *Output, maxChars int) {
	max := maxChars
	if max <= 0 {
		max = maxCharsDef
	}
	if max > maxCharsTop {
		max = maxCharsTop
	}
	if max < 300 {
		max = 300
	}
	total := utf8.RuneCountInString(out.Texto)
	if total > max {
		out.Texto = textutil.Truncate(out.Texto, max)
		out.Avisos = append(out.Avisos, fmt.Sprintf("texto recortado a %d de %d caracteres; pide max_caracteres (hasta %d) para ver más", max, total, maxCharsTop))
	}
}

// Extraer limpia el documento HTML (lo modifica) y saca título, texto, enlaces
// y datos incrustados en scripts.
func Extraer(doc *goquery.Document, base *url.URL) Documento {
	if b := doc.Find("base[href]").First(); b.Length() > 0 {
		if href, ok := b.Attr("href"); ok {
			if ref, err := url.Parse(strings.TrimSpace(href)); err == nil {
				base = base.ResolveReference(ref)
			}
		}
	}

	var d Documento
	d.Titulo = textutil.Clean(doc.Find("title").First().Text())
	if d.Titulo == "" {
		d.Titulo = textutil.Clean(doc.Find("h1").First().Text())
	}

	datos := extraerDatos(doc)

	// Quitar ruido evidente antes de leer el texto. No se quita <header>
	// porque muchos artículos ponen allí su título.
	doc.Find("script, style, noscript, svg, iframe, canvas, template, nav, footer, aside").Remove()

	root := doc.Find("body").First()
	if root.Length() == 0 {
		root = doc.Selection
	}
	d.Texto = render(root)

	d.Enlaces = extraerEnlaces(root, base, base)
	d.Imagenes = ImagenesEn(root, base)

	if len([]rune(d.Texto)) < 600 {
		if datos != "" {
			d.Datos = datos
		}
		if len([]rune(d.Texto)) < 200 {
			if datos == "" {
				d.Avisos = append(d.Avisos, "la página no devolvió texto visible; puede dibujarse con JavaScript (este lector no ejecuta JS) o estar vacía")
			} else {
				d.Avisos = append(d.Avisos, "poco texto visible; el contenido puede estar en los datos incrustados o dibujado con JavaScript")
			}
		}
	}

	// Aviso de error "silencioso": HTTP 200 con una página de error o aviso.
	cabezaFold := textutil.Fold(d.Titulo + " " + textutil.Truncate(d.Texto, 400))
	esCorta := len([]rune(d.Texto)) < 2500
	for _, m := range avisosError {
		if strings.Contains(cabezaFold, m) && (esCorta || strings.Contains(textutil.Fold(d.Titulo), m)) {
			d.Avisos = append(d.Avisos, fmt.Sprintf("la página parece un error o aviso del sitio (contiene %q); verifica la URL", m))
			break
		}
	}
	return d
}

func render(sel *goquery.Selection) string {
	var b strings.Builder
	for _, n := range sel.Nodes {
		renderNode(n, &b)
	}
	var crudas []string
	for _, line := range strings.Split(b.String(), "\n") {
		l := strings.TrimSuffix(textutil.Clean(line), " |")
		l = strings.TrimSpace(l)
		if l == "-" || l == "#" || l == "##" {
			continue
		}
		crudas = append(crudas, l)
	}
	// Colapsa líneas vacías repetidas y las que separan elementos de lista.
	var out []string
	for i, l := range crudas {
		if l == "" {
			if len(out) == 0 || out[len(out)-1] == "" || strings.HasPrefix(out[len(out)-1], "- ") {
				continue
			}
			siguiente := ""
			for _, n := range crudas[i+1:] {
				if n != "" {
					siguiente = n
					break
				}
			}
			if strings.HasPrefix(siguiente, "- ") {
				continue
			}
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func renderNode(n *html.Node, b *strings.Builder) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(n.Data)
	case html.ElementNode:
		t := strings.ToLower(n.Data)
		switch t {
		case "script", "style", "noscript", "svg", "iframe", "canvas", "template":
			return
		case "br":
			b.WriteString("\n")
			return
		case "hr":
			b.WriteString("\n\n")
			return
		}
		if len(t) == 2 && t[0] == 'h' && t[1] >= '1' && t[1] <= '6' {
			b.WriteString("\n\n" + strings.Repeat("#", int(t[1]-'0')) + " ")
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderNode(c, b)
			}
			b.WriteString("\n\n")
			return
		}
		if t == "li" {
			b.WriteString("\n- ")
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderNode(c, b)
			}
			return
		}
		if t == "td" || t == "th" {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderNode(c, b)
			}
			b.WriteString(" | ")
			return
		}
		esBloque := bloque[t]
		if esBloque {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderNode(c, b)
		}
		if esBloque {
			b.WriteString("\n")
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderNode(c, b)
		}
	}
}

// extraerEnlaces junta los enlaces útiles de la página: mismo dominio *.univalle.edu.co
// (o PDF público de Drive), sin menús de acceso, redes ni imágenes.
func extraerEnlaces(root *goquery.Selection, base, actual *url.URL) []Enlace {
	vistos := map[string]bool{}
	actualKey := sinFragmento(actual)
	var out []Enlace
	root.Find("a[href]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if len(out) >= maxEnlaces {
			return false
		}
		href, _ := s.Attr("href")
		href = strings.TrimSpace(href)
		if href == "" || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			return true
		}
		ref, err := url.Parse(href)
		if err != nil {
			return true
		}
		abs := base.ResolveReference(ref)
		if abs.Scheme != "https" && abs.Scheme != "http" {
			return true
		}
		if !enlacePermitido(abs) {
			return true
		}
		key := sinFragmento(abs)
		if key == actualKey || vistos[key] {
			return true
		}
		vistos[key] = true
		texto := textutil.Clean(s.Text())
		if texto == "" {
			texto = textutil.Clean(s.AttrOr("title", ""))
		}
		if texto == "" {
			texto = textutil.Clean(s.Find("img").First().AttrOr("alt", ""))
		}
		if texto == "" {
			texto = "enlace"
		}
		texto = textutil.Truncate(texto, maxTextoLink)
		out = append(out, Enlace{Texto: texto, URL: abs.String()})
		return true
	})
	return out
}

func enlacePermitido(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	esDrive := h == "drive.google.com" && httpx.DriveID(u.String()) != ""
	esUnivalle := h == "univalle.edu.co" || strings.HasSuffix(h, ".univalle.edu.co")
	if !esDrive && !esUnivalle {
		return false
	}
	lower := strings.ToLower(u.Path)
	for _, ext := range []string{".js", ".css", ".json", ".xml", ".rss"} {
		if strings.HasSuffix(lower, ext) {
			return false
		}
	}
	if linkImgExt[path.Ext(lower)] {
		return false
	}
	completo := strings.ToLower(u.String())
	for _, malo := range enlacesBasura {
		if strings.Contains(completo, malo) {
			return false
		}
	}
	return true
}

func sinFragmento(u *url.URL) string {
	copia := *u
	copia.Fragment = ""
	return copia.String()
}

// extraerDatos rescata JSON incrustado en <script> (JSON-LD, __NEXT_DATA__ o
// asignaciones window.X = {...}). Es la red de seguridad para páginas que se
// dibujan con JavaScript.
func extraerDatos(doc *goquery.Document) string {
	var partes []string
	total := 0
	agregar := func(raw string) bool {
		var compacto bytes.Buffer
		if err := json.Compact(&compacto, []byte(raw)); err != nil {
			return false
		}
		s := compacto.String()
		if s == "" || s == "{}" || s == "[]" || s == "null" {
			return true
		}
		if total+len(s) > maxDatos {
			s = textutil.Truncate(s, maxDatos-total)
		}
		partes = append(partes, s)
		total += len(s)
		return total < maxDatos
	}
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		tipo, _ := s.Attr("type")
		id, _ := s.Attr("id")
		code := strings.TrimSpace(s.Text())
		if code == "" {
			return true
		}
		esJSON := strings.Contains(strings.ToLower(tipo), "ld+json") || id == "__NEXT_DATA__"
		if esJSON {
			if json.Valid([]byte(code)) {
				return agregar(code)
			}
			return true
		}
		// Asignación simple: [const|let|var] [window.]nombre = { ... } | [ ... ];
		if i := strings.IndexByte(code, '='); i > 0 && i < 120 {
			izq := strings.TrimSpace(code[:i])
			der := strings.TrimSpace(code[i+1:])
			der = strings.TrimSuffix(der, ";")
			if scriptAsigRe.MatchString(izq) && len(der) > 1 && (der[0] == '{' || der[0] == '[') && json.Valid([]byte(der)) {
				return agregar(der)
			}
		}
		return true
	})
	return strings.Join(partes, "\n")
}
