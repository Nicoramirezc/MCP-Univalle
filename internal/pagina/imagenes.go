package pagina

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	stddraw "image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/Nicoramirezc/mcp-univalle/internal/httpx"
	"github.com/Nicoramirezc/mcp-univalle/internal/textutil"
)

const (
	maxImagenes       = 8
	maxLadoImagen     = 1600
	maxPixelesImagen  = 40_000_000
	ttlImagen         = 6 * time.Hour
	pesoImagenLiviana = 1 << 20
)

// Imagen es una imagen relevante de la página (afiche, foto, infografía).
type Imagen struct {
	URL   string
	Alt   string
	Ancho int
	Alto  int
}

// ImagenBin es una imagen lista para entregársela al modelo como contenido MCP.
type ImagenBin struct {
	Data  []byte
	MIME  string
	URL   string
	Ancho int
	Alto  int
}

// ImagenesEn junta las imágenes grandes o con texto alternativo de una parte de
// la página. Omite logos, íconos y botones pequeños.
func ImagenesEn(root *goquery.Selection, base *url.URL) []Imagen {
	if root == nil || base == nil {
		return nil
	}
	vistos := map[string]bool{}
	var out []Imagen
	root.Find("img").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if len(out) >= maxImagenes {
			return false
		}
		src := strings.TrimSpace(s.AttrOr("src", ""))
		if src == "" {
			src = strings.TrimSpace(s.AttrOr("data-src", ""))
		}
		if src == "" {
			src = strings.TrimSpace(s.AttrOr("data-lazy-src", ""))
		}
		if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
			return true
		}
		ref, err := url.Parse(src)
		if err != nil {
			return true
		}
		abs := base.ResolveReference(ref)
		if abs.Scheme != "https" && abs.Scheme != "http" {
			return true
		}
		host := strings.ToLower(abs.Hostname())
		if host != "univalle.edu.co" && !strings.HasSuffix(host, ".univalle.edu.co") {
			return true
		}
		lower := strings.ToLower(abs.Path)
		for _, malo := range []string{"/templates/", "logo", "icon", "favicon", "sprite", ".svg"} {
			if strings.Contains(lower, malo) {
				return true
			}
		}
		ancho := attrPx(s.AttrOr("width", ""))
		alto := attrPx(s.AttrOr("height", ""))
		alt := textutil.Clean(s.AttrOr("alt", ""))
		if ancho > 0 && alto > 0 && ancho < 200 && alto < 200 {
			return true
		}
		if ancho == 0 && alto == 0 && alt == "" {
			return true
		}
		key := abs.String()
		if vistos[key] {
			return true
		}
		vistos[key] = true
		out = append(out, Imagen{URL: key, Alt: textutil.Truncate(alt, 120), Ancho: ancho, Alto: alto})
		return true
	})
	return out
}

func attrPx(v string) int {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "px"))
	n, _ := strconv.Atoi(v)
	return n
}

// LeerImagen descarga una imagen pública de *.univalle.edu.co y la prepara para
// que el modelo la vea directamente (sin OCR): si es pesada o muy grande, la
// reduce a JPEG de hasta 1600 px por lado.
func (s *Service) LeerImagen(ctx context.Context, raw string) (ImagenBin, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ImagenBin{}, errors.New("falta la url de la imagen")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ImagenBin{}, fmt.Errorf("URL inválida: %q", raw)
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	host := strings.ToLower(u.Hostname())
	if host != "univalle.edu.co" && !strings.HasSuffix(host, ".univalle.edu.co") {
		return ImagenBin{}, fmt.Errorf("solo leo imágenes de *.univalle.edu.co (recibí %s)", host)
	}
	b, err := s.HTTP.FetchFile(ctx, u.String(), ttlImagen, func(b []byte) bool {
		return strings.HasPrefix(http.DetectContentType(b), "image/")
	})
	if err != nil {
		if errors.Is(err, httpx.ErrContenido) {
			return ImagenBin{}, errors.New("la URL no devolvió una imagen (puede ser HTML u otro archivo)")
		}
		return ImagenBin{}, err
	}
	data, mime, ancho, alto, err := prepararImagen(b)
	if err != nil {
		return ImagenBin{}, err
	}
	return ImagenBin{Data: data, MIME: mime, URL: u.String(), Ancho: ancho, Alto: alto}, nil
}

func prepararImagen(b []byte) (data []byte, mime string, ancho, alto int, err error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, "", 0, 0, errors.New("el archivo no es una imagen compatible (PNG, JPEG, GIF o WebP)")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixelesImagen {
		return nil, "", 0, 0, fmt.Errorf("imagen demasiado grande (%dx%d)", cfg.Width, cfg.Height)
	}
	if len(b) <= pesoImagenLiviana && cfg.Width <= maxLadoImagen && cfg.Height <= maxLadoImagen {
		if format == "jpeg" {
			format = "image/jpeg"
		} else {
			format = "image/" + format
		}
		return b, format, cfg.Width, cfg.Height, nil
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("no pude decodificar la imagen: %w", err)
	}
	w, h := cfg.Width, cfg.Height
	if w > h && w > maxLadoImagen {
		h = h * maxLadoImagen / w
		w = maxLadoImagen
	} else if h > maxLadoImagen {
		w = w * maxLadoImagen / h
		h = maxLadoImagen
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	stddraw.Draw(dst, dst.Bounds(), image.White, image.Point{}, stddraw.Src)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), stddraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, "", 0, 0, fmt.Errorf("no pude comprimir la imagen: %w", err)
	}
	return buf.Bytes(), "image/jpeg", w, h, nil
}
