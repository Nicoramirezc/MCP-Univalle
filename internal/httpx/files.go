package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Descarga de archivos (PDF). Es una excepción deliberada y acotada a la regla
// "solo *.univalle.edu.co": además se permiten los dos hosts públicos de
// Google Drive, porque las resoluciones del Consejo Académico se publican allí.
// Fetch (HTML) sigue siendo estricto; solo FetchFile/FetchPDF usan esta regla.

const maxFile = 12 << 20

// ErrContenido indica que lo descargado no tiene el formato esperado.
var ErrContenido = errors.New("la descarga no tiene el formato esperado")

var driveHosts = map[string]bool{
	"drive.google.com":             true,
	"drive.usercontent.google.com": true,
}

var driveIDRe = regexp.MustCompile(`/file/d/([A-Za-z0-9_-]{10,})`)

// DriveID devuelve el id de un enlace de Google Drive ("" si no lo es).
func DriveID(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || strings.ToLower(u.Hostname()) != "drive.google.com" {
		return ""
	}
	if m := driveIDRe.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	return u.Query().Get("id")
}

// DriveDownloadURL arma el enlace de descarga directa de un archivo público.
func DriveDownloadURL(id string) string {
	return "https://drive.google.com/uc?export=download&id=" + url.QueryEscape(id)
}

func checkFileURL(u *url.URL) error {
	if u.Scheme != "https" {
		return fmt.Errorf("solo se permiten URLs https (recibí %q)", u.Scheme)
	}
	h := strings.ToLower(u.Hostname())
	if driveHosts[h] || h == "univalle.edu.co" || strings.HasSuffix(h, allowedSuffix) {
		return nil
	}
	return fmt.Errorf("dominio no permitido para archivos: %s", h)
}

// FetchFile descarga un archivo (sin convertir el contenido) con caché en
// memoria. valid, si no es nil, decide si la respuesta sirve; lo inválido no
// se guarda en caché y devuelve ErrContenido.
func (c *Client) FetchFile(ctx context.Context, rawURL string, ttl time.Duration, valid func([]byte) bool) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if err := checkFileURL(u); err != nil {
		return nil, err
	}
	key := "file:" + u.String()

	c.cacheMu.Lock()
	e, ok := c.cache[key]
	c.cacheMu.Unlock()
	if ok && time.Since(e.at) < ttl {
		return e.body, nil
	}

	diskBody, diskAt, onDisk := diskLoad(key)
	if onDisk && time.Since(diskAt) < ttl && (valid == nil || valid(diskBody)) {
		c.memo(key, diskBody, diskAt)
		return diskBody, nil
	}

	jar, _ := cookiejar.New(nil)
	hc := *c.hc
	hc.Jar = jar
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 6 {
			return errors.New("demasiadas redirecciones")
		}
		return checkFileURL(req.URL)
	}

	ctx, cancel := context.WithTimeout(ctx, fetchBudget)
	defer cancel()

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.wait(ctx); err != nil {
			return nil, err
		}
		b, retry, err := c.onceFile(ctx, &hc, u.String())
		if err == nil {
			if valid != nil && !valid(b) {
				lastErr = ErrContenido
				break
			}
			now := time.Now()
			if len(b) > 0 {
				diskSave(key, b, now)
			}
			c.memo(key, b, now)
			return b, nil
		}
		lastErr = err
		if !retry || ctx.Err() != nil {
			break
		}
	}
	if onDisk && valid != nil && valid(diskBody) {
		c.logf("no pude actualizar %s (%v); uso copia en disco", u, lastErr)
		c.memo(key, diskBody, diskAt)
		return diskBody, nil
	}
	if errors.Is(lastErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("el servidor no respondió a tiempo al descargar el archivo; vuelve a intentar")
	}
	return nil, lastErr
}

func (c *Client) onceFile(ctx context.Context, hc *http.Client, rawURL string) (body []byte, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/pdf,*/*")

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
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxFile+1))
	if err != nil {
		return nil, true, err
	}
	if len(b) > maxFile {
		return nil, false, errors.New("el archivo supera el tamaño permitido")
	}
	return b, false, nil
}

// FetchPDF descarga un PDF desde un enlace de Drive (público) o de univalle.edu.co.
func (c *Client) FetchPDF(ctx context.Context, link string) ([]byte, error) {
	target := strings.TrimSpace(link)
	if id := DriveID(target); id != "" {
		target = DriveDownloadURL(id)
	}
	b, err := c.FetchFile(ctx, target, 6*time.Hour, func(b []byte) bool {
		return bytes.HasPrefix(b, []byte("%PDF-"))
	})
	if errors.Is(err, ErrContenido) {
		return nil, errors.New("la descarga no devolvió un PDF (el enlace puede no ser público o Drive pidió confirmación)")
	}
	return b, err
}
