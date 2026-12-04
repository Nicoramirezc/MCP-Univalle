// Package textutil agrupa utilidades pequeñas de texto y zona horaria.
package textutil

import (
	"regexp"
	"strings"
	"time"
)

// Bogota es la zona horaria de Colombia (UTC-5, sin horario de verano).
// Se usa una zona fija a propósito: así no depende de la base de datos de
// zonas horarias del sistema, que en Windows puede no estar disponible.
var Bogota = time.FixedZone("COT", -5*3600)

var (
	wsRe     = regexp.MustCompile(`\s+`)
	nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)
	accents  = strings.NewReplacer(
		"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
	)
)

// Clean colapsa espacios (incluido el espacio duro) y recorta los extremos.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
}

// Fold pasa a minúsculas, quita tildes/ñ y deja solo letras y números
// separados por un espacio. Sirve para comparar y buscar sin sorpresas.
func Fold(s string) string {
	s = accents.Replace(strings.ToLower(s))
	return strings.TrimSpace(nonAlnum.ReplaceAllString(s, " "))
}

// Truncate recorta s a max caracteres (no bytes).
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
