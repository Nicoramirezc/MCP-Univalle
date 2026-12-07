package planear

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/sira"
)

type fake map[string]sira.Output

func (f fake) Cupos(_ context.Context, q, _ string) (sira.Output, error) {
	o, ok := f[q]
	if !ok {
		return sira.Output{}, errors.New("no existe")
	}
	return o, nil
}

func g(num, horario string, disp int) sira.Grupo {
	return sira.Grupo{
		Numero:  num,
		Horario: []string{horario},
		Docente: "DOCENTE " + num,
		Cupos:   []sira.Cupo{{Programa: "Cupo Genrico"}, {Programa: "3550-00-DIU", Otorgado: 20, Disponible: disp}},
	}
}

func datos() fake {
	return fake{
		"A": {Cursos: []sira.Curso{{Codigo: "A", Nombre: "MATERIA A", Grupos: []sira.Grupo{
			g("01", "MAR: 10:00-12:00 , Edf. E12", 3),
			g("02", "MAR: 14:00-16:00 , Edf. E12", 3),
		}}}},
		"B": {Cursos: []sira.Curso{{Codigo: "B", Nombre: "MATERIA B", Grupos: []sira.Grupo{
			g("01", "MAR: 11:00-13:00 , Edf. B13", 3),
			g("02", "JUE: 10:00-12:00 , Edf. B13", 3),
			g("03", "MIÉ: 08:00-10:00 , Edf. B13", 0),
		}}}},
	}
}

func TestPlanesSinChoques(t *testing.T) {
	s := New(datos())
	out, err := s.Planear(context.Background(), Input{Materias: []string{"A", "B"}, Programa: "3550-00-DIU"})
	if err != nil {
		t.Fatal(err)
	}
	// A01+B01 choca (martes 11-12); B03 no tiene cupo. Quedan A01+B02, A02+B01, A02+B02.
	if out.Total != 3 {
		t.Fatalf("total = %d, quiero 3: %+v", out.Total, out.Planes)
	}
	best := out.Planes[0]
	if best.Elecciones[0].Grupo != "02" || best.Elecciones[1].Grupo != "01" || len(best.Dias) != 1 {
		t.Errorf("mejor plan = %+v", best)
	}
	if !strings.Contains(out.String(), "Opción 1") {
		t.Errorf("salida:\n%s", out.String())
	}
}

func TestFiltros(t *testing.T) {
	s := New(datos())
	out, err := s.Planear(context.Background(), Input{
		Materias: []string{"A", "B"}, Programa: "3550-00-DIU", DiasLibres: []string{"jueves"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || out.Planes[0].Elecciones[0].Grupo != "02" {
		t.Errorf("sin jueves solo cabe A02+B01: %+v", out.Planes)
	}

	out, _ = s.Planear(context.Background(), Input{
		Materias: []string{"A", "B"}, Programa: "3550-00-DIU", IncluirSinCupo: true, DiasLibres: []string{"martes", "jueves"},
	})
	if out.Total != 0 && len(out.Planes) != 0 {
		t.Errorf("solo queda B03 y A no tiene grupos fuera de martes: %+v", out.Planes)
	}
	if len(out.Diagnostico) == 0 || !strings.Contains(out.Diagnostico[0], "ningún grupo cumple") {
		t.Errorf("diagnóstico: %v", out.Diagnostico)
	}
}

func TestFijar(t *testing.T) {
	s := New(datos())
	out, _ := s.Planear(context.Background(), Input{
		Materias: []string{"A", "B"}, Programa: "3550-00-DIU", Fijar: []string{"A:2"},
	})
	for _, p := range out.Planes {
		if p.Elecciones[0].Grupo != "02" {
			t.Errorf("A debía quedar fija en el grupo 02: %+v", p)
		}
	}
	if out.Total != 2 {
		t.Errorf("total = %d, quiero 2", out.Total)
	}
}

func TestChoqueTotal(t *testing.T) {
	f := fake{
		"A": {Cursos: []sira.Curso{{Codigo: "A", Nombre: "A", Grupos: []sira.Grupo{g("01", "LUN: 08:00-10:00", 1)}}}},
		"B": {Cursos: []sira.Curso{{Codigo: "B", Nombre: "B", Grupos: []sira.Grupo{g("01", "LUN: 09:00-11:00", 1)}}}},
	}
	out, _ := New(f).Planear(context.Background(), Input{Materias: []string{"A", "B"}, Programa: "3550-00-DIU"})
	if out.Total != 0 || len(out.Diagnostico) == 0 || !strings.Contains(out.Diagnostico[0], "A y B chocan") {
		t.Errorf("diagnóstico: %+v", out)
	}
}

func TestAmbigua(t *testing.T) {
	f := fake{"calculo": {Opciones: []sira.Opcion{{Codigo: "111010C", Nombre: "CÁLCULO I"}, {Codigo: "111014C", Nombre: "CÁLCULO II"}}}}
	out, err := New(f).Planear(context.Background(), Input{Materias: []string{"calculo"}})
	if err != nil || len(out.Ambiguas) != 1 || len(out.Planes) != 0 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if !strings.Contains(out.String(), "111014C") {
		t.Errorf("debe listar los códigos:\n%s", out.String())
	}
}

func TestParseFranjas(t *testing.T) {
	fs, mal := parseFranjas([]string{"MIÉ: 07:00-09:30 , Edf. X", "texto raro", "SAB: 10:00-09:00"})
	if len(fs) != 1 || mal != 2 || fs[0].dia != 2 || fs[0].ini != 420 || fs[0].fin != 570 {
		t.Errorf("fs=%+v mal=%d", fs, mal)
	}
}

func TestEntradaInvalida(t *testing.T) {
	s := New(datos())
	for _, in := range []Input{
		{},
		{Materias: []string{"A"}, DiasLibres: []string{"funday"}},
		{Materias: []string{"A"}, HoraMin: "25:00"},
		{Materias: []string{"A"}, Fijar: []string{"A"}},
		{Materias: []string{"A"}, Bloqueos: []string{"LUN 25:00-26:00"}},
	} {
		if _, err := s.Planear(context.Background(), in); err == nil {
			t.Errorf("esperaba error para %+v", in)
		}
	}
}

func TestBloqueos(t *testing.T) {
	out, err := New(datos()).Planear(context.Background(), Input{
		Materias: []string{"A", "B"}, Programa: "3550-00-DIU",
		Bloqueos: []string{"MAR 09:00-11:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != 2 {
		t.Fatalf("total = %d, quiero 2: %+v", out.Total, out.Planes)
	}
	for _, p := range out.Planes {
		if p.Elecciones[0].Grupo != "02" {
			t.Errorf("el bloqueo debía descartar A01: %+v", p)
		}
	}
}

func TestFijarInexistenteAvisa(t *testing.T) {
	out, err := New(datos()).Planear(context.Background(), Input{
		Materias: []string{"A", "B"}, Programa: "3550-00-DIU", Fijar: []string{"Z:01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	aviso := strings.Join(out.Advertencias, " ")
	if !strings.Contains(aviso, "no está en 'materias'") {
		t.Errorf("avisos = %v", out.Advertencias)
	}
}

func TestTopKYConservaElMejor(t *testing.T) {
	var gs []sira.Grupo
	for i := 0; i < topPlanes+50; i++ {
		h := []string{"LUN: 08:00-10:00", "MAR: 08:00-10:00"}
		if i == topPlanes+49 {
			h = []string{"LUN: 08:00-10:00"} // un solo día: el mejor plan
		}
		gs = append(gs, sira.Grupo{
			Numero: fmt.Sprintf("%03d", i), Horario: h, Docente: "D",
			Cupos: []sira.Cupo{{Programa: "3550-00-DIU", Disponible: 1}},
		})
	}
	f := fake{"A": {Cursos: []sira.Curso{{Codigo: "A", Nombre: "A", Grupos: gs}}}}
	out, err := New(f).Planear(context.Background(), Input{Materias: []string{"A"}, Programa: "3550-00-DIU"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != topPlanes+50 {
		t.Errorf("total = %d, quiero %d", out.Total, topPlanes+50)
	}
	if len(out.Planes) == 0 || out.Planes[0].Elecciones[0].Grupo != fmt.Sprintf("%03d", topPlanes+49) {
		t.Errorf("el top-K perdió el mejor plan: %+v", out.Planes)
	}
}
