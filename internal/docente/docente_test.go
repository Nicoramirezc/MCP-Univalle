package docente

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
)

func fixture(t *testing.T) []sira.Curso {
	t.Helper()
	b, err := os.ReadFile("testdata/cursos.json")
	if err != nil {
		t.Fatal(err)
	}
	var cursos []sira.Curso
	if err := json.Unmarshal(b, &cursos); err != nil {
		t.Fatal(err)
	}
	return cursos
}

func TestIniciales(t *testing.T) {
	casos := map[string]string{
		"ESCUELA DE INGENIERÍA DE SISTEMAS Y COMPUTACIÓN": "eisc",
		"Escuela de Ingenieria Electrica":                 "eie",
		"":                                                "",
	}
	for in, want := range casos {
		if got := iniciales(in); got != want {
			t.Errorf("iniciales(%q) = %q, quiero %q", in, got, want)
		}
	}
}

func TestResolverUnidadPorCodigo(t *testing.T) {
	s := New(nil, nil)
	got, nombre, err := s.resolverUnidad(context.Background(), "750", sira.SedeCali)
	if err != nil || got != "750" || nombre != "" {
		t.Errorf("resolverUnidad(750) = %q %q %v", got, nombre, err)
	}
}

func TestBuscarGruposPorNombreYCorreo(t *testing.T) {
	cursos := fixture(t)

	grupos, aviso := buscarGrupos(cursos, "RAUL ERNESTO GUTIERREZ REYES", "raul.gutierrez@correounivalle.edu.co")
	if len(grupos) != 1 || grupos[0].Codigo != "750020C" {
		t.Fatalf("grupos = %+v, aviso %q", grupos, aviso)
	}
	if aviso != "" {
		t.Errorf("no esperaba respaldo: %q", aviso)
	}

	grupos, _ = buscarGrupos(cursos, "", "raul.ernesto.gutierrez@correounivalle.edu.co")
	if len(grupos) != 1 || grupos[0].Codigo != "750020C" {
		t.Errorf("por correo = %+v", grupos)
	}
}

func TestBuscarGruposRespaldoYOrden(t *testing.T) {
	var solo []sira.Curso
	for _, c := range fixture(t) {
		if c.Codigo == "750010C" {
			solo = append(solo, c)
		}
	}
	grupos, aviso := buscarGrupos(solo, "RAUL ERNESTO GUTIERREZ REYES", "")
	if len(grupos) != 2 {
		t.Fatalf("grupos = %+v", grupos)
	}
	if grupos[0].Numero != "2" || grupos[1].Numero != "10" {
		t.Errorf("orden = %q, %q; quiero 2, 10", grupos[0].Numero, grupos[1].Numero)
	}
	if !strings.Contains(aviso, "nombre completo") {
		t.Errorf("aviso = %q", aviso)
	}
}
