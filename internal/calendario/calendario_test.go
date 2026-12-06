package calendario

import (
	"os"
	"strings"
	"testing"
)

// Fixture RECONSTRUIDO a partir de lo observado en la página (no es el HTML
// real). Reemplázalo por uno real:
//
//	univalle-mcp --probe https://secretariageneral.univalle.edu.co/ca-resoluciones --save internal/calendario/testdata/lista.html
const fixtureLista = `<html><body><div class="item-page">
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA202/view?usp=sharing">RESOLUCIÓN No.202</a> <strong>Noviembre 5 de 2026</strong><a href="/%20 https:/drive.google.com/file/d/ZZZZZZZZZZZZ/view?usp=sharing">/%20 https:/drive.google.com/file/d/ZZZZZZZZZZZZ/view?usp=sharing</a>“Por la cual se modifica la <a href="https://drive.google.com/file/d/AAAAAAAAAA081/view">Resolución del Consejo Académico No. 081 del 7 de mayo de 2026</a>, con la cual se definió el calendario de actividades para los programas académicos de pregrado que se ofrecen en la Sede Cali correspondiente al segundo período Académico de 2026”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA203/view?usp=sharing">RESOLUCIÓN No.203</a> <strong>Noviembre 5 de 2026</strong>“Por la cual se establece el calendario de actividades para el proceso de reingreso y traslado de los programas de pregrado de la Sede Cali, correspondiente al primer período académico de 2027”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA187/view?usp=sharing">RESOLUCIÓN No.187</a> <strong>Octubre 8 de 2026</strong>“Por la cual se modifica la oferta de cupos de un programa académico”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA185/view?usp=sharing">RESOLUCIÓN No.185</a> <strong>Octubre 1 de 2026</strong>“Por la cual se deroga la Resolución del Consejo Académico No. 160 del 10 de septiembre de 2026 y se establece el Calendario Académico del programa Colombia Creativa”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA162/view?usp=sharing">RESOLUCIÓN No.162</a> <strong>Septiembre 10 de 2026</strong>“Por la cual se modifica la Resolución del Consejo Académico No. 081 del 7 de mayo de 2026, calendario de actividades para los programas académicos de pregrado que se ofrecen en la Sede Cali correspondiente al segundo período Académico de 2026”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA160/view?usp=sharing">RESOLUCIÓN No.160</a> <strong>Septiembre 10 de 2026</strong>“Por la cual se establece el calendario de actividades del programa Colombia Creativa 2026”.</p>
<hr>
<p><a href="https://drive.google.com/file/d/AAAAAAAAAA081/view?usp=sharing">RESOLUCIÓN No.081</a> <strong>Mayo 7 de 2026</strong>“Por la cual se define el calendario de actividades para los programas académicos de pregrado que se ofrecen en la Sede Cali correspondiente al segundo período Académico de 2026”. Modificada por la <a href="https://drive.google.com/file/d/AAAAAAAAAA202/view?usp=sharing">https://drive.google.com/file/d/AAAAAAAAAA202/view?usp=sharing</a><a href="https://drive.google.com/file/d/AAAAAAAAAA202/view?usp=sharing">resolución del Consejo Académico No.202 del 5 de noviembre de 2026.</a></p>
</div></body></html>`

func familias(t *testing.T, q string) []Familia {
	t.Helper()
	rs, err := ParseLista([]byte(fixtureLista))
	if err != nil {
		t.Fatal(err)
	}
	return indexar(rs).familias(q, 5)
}

func TestParseLista(t *testing.T) {
	rs, err := ParseLista([]byte(fixtureLista))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 7 {
		t.Fatalf("esperaba 7 resoluciones, obtuve %d", len(rs))
	}
	r := rs[0]
	if r.Clave != (ref{202, 2026}) || r.Fecha.Format("2006-01-02") != "2026-11-05" {
		t.Errorf("primera: %+v", r)
	}
	if len(r.modifica) != 1 || r.modifica[0] != (ref{81, 2026}) {
		t.Errorf("202 debería modificar la 081: %+v", r.modifica)
	}
	if !strings.HasPrefix(r.URL, "https://drive.google.com/file/d/AAAAAAAAAA202") {
		t.Errorf("url: %q", r.URL)
	}
	if esCalendario(rs[2]) {
		t.Errorf("la 187 (oferta) no es un calendario: %q", rs[2].Titulo)
	}
	base := rs[6]
	if len(base.modificadaPor) != 1 || base.modificadaPor[0] != (ref{202, 2026}) {
		t.Errorf("081 modificada por: %+v", base.modificadaPor)
	}
}

func TestFamiliaCali(t *testing.T) {
	fs := familias(t, "matrícula cali 2026")
	if len(fs) != 1 || fs[0].Raiz.Clave.Num != 81 {
		t.Fatalf("familias: %+v", fs)
	}
	mods := fs[0].Mods
	if len(mods) != 2 || mods[0].Clave.Num != 162 || mods[1].Clave.Num != 202 {
		t.Errorf("modificaciones (cronológicas): %+v", mods)
	}
}

func TestReingreso(t *testing.T) {
	fs := familias(t, "reingreso 2027")
	if len(fs) != 1 || fs[0].Raiz.Clave.Num != 203 {
		t.Fatalf("familias: %+v", fs)
	}
}

func TestDerogada(t *testing.T) {
	fs := familias(t, "colombia")
	if len(fs) != 1 || fs[0].Raiz.Clave.Num != 185 {
		t.Fatalf("la 160 está derogada por la 185: %+v", fs)
	}
}

func TestSinConsulta(t *testing.T) {
	if fs := familias(t, ""); len(fs) < 3 {
		t.Errorf("sin consulta debería listar los calendarios recientes: %d", len(fs))
	}
}

func TestResolucionExacta(t *testing.T) {
	b, err := os.ReadFile("testdata/lista.html")
	if err != nil {
		t.Skip("falta testdata/lista.html")
	}
	rs, err := ParseLista(b)
	if err != nil {
		t.Fatal(err)
	}
	want, ok := refBuscada("RESOLUCIÓN No. 261 Diciembre 17 de 2020")
	if !ok || want != (ref{261, 2020}) {
		t.Fatalf("refBuscada: %+v, %v", want, ok)
	}
	if _, ok := refBuscada("matrícula cali 2026"); ok {
		t.Error("una consulta normal no debe tomarse como resolución exacta")
	}
	r := buscarRef(rs, want)
	if r == nil {
		t.Fatal("no encontré la Resolución 261 de 2020")
	}
	if !strings.Contains(r.Titulo, "práctica clínica") {
		t.Errorf("título: %q", r.Titulo)
	}
	if notas := strings.Join(r.Notas, " "); !strings.Contains(notas, "117 de 2021") {
		t.Errorf("faltan las notas de la lista: %q", notas)
	}
	s := Output{Consulta: "261 de 2020", Exacta: true, Familias: []Familia{{Raiz: r}}, Fuente: Fuente}.String()
	for _, w := range []string{"Resolución del Consejo Académico", "práctica clínica", "Res.117 de 2021"} {
		if !strings.Contains(s, w) {
			t.Errorf("falta %q en:\n%s", w, s)
		}
	}
}

func TestRecortarExtremos(t *testing.T) {
	s := strings.Repeat("a", maxCharsExacta+2000) + "NOTA FINAL"
	got := recortarExtremos(s, maxCharsExacta)
	if len([]rune(got)) >= len([]rune(s)) {
		t.Error("no recortó")
	}
	if !strings.Contains(got, "NOTA FINAL") {
		t.Error("perdió el final (donde van las notas)")
	}
}

func TestString(t *testing.T) {
	fs := familias(t, "cali 2026")
	s := Output{Consulta: "cali 2026", Familias: fs, Fuente: Fuente}.String()
	for _, want := range []string{"Resolución 081 del 2026-05-07", "Modificada por Resolución 202 del 2026-11-05", "prevalecen"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en:\n%s", want, s)
		}
	}
}
