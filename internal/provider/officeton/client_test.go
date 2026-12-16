package officeton

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IvanNas-cmd/bookfinder-by/internal/domain"
)

func TestClient_SearchSkipsMugsAndParsesMinskStores(t *testing.T) {
	const searchHTML = `
<html><body>
  <div class="prod-item">
    <a href="/articul/kruzhka-harry-potter-1/" class="prod-pic__link">Кружка Harry Potter</a>
    <span class="price-item__val_new">19.00</span>
  </div>
  <div class="prod-item">
    <a href="/articul/kniga-na-angliyskom-yazyke-harry-potter-909/" class="prod-pic__link">Книга на английском языке "Harry Potter and the Order of the Phoenix", Rowling J.K.</a>
    <span class="price-item__val_new">46.45</span>
  </div>
</body></html>`

	const detailHTML = `
<html><head>
  <meta property="og:image" content="/upload/cover.jpg" />
</head><body>
  <h1>Книга на английском языке "Harry Potter and the Order of the Phoenix", Rowling J.K. <span class="city-title__text">в Минске</span></h1>
  <span class="price-item__val_new">46.45</span>
  <div id="prod-tab-description"><div class="wrap-text">Harry Potter faces his fifth year at Hogwarts.</div></div>
  <div id="prod-tab-props"><table>
    <tr itemprop="additionalProperty"><td itemprop="name">Автор</td><td><span itemprop="value">Джоан Роулинг</span></td></tr>
    <tr itemprop="additionalProperty"><td itemprop="name">Язык</td><td><span itemprop="value">на английском</span></td></tr>
  </table></div>
  <div id="prod-tab-stores"><table><tbody>
    <tr>
      <td>ОфистонМаркет в ТРЦ Galleria Minsk</td>
      <td>220004, г. Минск, пр-т Победителей, 9 <div class="tab-stores__time">10-22</div></td>
      <td class="tab-stores__availability available2"><span>1 шт.</span></td>
    </tr>
    <tr>
      <td>ОфистонМаркет на Сурганова</td>
      <td>г. Минск, ул. Сурганова, 54</td>
      <td class="tab-stores__availability unavailable2">Нет в наличии</td>
    </tr>
  </tbody></table></div>
</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/" {
			_, _ = w.Write([]byte(searchHTML))
			return
		}
		_, _ = w.Write([]byte(detailHTML))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.baseURL = srv.URL

	offers, err := c.Search(context.Background(), "Harry Potter")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(offers) != 1 {
		t.Fatalf("expected 1 book (mug filtered out), got %d", len(offers))
	}
	got := offers[0]
	if got.Language != domain.LangEN || got.Author != "Джоан Роулинг" || got.PriceBYN != "46.45" {
		t.Fatalf("unexpected book metadata: %+v", got)
	}
	if got.MinskStoresCount() != 1 || got.Stores[0].Address != "220004, г. Минск, пр-т Победителей, 9" {
		t.Fatalf("unexpected Minsk stores: %+v", got.Stores)
	}
}
