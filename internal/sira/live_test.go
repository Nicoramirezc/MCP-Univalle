package sira

import (
	"context"
	"os"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
)

// TestLiveElectivas comprueba la descarga completa del listado de electivas
// (2 MB) y que una búsqueda sin coincidencias no falle por ese complemento.
func TestLiveElectivas(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("LIVE=1 para descargar")
	}
	h := httpx.New("univalle-mcp/live", nil)
	s := New(h)

	ops, err, _ := s.listaElectivas(context.Background(), SedeCali)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) < 50 {
		t.Fatalf("electivas = %d, quiero al menos 50", len(ops))
	}
	encontrada := false
	for _, op := range ops {
		if op.Codigo == "102061C" {
			encontrada = true
			if op.Nombre != "ÉTICA Y RESPONSABILIDAD SOCIAL" {
				t.Errorf("nombre de 102061C = %q", op.Nombre)
			}
		}
	}
	if !encontrada {
		t.Error("no encontré 102061C en las electivas")
	}

	out, err := s.Horarios(context.Background(), "GUTIERREZ", SedeCali)
	if err != nil {
		t.Fatalf("una búsqueda sin resultados no debe fallar: %v", err)
	}
	if len(out.Cursos) != 0 {
		t.Fatalf("no esperaba cursos para un apellido: %+v", out.Cursos)
	}
	if len(out.Advertencias) == 0 {
		t.Fatalf("quiero el aviso de que no encontró la asignatura:\n%s", out.String())
	}
}
