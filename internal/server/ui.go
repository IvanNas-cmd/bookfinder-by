package server

// testConsoleHTML serves an editorial bookshop web interface and live test bench on port 8080.
const testConsoleHTML = `<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>BookFinder BY — Книжный поиск по Минску и открытым библиотекам</title>
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%23154734' stroke-width='2' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20'/%3E%3C/svg%3E" />
  <link rel="preconnect" href="https://fonts.googleapis.com" />
  <link rel="preconnect" href="https://fonts.gstatic.com" crossorigin />
  <link href="https://fonts.googleapis.com/css2?family=Cormorant+Garamond:ital,wght@0,600;0,700;1,600&family=Inter:wght@400;500;600&family=JetBrains+Mono:wght@400;500&display=swap" rel="stylesheet" />
  <style>
    :root {
      --bg: #f7f7f4;
      --surface: #ffffff;
      --surface-alt: #efefea;
      --ink: #111315;
      --muted: #525866;
      --border: #e1e1d8;
      --accent: #154734;
      --accent-hover: #0e3224;
      --accent-soft: #e7f3ed;
      --accent-ink: #0f3a29;
      --shadow-sm: 0 1px 2px rgba(17, 19, 21, 0.04);
      --shadow-book: 6px 10px 24px rgba(17, 19, 21, 0.14), 1px 2px 6px rgba(17, 19, 21, 0.08);
      --font-display: "Cormorant Garamond", Georgia, serif;
      --font-sans: "Inter", -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
      --font-mono: "JetBrains Mono", ui-monospace, monospace;
    }

    * { box-sizing: border-box; }

    body {
      margin: 0;
      background: var(--bg);
      color: var(--ink);
      font-family: var(--font-sans);
      font-size: 15px;
      line-height: 1.55;
      -webkit-font-smoothing: antialiased;
    }

    a { color: var(--accent); text-decoration: none; }
    a:hover { text-decoration: underline; }

    button:focus-visible, input:focus-visible, select:focus-visible, a:focus-visible {
      outline: 2px solid var(--accent);
      outline-offset: 2px;
    }

    .page {
      max-width: 1120px;
      margin: 0 auto;
      padding: 24px 20px 56px;
    }

    /* Editorial Top Header */
    .masthead {
      display: flex;
      flex-wrap: wrap;
      justify-content: space-between;
      align-items: baseline;
      gap: 12px 24px;
      padding-bottom: 16px;
      border-bottom: 1px solid var(--border);
      margin-bottom: 24px;
    }

    .brand {
      display: flex;
      flex-wrap: wrap;
      align-items: baseline;
      gap: 4px 12px;
    }

    .brand-title {
      font-family: var(--font-display);
      font-size: 32px;
      font-weight: 700;
      line-height: 1.05;
      letter-spacing: -0.02em;
      white-space: nowrap;
      margin: 0;
    }

    .brand-sub {
      color: var(--muted);
      font-size: 13px;
    }

    .sources-note {
      color: var(--muted);
      font-size: 13px;
    }

    /* Search Bar & Controls */
    .search-shell {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      padding: 16px;
      box-shadow: var(--shadow-sm);
      margin-bottom: 24px;
    }

    .search-form {
      display: flex;
      gap: 10px;
      flex-wrap: wrap;
    }

    .input-wrap {
      position: relative;
      flex: 1 1 320px;
      display: flex;
      align-items: center;
    }

    .input-icon {
      position: absolute;
      left: 14px;
      color: var(--muted);
      pointer-events: none;
      display: flex;
    }

    .search-input {
      width: 100%;
      min-height: 44px;
      padding: 10px 14px 10px 40px;
      border: 1px solid var(--border);
      border-radius: 8px;
      background: var(--bg);
      color: var(--ink);
      font-family: var(--font-sans);
      font-size: 15px;
      transition: border-color 150ms ease, background 150ms ease;
    }

    .search-input:focus {
      background: var(--surface);
      border-color: var(--accent);
      outline: none;
    }

    .btn-primary {
      min-height: 44px;
      padding: 0 22px;
      border: none;
      border-radius: 8px;
      background: var(--accent);
      color: #ffffff;
      font-family: var(--font-sans);
      font-size: 14px;
      font-weight: 600;
      cursor: pointer;
      transition: background 150ms ease;
    }

    .btn-primary:hover { background: var(--accent-hover); }
    .btn-primary:disabled { opacity: 0.6; cursor: wait; }

    .toolbar {
      display: flex;
      flex-wrap: wrap;
      justify-content: space-between;
      align-items: center;
      gap: 12px 20px;
      margin-top: 14px;
      padding-top: 14px;
      border-top: 1px solid var(--border);
    }

    .filters {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 12px;
    }

    .segmented {
      display: inline-flex;
      background: var(--surface-alt);
      padding: 3px;
      border-radius: 8px;
      border: 1px solid var(--border);
    }

    .seg-btn {
      min-height: 32px;
      padding: 4px 12px;
      border: none;
      background: transparent;
      color: var(--muted);
      font-family: var(--font-sans);
      font-size: 13px;
      font-weight: 500;
      border-radius: 6px;
      cursor: pointer;
      transition: background 150ms ease, color 150ms ease;
    }

    .seg-btn[aria-pressed="true"] {
      background: var(--surface);
      color: var(--ink);
      box-shadow: var(--shadow-sm);
    }

    .samples {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 6px;
    }

    .samples-label {
      color: var(--muted);
      font-size: 12px;
      margin-right: 4px;
    }

    .sample-btn {
      min-height: 30px;
      padding: 4px 10px;
      border: 1px solid var(--border);
      background: var(--surface);
      color: var(--ink);
      border-radius: 6px;
      font-size: 12px;
      cursor: pointer;
      transition: border-color 150ms ease, background 150ms ease;
    }

    .sample-btn:hover {
      border-color: var(--accent);
      background: var(--accent-soft);
      color: var(--accent-ink);
    }

    .status-bar {
      font-size: 12px;
      color: var(--muted);
      font-family: var(--font-mono);
      margin-top: 10px;
      min-height: 18px;
    }

    /* Two-Column Catalog + Reading Sheet */
    .catalog-grid {
      display: grid;
      grid-template-columns: 1fr;
      gap: 20px;
      align-items: start;
    }

    @media (min-width: 820px) {
      .catalog-grid {
        grid-template-columns: 380px 1fr;
      }
      .results-panel {
        position: sticky;
        top: 20px;
      }
      .list-body {
        max-height: calc(100vh - 110px);
      }
    }

    .panel {
      background: var(--surface);
      border: 1px solid var(--border);
      border-radius: 12px;
      box-shadow: var(--shadow-sm);
      overflow: hidden;
    }

    .panel-head {
      padding: 12px 16px;
      border-bottom: 1px solid var(--border);
      display: flex;
      justify-content: space-between;
      align-items: center;
      background: var(--surface);
    }

    .panel-title {
      margin: 0;
      font-size: 13px;
      font-weight: 600;
      color: var(--muted);
    }

    .list-body {
      max-height: 440px;
      overflow-y: auto;
      scrollbar-width: thin;
      scrollbar-color: var(--border) transparent;
    }

    .edition-row {
      width: 100%;
      text-align: left;
      background: var(--surface);
      border: none;
      border-bottom: 1px solid var(--border);
      padding: 14px 16px;
      display: flex;
      gap: 12px;
      cursor: pointer;
      font-family: var(--font-sans);
      transition: background 140ms ease;
    }

    .edition-row:last-child { border-bottom: none; }
    .edition-row:hover { background: var(--bg); }
    .edition-row.active {
      background: var(--accent-soft);
      box-shadow: inset 3px 0 0 var(--accent);
    }

    .thumb {
      width: 44px;
      height: 64px;
      flex-shrink: 0;
      border-radius: 3px;
      background: var(--surface-alt);
      border: 1px solid var(--border);
      object-fit: cover;
      display: flex;
      align-items: center;
      justify-content: center;
      color: var(--muted);
    }

    .row-main { min-width: 0; flex: 1; }

    .row-badges {
      display: flex;
      flex-wrap: wrap;
      gap: 6px;
      margin-bottom: 4px;
    }

    .tag {
      display: inline-flex;
      align-items: center;
      font-size: 11px;
      font-weight: 500;
      padding: 2px 7px;
      border-radius: 4px;
      background: var(--surface-alt);
      color: var(--muted);
    }

    .tag.en {
      background: var(--accent-soft);
      color: var(--accent-ink);
      font-weight: 600;
    }

    .row-title {
      font-size: 14px;
      font-weight: 600;
      color: var(--ink);
      line-height: 1.35;
      margin-bottom: 3px;
    }

    .row-meta {
      font-size: 12px;
      color: var(--muted);
      display: flex;
      justify-content: space-between;
      align-items: baseline;
      gap: 8px;
    }

    .row-meta > span:first-child {
      min-width: 0;
    }

    .row-price {
      font-family: var(--font-mono);
      font-weight: 500;
      color: var(--ink);
      white-space: nowrap;
      flex-shrink: 0;
    }

    .group-divider {
      padding: 8px 16px;
      font-size: 12px;
      font-weight: 600;
      color: var(--muted);
      background: var(--bg);
      border-bottom: 1px solid var(--border);
    }

    /* Reading Sheet (Detail Panel) */
    .detail-sheet {
      padding: 24px;
    }

    .book-hero {
      display: flex;
      gap: 24px;
      flex-wrap: wrap;
      align-items: flex-start;
      padding-bottom: 20px;
      border-bottom: 1px solid var(--border);
    }

    .book-cover-frame {
      position: relative;
      width: 148px;
      flex-shrink: 0;
      border-radius: 4px 6px 6px 4px;
      overflow: hidden;
      box-shadow: var(--shadow-book);
      background: var(--surface-alt);
      aspect-ratio: 2 / 3;
      display: flex;
      align-items: center;
      justify-content: center;
      color: var(--muted);
    }

    .book-cover-frame::after {
      content: "";
      position: absolute;
      inset: 0 auto 0 0;
      width: 8px;
      background: linear-gradient(90deg, rgba(0,0,0,0.16), rgba(255,255,255,0.14) 55%, transparent);
      pointer-events: none;
    }

    .book-cover-frame img {
      width: 100%;
      height: 100%;
      object-fit: cover;
      display: block;
    }

    .book-info {
      flex: 1 1 260px;
      min-width: 0;
    }

    .book-title {
      font-family: var(--font-display);
      font-size: 28px;
      font-weight: 700;
      line-height: 1.15;
      margin: 8px 0 6px;
      color: var(--ink);
    }

    .book-author {
      font-size: 15px;
      color: var(--muted);
      margin: 0 0 14px;
    }

    .price-row {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 12px 16px;
      margin-top: 12px;
    }

    .price-big {
      font-family: var(--font-mono);
      font-size: 20px;
      font-weight: 500;
      color: var(--ink);
    }

    .btn-link {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      min-height: 40px;
      padding: 8px 16px;
      border-radius: 8px;
      background: var(--accent);
      color: #ffffff;
      font-size: 13px;
      font-weight: 600;
      text-decoration: none;
    }

    .btn-link:hover {
      background: var(--accent-hover);
      text-decoration: none;
    }

    .btn-secondary {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      min-height: 36px;
      padding: 6px 12px;
      border-radius: 6px;
      border: 1px solid var(--border);
      background: var(--surface);
      color: var(--ink);
      font-size: 13px;
      font-weight: 500;
    }

    .btn-secondary:hover {
      border-color: var(--accent);
      background: var(--accent-soft);
      text-decoration: none;
    }

    .section-block {
      padding-top: 20px;
    }

    .section-heading {
      font-size: 14px;
      font-weight: 600;
      margin: 0 0 10px;
      color: var(--ink);
    }

    .synopsis {
      margin: 0;
      color: #272b33;
      max-width: 68ch;
      font-size: 14px;
      line-height: 1.6;
    }

    .store-list {
      list-style: none;
      padding: 0;
      margin: 0;
      display: grid;
      gap: 8px;
    }

    .store-item {
      display: flex;
      justify-content: space-between;
      align-items: center;
      gap: 12px;
      padding: 10px 12px;
      background: var(--bg);
      border: 1px solid var(--border);
      border-radius: 8px;
      font-size: 13px;
    }

    .store-addr {
      display: flex;
      align-items: center;
      gap: 8px;
      min-width: 0;
      color: var(--ink);
      font-weight: 500;
    }

    .store-addr svg, .btn-link svg, .btn-secondary svg {
      flex-shrink: 0;
    }

    .store-avail {
      color: var(--accent-ink);
      font-size: 12px;
      font-weight: 500;
      white-space: nowrap;
    }

    .digital-cards {
      display: grid;
      gap: 8px;
    }

    .digital-card {
      padding: 12px;
      background: var(--bg);
      border: 1px solid var(--border);
      border-radius: 8px;
      display: flex;
      justify-content: space-between;
      align-items: center;
      flex-wrap: wrap;
      gap: 10px;
    }

    .digital-links {
      display: flex;
      gap: 8px;
      flex-wrap: wrap;
    }

    .empty-state {
      padding: 40px 24px;
      text-align: center;
      color: var(--muted);
      font-size: 14px;
    }

    .skeleton {
      height: 76px;
      margin: 12px 16px;
      border-radius: 8px;
      background: linear-gradient(90deg, var(--surface-alt) 25%, #f5f5f1 50%, var(--surface-alt) 75%);
      background-size: 200% 100%;
      animation: shimmer 1.2s infinite linear;
    }

    @keyframes shimmer {
      0% { background-position: 200% 0; }
      100% { background-position: -200% 0; }
    }

    @media (prefers-reduced-motion: reduce) {
      .skeleton { animation: none; }
      * { transition: none !important; }
    }
  </style>
</head>
<body>
  <div class="page">
    <header class="masthead">
      <div class="brand">
        <h1 class="brand-title">BookFinder BY</h1>
        <span class="brand-sub">Поиск книг по Минску и открытым библиотекам</span>
      </div>
      <div class="sources-note">Белкнига · Букваешка · Офистон Маркет · Читатель.by · Викитека · Archive.org</div>
    </header>

    <section class="search-shell" aria-label="Поиск книг">
      <form id="search-form" class="search-form">
        <div class="input-wrap">
          <span class="input-icon" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
          </span>
          <input id="q" class="search-input" type="search" placeholder="Название книги или фамилия автора (русский или English)" required minlength="2" aria-label="Название книги или автор" />
        </div>
        <button id="go" class="btn-primary" type="submit">Найти книгу</button>
      </form>

      <div class="toolbar">
        <div class="filters">
          <div class="segmented" role="group" aria-label="Язык издания">
            <button type="button" class="seg-btn" id="lang-all" aria-pressed="true">Все языки</button>
            <button type="button" class="seg-btn" id="lang-en" aria-pressed="false">Оригинал EN</button>
          </div>
          <div class="segmented" role="group" aria-label="Регион магазинов">
            <button type="button" class="seg-btn" id="city-minsk" aria-pressed="true">Минск</button>
            <button type="button" class="seg-btn" id="city-belarus" aria-pressed="false">Вся Беларусь</button>
          </div>
        </div>

        <div class="samples">
          <span class="samples-label">Быстрая проверка:</span>
          <button type="button" class="sample-btn" data-q="Достоевский Идиот">Достоевский Идиот</button>
          <button type="button" class="sample-btn" data-q="Harry Potter">Harry Potter (EN)</button>
          <button type="button" class="sample-btn" data-q="The Great Gatsby">The Great Gatsby</button>
          <button type="button" class="sample-btn" data-q="1984">1984</button>
        </div>
      </div>

      <div id="status" class="status-bar" aria-live="polite"></div>
    </section>

    <main class="catalog-grid">
      <section class="panel results-panel" aria-label="Найденные издания">
        <div class="panel-head">
          <h2 class="panel-title">Найденные издания</h2>
          <span id="count-label" class="panel-title">0</span>
        </div>
        <div id="list" class="list-body">
          <div class="empty-state">Выбери тестовый запрос или введи название книги выше.</div>
        </div>
      </section>

      <section class="panel" aria-label="Карточка выбранной книги">
        <div class="panel-head">
          <h2 class="panel-title">Карточка издания</h2>
          <span id="source-label" class="panel-title"></span>
        </div>
        <div id="detail" class="detail-sheet">
          <div class="empty-state">Нажми на любое издание слева — здесь появятся обложка, аннотация и точные адреса в Минске.</div>
        </div>
      </section>
    </main>
  </div>

  <script>
    const srcName = { belkniga: 'Белкнига', bukvaeshka: 'Букваешка', officeton: 'Офистон Маркет', chitatel: 'Читатель.by' };
    const digName = { 'wikisource.ru': 'Викитека', 'wikisource.en': 'Викитека (EN)', 'archive.org': 'Internet Archive', 'openlibrary': 'Open Library', 'gutendex': 'Project Gutenberg', 'gutenberg': 'Project Gutenberg' };
    const langName = { en: 'Оригинал EN', bilingual: 'Билингва', ru: 'Русский' };

    const pinSVG = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 10c0 6-8 12-8 12s-8-6-8-12a8 8 0 0 1 16 0Z"/><circle cx="12" cy="10" r="3"/></svg>';
    const extSVG = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><polyline points="15 3 21 3 21 9"/><line x1="10" y1="14" x2="21" y2="3"/></svg>';
    const bookSVG = '<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/></svg>';

    let state = { lang: 'all', city: 'minsk', data: null };
    const form = document.getElementById('search-form');
    const qInput = document.getElementById('q');
    const goBtn = document.getElementById('go');
    const statusEl = document.getElementById('status');
    const listEl = document.getElementById('list');
    const detailEl = document.getElementById('detail');
    const countEl = document.getElementById('count-label');
    const sourceEl = document.getElementById('source-label');

    function esc(s) {
      return String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
    }

    function setPressed(idA, idB, activeFirst) {
      document.getElementById(idA).setAttribute('aria-pressed', activeFirst ? 'true' : 'false');
      document.getElementById(idB).setAttribute('aria-pressed', activeFirst ? 'false' : 'true');
    }

    async function runSearch(q) {
      const clean = (q || '').trim();
      if (clean.length < 2) return;
      goBtn.disabled = true;
      statusEl.textContent = 'Ищем в 4 магазинах Минска и открытых библиотеках...';
      listEl.innerHTML = '<div class="skeleton"></div><div class="skeleton"></div><div class="skeleton"></div>';
      try {
        const params = new URLSearchParams({ q: clean, lang: state.lang, city: state.city });
        const resp = await fetch('/api/search?' + params.toString());
        if (!resp.ok) throw new Error(await resp.text());
        state.data = await resp.json();
        const errNote = (state.data.failed_sources && state.data.failed_sources.length)
          ? ' · не ответили: ' + state.data.failed_sources.join(', ')
          : '';
        statusEl.textContent = state.data.elapsed_ms + ' ms' + (state.data.from_cache ? ' · из кэша' : '') + errNote;
        renderList();
      } catch (e) {
        statusEl.textContent = 'Ошибка поиска: ' + e.message;
        listEl.innerHTML = '<div class="empty-state">Не удалось выполнить запрос. Попробуй ещё раз.</div>';
      } finally {
        goBtn.disabled = false;
      }
    }

    function renderList() {
      const offers = (state.data && state.data.offers) || [];
      const digital = (state.data && state.data.digital) || [];
      countEl.textContent = String(offers.length + digital.length);

      if (!offers.length && !digital.length) {
        listEl.innerHTML = '<div class="empty-state">' +
          (state.lang === 'en'
            ? 'Книг строго в оригинале (EN) не найдено. Переключи фильтр на «Все языки».'
            : 'Точных совпадений не найдено. Попробуй указать короче название или автора.') +
          '</div>';
        detailEl.innerHTML = '<div class="empty-state">Выберите другое условие поиска.</div>';
        sourceEl.textContent = '';
        return;
      }

      let html = '';
      if (offers.length) {
        html += '<div class="group-divider">Бумажные издания в магазинах</div>';
        offers.forEach((o, i) => {
          const lCls = o.language === 'en' ? 'tag en' : 'tag';
          const lTxt = langName[o.language] || 'Книга';
          const thumb = o.cover_url
            ? '<img class="thumb" src="' + esc(o.cover_url) + '" alt="" loading="lazy" onerror="this.outerHTML=\'<div class=thumb>\'+bookSVG+\'</div>\'" />'
            : '<div class="thumb">' + bookSVG + '</div>';
          const storesLabel = (o.stores && o.stores.length) ? 'точек: ' + o.stores.length : '';
          const metaLeft = [o.author, storesLabel].filter(Boolean).join(' · ');
          html += '<button type="button" class="edition-row" data-kind="o" data-idx="' + i + '">' +
            thumb +
            '<div class="row-main">' +
              '<div class="row-badges">' +
                '<span class="' + lCls + '">' + esc(lTxt) + '</span>' +
                '<span class="tag">' + esc(srcName[o.source] || o.source) + '</span>' +
              '</div>' +
              '<div class="row-title">' + esc(o.title) + '</div>' +
              '<div class="row-meta">' +
                '<span>' + esc(metaLeft) + '</span>' +
                (o.price_byn ? '<span class="row-price">' + esc(o.price_byn) + ' BYN</span>' : '') +
              '</div>' +
            '</div>' +
          '</button>';
        });
      }

      if (digital.length) {
        html += '<div class="group-divider">Открытые библиотеки (бесплатно)</div>';
        digital.forEach((d, i) => {
          html += '<button type="button" class="edition-row" data-kind="d" data-idx="' + i + '">' +
            '<div class="thumb">' + bookSVG + '</div>' +
            '<div class="row-main">' +
              '<div class="row-badges">' +
                '<span class="tag">Бесплатно</span>' +
                '<span class="tag">' + esc(digName[d.source] || d.source) + '</span>' +
              '</div>' +
              '<div class="row-title">' + esc(d.title) + '</div>' +
              '<div class="row-meta"><span>' + esc(d.author || 'Открытый архив') + '</span></div>' +
            '</div>' +
          '</button>';
        });
      }

      listEl.innerHTML = html;
      const rows = listEl.querySelectorAll('.edition-row');
      rows.forEach(btn => {
        btn.addEventListener('click', () => {
          rows.forEach(x => x.classList.remove('active'));
          btn.classList.add('active');
          if (btn.dataset.kind === 'o') showOffer(offers[Number(btn.dataset.idx)], digital);
          else showDigital(digital[Number(btn.dataset.idx)]);
        });
      });

      if (rows.length) {
        rows[0].classList.add('active');
        if (offers.length) showOffer(offers[0], digital);
        else showDigital(digital[0]);
      }
    }

    function showOffer(o, digital) {
      sourceEl.textContent = srcName[o.source] || o.source;
      const cover = o.cover_url
        ? '<img src="' + esc(o.cover_url) + '" alt="Обложка ' + esc(o.title) + '" onerror="this.parentElement.innerHTML=bookSVG" />'
        : bookSVG;
      const lCls = o.language === 'en' ? 'tag en' : 'tag';
      const lTxt = langName[o.language] || 'Издание';

      let html = '<div class="book-hero">' +
        '<div class="book-cover-frame">' + cover + '</div>' +
        '<div class="book-info">' +
          '<div class="row-badges"><span class="' + lCls + '">' + esc(lTxt) + '</span><span class="tag">' + esc(srcName[o.source] || o.source) + '</span></div>' +
          '<h3 class="book-title">' + esc(o.title) + '</h3>' +
          (o.author ? '<p class="book-author">' + esc(o.author) + '</p>' : '') +
          '<div class="price-row">' +
            (o.price_byn ? '<span class="price-big">' + esc(o.price_byn) + ' BYN</span>' : '') +
            (o.url ? '<a class="btn-link" href="' + esc(o.url) + '" target="_blank" rel="noopener">Открыть в магазине ' + extSVG + '</a>' : '') +
          '</div>' +
        '</div>' +
      '</div>';

      if (o.description) {
        html += '<div class="section-block"><h4 class="section-heading">Аннотация</h4><p class="synopsis">' + esc(o.description.slice(0, 650)) + '</p></div>';
      }

      html += '<div class="section-block"><h4 class="section-heading">Где купить и забрать</h4>';
      if (o.stores && o.stores.length) {
        html += '<ul class="store-list">' + o.stores.map(s =>
          '<li class="store-item">' +
            '<a class="store-addr" href="https://yandex.by/maps/?text=' + encodeURIComponent(s.address) + '" target="_blank" rel="noopener">' +
              pinSVG + '<span>' + esc(s.address) + '</span>' +
            '</a>' +
            '<span class="store-avail">' + esc(s.availability || 'В наличии') + '</span>' +
          '</li>'
        ).join('') + '</ul>';
      } else {
        html += '<p class="synopsis" style="color:var(--muted)">Точные остатки в выбранном регионе не указаны — проверь наличие на странице магазина или переключи на «Вся Беларусь».</p>';
      }
      html += '</div>';

      if (digital && digital.length) {
        html += '<div class="section-block"><h4 class="section-heading">Открытые библиотеки (бесплатно)</h4><div class="digital-cards">' +
          digital.slice(0, 3).map(renderDigitalCard).join('') +
        '</div></div>';
      }
      detailEl.innerHTML = html;
    }

    function showDigital(d) {
      sourceEl.textContent = digName[d.source] || d.source;
      detailEl.innerHTML =
        '<div class="row-badges"><span class="tag">Открытый доступ</span><span class="tag">' + esc(digName[d.source] || d.source) + '</span></div>' +
        '<h3 class="book-title">' + esc(d.title) + '</h3>' +
        (d.author ? '<p class="book-author">' + esc(d.author) + '</p>' : '') +
        '<div class="section-block">' + renderDigitalCard(d) + '</div>' +
        '<p class="synopsis" style="margin-top:16px;color:var(--muted)">Легальный открытый архив: книги в общественном достоянии и свободные издания.</p>';
    }

    function renderDigitalCard(d) {
      let links = [];
      if (d.reader_url) links.push('<a class="btn-secondary" href="' + esc(d.reader_url) + '" target="_blank" rel="noopener">Читать онлайн ' + extSVG + '</a>');
      if (d.pdf_url) links.push('<a class="btn-secondary" href="' + esc(d.pdf_url) + '" target="_blank" rel="noopener">PDF</a>');
      if (d.epub_url) links.push('<a class="btn-secondary" href="' + esc(d.epub_url) + '" target="_blank" rel="noopener">EPUB</a>');
      return '<div class="digital-card">' +
        '<div><div style="font-weight:600;font-size:13px">' + esc(d.title) + '</div>' +
        '<div style="font-size:12px;color:var(--muted)">' + esc(digName[d.source] || d.source) + (d.author ? ' · ' + esc(d.author) : '') + '</div></div>' +
        '<div class="digital-links">' + links.join('') + '</div>' +
      '</div>';
    }

    form.addEventListener('submit', e => { e.preventDefault(); runSearch(qInput.value); });
    document.querySelectorAll('.sample-btn').forEach(btn => btn.addEventListener('click', () => {
      qInput.value = btn.dataset.q;
      runSearch(btn.dataset.q);
    }));
    document.getElementById('lang-all').addEventListener('click', () => {
      state.lang = 'all'; setPressed('lang-all', 'lang-en', true);
      if (qInput.value.trim().length >= 2) runSearch(qInput.value);
    });
    document.getElementById('lang-en').addEventListener('click', () => {
      state.lang = 'en'; setPressed('lang-all', 'lang-en', false);
      if (qInput.value.trim().length >= 2) runSearch(qInput.value);
    });
    document.getElementById('city-minsk').addEventListener('click', () => {
      state.city = 'minsk'; setPressed('city-minsk', 'city-belarus', true);
      if (qInput.value.trim().length >= 2) runSearch(qInput.value);
    });
    document.getElementById('city-belarus').addEventListener('click', () => {
      state.city = 'belarus'; setPressed('city-minsk', 'city-belarus', false);
      if (qInput.value.trim().length >= 2) runSearch(qInput.value);
    });

    // Auto-run an initial sample on load so the screen immediately demonstrates real book data.
    qInput.value = 'Harry Potter';
    runSearch('Harry Potter');
  </script>
</body>
</html>
`
