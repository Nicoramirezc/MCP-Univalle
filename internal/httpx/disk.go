package httpx

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Caché en disco de las descargas (páginas y PDF). Sobrevive a los reinicios:
// el reglamento y las resoluciones se sirven de la copia local hasta que vence
// el TTL. Al vencer se vuelve a descargar y solo se reescribe si el contenido
// cambió, de modo que el texto guardado siempre corresponde al documento vivo.
//
// shortcut: sin poda por antigüedad; el número de URLs es pequeño (unas decenas)
// y cada entrada se reescribe al cambiar. Si se cachean muchas más URLs, añadir
// limpieza por fecha.
const cacheEnv = "UNIVALLE_CACHE_DIR"

var diskMu sync.Mutex

func cacheDir() string {
	if d := os.Getenv(cacheEnv); d != "" {
		return d
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "univalle-mcp")
}

type diskMeta struct {
	URL string    `json:"url"`
	At  time.Time `json:"at"`
	Sha string    `json:"sha"`
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func diskPaths(key string) (bin, meta string) {
	h := sha256.Sum256([]byte(key))
	k := hex.EncodeToString(h[:12])
	dir := cacheDir()
	return filepath.Join(dir, k+".bin"), filepath.Join(dir, k+".json")
}

// diskLoad devuelve la copia guardada y la fecha en que se descargó.
func diskLoad(key string) ([]byte, time.Time, bool) {
	bin, meta := diskPaths(key)
	mb, err := os.ReadFile(meta)
	if err != nil {
		return nil, time.Time{}, false
	}
	var m diskMeta
	if json.Unmarshal(mb, &m) != nil || m.URL != key {
		return nil, time.Time{}, false
	}
	b, err := os.ReadFile(bin)
	if err != nil || shaHex(b) != m.Sha {
		return nil, time.Time{}, false
	}
	return b, m.At, true
}

// diskSave guarda la descarga. Si el contenido es idéntico al anterior solo
// actualiza la fecha (no reescribe el archivo).
func diskSave(key string, body []byte, at time.Time) {
	diskMu.Lock()
	defer diskMu.Unlock()

	bin, meta := diskPaths(key)
	sha := shaHex(body)
	if mb, err := os.ReadFile(meta); err == nil {
		var m diskMeta
		if json.Unmarshal(mb, &m) == nil && m.URL == key && m.Sha == sha {
			m.At = at
			writeFile(meta, mustJSON(m))
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return
	}
	writeFile(bin, body)
	writeFile(meta, mustJSON(diskMeta{URL: key, At: at, Sha: sha}))
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func writeFile(path string, b []byte) {
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}
