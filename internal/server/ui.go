package server

// testConsoleHTML serves a lightweight local test console (and Telegram Mini App-compatible web view)
// on port 8080 so every bookstore provider, language filter, and search ranking can be tested in a browser.
const testConsoleHTML = `<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>BookFinder BY — Консоль поиска и тестирования</title>
  <style>
    :root {
      --bg: #f6f5f2;
      --surface: #ffffff;
      --ink: #18181b;
      --muted: #6b7280;
      --border: #e4e2dd;
      --accent: #b45309;
      --accent-soft: #fef3c7;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Inter, sans-serif;
      background: var(--bg);
      color: var(--ink);
      line-height: 1.5;
    }
    .wrap { max-width: 960px; margin: 0 auto; padding: 24px 16px 48px; }
    header { margin-bottom: 20px; }
    h1 { font-size: 22px; font-weight: 700; margin: 0 0 4px; letter-spacing: -0.02em; }
    .sub { color: var(--muted); font-size: 14px; margin: 0; }
    .panel {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 16px;
      margin-bottom: 16px;
    }
    .search-row { display: flex; gap: 8px; flex-wrap: wrap; }
    input[type="search"] {
      flex: 1 1 280px;
      padding: 10px 12px;
      border: 1px solid var(--border);
      border-radius: 8px;
      font-size: 15px;
      background: #fff;
      color: var(--ink);
    }
    button.primary {
      background: var(--accent);
      color: #fff;
      border: none;
      border-radius: 8px;
      padding: 10px 18px;
      font-size: 14px;
      font-weight: 600;
      cursor: pointer;
    }
    button.primary:disabled { opacity: 0.6; cursor: wait; }
    .controls { display: flex; gap: 16px; flex-wrap: wrap; margin-top: 12px; align-items: center; font-size: 13px; }
    .chips { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 12px; }
    .chip {
      background: var(--bg);
      border: 1px solid var(--border);
      color: var(--ink);
      border-radius: 999px;
      padding: 4px 10px;
      font-size: 12px;
      cursor: pointer;
    }
    .chip:hover { border-color: var(--accent); }
    .grid { display: grid; grid-template-columns: 1fr; gap: 12px; }
    @media (min-width: 760px) { .grid { grid-template-columns: 1.05fr 1fr; align-items: start; } }
    .item {
      border: 1px solid var(--border);
      background: var(--surface);
      border-radius: 10px;
      padding: 12px;
      cursor: pointer;
      transition: border-color .15s;
    }
    .item:hover, .item.active { border-color: var(--accent); }
    .badge {
      display: inline-block;
      font-size: 11px;
      padding: 2px 7px;
      border-radius: 6px;
      background: var(--bg);
      border: 1px solid var(--border);
      margin-right: 4px;
    }
    .badge.en { background: var(--accent-soft); border-color: #f59e0b; color: #92400e; }
    .title { font-weight: 600; font-size: 14px; margin: 6px 0 4px; }
    .meta { color: var(--muted); font-size: 13px; }
    .detail-cover { width: 120px; border-radius: 6px; border: 1px solid var(--border); float: right; margin: 0 0 12px 12px; }
    .stores { padding-left: 16px; margin: 8px 0; font-size: 13px; }
    a { color: var(--accent); text-decoration: none; }
    a:hover { text-decoration: underline; }
    .empty { color: var(--muted); font-size: 14px; padding: 12px 0; }
  </style>
</head>
<body>
  <div class="wrap">
    <header>
      <h1>BookFinder BY · Поиск и тест-стенд</h1>
      <p class="sub">Белкнига · Букваешка · Офистон Маркет · Читатель.by · Викитека · Internet Archive · Open Library</p>
    </header>

    <section class="panel">
      <form id="search-form" class="search-row">
        <input id="q" type="search" placeholder="Название книги или автор, например: Harry Potter или Достоевский Идиот" required minlength="2" />
        <button id="go" class="primary" type="submit">Найти</button>
      </form>
      <div class="controls">
        <label><input type="checkbox" id="only-en" /> Только оригиналы (EN)</label>
        <label>
          Регион:
          <select id="city">
            <option value="minsk" selected>Минск</option>
            <option value="belarus">Вся Беларусь</option>
          </select>
        </label>
        <span id="status" class="meta"></span>
      </div>
      <div class="chips">
        <button type="button" class="chip" data-q="Достоевский Идиот">Достоевский Идиот</button>
        <button type="button" class="chip" data-q="Harry Potter">Harry Potter (EN)</button>
        <button type="button" class="chip" data-q="The Great Gatsby">The Great Gatsby</button>
        <button type="button" class="chip" data-q="1984">1984</button>
        <button type="button" class="chip" data-q="Pride and Prejudice">Pride and Prejudice</button>
      </div>
    </section>

    <div class="grid">
      <section id="list" class="panel"><div class="empty">Выбери тестовый запрос выше или введи свой.</div></section>
      <section id="detail" class="panel"><div class="empty">Нажми на любое издание слева, чтобы посмотреть обложку, описание и адреса в Минске.</div></section>
    </div>
  </div>

  <script>
    let lastData = null;
    const form = document.getElementById('search-form');
    const qInput = document.getElementById('q');
    const onlyEn = document.getElementById('only-en');
    const citySel = document.getElementById('city');
    const statusEl = document.getElementById('status');
    const listEl = document.getElementById('list');
    const detailEl = document.getElementById('detail');
    const goBtn = document.getElementById('go');

    const srcName = { belkniga: 'Белкнига', bukvaeshka: 'Букваешка', officeton: 'Офистон Маркет', chitatel: 'Читатель.by' };
    const langName = { en: 'Оригинал EN', bilingual: 'Билингва', ru: 'Русский' };

    function esc(s) {
      return String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
    }

    async function runSearch(q) {
      if (!q || q.trim().length < 2) return;
      goBtn.disabled = true;
      statusEl.textContent = 'Ищу в магазинах и открытых библиотеках...';
      try {
        const params = new URLSearchParams({ q: q.trim(), lang: onlyEn.checked ? 'en' : 'all', city: citySel.value });
        const resp = await fetch('/api/search?' + params.toString());
        if (!resp.ok) throw new Error(await resp.text());
        lastData = await resp.json();
        statusEl.textContent = lastData.elapsed_ms + ' ms' + (lastData.from_cache ? ' · из кэша' : '') +
          (lastData.failed_sources && lastData.failed_sources.length ? ' · сбои: ' + lastData.failed_sources.join(', ') : '');
        renderList();
      } catch (e) {
        statusEl.textContent = 'Ошибка: ' + e.message;
      } finally {
        goBtn.disabled = false;
      }
    }

    function renderList() {
      const offers = (lastData && lastData.offers) || [];
      const digital = (lastData && lastData.digital) || [];
      if (!offers.length && !digital.length) {
        listEl.innerHTML = '<div class="empty">Совпадений не найдено. Попробуй снять фильтр оригинала или упростить запрос.</div>';
        detailEl.innerHTML = '<div class="empty">Нет данных для карточки.</div>';
        return;
      }
      let html = '';
      offers.forEach((o, i) => {
        const lCls = o.language === 'en' ? 'badge en' : 'badge';
        const lTxt = langName[o.language] || 'Книга';
        html += '<div class="item" data-kind="o" data-idx="' + i + '">' +
          '<span class="' + lCls + '">' + esc(lTxt) + '</span>' +
          '<span class="badge">' + esc(srcName[o.source] || o.source) + '</span>' +
          (o.price_byn ? '<span class="badge">' + esc(o.price_byn) + ' BYN</span>' : '') +
          '<div class="title">' + esc(o.title) + '</div>' +
          '<div class="meta">' + esc(o.author || '') + (o.stores && o.stores.length ? ' · точек: ' + o.stores.length : '') + '</div>' +
          '</div>';
      });
      digital.forEach((d, i) => {
        html += '<div class="item" data-kind="d" data-idx="' + i + '">' +
          '<span class="badge">Бесплатно</span><span class="badge">' + esc(d.source) + '</span>' +
          '<div class="title">' + esc(d.title) + '</div>' +
          '<div class="meta">' + esc(d.author || '') + '</div></div>';
      });
      listEl.innerHTML = html;
      listEl.querySelectorAll('.item').forEach(el => {
        el.addEventListener('click', () => {
          listEl.querySelectorAll('.item').forEach(x => x.classList.remove('active'));
          el.classList.add('active');
          if (el.dataset.kind === 'o') showOffer(offers[Number(el.dataset.idx)]);
          else showDigital(digital[Number(el.dataset.idx)]);
        });
      });
      if (offers.length) {
        listEl.querySelector('.item').classList.add('active');
        showOffer(offers[0]);
      } else if (digital.length) {
        listEl.querySelector('.item').classList.add('active');
        showDigital(digital[0]);
      }
    }

    function showOffer(o) {
      let html = '';
      if (o.cover_url) html += '<img class="detail-cover" src="' + esc(o.cover_url) + '" alt="" />';
      html += '<h3 style="margin:0 0 6px">' + esc(o.title) + '</h3>';
      if (o.author) html += '<div class="meta" style="margin-bottom:8px">Автор: ' + esc(o.author) + '</div>';
      if (o.price_byn) html += '<div style="font-weight:700;margin-bottom:8px">' + esc(o.price_byn) + ' BYN · ' + esc(srcName[o.source] || o.source) + '</div>';
      if (o.url) html += '<p><a href="' + esc(o.url) + '" target="_blank" rel="noopener">Открыть страницу товара →</a></p>';
      if (o.description) html += '<p style="font-size:13px">' + esc(o.description.slice(0, 500)) + '</p>';
      html += '<h4 style="margin:12px 0 4px">Адреса в наличии:</h4>';
      if (o.stores && o.stores.length) {
        html += '<ul class="stores">' + o.stores.map(s =>
          '<li><a href="https://yandex.by/maps/?text=' + encodeURIComponent(s.address) + '" target="_blank">' +
          esc(s.address) + '</a>' + (s.availability ? ' (' + esc(s.availability) + ')' : '') + '</li>'
        ).join('') + '</ul>';
      } else {
        html += '<div class="meta">Точные остатки по точкам не указаны или нет в выбранном городе.</div>';
      }
      detailEl.innerHTML = html;
    }

    function showDigital(d) {
      let links = [];
      if (d.reader_url) links.push('<a href="' + esc(d.reader_url) + '" target="_blank">Читать онлайн</a>');
      if (d.pdf_url) links.push('<a href="' + esc(d.pdf_url) + '" target="_blank">Скачать PDF</a>');
      if (d.epub_url) links.push('<a href="' + esc(d.epub_url) + '" target="_blank">Скачать EPUB</a>');
      detailEl.innerHTML = '<h3 style="margin:0 0 6px">' + esc(d.title) + '</h3>' +
        (d.author ? '<div class="meta">Автор: ' + esc(d.author) + '</div>' : '') +
        '<p class="meta">Источник: ' + esc(d.source) + '</p>' +
        '<p>' + (links.join(' · ') || 'Нет прямых ссылок') + '</p>';
    }

    form.addEventListener('submit', e => { e.preventDefault(); runSearch(qInput.value); });
    document.querySelectorAll('.chip').forEach(c => c.addEventListener('click', () => {
      qInput.value = c.dataset.q;
      runSearch(c.dataset.q);
    }));
    onlyEn.addEventListener('change', () => { if (qInput.value.trim()) runSearch(qInput.value); });
    citySel.addEventListener('change', () => { if (qInput.value.trim()) runSearch(qInput.value); });
  </script>
</body>
</html>
`
