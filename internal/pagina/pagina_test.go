package pagina

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
)

func TestExtraer(t *testing.T) {
	body, err := os.ReadFile("testdata/pagina.html")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := httpx.Doc(body)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://www.univalle.edu.co/admisiones/index.html")
	d := Extraer(doc, base)

	if d.Titulo != "Admisiones | Universidad del Valle" {
		t.Errorf("título = %q", d.Titulo)
	}
	for _, esperado := range []string{"# Admisiones pregrado", "Consulta el calendario", "- Inscripciones abiertas", "Ingeniería de Sistemas | 40"} {
		if !strings.Contains(d.Texto, esperado) {
			t.Errorf("texto no contiene %q:\n%s", esperado, d.Texto)
		}
	}
	for _, ruido := range []string{"MenuRuido", "PieRuido", "facebook"} {
		if strings.Contains(d.Texto, ruido) {
			t.Errorf("texto conserva ruido %q:\n%s", ruido, d.Texto)
		}
	}
	if len(d.Enlaces) != 3 {
		t.Fatalf("enlaces = %v, esperaba 3 (calendario, programas, drive)", d.Enlaces)
	}
	if d.Enlaces[0].URL != "https://www.univalle.edu.co/admisiones/calendario" {
		t.Errorf("enlace relativo mal resuelto: %s", d.Enlaces[0].URL)
	}
	if d.Enlaces[1].URL != "https://www.univalle.edu.co/programas" {
		t.Errorf("enlace absoluto: %s", d.Enlaces[1].URL)
	}
	if !strings.HasPrefix(d.Enlaces[2].URL, "https://drive.google.com/file/d/") {
		t.Errorf("enlace de Drive: %s", d.Enlaces[2].URL)
	}
	if !strings.Contains(d.Datos, `"carrera":"sistemas"`) {
		t.Errorf("no rescató el JSON del script: %q", d.Datos)
	}
	if len(d.Imagenes) != 1 {
		t.Fatalf("imágenes = %+v, esperaba solo el afiche", d.Imagenes)
	}
	if d.Imagenes[0].URL != "https://www.univalle.edu.co/images/Restaurante/afiche.png" || d.Imagenes[0].Ancho != 481 || d.Imagenes[0].Alto != 641 {
		t.Errorf("afiche mal resuelto: %+v", d.Imagenes[0])
	}
	out := Output{URL: base.String(), Imagenes: d.Imagenes, ConsultadoEn: "2026-12-30T00:00:00-05:00"}.String()
	for _, want := range []string{"sin OCR", "usuario", "Abrir: " + d.Imagenes[0].URL} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if len(d.Avisos) != 0 {
		t.Errorf("avisos inesperados: %v", d.Avisos)
	}
}

func TestMarcarPaginas(t *testing.T) {
	out := Output{EsPDF: true, URL: "https://x/univalle.pdf", Paginas: 3, Texto: marcarPaginas([]string{"uno", "", "tres"}), ConsultadoEn: "2026-12-30T00:00:00-05:00"}
	s := out.String()
	for _, want := range []string{"(3 páginas)", "--- Página 1 de 3 ---\nuno", "--- Página 2 de 3 ---\n(sin texto en esta página)", "--- Página 3 de 3 ---\ntres"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en:\n%s", want, s)
		}
	}
}

func TestAvisoPaginaSinTexto(t *testing.T) {
	casos := []struct {
		nombre string
		html   string
		aviso  string
	}{
		{
			nombre: "shell JS",
			html:   `<html><head><title>App</title></head><body><div id="root">Loading...</div><script>window.__DATA__={"x":1};</script></body></html>`,
			aviso:  "JavaScript",
		},
		{
			nombre: "404 silencioso",
			html:   `<html><head><title>404 Not Found</title></head><body><p>La página no encontrada.</p></body></html>`,
			aviso:  "parece un error",
		},
	}
	for _, c := range casos {
		doc, _ := httpx.Doc([]byte(c.html))
		d := Extraer(doc, &url.URL{Scheme: "https", Host: "www.univalle.edu.co"})
		var juntos []string
		for _, a := range d.Avisos {
			juntos = append(juntos, a)
		}
		if !strings.Contains(strings.Join(juntos, " "), c.aviso) {
			t.Errorf("%s: avisos = %v, esperaba %q", c.nombre, d.Avisos, c.aviso)
		}
	}
}

func TestRecortarAvisaYNoParteRune(t *testing.T) {
	out := Output{Texto: strings.Repeat("á", 1000)}
	recortar(&out, 300)
	if n := len([]rune(strings.TrimSuffix(out.Texto, "…"))); n != 300 {
		t.Errorf("recortó a %d runes, esperaba 300", n)
	}
	if len(out.Avisos) != 1 || !strings.Contains(out.Avisos[0], "de 1000 caracteres") {
		t.Errorf("avisos = %v", out.Avisos)
	}
	if !strings.Contains(out.String(), "Fuente: ") {
		t.Errorf("String sin fuente: %s", out.Texto)
	}
}
