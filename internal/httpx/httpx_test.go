package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// La caché en disco conserva la descarga entre reinicios y detecta cambios.
func TestDiskCache(t *testing.T) {
	t.Setenv(cacheEnv, t.TempDir())
	const key = "file:https://example.test/reglamento.pdf"
	t1 := time.Now().Add(-time.Hour).Truncate(time.Second)

	diskSave(key, []byte("v1"), t1)
	b, at, ok := diskLoad(key)
	if !ok || string(b) != "v1" || !at.Equal(t1) {
		t.Fatalf("diskLoad = %q %v %v", b, at, ok)
	}

	// Mismo contenido: solo se actualiza la fecha.
	t2 := t1.Add(time.Minute)
	diskSave(key, []byte("v1"), t2)
	if _, at, _ := diskLoad(key); !at.Equal(t2) {
		t.Errorf("fecha no actualizada: %v", at)
	}

	// Contenido nuevo: se reemplaza.
	diskSave(key, []byte("v2"), t2)
	if b, _, _ := diskLoad(key); string(b) != "v2" {
		t.Errorf("no reemplazó: %q", b)
	}

	// Otra URL no comparte la entrada.
	if _, _, ok := diskLoad(key + "x"); ok {
		t.Error("otra clave devolvió la misma entrada")
	}

	// Archivo alterado en disco: se descarta.
	bin, _ := diskPaths(key)
	if err := os.WriteFile(bin, []byte("otra cosa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := diskLoad(key); ok {
		t.Error("aceptó un archivo con hash que no coincide")
	}
}

// Un servidor que no responde debe cortarse pronto y con un mensaje que invite
// al agente a reintentar, no con "context deadline exceeded".
func TestSendCortaPorDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	c := New("test", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.send(ctx, c.hc, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	})
	if err == nil || !strings.Contains(err.Error(), "no respondió a tiempo") {
		t.Fatalf("error = %v, se esperaba el aviso de reintento", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("send tardó %s", d)
	}
}
