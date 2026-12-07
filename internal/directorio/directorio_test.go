package directorio

import (
	"os"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
)

// Los archivos de testdata/ son HTML REAL descargado con
//   univalle-mcp --probe "<url>" --save archivo.html
// (los buscar-*.html llegaron en Latin-1 y se convirtieron a UTF-8).

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Skipf("falta testdata/%s", name)
	}
	return b
}

func TestFichaPersonaReal(t *testing.T) {
	title, campos := ParseDetail(fixture(t, "ficha.html"))
	if title != "XIMENA CASTRO FLOREZ" {
		t.Errorf("título: %q", title)
	}
	if len(campos) != 3 {
		t.Fatalf("esperaba 3 campos, obtuve %d: %+v", len(campos), campos)
	}
	if campos[0].Valor != "DEPARTAMENTO DE MEDICINA FAMILIAR · DOCENTE" {
		t.Errorf("cargo: %q", campos[0].Valor)
	}
}

func TestFichaDependenciaReal(t *testing.T) {
	title, campos := ParseDetail(fixture(t, "dependencia-paso3.html"))
	if !strings.HasPrefix(title, "ASISTENCIA ADMINISTRATIVA EIEE") {
		t.Errorf("título: %q", title)
	}
	if len(campos) != 5 {
		t.Fatalf("esperaba 5 campos (4 + personal adjunto), obtuve %d: %+v", len(campos), campos)
	}
	if campos[1].Etiqueta != "Extensión" || campos[1].Valor != "3212100 Ext 2320" {
		t.Errorf("extensión: %+v", campos[1])
	}
	last := campos[len(campos)-1]
	if last.Etiqueta != "Personal adjunto" || !strings.Contains(last.Valor, "LUIS HELMER SOLARTE ARCINIEGAS (TECNICO)") {
		t.Errorf("personal adjunto: %+v", last)
	}
}

func TestUrgenciasReal(t *testing.T) {
	doc, err := httpx.Doc(fixture(t, "urgencias.html"))
	if err != nil {
		t.Fatal(err)
	}
	rows := ParseRows(doc)
	if len(rows) != 10 {
		t.Fatalf("esperaba 10 filas, obtuve %d: %v", len(rows), rows)
	}
	for _, r := range rows {
		for _, c := range r {
			if strings.HasPrefix(c, "·") || strings.HasSuffix(c, "·") || strings.Contains(c, "· ·") {
				t.Errorf("separador colgante en %q", c)
			}
		}
	}
	if got := rows[3][1]; got != "3212100 Ext 2140 · 3212100 Ext 2443 · 3315818 · 3397217" {
		t.Errorf("central de radio: %q", got)
	}
	if got := rows[2][1]; got != "3212100 Ext 2363" {
		t.Errorf("salud ocupacional: %q", got)
	}
}

func TestBuscadorSitioReal(t *testing.T) {
	hits, total := parseSearch(fixture(t, "buscar-castro.html"))
	if total != 22 || len(hits) != 10 {
		t.Fatalf("castro: total=%d hits=%d", total, len(hits))
	}
	for _, h := range hits {
		if h.Kind != Persona {
			t.Errorf("debería ser persona: %+v", h)
		}
	}
	if hits[1].Name != "ANDREA CECILIA NIÑO CASTRO" {
		t.Errorf("segundo resultado: %q", hits[1].Name)
	}

	hits, total = parseSearch(fixture(t, "buscar-medicina.html"))
	if total != 7 || len(hits) != 7 {
		t.Fatalf("medicina: total=%d hits=%d", total, len(hits))
	}
	for _, h := range hits {
		if h.Kind != Dependencia {
			t.Errorf("debería ser dependencia: %+v", h)
		}
	}
}

// El buscador del sitio también devuelve edificios (visto con la consulta "agora":
// el sitio informó 3 resultados y antes solo se reconocía 1).
func TestBuscadorIncluyeEdificios(t *testing.T) {
	const page = `<html><body>Se encontraron 3 resultados relacionados
<a href="index.php?accion=Dependencias&paso=4&depend=2498">PORTERIA AGORA - SECCION DE SEGURIDAD Y VIGILANCIA</a>
<a href="index.php?accion=Edificios&edif=91&paso=3">A1 - AGORA</a>
<a href="index.php?accion=Edificios&edif=62&paso=3">998 - FUNDACION GENERAL DE APOYO - AUDITORIO AGORA</a>
</body></html>`
	hits, total := parseSearch([]byte(page))
	if total != 3 || len(hits) != 3 {
		t.Fatalf("total=%d hits=%d", total, len(hits))
	}
	kinds := map[Kind]int{}
	for _, h := range hits {
		kinds[h.Kind]++
	}
	if kinds[Dependencia] != 1 || kinds[Edificio] != 2 {
		t.Errorf("tipos: %v", kinds)
	}
}

func TestSearch(t *testing.T) {
	entries := []Entry{
		{Kind: Persona, Name: "XIMENA CASTRO FLOREZ"},
		{Kind: Persona, Name: "XIMENA DOSMAN GRISALES"},
		{Kind: Persona, Name: "XIOMARA NARANJO TORRES"},
	}
	prepare(entries)
	if got := len(search(entries, "castro")); got != 1 {
		t.Errorf("castro: %d", got)
	}
	if got := len(search(entries, "ximena")); got != 2 {
		t.Errorf("ximena: %d", got)
	}
	if got := len(search(entries, "flórez castro")); got != 1 {
		t.Errorf("flórez castro: %d", got)
	}
	if got := len(search(entries, "   ")); got != 0 {
		t.Errorf("consulta vacía: %d", got)
	}
}

func TestResolve(t *testing.T) {
	base := Base + "?accion=Personal&paso=3A&inicial=X"
	canon, q, ok := resolve(base, "index.php?accion=Personal&paso=4&id=3740")
	if !ok || q.Get("id") != "3740" || q.Get("paso") != "4" {
		t.Fatalf("resolve falló: %q %v %v", canon, q, ok)
	}
	if _, _, ok := resolve(base, "https://example.com/x"); ok {
		t.Error("debería rechazar dominios externos")
	}
	if _, _, ok := resolve(base, "mailto:a@b.c"); ok {
		t.Error("debería rechazar mailto")
	}
	_, q, ok = resolve(base, "index.php?accion=Edificios&paso=2&sede= 12")
	if !ok || q.Get("sede") != "12" {
		t.Errorf("sede con espacio: %q ok=%v", q.Get("sede"), ok)
	}
}

func TestLongestToken(t *testing.T) {
	if got := longestToken([]string{"de", "castro", "luis"}); got != "castro" {
		t.Errorf("longestToken: %q", got)
	}
}

func TestSoloUrgencia(t *testing.T) {
	for q, want := range map[string]bool{
		"urgencias": true, "llamadas urgentes": true, "numeros de emergencia": true,
		"telefonos": false, "castro": false, "": false,
	} {
		if got := soloUrgencia(q); got != want {
			t.Errorf("soloUrgencia(%q) = %v, esperaba %v", q, got, want)
		}
	}
}

func TestOutputString(t *testing.T) {
	out := Output{
		Consulta: "castro", Total: 22,
		Resultados: []Resultado{{
			Tipo: "persona", Nombre: "ADRIANA AGUILERA CASTRO", Fuente: "https://x/1",
			Datos: []Campo{{Etiqueta: "Correo electrónico", Valor: "a@b.co"}},
		}},
		Otras:        []string{"DIEGO GARZON CASTRO (persona)"},
		Advertencias: []string{"hay más"},
		ConsultadoEn: "2026-12-03T13:48:48-05:00",
	}
	s := out.String()
	for _, want := range []string{"22 coincidencia(s)", "detalle de las primeras 1", "1. ADRIANA AGUILERA CASTRO [persona]",
		"Correo electrónico: a@b.co", "Otras coincidencias sin detalle (1)", "- hay más"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en:\n%s", want, s)
		}
	}
}
