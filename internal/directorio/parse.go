package directorio

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

// Los <br> se convierten en " · "; esto colapsa separadores repetidos o colgantes.
var dotsRe = regexp.MustCompile(`(?:\s*·\s*)+`)

func tidy(s string) string {
	s = textutil.Clean(s)
	s = dotsRe.ReplaceAllString(s, " · ")
	return strings.Trim(s, " ·")
}

// Campo es un par etiqueta/valor de una ficha ("Cargo desempeñado" → "DOCENTE").
type Campo struct {
	Etiqueta string `json:"etiqueta"`
	Valor    string `json:"valor"`
}

// ParseDetail lee una ficha del directorio. Es genérico a propósito: toma
// cualquier fila de tabla cuya primera celda termine en ":" como etiqueta,
// así que si la ficha trae "Extensión:" o "Teléfono:" aparece sin programar
// cada campo. Si no encuentra ninguna, cae a filas de 2+ celdas con texto.
func ParseDetail(body []byte) (title string, campos []Campo) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return "", nil
	}
	doc.Find("br").ReplaceWithHtml(" · ")

	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td, th")
		if cells.Length() < 2 {
			return
		}
		label := textutil.Clean(cells.Eq(0).Text())
		if !strings.HasSuffix(label, ":") || len(label) > 60 {
			return
		}
		value := tidy(cells.Eq(1).Text())
		if value == "" {
			return
		}
		if title == "" {
			// El nombre suele estar en la primera fila de la misma tabla.
			first := tr.Closest("table").Find("tr").First()
			if first.Length() > 0 && !first.IsSelection(tr) {
				t := textutil.Clean(first.ChildrenFiltered("td, th").First().Text())
				if t != "" && !strings.HasSuffix(t, ":") {
					title = t
				}
			}
		}
		campos = append(campos, Campo{
			Etiqueta: strings.TrimSpace(strings.TrimSuffix(label, ":")),
			Valor:    value,
		})
	})

	if staff := personalAdjunto(doc); staff != "" {
		campos = append(campos, Campo{Etiqueta: "Personal adjunto", Valor: staff})
	}

	if len(campos) == 0 {
		for _, r := range ParseRows(doc) {
			campos = append(campos, Campo{Etiqueta: r[0], Valor: strings.Join(r[1:], " · ")})
		}
	}
	return title, campos
}

const maxPersonalAdjunto = 40

// personalAdjunto lee la sección "Personal adjunto" de las fichas de
// dependencia: filas de [nombre | cargo] bajo un encabezado con ese título.
func personalAdjunto(doc *goquery.Document) string {
	var out []string
	doc.Find("tr").EachWithBreak(func(_ int, tr *goquery.Selection) bool {
		if textutil.Fold(tr.Text()) != "personal adjunto" {
			return true
		}
		tr.NextAll().Each(func(_ int, row *goquery.Selection) {
			cells := row.ChildrenFiltered("td, th")
			if cells.Length() < 2 {
				return
			}
			name := tidy(cells.Eq(0).Text())
			cargo := tidy(cells.Eq(1).Text())
			if name == "" {
				return
			}
			if cargo != "" {
				name += " (" + cargo + ")"
			}
			out = append(out, name)
		})
		return false
	})
	if len(out) > maxPersonalAdjunto {
		extra := len(out) - maxPersonalAdjunto
		out = append(out[:maxPersonalAdjunto], fmt.Sprintf("…y %d más", extra))
	}
	return strings.Join(out, "; ")
}

// ParseRows devuelve las filas "de contenido": 2+ celdas con texto, sin
// tablas anidadas, sin el pie de página.
func ParseRows(doc *goquery.Document) [][]string {
	doc.Find("br").ReplaceWithHtml(" · ")
	var rows [][]string
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		if tr.Find("table").Length() > 0 {
			return // fila contenedora de otra tabla
		}
		var cells []string
		tr.ChildrenFiltered("td, th").Each(func(_ int, c *goquery.Selection) {
			if t := tidy(c.Text()); t != "" {
				cells = append(cells, t)
			}
		})
		if len(cells) < 2 {
			return
		}
		if strings.Contains(textutil.Fold(strings.Join(cells, " ")), "copyright") {
			return
		}
		for _, c := range cells {
			if len(c) > 300 {
				return
			}
		}
		rows = append(rows, cells)
	})
	return rows
}

// resolve convierte un href en una URL canónica https del propio directorio.
// Devuelve ok=false para enlaces externos, mailto:, javascript:, etc.
func resolve(base, href string) (canon string, q url.Values, ok bool) {
	b, err := url.Parse(base)
	if err != nil {
		return
	}
	r, err := b.Parse(strings.TrimSpace(href))
	if err != nil {
		return
	}
	if r.Hostname() != host || (r.Scheme != "https" && r.Scheme != "http") {
		return
	}
	r.Scheme = "https"
	r.Fragment = ""
	r.Path = path.Clean(r.Path)
	q = r.Query()
	for _, vs := range q { // el sitio genera enlaces como "sede= 12" (con espacio)
		for i := range vs {
			vs[i] = strings.TrimSpace(vs[i])
		}
	}
	r.RawQuery = q.Encode()
	return r.String(), q, true
}
