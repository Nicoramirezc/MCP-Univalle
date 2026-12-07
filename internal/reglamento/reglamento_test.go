package reglamento

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
)

// Texto RECONSTRUIDO (no es el reglamento real) para probar la división y la búsqueda.
func textoDemo() string {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "ARTÍCULO %d. Disposición número %d del reglamento estudiantil que regula un tema distinto cada vez.\n", i, i)
	}
	b.WriteString("ARTÍCULO 11. La cancelación de asignaturas se podrá solicitar dentro de las fechas fijadas por el calendario académico.\n")
	b.WriteString("ARTÍCULO 12. La pérdida de la calidad de estudiante ocurre cuando se cumplen las causales de este reglamento.\n")
	return b.String()
}

func TestDividirYBuscar(t *testing.T) {
	ts := dividir(textoDemo())
	if len(ts) != 12 || ts[10].Etiqueta != "Artículo 11" {
		t.Fatalf("trozos = %d (%v)", len(ts), ts[len(ts)-1].Etiqueta)
	}
	r := buscar(ts, tokens("¿Cómo cancelo una asignatura? cancelación"), 3, "")
	if len(r) == 0 || r[0].Etiqueta != "Artículo 11" {
		t.Errorf("resultado: %+v", r)
	}
	r = buscar(ts, tokens("pérdida calidad estudiante"), 1, "")
	if len(r) != 1 || r[0].Etiqueta != "Artículo 12" {
		t.Errorf("resultado: %+v", r)
	}
}

func TestFragmentosSinArticulos(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&b, "Línea de texto número %d sin encabezados de artículo en este documento.\n", i)
	}
	ts := dividir(b.String())
	if len(ts) < 3 || !strings.HasPrefix(ts[0].Etiqueta, "Fragmento") {
		t.Errorf("fragmentos: %d", len(ts))
	}
}

func TestEncabezadosRojosDelPDF(t *testing.T) {
	// El PDF compilado parte los encabezados y el OCR confunde 11 con "l lo".
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "ARTÍCULO %d. Disposición %d del reglamento estudiantil.\n", i, i)
	}
	b.WriteString("ARTÍCULO l lo. Los representantes estudiantiles no podrán tener vínculo laboral con la Universidad.\n")
	b.WriteString("A\nRTÍCULO 12o. La Institución reconocerá la existencia de un Consejo Estudiantil de la Universidad.\n")
	b.WriteString("ARTÍCULO 96o. No serán considerados para efectos de asignación de estímulos los estudiantes que:\n")
	ts := dividir(b.String())
	var nums []string
	for _, x := range ts {
		nums = append(nums, x.Etiqueta)
	}
	want := []string{"Artículo 11", "Artículo 12", "Artículo 96"}
	for _, w := range want {
		found := false
		for _, n := range nums {
			if n == w {
				found = true
			}
		}
		if !found {
			t.Errorf("no detecté %q en %v", w, nums)
		}
	}
	r := buscar(ts, tokens("estímulos asignación estudiantes"), 1, "Artículo 96")
	if len(r) != 1 || r[0].Etiqueta != "Artículo 96" {
		t.Errorf("resultado: %+v", r)
	}
	if n := numeroArticulo("¿Qué dice el Artículo 96?"); n != "96" {
		t.Errorf("numeroArticulo = %q", n)
	}
	if n := numeroArticulo("art 59"); n != "59" {
		t.Errorf("numeroArticulo abreviado = %q", n)
	}
}

func TestEncabezadoCitadoNoReemplazaArticulo(t *testing.T) {
	// En el PDF real, el considerando cita "… del ARTÍCULO 18o. del Estatuto…"
	// antes de que empiecen los artículos. Ese texto no debe quedarse con la
	// etiqueta del artículo 18 real.
	var b strings.Builder
	b.WriteString("en especial las que le confiere el literal e) del\nARTÍCULO 18o. del Estatuto General de la Institución, y\nC O N S I D E R A N D O:\n")
	for i := 1; i <= 17; i++ {
		fmt.Fprintf(&b, "ARTÍCULO %d. Texto del artículo %d del reglamento estudiantil.\n", i, i)
	}
	b.WriteString("ARTÍCULO 18. Los estudiantes tienen derecho a la representación en los cuerpos colegiados de la Universidad.\n")
	for i := 19; i <= 25; i++ {
		fmt.Fprintf(&b, "ARTÍCULO %d. Texto del artículo %d del reglamento estudiantil.\n", i, i)
	}
	ts := dividir(b.String())
	n := 0
	for _, x := range ts {
		if x.Etiqueta == "Artículo 18" {
			n++
			if !strings.Contains(x.Texto, "representación en los cuerpos") {
				t.Errorf("se quedó el texto citado: %.90q", x.Texto)
			}
		}
	}
	if n != 1 {
		t.Errorf("artículo 18 aparece %d veces", n)
	}
}

func TestPaginaConTexto(t *testing.T) {
	const page = `<html><body><nav>menú</nav><div class="item-page">` +
		`<p>ARTÍCULO 1. Primera disposición del reglamento estudiantil de la universidad.</p>` +
		`<p>ARTÍCULO 2. Segunda disposición del reglamento estudiantil de la universidad.</p></div></body></html>`
	doc, err := httpx.Doc([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	txt := blockText(doc)
	if n := len(artRe.FindAllStringIndex(txt, -1)); n != 2 {
		t.Errorf("artículos detectados = %d en %q", n, txt)
	}
}

func TestEnlacesDocumento(t *testing.T) {
	const page = `<html><body><aside><a href="https://drive.google.com/file/d/AAAAAAAAAAAAAA/view">Miembros</a></aside>` +
		`<div class="item-page"><a href="/images/reglamento.pdf">Reglamento</a>` +
		`<a href="https://drive.google.com/file/d/BBBBBBBBBBBBBB/view">Descargar reglamento</a>` +
		`<a href="https://drive.google.com/file/d/CCCCCCCCCCCCCC/view">Otra cosa</a></div></body></html>`
	doc, _ := httpx.Doc([]byte(page))
	ls := enlacesDocumento(doc, URLPregrado)
	if len(ls) != 2 || !strings.HasSuffix(ls[0], "/images/reglamento.pdf") || !strings.Contains(ls[1], "BBBB") {
		t.Errorf("enlaces: %v", ls)
	}
}

func TestCombinar(t *testing.T) {
	base := documento{url: "compilado", trozos: conFold([]Trozo{
		{Etiqueta: "Artículo 1", Texto: "base uno"},
		{Etiqueta: "Artículo 2", Texto: "compilado dos"},
		{Etiqueta: "Artículo 4", Texto: "compilado cuatro"},
	})}
	mod := documento{url: "acuerdo", trozos: conFold([]Trozo{
		{Etiqueta: "Artículo 2", Texto: "modificado dos"},
		{Etiqueta: "Artículo 3", Texto: "nuevo tres"},
		{Etiqueta: "Fragmento 1", Texto: "anexo"},
	})}
	ts, origen := combinar([]documento{mod, base})
	if origen != "compilado" || len(ts) != 5 {
		t.Fatalf("origen=%q trozos=%d", origen, len(ts))
	}
	if ts[1].Texto != "compilado dos" || ts[1].Fuente != "compilado" {
		t.Errorf("el compilado debe ganar el artículo repetido: %+v", ts[1])
	}
	if ts[3].Etiqueta != "Artículo 3" || ts[3].Fuente != "acuerdo" {
		t.Errorf("falta el artículo nuevo: %+v", ts[3])
	}
}

func TestNivelInvalido(t *testing.T) {
	if n, ok := normNivel(""); n != "pregrado" || !ok {
		t.Errorf("vacío = %q %v", n, ok)
	}
	if n, ok := normNivel("posgrado"); n != "posgrado" || !ok {
		t.Errorf("posgrado = %q %v", n, ok)
	}
	if _, ok := normNivel("doctorado"); ok {
		t.Error("doctorado no es un nivel válido")
	}
}

func TestIDFPesaPalabraRara(t *testing.T) {
	ts := conFold([]Trozo{
		{Etiqueta: "Artículo 1", Texto: strings.Repeat("estudiante ", 20)},
		{Etiqueta: "Artículo 2", Texto: "El reintegro del estudiante."},
	})
	r := buscar(ts, tokens("estudiante reintegro"), 2, "")
	if len(r) != 2 || r[0].Etiqueta != "Artículo 2" {
		t.Errorf("orden = %+v", r)
	}
}

func TestLegible(t *testing.T) {
	if legible("ConsejoSuperiorACUERDONo.009Noviembre13de1997") {
		t.Error("texto sin espacios no es legible")
	}
	if !legible(strings.Repeat("palabra ", 100)) {
		t.Error("texto normal debe ser legible")
	}
}
