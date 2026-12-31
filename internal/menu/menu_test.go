package menu

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

// Fixture RECONSTRUIDO a partir de lo observado en la página (no es el HTML
// real). Reemplázalo por uno real:  univalle-mcp --probe <url> --save fixture.html
const fixture = `<html><body><table><tr><td>
<table>
<tr><td colspan="7">¡Bienvenidos al Restaurante Universitario!<br>Horario de atención<br>11:30 a. m. a 2:00 p. m.</td></tr>
<tr><td colspan="7"><b>Lunes 30 de noviembre al 04 de Diciembre de 2026</b><br><b>(Menú sujeto a cambios)</b></td></tr>
<tr><td><b>Día</b></td><td><b>Sopa</b></td><td><b>Arroz</b></td><td><b>Carne</b></td><td><b>Principio</b></td><td><b>Ensalada</b></td><td><b>Jugo</b></td></tr>
<tr><td><b>Lunes 30</b></td><td>De Huevo</td><td>Blanco</td><td>Churrasquito</td><td>Papa al Perejil</td><td>Mixta</td><td>Naranja</td></tr>
<tr><td><b>Martes 01</b></td><td>De Cuchuco</td><td colspan="2">Arroz con pollo</td><td>Maduro al horno</td><td>Tomate campestre</td><td>Mora</td></tr>
<tr><td><b>Miercoles 02</b></td><td>De Lentejas</td><td>Blanco</td><td>Pescado</td><td>Pastas con mayonesa</td><td>Repollo y zanahoria</td><td>Maracuya</td></tr>
</table></td></tr></table></body></html>`

func TestParse(t *testing.T) {
	sem, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(sem.Dias) != 3 {
		t.Fatalf("esperaba 3 días, obtuve %d", len(sem.Dias))
	}
	if sem.Desde != "2026-11-30" || sem.Hasta != "2026-12-04" {
		t.Errorf("rango incorrecto: %s a %s", sem.Desde, sem.Hasta)
	}
	if sem.Dias[0].Fecha != "2026-11-30" || sem.Dias[1].Fecha != "2026-12-01" || sem.Dias[2].Fecha != "2026-12-02" {
		t.Errorf("fechas incorrectas: %+v", sem.Dias)
	}
	if got := len(sem.Dias[1].Menu); got != 5 { // el martes junta arroz y carne en una celda
		t.Errorf("martes: esperaba 5 componentes, obtuve %d", got)
	}
	if c := sem.Dias[1].Menu[1]; c.Componente != "Arroz / Carne" || c.Plato != "Arroz con pollo" {
		t.Errorf("martes (colspan): %+v", c)
	}
	if c := sem.Dias[1].Menu[4]; c.Componente != "Jugo" || c.Plato != "Mora" {
		t.Errorf("martes, jugo: %+v", c)
	}
	if sem.Dias[2].Menu[0].Plato != "De Lentejas" {
		t.Errorf("sopa del miércoles: %q", sem.Dias[2].Menu[0].Plato)
	}
}

func TestPick(t *testing.T) {
	sem, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, textutil.Bogota)

	tg, err := resolveTarget("", now)
	if err != nil {
		t.Fatal(err)
	}
	if d := pick(sem, tg); d == nil || d.Dia != "Miercoles 02" {
		t.Errorf("hoy debería ser Miercoles 02, obtuve %+v", d)
	}

	tg, _ = resolveTarget("lunes", now)
	if d := pick(sem, tg); d == nil || d.Fecha != "2026-11-30" {
		t.Errorf("'lunes' debería ser 2026-11-30, obtuve %+v", d)
	}

	tg, _ = resolveTarget("2026-12-07", now)
	if d := pick(sem, tg); d != nil {
		t.Errorf("no debería haber menú el 2026-12-07, obtuve %+v", d)
	}

	if _, err := resolveTarget("cuando sea", now); err == nil {
		t.Error("esperaba error por fecha inválida")
	}
}

// Prueba contra el HTML REAL descargado con --probe --save (semana 30 nov - 04 dic 2026).
func TestParseHTMLReal(t *testing.T) {
	body, err := os.ReadFile("testdata/menu.html")
	if err != nil {
		t.Skip("falta testdata/menu.html")
	}
	sem, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(sem.Dias) != 5 || sem.Desde != "2026-11-30" || sem.Hasta != "2026-12-04" {
		t.Fatalf("semana: %d días, %s a %s", len(sem.Dias), sem.Desde, sem.Hasta)
	}
	for _, d := range sem.Dias {
		last := d.Menu[len(d.Menu)-1]
		if last.Componente != "Jugo" {
			t.Errorf("%s: el último componente debería ser Jugo, es %+v", d.Dia, last)
		}
	}
	mar := sem.Dias[1]
	if mar.Menu[1].Componente != "Arroz / Carne" || mar.Menu[1].Plato != "Arroz con pollo" {
		t.Errorf("martes: %+v", mar.Menu)
	}
}

func TestImagenesDePagina(t *testing.T) {
	const page = `<html><body><div class="item-page">
<img src="/images/Restaurante/bienvenida.png" width="739" height="379" alt="">
<img src="/images/Restaurante/Fechas_finalizacion.png" width="481" height="641" alt="">
<img src="/images/Restaurante/Botn compra.png" alt="">
</div></body></html>`
	ims := imagenesDePagina([]byte(page))
	if len(ims) != 2 {
		t.Fatalf("imágenes = %+v, esperaba 2 afiches", ims)
	}
	if !strings.Contains(ims[1].URL, "Fechas_finalizacion") {
		t.Errorf("no conservó el afiche: %+v", ims)
	}
	if ims[1].URL != "https://vicebienestar.univalle.edu.co/images/Restaurante/Fechas_finalizacion.png" {
		t.Errorf("URL mal resuelta: %s", ims[1].URL)
	}
	if ims[1].Ancho != 481 || ims[1].Alto != 641 {
		t.Errorf("dimensiones: %+v", ims[1])
	}
	out := Output{Advertencias: []string{"sin tabla"}, Imagenes: ims, Fuente: Fuente}
	for _, want := range []string{"imagen_leer", "sin OCR", "usuario", "Abrir: " + ims[1].URL} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en String:\n%s", want, out.String())
		}
	}
}

func TestOutputString(t *testing.T) {
	sem, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	d := pick(sem, target{date: time.Date(2026, 12, 2, 0, 0, 0, 0, textutil.Bogota), hasDate: true})
	if d == nil {
		t.Fatal("no encontré el miércoles")
	}
	txt := Output{Dia: d.Dia, FechaConsultada: d.Fecha, Menu: d.Menu, Fuente: Fuente}.String()
	for _, want := range []string{"Miercoles 02 (2026-12-02)", "- Sopa: De Lentejas", "- Jugo: Maracuya", "Fuente: " + Fuente} {
		if !strings.Contains(txt, want) {
			t.Errorf("falta %q en:\n%s", want, txt)
		}
	}
}
