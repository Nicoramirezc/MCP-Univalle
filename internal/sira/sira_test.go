package sira

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPatronDifuso(t *testing.T) {
	casos := map[string]string{
		"cálculo":        "%C_LC_L_%",
		"fisica":         "%F_S_C_%",
		"programacion":   "%PR_GR_M_C___%",
		"Álgebra lineal": "%_LG_BR_%L____L%",
	}
	for in, want := range casos {
		if got := patronDifuso(in); got != want {
			t.Errorf("patronDifuso(%q) = %q, quiero %q", in, got, want)
		}
	}
}

func TestParseOpciones(t *testing.T) {
	ops := parseOpciones(fixture(t, "wincombo.html"))
	if len(ops) < 5 {
		t.Fatalf("opciones = %d, quiero al menos 5", len(ops))
	}
	vistos := map[string]bool{}
	for _, op := range ops {
		vistos[op.Codigo] = true
		if op.Nombre == "" {
			t.Errorf("opción %s sin nombre", op.Codigo)
		}
	}
	for _, cod := range []string{"111010C", "111021C", "111022C"} {
		if !vistos[cod] {
			t.Errorf("falta %s", cod)
		}
	}
}

func TestParseHorarios(t *testing.T) {
	cursos, err := parseHorarios(fixture(t, "horarios.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cursos) != 1 {
		t.Fatalf("cursos = %d, quiero 1", len(cursos))
	}
	c := cursos[0]
	if c.Codigo != "507013C" || c.Creditos != "2" {
		t.Errorf("curso = %+v", c)
	}
	if len(c.Grupos) != 2 {
		t.Fatalf("grupos = %d, quiero 2", len(c.Grupos))
	}
	g := c.Grupos[0]
	if g.Numero != "01" || !strings.HasPrefix(g.Horario[0], "MAR:") {
		t.Errorf("grupo = %+v", g)
	}
	if !strings.Contains(g.Docente, "JOHN ALEXANDER CAMACHO") {
		t.Errorf("docente = %q", g.Docente)
	}
}

func TestParseCupos(t *testing.T) {
	cursos, err := parseCupos(fixture(t, "cupos.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cursos) != 1 || len(cursos[0].Grupos) != 2 {
		t.Fatalf("cursos = %+v", cursos)
	}
	g := cursos[0].Grupos[0]
	if g.Numero != "01" || len(g.Cupos) != 2 {
		t.Fatalf("grupo = %+v", g)
	}
	prog := g.Cupos[1]
	if prog.Programa != "3550-00-DIU" || prog.Otorgado != 20 || prog.Matriculado != 18 || prog.Disponible != 2 {
		t.Errorf("cupo = %+v", prog)
	}
}

func TestParseElectivas(t *testing.T) {
	html := []byte(`<html><body><table>
<tr><td><font color='006699' size='3'>102061C -> ÉTICA Y RESPONSABILIDAD SOCIAL</font></td><td>Crd. 2</td><td>Sede: 00</td></tr>
<tr><td><font color='006699' size='3'>111055C -> GEOMETRÍA FUNDAMENTAL</font></td><td>Crd. 3</td><td>Sede: 00</td></tr>
<tr><td><font color='006699' size='3'>111055C -> GEOMETRÍA FUNDAMENTAL</font></td><td>Crd. 3</td><td>Sede: 00</td></tr>
<tr><td><font color='006699' size='3'>404002C -> DEPORTE Y SALUD</font>Crd. 2 Sede: 00 DOCENTE: SANDRA GUTIERREZ</td></tr>
</table></body></html>`)
	ops := parseElectivas(html)
	if len(ops) != 3 {
		t.Fatalf("opciones = %d, quiero 3 (sin duplicados)", len(ops))
	}
	if ops[0].Codigo != "102061C" {
		t.Errorf("primera opción = %+v", ops[0])
	}
	if ops[2].Nombre != "DEPORTE Y SALUD" {
		t.Errorf("el nombre arrastró texto de la tabla: %q", ops[2].Nombre)
	}
}

func TestStringCupos(t *testing.T) {
	out := Output{Cupos: true, Sede: "00", Cursos: []Curso{{
		Codigo: "X", Nombre: "N",
		Grupos: []Grupo{{Numero: "01", Cupos: []Cupo{
			{Programa: "Cupo Genrico"},
			{Programa: "Cupo Genrico", Otorgado: 5, Matriculado: 4, Disponible: 1},
			{Programa: "3550-00-DIU", Otorgado: 20, Matriculado: 18, Disponible: 2},
		}}},
	}}}
	s := out.String()
	if strings.Contains(s, "Cupo Genérico: 0 otorgados") {
		t.Errorf("no debe mostrar la fila genérica vacía:\n%s", s)
	}
	for _, want := range []string{
		"Cupo Genérico: 5 otorgados, 4 matriculados, 1 disponibles",
		"3550-00-DIU: 20 otorgados, 18 matriculados, 2 disponibles",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en:\n%s", want, s)
		}
	}
}

func TestFiltrarDocente(t *testing.T) {
	out := Output{Cursos: []Curso{{
		Codigo: "A", Nombre: "A",
		Grupos: []Grupo{
			{Numero: "01", Docente: "RAUL ERNESTO GUTIERREZ REYES raul@correo"},
			{Numero: "02", Docente: "OTRA PERSONA otra@correo"},
		},
	}}}
	got := FiltrarDocente(out, "gutierrez raul")
	if len(got.Cursos) != 1 || len(got.Cursos[0].Grupos) != 1 || got.Cursos[0].Grupos[0].Numero != "01" {
		t.Errorf("filtro = %+v", got.Cursos)
	}
	if got := FiltrarDocente(out, "nadie"); len(got.Cursos) != 0 || len(got.Advertencias) == 0 {
		t.Errorf("sin coincidencias: %+v", got)
	}
	amb := FiltrarDocente(Output{Opciones: []Opcion{{Codigo: "A", Nombre: "A"}}}, "gutierrez")
	if len(amb.Advertencias) == 0 {
		t.Error("una materia ambigua debe avisar que el filtro de docente no se aplicó")
	}
}

func TestHorasSemanales(t *testing.T) {
	if got := HorasSemanales([]string{"LUN: 08:00-10:00 , Edf. E12", "MIÉ: 07:00-08:30", "texto raro"}); got != 210 {
		t.Errorf("minutos = %d, quiero 210", got)
	}
}

func TestListaElectivasCacheaFallo(t *testing.T) {
	s := New(nil)
	s.ec[SedeCali] = ecEntry{err: errors.New("sin red"), at: time.Now()}
	_, err, fresco := s.listaElectivas(context.Background(), SedeCali)
	if err == nil || fresco {
		t.Errorf("err = %v, fresco = %v; el fallo cacheado no debe reintentar ni avisar de nuevo", err, fresco)
	}
	elec, aviso, err := s.electivas(context.Background(), SedeCali, "ética")
	if err == nil || aviso != "" || elec != nil {
		t.Errorf("electivas() = %v, %q, %v", elec, aviso, err)
	}
}

func TestNormalizarSede(t *testing.T) {
	if got := normalizarSede(""); got != SedeCali {
		t.Errorf("vacía = %q", got)
	}
	if got := normalizarSede("7"); got != "07" {
		t.Errorf("una cifra = %q", got)
	}
}
