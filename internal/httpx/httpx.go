// Package httpx es el cliente HTTP compartido: educado con los servidores de
// la universidad (pausa entre peticiones, reintentos acotados, caché) y
// restringido a dominios *.univalle.edu.co.
package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
)

const (
	maxBody       = 4 << 20 // 4 MB por página
	allowedSuffix = ".univalle.edu.co"
	maxCacheItems = 500

	// Techo por descarga (los reintentos comparten el presupuesto) y por
	// intento. Sin esto, 3 intentos de 20 s dejan al agente esperando ~1 min.
	// El listado de electivas de SIRA pesa ~2 MB y ronda los 10 s: con 8 s
	// quedaba al límite y a veces se cortaba.
	fetchBudget    = 20 * time.Second
	attemptTimeout = 15 * time.Second
)

type cacheEntry struct {
	body []byte
	at   time.Time
}

// Client descarga páginas respetando una pausa mínima entre peticiones.
type Client struct {
	hc     *http.Client
	ua     string
	minGap time.Duration
	logf   func(format string, args ...any)

	gapMu sync.Mutex
	last  time.Time

	cacheMu sync.Mutex
	cache   map[string]cacheEntry
}

// New crea el cliente. logf debe escribir en stderr (nunca en stdout).
func New(userAgent string, logf func(string, ...any)) *Client {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	c := &Client{
		ua:     userAgent,
		minGap: 300 * time.Millisecond,
		logf:   logf,
		cache:  map[string]cacheEntry{},
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = dialAll
	c.hc = &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("demasiadas redirecciones")
			}
			return checkURL(req.URL)
		},
	}
	return c
}

// dialAll conecta a todas las direcciones del host en paralelo y usa la
// primera que responde. Go las prueba en serie: si el DNS devuelve una IP
// caída antes de la buena, cada consulta espera el timeout completo.
func dialAll(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no pude resolver %s", host)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(ips))
	for _, ip := range ips {
		go func(ip net.IPAddr) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			results <- result{conn, err}
		}(ip)
	}

	var firstErr error
	for range ips {
		r := <-results
		if r.err == nil {
			return r.conn, nil
		}
		if firstErr == nil {
			firstErr = r.err
		}
	}
	return nil, firstErr
}

func checkURL(u *url.URL) error {
	if u.Scheme != "https" {
		return fmt.Errorf("solo se permiten URLs https (recibí %q)", u.Scheme)
	}
	h := strings.ToLower(u.Hostname())
	if h != "univalle.edu.co" && !strings.HasSuffix(h, allowedSuffix) {
		return fmt.Errorf("dominio no permitido: %s", h)
	}
	return nil
}

func parseAllowed(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

// Fetch devuelve el HTML de rawURL ya convertido a UTF-8.
// Si hay una copia en caché más joven que ttl la usa. Si la descarga falla y
// existe una copia vieja, la devuelve con stale=true en vez de fallar.
func (c *Client) Fetch(ctx context.Context, rawURL string, ttl time.Duration) (body []byte, at time.Time, stale bool, err error) {
	u, err := parseAllowed(rawURL)
	if err != nil {
		return nil, time.Time{}, false, err
	}
	key := u.String()

	c.cacheMu.Lock()
	e, ok := c.cache[key]
	c.cacheMu.Unlock()
	if ok && time.Since(e.at) < ttl {
		return e.body, e.at, false, nil
	}

	diskBody, diskAt, onDisk := diskLoad(key)
	if onDisk && time.Since(diskAt) < ttl {
		c.memo(key, diskBody, diskAt)
		return diskBody, diskAt, false, nil
	}

	b, err := c.send(ctx, c.hc, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	})
	if err != nil {
		if ok {
			c.logf("no pude actualizar %s (%v); uso copia anterior", key, err)
			return e.body, e.at, true, nil
		}
		if onDisk {
			c.logf("no pude actualizar %s (%v); uso copia en disco", key, err)
			c.memo(key, diskBody, diskAt)
			return diskBody, diskAt, true, nil
		}
		return nil, time.Time{}, false, err
	}
	if len(b) == 0 && onDisk {
		// El servidor respondió vacío: conservar lo guardado.
		c.memo(key, diskBody, diskAt)
		return diskBody, diskAt, true, nil
	}

	now := time.Now()
	if len(b) > 0 {
		diskSave(key, b, now)
	}
	c.memo(key, b, now)
	return b, now, false, nil
}

func (c *Client) memo(key string, body []byte, at time.Time) {
	c.cacheMu.Lock()
	if len(c.cache) >= maxCacheItems {
		c.cache = map[string]cacheEntry{}
	}
	c.cache[key] = cacheEntry{body: body, at: at}
	c.cacheMu.Unlock()
}

// Session mantiene cookies entre peticiones. El buscador del directorio
// guarda la búsqueda en la sesión del servidor, así que para paginar los
// resultados hay que reutilizar la misma. Las sesiones no usan caché.
type Session struct {
	c  *Client
	hc *http.Client
}

// NewSession crea una sesión nueva e independiente (con su propio jar de cookies).
func (c *Client) NewSession() *Session {
	jar, _ := cookiejar.New(nil)
	hc := *c.hc
	hc.Jar = jar
	return &Session{c: c, hc: &hc}
}

// Get descarga una URL dentro de la sesión.
func (s *Session) Get(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := parseAllowed(rawURL)
	if err != nil {
		return nil, err
	}
	return s.c.send(ctx, s.hc, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	})
}

// PostForm envía un formulario (application/x-www-form-urlencoded).
func (s *Session) PostForm(ctx context.Context, rawURL string, form url.Values) ([]byte, error) {
	return s.postForm(ctx, rawURL, form.Encode())
}

// PostFormLatin1 envía el formulario con los valores en ISO-8859-1. Los
// sistemas viejos de la universidad (SIRA) comparan el botón tal cual y no
// entienden UTF-8 en las tildes.
func (s *Session) PostFormLatin1(ctx context.Context, rawURL string, form url.Values) ([]byte, error) {
	return s.postForm(ctx, rawURL, encodeLatin1(form))
}

func (s *Session) postForm(ctx context.Context, rawURL, enc string) ([]byte, error) {
	u, err := parseAllowed(rawURL)
	if err != nil {
		return nil, err
	}
	return s.c.send(ctx, s.hc, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(enc))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	})
}

func encodeLatin1(form url.Values) string {
	var b strings.Builder
	for k, vals := range form {
		for _, v := range vals {
			if b.Len() > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(k))
			b.WriteByte('=')
			b.WriteString(url.QueryEscape(toLatin1(v)))
		}
	}
	return b.String()
}

func toLatin1(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 255 {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return string(b)
}

func (c *Client) wait(ctx context.Context) error {
	c.gapMu.Lock()
	now := time.Now()
	next := c.last.Add(c.minGap)
	if next.After(now) {
		c.last = next
	} else {
		c.last = now
	}
	d := time.Until(c.last)
	c.gapMu.Unlock()
	if d <= 0 {
		return nil
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// send ejecuta la petición con pausa entre peticiones y hasta 3 intentos,
// dentro de un presupuesto total por descarga.
func (c *Client) send(ctx context.Context, hc *http.Client, build func() (*http.Request, error)) ([]byte, error) {
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > fetchBudget {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, fetchBudget)
		defer cancel()
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt) * 700 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err := c.wait(ctx); err != nil {
			return nil, err
		}
		req, err := build()
		if err != nil {
			return nil, err
		}
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		b, retry, err := c.once(hc, req.WithContext(actx))
		cancel()
		if err == nil {
			return b, nil
		}
		lastErr = err
		if !retry || ctx.Err() != nil {
			break
		}
	}
	if errors.Is(lastErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("el servidor de la universidad no respondió a tiempo; vuelve a intentar")
	}
	return nil, lastErr
}

func (c *Client) once(hc *http.Client, req *http.Request) (body []byte, retry bool, err error) {
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "es-CO,es;q=0.9")

	resp, err := hc.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("el servidor respondió %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("el servidor respondió %d", resp.StatusCode)
	}
	// charset.NewReader detecta ISO-8859-1/Windows-1252 y convierte a UTF-8.
	r, err := charset.NewReader(io.LimitReader(resp.Body, maxBody), resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, false, err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

// Doc convierte HTML en un documento goquery.
func Doc(body []byte) (*goquery.Document, error) {
	return goquery.NewDocumentFromReader(bytes.NewReader(body))
}
