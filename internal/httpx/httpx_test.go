package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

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
