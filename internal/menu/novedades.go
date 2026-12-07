package menu

import (
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	siteBase     = "https://vicebienestar.univalle.edu.co"
	maxNovedades = 5
)

// Novedad es un aviso publicado en la página del restaurante (días sin servicio, cambios, etc.).
type Novedad struct {
	Titulo  string
	Resumen string
	URL     string
}

var tituloAttrRe = regexp.MustCompile(`"(.+)"`)

// ParseNovedades lee el módulo de noticias de la página del restaurante.
// La página lo repite (columna lateral y cuerpo), así que se quitan duplicados.
func ParseNovedades(body []byte) []Novedad {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Novedad
	doc.Find("div.home-conviene-text").Each(func(_ int, s *goquery.Selection) {
		if len(out) >= maxNovedades {
			return
		}
		a := s.Find("a.moduleItemTitle").First()
		href, _ := a.Attr("href")
		titulo := textutil.Clean(a.Text())
		// El título visible suele venir recortado ("..."); el completo está en el enlace de la imagen.
		if t, ok := s.Parent().Find("a.moduleItemImage").First().Attr("title"); ok {
			if m := tituloAttrRe.FindStringSubmatch(t); m != nil {
				titulo = textutil.Clean(m[1])
			}
		}
		if titulo == "" {
			return
		}
		p := s.Find(".home-conviene-paragraph").First().Clone()
		p.Find(".leer-mas-enlace").Remove()
		u := href
		if strings.HasPrefix(u, "/") {
			u = siteBase + u
		}
		key := u
		if key == "" {
			key = titulo
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Novedad{Titulo: titulo, Resumen: textutil.Clean(p.Text()), URL: u})
	})
	return out
}
