package directorio

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

// Personas, dependencias y edificios se buscan con el buscador del propio sitio
// (POST accion=Buscar, campo patron): 1 petición en vez de rastrear cientos
// de páginas. Los resultados se paginan por GET (?inicio=10&accion=Buscar)
// pero dependen de la sesión del servidor, por eso se usa una Session.
const (
	searchPageSize = 10
	maxSearchPages = 5
	searchTTL      = 10 * time.Minute
	minPatronLen   = 3
)

var totalRe = regexp.MustCompile(`(?i)se encontraron\s+(\d+)\s+resultado`)

type siteResult struct {
	at    time.Time
	hits  []Entry
	total int
	warns []string
}

// parseSearch lee una página de resultados del buscador del sitio.
func parseSearch(body []byte) (entries []Entry, total int) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, 0
	}
	if m := totalRe.FindStringSubmatch(textutil.Clean(doc.Text())); m != nil {
		total, _ = strconv.Atoi(m[1])
	}
	for _, sp := range specs {
		entries = append(entries, sp.extract(doc, Base)...)
	}
	return entries, total
}

// longestToken devuelve la palabra más larga: es la más selectiva para
// pedirle al sitio (se filtra después, localmente, con todas las palabras).
func longestToken(toks []string) string {
	best := ""
	for _, t := range toks {
		if len(t) > len(best) {
			best = t
		}
	}
	return best
}

func (s *Service) buscarEnSitio(ctx context.Context, patron string) (siteResult, error) {
	s.searchMu.Lock()
	if r, ok := s.searches[patron]; ok && time.Since(r.at) < searchTTL {
		s.searchMu.Unlock()
		return r, nil
	}
	s.searchMu.Unlock()

	sess := s.http.NewSession()
	body, err := sess.PostForm(ctx, Base, url.Values{"accion": {"Buscar"}, "patron": {patron}})
	if err != nil {
		return siteResult{}, err
	}
	first, total := parseSearch(body)
	if total == 0 && len(first) > 0 {
		total = len(first)
	}

	res := siteResult{at: time.Now(), total: total}
	seen := map[string]bool{}
	add := func(es []Entry) int {
		n := 0
		for _, e := range es {
			if !seen[e.URL] {
				seen[e.URL] = true
				res.hits = append(res.hits, e)
				n++
			}
		}
		return n
	}
	add(first)

	pages := (total + searchPageSize - 1) / searchPageSize
	if pages > maxSearchPages {
		pages = maxSearchPages
	}
	for p := 1; p < pages; p++ {
		b, err := sess.Get(ctx, fmt.Sprintf("%s?inicio=%d&accion=Buscar", Base, p*searchPageSize))
		if err != nil {
			res.warns = append(res.warns, fmt.Sprintf("No pude cargar la página %d de resultados del sitio: %v", p+1, err))
			break
		}
		more, _ := parseSearch(b)
		if add(more) == 0 {
			res.warns = append(res.warns, "El sitio no entregó más páginas de resultados; puede haber coincidencias adicionales.")
			break
		}
	}
	if total > len(res.hits) {
		res.warns = append(res.warns, fmt.Sprintf(
			"El sitio encontró %d coincidencias para %q; analicé las primeras %d. Refina la búsqueda (nombre y apellido).",
			total, patron, len(res.hits)))
	}

	s.searchMu.Lock()
	if len(s.searches) > 100 {
		s.searches = map[string]siteResult{}
	}
	s.searches[patron] = res
	s.searchMu.Unlock()
	return res, nil
}

func filterKind(hits []Entry, tipo string) []Entry {
	var out []Entry
	for _, e := range hits {
		if tipo == "todos" || string(e.Kind) == tipo {
			out = append(out, e)
		}
	}
	return out
}
