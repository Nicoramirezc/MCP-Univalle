package menu

import (
	"strings"
	"testing"
)

const novedadesHTML = `<html><body>
<ul><li><div class="home-conviene-img"><a class="moduleItemImage" href="/index.php/component/k2/item/730-x" title="Continue reading &quot;Novedad en el servicio 18 y 19 de noviembre&quot;"><img src="a.jpg"></a></div>
<div class="home-conviene-text"><div class="home-conviene-titulo"><a class="moduleItemTitle" href="/index.php/component/k2/item/730-x">Novedad en el servicio 18 y 19 de noviembre</a></div>
<div class="home-conviene-paragraph">Les informamos que los días 18 y 19 de noviembre del 2026, no se prestará&#8230;<div class="leer-mas-enlace"><a class="moduleItemReadMore" href="/index.php/component/k2/item/730-x">Ver más</a></div></div></div></li>
<li><div class="home-conviene-img"><a class="moduleItemImage" href="/index.php/component/k2/item/727-y" title="Continue reading &quot;El Restaurante Universitario reactiva su servicio con instalaciones recuperadas.&quot;"><img src="b.jpg"></a></div>
<div class="home-conviene-text"><div class="home-conviene-titulo"><a class="moduleItemTitle" href="/index.php/component/k2/item/727-y">El Restaurante Universitario reactiva su...</a></div>
<div class="home-conviene-paragraph">Luego de culminar las reparaciones&#8230;<div class="leer-mas-enlace"><a href="/x">Ver más</a></div></div></div></li></ul>
<ul><li><div class="home-conviene-text"><div class="home-conviene-titulo"><a class="moduleItemTitle" href="/index.php/component/k2/item/730-x">Novedad en el servicio 18 y 19 de noviembre</a></div></div></li></ul>
</body></html>`

func TestParseNovedades(t *testing.T) {
	ns := ParseNovedades([]byte(novedadesHTML))
	if len(ns) != 2 {
		t.Fatalf("esperaba 2 novedades sin duplicados, obtuve %d: %+v", len(ns), ns)
	}
	if ns[0].Titulo != "Novedad en el servicio 18 y 19 de noviembre" || !strings.HasPrefix(ns[0].URL, "https://vicebienestar.univalle.edu.co/index.php/") {
		t.Errorf("primera: %+v", ns[0])
	}
	if strings.Contains(ns[0].Resumen, "Ver más") || !strings.HasPrefix(ns[0].Resumen, "Les informamos") {
		t.Errorf("resumen: %q", ns[0].Resumen)
	}
	if ns[1].Titulo != "El Restaurante Universitario reactiva su servicio con instalaciones recuperadas." {
		t.Errorf("título completo: %q", ns[1].Titulo)
	}
}
