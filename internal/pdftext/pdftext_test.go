package pdftext

import (
	"os"
	"strings"
	"testing"
)

// cifrado.pdf es la Resolución 081 de 2026 descargada de Drive: PDF real
// cifrado con AES-128 y contraseña vacía, que antes no se podía leer.
func TestTextCifrado(t *testing.T) {
	b, err := os.ReadFile("testdata/cifrado.pdf")
	if err != nil {
		t.Skip("falta testdata/cifrado.pdf")
	}
	txt, err := Text(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(txt) < 500 || !strings.Contains(txt, "Calendario Académico") {
		t.Fatalf("texto inesperado (%d caracteres): %.200q", len(txt), txt)
	}
	pages, err := Paginas(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) < 2 {
		t.Fatalf("esperaba varias páginas, obtuve %d", len(pages))
	}
	joined := strings.Join(pages, "\n")
	if !strings.Contains(joined, "Calendario Académico") {
		t.Error("Paginas no conserva el texto del documento")
	}
}
