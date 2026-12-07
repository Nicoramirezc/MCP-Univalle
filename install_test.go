package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgregarUnivalleConservaConfig(t *testing.T) {
	entrada := []byte(`{
  "$schema": "https://opencode.ai/config.json",
  "model": "anthropic/claude",
  "mcp": { "servers": { "otro": { "type": "remote", "url": "https://ejemplo/mcp" } } }
}`)
	exe := `C:\herramientas\univalle-mcp.exe`
	b, err := agregarUnivalle(entrada, exe)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Model string `json:"model"`
		MCP   struct {
			Servers map[string]struct {
				Type     string   `json:"type"`
				URL      string   `json:"url"`
				Command  []string `json:"command"`
				Protocol string   `json:"protocol"`
				Enabled  *bool    `json:"enabled"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Model != "anthropic/claude" || cfg.MCP.Servers["otro"].URL != "https://ejemplo/mcp" {
		t.Errorf("se perdió configuración: %s", b)
	}
	u := cfg.MCP.Servers["univalle"]
	if u.Type != "local" || u.Protocol != "legacy" || len(u.Command) != 1 || u.Command[0] != exe {
		t.Errorf("univalle = %+v", u)
	}
	if u.Enabled != nil {
		t.Error("no debe escribir 'enabled': en V2 se usa 'disabled'")
	}
}

func TestAgregarUnivalleCreaArchivo(t *testing.T) {
	b, err := agregarUnivalle(nil, "/usr/local/bin/univalle-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"$schema"`) || !strings.Contains(string(b), `"/usr/local/bin/univalle-mcp"`) {
		t.Errorf("config nueva = %s", b)
	}
}

func TestAgregarUnivalleNoTocaSchemaAusente(t *testing.T) {
	b, err := agregarUnivalle([]byte(`{"model":"x"}`), "univalle-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"$schema"`) {
		t.Errorf("no debe añadir campos ajenos al servidor: %s", b)
	}
}

func TestAgregarUnivalleRechazaJSONC(t *testing.T) {
	entrada := []byte("{\n  // comentario\n  \"model\": \"x\"\n}")
	if _, err := agregarUnivalle(entrada, "univalle-mcp"); err == nil {
		t.Error("esperaba error para no borrar los comentarios")
	}
}

func TestAgregarUnivalleRechazaTiposInvalidos(t *testing.T) {
	for _, entrada := range []string{
		`{"mcp": "texto"}`,
		`{"mcp": {"servers": []}}`,
	} {
		if _, err := agregarUnivalle([]byte(entrada), "univalle-mcp"); err == nil {
			t.Errorf("esperaba error para %s", entrada)
		}
	}
}
