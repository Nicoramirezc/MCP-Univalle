package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// runInstall registra el servidor en la configuración de un cliente.
func runInstall(args []string) int {
	if len(args) == 0 {
		usoInstalar()
		return 2
	}
	if args[0] != "opencode" {
		fmt.Fprintf(os.Stderr, "cliente %q no soportado; por ahora: opencode\n", args[0])
		usoInstalar()
		return 2
	}
	fs := flag.NewFlagSet("install opencode", flag.ContinueOnError)
	imprimir := fs.Bool("print", false, "muestra el bloque sin escribir nada")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		usoInstalar()
		return 2
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "no pude obtener la ruta de este programa:", err)
		return 1
	}
	return instalarOpenCode(exe, *imprimir)
}

func usoInstalar() {
	fmt.Fprintln(os.Stderr, "uso: univalle-mcp install opencode [--print]")
}

func instalarOpenCode(exe string, imprimir bool) int {
	bloque := bloqueOpenCode(exe)
	if imprimir {
		fmt.Println(bloque)
		return 0
	}
	ruta, err := rutaConfigOpenCode()
	if err != nil {
		fmt.Fprintf(os.Stderr, "no pude ubicar la configuración de OpenCode: %v\n\n%s\n", err, bloque)
		return 1
	}
	actual, err := os.ReadFile(ruta)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "no pude leer %s: %v\n\nPega este bloque a mano:\n\n%s\n", ruta, err, bloque)
		return 1
	}
	nuevo, err := agregarUnivalle(actual, exe)
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"No toqué %s (%v).\nAgrega el objeto \"univalle\" dentro de mcp.servers:\n\n%s\n", ruta, err, bloque)
		return 0
	}
	if err := escribirAtomico(ruta, nuevo); err != nil {
		fmt.Fprintf(os.Stderr, "no pude escribir %s: %v\n", ruta, err)
		return 1
	}
	fmt.Printf("Listo: agregué \"univalle\" a %s\n", ruta)
	fmt.Println("OpenCode lo detecta al guardar; si no aparece, ejecuta /reload.")
	return 0
}

// rutaConfigOpenCode devuelve el archivo global que OpenCode lee. Si ya hay un
// .jsonc con comentarios, se elige ese y agregarUnivalle pedirá pegarlo a mano.
func rutaConfigOpenCode() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	dir := filepath.Join(base, "opencode")
	for _, nombre := range []string{"opencode.json", "opencode.jsonc"} {
		if _, err := os.Stat(filepath.Join(dir, nombre)); err == nil {
			return filepath.Join(dir, nombre), nil
		}
	}
	return filepath.Join(dir, "opencode.json"), nil
}

// agregarUnivalle conserva el resto del archivo y solo cambia mcp.servers.
// Rechaza JSONC con comentarios en vez de reescribirlo y perderlos.
func agregarUnivalle(actual []byte, exe string) ([]byte, error) {
	cfg := map[string]any{}
	nuevo := len(strings.TrimSpace(string(actual))) == 0
	if !nuevo {
		if err := json.Unmarshal(actual, &cfg); err != nil {
			return nil, fmt.Errorf("no es JSON válido o tiene comentarios JSONC: %w", err)
		}
	}
	if nuevo {
		cfg["$schema"] = "https://opencode.ai/config.json"
	}
	mcp, ok := cfg["mcp"].(map[string]any)
	if cfg["mcp"] != nil && !ok {
		return nil, errors.New("\"mcp\" no es un objeto")
	}
	if mcp == nil {
		mcp = map[string]any{}
		cfg["mcp"] = mcp
	}
	servers, ok := mcp["servers"].(map[string]any)
	if mcp["servers"] != nil && !ok {
		return nil, errors.New("\"mcp.servers\" no es un objeto")
	}
	if servers == nil {
		servers = map[string]any{}
		mcp["servers"] = servers
	}
	servers["univalle"] = map[string]any{
		"type":     "local",
		"command":  []string{exe},
		"protocol": "legacy",
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func bloqueOpenCode(exe string) string {
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"mcp": map[string]any{
			"servers": map[string]any{
				"univalle": map[string]any{
					"type":     "local",
					"command":  []string{exe},
					"protocol": "legacy",
				},
			},
		},
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return string(b)
}

func escribirAtomico(ruta string, datos []byte) error {
	dir := filepath.Dir(ruta)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	modo := os.FileMode(0o644)
	if fi, err := os.Stat(ruta); err == nil {
		modo = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".opencode-*.json")
	if err != nil {
		return err
	}
	nombre := tmp.Name()
	defer os.Remove(nombre)
	if _, err := tmp.Write(datos); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(nombre, modo); err != nil {
		return err
	}
	return os.Rename(nombre, ruta)
}
