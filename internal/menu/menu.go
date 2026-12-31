// Package menu lee el menú semanal del Restaurante Universitario desde la
// página de Vicerrectoría de Bienestar y lo entrega estructurado.
package menu

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/pagina"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	// Fuente es la página pública de donde sale el menú.
	Fuente   = "https://vicebienestar.univalle.edu.co/restaurante-universitario"
	cacheTTL = 30 * time.Minute
	dateFmt  = "2006-01-02"
)

var weekdays = map[string]time.Weekday{
	"lunes": time.Monday, "martes": time.Tuesday, "miercoles": time.Wednesday,
	"jueves": time.Thursday, "viernes": time.Friday, "sabado": time.Saturday,
	"domingo": time.Sunday,
}

var months = map[string]time.Month{
	"enero": time.January, "febrero": time.February, "marzo": time.March,
	"abril": time.April, "mayo": time.May, "junio": time.June,
	"julio": time.July, "agosto": time.August, "septiembre": time.September,
	"setiembre": time.September, "octubre": time.October,
	"noviembre": time.November, "diciembre": time.December,
}

// "30 de noviembre al 04 de diciembre de 2026" (sobre texto ya "plegado").
var rangeRe = regexp.MustCompile(`(\d{1,2})\s+de\s+([a-z]+)\s+al\s+(\d{1,2})\s+de\s+([a-z]+)\s+de\s+(\d{4})`)

var errNoTable = errors.New("no encontré la tabla del menú")

// Componente es una parte del almuerzo (sopa, arroz, carne...).
type Componente struct {
	Componente string `json:"componente"`
	Plato      string `json:"plato"`
}

// Dia es el menú de un día.
type Dia struct {
	Dia   string       `json:"dia"`
	Fecha string       `json:"fecha,omitempty"` // AAAA-MM-DD
	Menu  []Componente `json:"menu"`

	weekday time.Weekday
	num     int
}

// Semana es todo lo publicado en la página.
type Semana struct {
	Encabezado string
	Desde      string
	Hasta      string
	Dias       []Dia
}

func (s *Semana) tieneFechas() bool {
	for _, d := range s.Dias {
		if d.Fecha != "" {
			return true
		}
	}
	return false
}

// Output es lo que devuelve la herramienta restaurante_menu.
type Output struct {
	Novedades []Novedad       `json:"novedades,omitempty"`
	Imagenes  []pagina.Imagen `json:"imagenes,omitempty"`

	FechaConsultada string       `json:"fecha_consultada,omitempty"`
	Dia             string       `json:"dia,omitempty"`
	Menu            []Componente `json:"menu,omitempty"`
	SemanaPublicada string       `json:"semana_publicada,omitempty"`
	SemanaCompleta  []Dia        `json:"semana_completa,omitempty"`
	NotaDeLaPagina  string       `json:"nota_de_la_pagina,omitempty"`
	TextoCrudo      string       `json:"texto_crudo,omitempty"`
	Advertencias    []string     `json:"advertencias,omitempty"`
	Fuente          string       `json:"fuente"`
	ConsultadoEn    string       `json:"consultado_en,omitempty"`
}

// Service consulta y cachea el menú.
type Service struct {
	HTTP *httpx.Client
	Now  func() time.Time // inyectable para pruebas
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Parse interpreta la tabla del menú. Es deliberadamente tolerante:
// celdas vacías se omiten y filas ajenas a la tabla se ignoran.
func Parse(body []byte) (*Semana, error) {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil, err
	}
	doc.Find("br").ReplaceWithHtml(" ")

	sem := &Semana{}
	var headers []string
	var start, end time.Time
	haveRange := false
	finished := false

	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		if finished {
			return
		}
		cells := tr.ChildrenFiltered("td, th")
		n := cells.Length()
		if n == 0 {
			return
		}
		texts := make([]string, n)
		spans := make([]int, n) // colspan de cada celda (una celda puede ocupar varias columnas)
		cells.Each(func(i int, c *goquery.Selection) {
			texts[i] = textutil.Clean(c.Text())
			spans[i] = 1
			if v, ok := c.Attr("colspan"); ok {
				if k, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && k > 1 {
					spans[i] = k
				}
			}
		})

		// Rango de fechas de la semana (en el encabezado de la tabla).
		if !haveRange {
			for _, t := range texts {
				if len(t) > 500 {
					continue
				}
				if s, e, ok := parseRange(textutil.Fold(t)); ok {
					start, end, haveRange = s, e, true
					sem.Encabezado = t
					break
				}
			}
		}

		// Fila de títulos: Día | Sopa | Arroz | ...
		if headers == nil {
			if n >= 3 && textutil.Fold(texts[0]) == "dia" {
				headers = texts
			}
			return
		}

		// Filas de días: "Lunes 30" | ...
		first := strings.Fields(textutil.Fold(texts[0]))
		wd, isDay := time.Sunday, false
		if len(first) > 0 && len(texts[0]) <= 40 {
			wd, isDay = weekdays[first[0]]
		}
		if !isDay {
			if len(sem.Dias) > 0 {
				finished = true // terminó la tabla
			}
			return
		}
		d := Dia{Dia: texts[0], weekday: wd}
		if len(first) > 1 {
			if v, err := strconv.Atoi(first[1]); err == nil {
				d.num = v
			}
		}
		// Se avanza por columnas reales: una celda con colspan=2 (p. ej.
		// "Arroz con pollo" ocupando Arroz y Carne) cubre dos encabezados.
		col := spans[0]
		for i := 1; i < n; i++ {
			if texts[i] != "" && col < len(headers) {
				end := col + spans[i]
				if end > len(headers) {
					end = len(headers)
				}
				d.Menu = append(d.Menu, Componente{
					Componente: strings.Join(headers[col:end], " / "),
					Plato:      texts[i],
				})
			}
			col += spans[i]
		}
		sem.Dias = append(sem.Dias, d)
	})

	if headers == nil || len(sem.Dias) == 0 {
		return nil, errNoTable
	}

	if haveRange {
		sem.Desde, sem.Hasta = start.Format(dateFmt), end.Format(dateFmt)
		for i := range sem.Dias {
			for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
				if d.Day() == sem.Dias[i].num && d.Weekday() == sem.Dias[i].weekday {
					sem.Dias[i].Fecha = d.Format(dateFmt)
					break
				}
			}
		}
	}
	return sem, nil
}

func parseRange(folded string) (start, end time.Time, ok bool) {
	m := rangeRe.FindStringSubmatch(folded)
	if m == nil {
		return
	}
	d1, _ := strconv.Atoi(m[1])
	d2, _ := strconv.Atoi(m[3])
	m1, ok1 := months[m[2]]
	m2, ok2 := months[m[4]]
	year, _ := strconv.Atoi(m[5])
	if !ok1 || !ok2 || year == 0 {
		return
	}
	ys := year
	if m1 > m2 { // semana que cruza de diciembre a enero
		ys = year - 1
	}
	start = time.Date(ys, m1, d1, 0, 0, 0, 0, textutil.Bogota)
	end = time.Date(year, m2, d2, 0, 0, 0, 0, textutil.Bogota)
	if end.Before(start) || end.Sub(start) > 14*24*time.Hour {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

type target struct {
	date    time.Time
	hasDate bool
	wd      time.Weekday
	hasWD   bool
	label   string
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.In(textutil.Bogota).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, textutil.Bogota)
}

func resolveTarget(fecha string, now time.Time) (target, error) {
	today := startOfDay(now)
	f := textutil.Fold(fecha)
	switch f {
	case "", "hoy":
		return target{date: today, hasDate: true, label: "hoy"}, nil
	case "manana":
		return target{date: today.AddDate(0, 0, 1), hasDate: true, label: "mañana"}, nil
	case "pasado manana":
		return target{date: today.AddDate(0, 0, 2), hasDate: true, label: "pasado mañana"}, nil
	}
	if wd, ok := weekdays[f]; ok {
		return target{wd: wd, hasWD: true, label: f}, nil
	}
	if t, err := time.ParseInLocation(dateFmt, strings.TrimSpace(fecha), textutil.Bogota); err == nil {
		return target{date: t, hasDate: true, label: t.Format(dateFmt)}, nil
	}
	return target{}, fmt.Errorf("fecha no válida %q: usa 'hoy', 'mañana', un día de la semana (p. ej. 'lunes') o AAAA-MM-DD", fecha)
}

func pick(sem *Semana, t target) *Dia {
	for i := range sem.Dias {
		d := &sem.Dias[i]
		if t.hasWD && d.weekday == t.wd {
			return d
		}
		if t.hasDate && d.Fecha != "" && d.Fecha == t.date.Format(dateFmt) {
			return d
		}
	}
	// Si no se pudieron deducir fechas, se cae al nombre del día.
	if t.hasDate && !sem.tieneFechas() {
		for i := range sem.Dias {
			if sem.Dias[i].weekday == t.date.Weekday() {
				return &sem.Dias[i]
			}
		}
	}
	return nil
}

// Menu responde la consulta de la herramienta.
func (s *Service) Menu(ctx context.Context, fecha string) (Output, error) {
	out := Output{Fuente: Fuente}

	t, err := resolveTarget(fecha, s.now())
	if err != nil {
		return out, err
	}

	body, at, stale, err := s.HTTP.Fetch(ctx, Fuente, cacheTTL)
	if err != nil {
		return out, fmt.Errorf("no pude consultar la página del restaurante: %w", err)
	}
	out.ConsultadoEn = at.In(textutil.Bogota).Format(time.RFC3339)
	if stale {
		out.Advertencias = append(out.Advertencias,
			"No pude actualizar la página; estos datos son de una consulta anterior.")
	}

	out.Novedades = ParseNovedades(body)
	out.Imagenes = imagenesDePagina(body)
	sem, perr := Parse(body)
	if perr != nil {
		out.Advertencias = append(out.Advertencias,
			"No encontré una tabla de menú publicada (la página puede mostrar solo avisos o afiches). Revisa las novedades y comparte con el usuario los enlaces de los afiches: no puedo leer imágenes sin OCR ni visión, así que no adivines su contenido.")
		out.TextoCrudo = rawMenuText(body)
		return out, nil
	}

	out.NotaDeLaPagina = sem.Encabezado
	if sem.Desde != "" {
		out.SemanaPublicada = sem.Desde + " a " + sem.Hasta
	}
	if strings.Contains(textutil.Fold(sem.Encabezado), "sujeto a cambios") {
		out.Advertencias = append(out.Advertencias, "La universidad indica que el menú está sujeto a cambios.")
	}

	d := pick(sem, t)
	if d == nil {
		semana := "(no pude determinar el rango)"
		if sem.Desde != "" {
			semana = sem.Desde + " a " + sem.Hasta
		}
		out.Advertencias = append(out.Advertencias,
			fmt.Sprintf("No hay menú publicado para %s. La página publica la semana %s.", t.label, semana))
		out.SemanaCompleta = sem.Dias
		if t.hasDate {
			out.FechaConsultada = t.date.Format(dateFmt)
		}
		return out, nil
	}

	out.Dia = d.Dia
	out.Menu = d.Menu
	switch {
	case d.Fecha != "":
		out.FechaConsultada = d.Fecha
	case t.hasDate:
		out.FechaConsultada = t.date.Format(dateFmt)
		out.Advertencias = append(out.Advertencias,
			"No pude confirmar la fecha exacta del menú; lo emparejé por el nombre del día.")
	}
	return out, nil
}

// imagenesDePagina saca los afiches e imágenes grandes del contenido principal
// (no la plantilla ni las redes sociales).
func imagenesDePagina(body []byte) []pagina.Imagen {
	doc, err := httpx.Doc(body)
	if err != nil {
		return nil
	}
	base, _ := url.Parse(Fuente)
	root := doc.Find("div.item-page").First()
	if root.Length() == 0 {
		root = doc.Find("body").First()
	}
	if root.Length() == 0 {
		return nil
	}
	// Las miniaturas de K2 repiten las novedades que ya se listan aparte.
	todas := pagina.ImagenesEn(root, base)
	var out []pagina.Imagen
	for _, im := range todas {
		if !strings.Contains(im.URL, "/media/k2/items/cache/") {
			out = append(out, im)
		}
	}
	return out
}

// rawMenuText es el plan B: el texto de la tabla que parece del menú.
func rawMenuText(body []byte) string {
	doc, err := httpx.Doc(body)
	if err != nil {
		return ""
	}
	best := ""
	doc.Find("table").Each(func(_ int, tb *goquery.Selection) {
		txt := textutil.Clean(tb.Text())
		f := textutil.Fold(txt)
		if !strings.Contains(f, "sopa") || !strings.Contains(f, "arroz") {
			return
		}
		if best == "" || len(txt) < len(best) {
			best = txt
		}
	})
	return textutil.Truncate(best, 3000)
}

// String es la respuesta que ve el agente: texto compacto (gasta pocos tokens).
func (o Output) String() string {
	var b strings.Builder
	switch {
	case len(o.Menu) > 0:
		fmt.Fprintf(&b, "Almuerzo del Restaurante Universitario, %s", o.Dia)
		if o.FechaConsultada != "" {
			fmt.Fprintf(&b, " (%s)", o.FechaConsultada)
		}
		b.WriteString(":\n")
		for _, c := range o.Menu {
			fmt.Fprintf(&b, "- %s: %s\n", c.Componente, c.Plato)
		}
	case len(o.SemanaCompleta) > 0:
		b.WriteString("Menú de la semana publicada:\n")
		for _, d := range o.SemanaCompleta {
			parts := make([]string, 0, len(d.Menu))
			for _, c := range d.Menu {
				parts = append(parts, c.Componente+" "+c.Plato)
			}
			fmt.Fprintf(&b, "- %s", d.Dia)
			if d.Fecha != "" {
				fmt.Fprintf(&b, " (%s)", d.Fecha)
			}
			fmt.Fprintf(&b, ": %s\n", strings.Join(parts, "; "))
		}
	case o.TextoCrudo != "":
		b.WriteString("Texto de la tabla del menú (no pude estructurarlo):\n" + o.TextoCrudo + "\n")
	}
	if o.SemanaPublicada != "" {
		fmt.Fprintf(&b, "Semana publicada: %s\n", o.SemanaPublicada)
	}
	for _, w := range o.Advertencias {
		b.WriteString("Aviso: " + w + "\n")
	}
	if len(o.Novedades) > 0 {
		b.WriteString("Novedades publicadas en la página (pueden ser antiguas; revisa el título):\n")
		for _, n := range o.Novedades {
			fmt.Fprintf(&b, "- %s", n.Titulo)
			if n.Resumen != "" {
				fmt.Fprintf(&b, ": %s", n.Resumen)
			}
			if n.URL != "" {
				fmt.Fprintf(&b, " (%s)", n.URL)
			}
			b.WriteString("\n")
		}
	}
	if len(o.Imagenes) > 0 {
		b.WriteString("Afiches/imágenes de la página (enlaces para que el usuario los abra; sin OCR, el modelo solo los ve si tiene visión y usa imagen_leer):\n")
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
	fmt.Fprintf(&b, "Fuente: %s", o.Fuente)
	if o.ConsultadoEn != "" {
		fmt.Fprintf(&b, " (consultado %s)", o.ConsultadoEn)
	}
	return b.String()
}
