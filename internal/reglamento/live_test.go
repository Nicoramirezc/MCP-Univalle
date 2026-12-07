package reglamento

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
)

func TestLiveConteoArticulos(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("LIVE=1 para descargar")
	}
	h := httpx.New("univalle-mcp/live", nil)
	s := New(h)
	ts, origen, avisos, err := s.cargar(context.Background(), "pregrado")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("origen=%s trozos=%d avisos=%v\n", origen, len(ts), avisos)
	for _, n := range []string{"11", "49", "96", "97", "98", "99", "100"} {
		found := false
		for _, x := range ts {
			if x.Etiqueta == "Artículo "+n {
				found = true
			}
		}
		if !found {
			t.Errorf("falta artículo %s", n)
		}
	}
	for _, x := range ts {
		if x.Etiqueta == "Artículo 96" {
			fmt.Printf("\n%s -> %.160q\n", x.Etiqueta, x.Texto)
		}
	}

	out, err := s.Consultar(context.Background(), Input{Consulta: "Artículo 96", Nivel: "pregrado", Limite: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Resultados) == 0 || out.Resultados[0].Etiqueta != "Artículo 96" {
		t.Errorf("la consulta no devolvió el artículo 96: %+v", out.Resultados)
	}
	fmt.Printf("\n--- respuesta ---\n%s\n", out.String()[:600])

	out, err = s.Consultar(context.Background(), Input{Consulta: "Artículo 18", Nivel: "pregrado", Limite: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Resultados) == 0 || strings.Contains(out.Resultados[0].Texto, "Estatuto General") {
		t.Errorf("el artículo 18 se quedó con el texto citado: %+v", out.Resultados)
	}
}
