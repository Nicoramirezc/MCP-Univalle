// Package pdftext extrae el texto de un PDF (sin OCR).
package pdftext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// ErrSinTexto: el PDF no trae texto seleccionable (probablemente es una imagen).
var ErrSinTexto = errors.New("el PDF no tiene texto legible (puede ser un escaneo); abre el enlace")

// Text devuelve el texto del PDF, una línea por renglón y sin líneas vacías.
func Text(b []byte) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text, err = "", fmt.Errorf("no pude leer el PDF: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		// Las resoluciones del Consejo Académico vienen cifradas (AES-128) con
		// contraseña vacía: pdfcpu las descifra y el lector puede abrirlas.
		if limpio := descifrar(b); limpio != nil {
			r, err = pdf.NewReader(bytes.NewReader(limpio), int64(len(limpio)))
		}
	}
	if err != nil {
		return "", fmt.Errorf("no pude abrir el PDF: %w", err)
	}
	rd, err := r.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("no pude extraer el texto del PDF: %w", err)
	}
	data, err := io.ReadAll(rd)
	if err != nil {
		return "", err
	}
	text = Normalize(string(data))
	if len(text) < 40 {
		return "", ErrSinTexto
	}
	return text, nil
}

// descifrar devuelve el PDF sin cifrar cuando tiene contraseña vacía; nil si
// no se puede (el llamador conserva el error original).
func descifrar(b []byte) []byte {
	var out bytes.Buffer
	conf := model.NewDefaultConfiguration()
	if err := api.Decrypt(context.Background(), bytes.NewReader(b), &out, conf); err != nil {
		return nil
	}
	return out.Bytes()
}

// Normalize limpia espacios y líneas vacías.
func Normalize(s string) string {
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if l := strings.Join(strings.Fields(line), " "); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
