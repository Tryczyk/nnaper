(function (window) {
  'use strict';

  const CANONICAL_LEVELS = [
    { order: 1, level: 'world', label: 'Ziemia', next: 'continent' },
    { order: 2, level: 'continent', label: 'Kontynent', next: 'country' },
    { order: 3, level: 'country', label: 'Kraj', next: 'voivodeship' },
    { order: 4, level: 'voivodeship', label: 'Województwo', next: 'county' },
    { order: 5, level: 'county', label: 'Powiat', next: 'commune' },
    { order: 6, level: 'commune', label: 'Gmina', next: 'locality' },
    { order: 7, level: 'locality', label: 'Miejscowość', next: 'district' },
    { order: 8, level: 'district', label: 'Dzielnica', next: 'street' },
    { order: 9, level: 'street', label: 'Ulica', next: null }
  ];

  const LEVEL_MAP = {};
  CANONICAL_LEVELS.forEach((lvl) => {
    LEVEL_MAP[lvl.level] = lvl;
  });

  function escapeHtml(val) {
    return String(val == null ? '' : val)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  function clampPercent(pct) {
    const num = Number(pct);
    return Number.isFinite(num) ? Math.max(0, Math.min(100, num)) : 0;
  }

  function formatPercent(pct) {
    const c = clampPercent(pct);
    if (c > 0 && c < 0.001) return '<0.001%';
    if (c > 0 && c < 0.01) return `${c.toFixed(3)}%`;
    return `${c.toFixed(2)}%`;
  }

  function formatDistance(meters) {
    const m = Math.max(0, Number(meters) || 0);
    return m >= 1000 ? `${(m / 1000).toFixed(2)} km` : `${Math.round(m)} m`;
  }

  function isValidBbox(bbox) {
    return Array.isArray(bbox) && bbox.length === 4 && bbox.every((v) => typeof v === 'number' && Number.isFinite(v));
  }

  function isValidCentroid(c) {
    return Boolean(c && typeof c.lon === 'number' && Number.isFinite(c.lon) && typeof c.lat === 'number' && Number.isFinite(c.lat));
  }

  function getLevelMeta(level) {
    return LEVEL_MAP[level] || CANONICAL_LEVELS[0];
  }

  function renderAuthRequired(els) {
    if (els.levelsBar) els.levelsBar.innerHTML = '';
    if (els.breadcrumbs) els.breadcrumbs.innerHTML = '';
    if (els.summaryCard) els.summaryCard.innerHTML = '';
    if (els.pagination) els.pagination.innerHTML = '';
    if (els.indexingBanner) els.indexingBanner.style.display = 'none';
    if (els.errorBanner) els.errorBanner.style.display = 'none';
    if (els.toolbar) els.toolbar.style.display = 'none';
    if (els.navRow) els.navRow.style.display = 'none';
    if (!els.resultsList) return;
    els.resultsList.innerHTML = `
      <div class="discovery-empty-box" id="discovery-auth-prompt">
        <div style="font-size:14px; font-weight:700; color:#f8fafc;">Wymagane logowanie</div>
        <div>Zaloguj się na swoje konto, aby wyświetlić statystyki odkrycia sieci drogowej dla swoich tras GPS.</div>
        <button type="button" id="btn-discovery-open-login" class="discovery-btn discovery-btn-primary">Otwórz panel logowania</button>
      </div>`;
  }

  function renderIndexingBanner(bannerEl, dataset) {
    if (!bannerEl) return;
    bannerEl.style.display = 'none';
    bannerEl.innerHTML = '';
  }

  function renderErrorBanner(bannerEl, message) {
    if (!bannerEl) return;
    if (message) {
      bannerEl.style.display = 'flex';
      bannerEl.textContent = message;
    } else {
      bannerEl.style.display = 'none';
      bannerEl.textContent = '';
    }
  }

  function renderLevelsBar(container, overviewLevels, activeLevel, isGlobalSearch) {
    if (!container) return;
    const byLevel = {};
    (Array.isArray(overviewLevels) ? overviewLevels : []).forEach((item) => {
      if (item && item.level) byLevel[item.level] = item;
    });

    container.innerHTML = CANONICAL_LEVELS.map((def) => {
      const stat = byLevel[def.level] || {};
      const total = Number(stat.total_units || 0);
      const visited = Number(stat.visited_units || 0);
      const pct = clampPercent(stat.coverage_percent || 0);
      const stepPctText = pct > 0 && pct < 0.1 ? '<0.1%' : `${pct.toFixed(1)}%`;
      const activeClass = !isGlobalSearch && activeLevel === def.level ? ' active' : '';
      return `
        <button type="button" class="discovery-level-step${activeClass}" data-level="${def.level}" title="${escapeHtml(def.label)}">
          <div class="discovery-level-step-top">
            <span>${escapeHtml(def.label)}</span>
            <span class="discovery-level-step-pct">${stepPctText}</span>
          </div>
          <div class="discovery-level-step-sub">${visited} / ${total}</div>
        </button>
      `;
    }).join('');
  }

  function renderBreadcrumbs(container, backBtn, state, unitsData) {
    if (backBtn) {
      const canGoBack = Boolean(state.parentId !== null || state.isGlobalSearch || state.level !== 'world');
      backBtn.disabled = !canGoBack;
    }
    if (!container) return;

    if (state.isGlobalSearch) {
      container.innerHTML = `
        <button type="button" class="discovery-crumb-btn" data-crumb-root="1">Wszystkie poziomy (Ziemia)</button>
        <span class="discovery-crumb-sep">&rsaquo;</span>
        <span>Wyszukiwanie globalne</span>
      `;
      return;
    }

    const crumbs = Array.isArray(unitsData && unitsData.breadcrumbs) ? unitsData.breadcrumbs : [];
    const levelMeta = getLevelMeta(state.level);
    const parts = [];

    crumbs.forEach((c) => {
      if (parts.length > 0) parts.push('<span class="discovery-crumb-sep">&rsaquo;</span>');
      parts.push(
        `<button type="button" class="discovery-crumb-btn" data-crumb-unit-id="${c.unit_id}" data-crumb-level="${escapeHtml(c.level)}">${escapeHtml(c.name)}</button>`
      );
    });

    if (parts.length > 0) parts.push('<span class="discovery-crumb-sep">&rsaquo;</span>');
    parts.push(`<span style="color:#f8fafc; font-weight:600;">${escapeHtml(levelMeta.label)}</span>`);
    container.innerHTML = parts.join('');
  }

  function renderSummaryCard(container, state, data, overviewLevels) {
    if (!container) return;
    if (state.isGlobalSearch) {
      const total = Number((data && data.total) || 0);
      container.innerHTML = `
        <div class="discovery-summary-top">
          <div class="discovery-summary-title">Wyszukiwanie globalne: "${escapeHtml(state.query)}"</div>
          <div class="discovery-summary-metrics"><span>Znalezionych pozycji: <strong>${total}</strong></span></div>
        </div>
      `;
      return;
    }

    const summary = (data && data.summary) || {};
    const levelMeta = getLevelMeta(state.level);
    const pct = clampPercent(summary.coverage_percent || 0);
    const totalLen = formatDistance(summary.total_length_m);
    const coveredLen = formatDistance(summary.covered_length_m);
    const totalUnits = Number(summary.total_units || 0);
    const visitedUnits = Number(summary.visited_units || 0);
    const parentName = data && data.parent && data.parent.name ? ` &mdash; ${escapeHtml(data.parent.name)}` : '';

    const overviewItem = (Array.isArray(overviewLevels) ? overviewLevels : []).find((l) => l.level === state.level);
    const partialFlag =
      summary.has_full_osm_data === false ||
      (data && data.parent && data.parent.has_full_osm_data === false) ||
      (overviewItem && overviewItem.has_full_osm_data === false);

    const partialBadge = partialFlag
      ? '<span class="discovery-badge-partial" title="Wybrany wycinek OSM nie zawiera pełnych granic dla tego poziomu">Częściowe dane OSM</span>'
      : '';

    const unitWord = state.level === 'street' ? 'ulic' : 'jednostek';

    container.innerHTML = `
      <div class="discovery-summary-top">
        <div class="discovery-summary-title">${escapeHtml(levelMeta.label)}${parentName} ${partialBadge}</div>
        <div class="discovery-summary-pct">${formatPercent(pct)}</div>
      </div>
      <div class="discovery-progress-track">
        <div class="discovery-progress-fill" style="width: ${pct.toFixed(2)}%;"></div>
      </div>
      <div class="discovery-summary-metrics">
        <span>Pokryte drogi: <strong>${coveredLen}</strong> / ${totalLen}</span>
        <span>Odwiedzone (${unitWord}): <strong>${visitedUnits}</strong> / ${totalUnits}</span>
      </div>
    `;
  }

  const WIKIDATA_CREST_CACHE = new Map();
  const WIKI_FALLBACK_CACHE = new Map();

  function applyCrestAndWiki(qid, data, root) {
    if (!data) return;
    if (data.crestUrl) {
      root.querySelectorAll(`img[data-wikidata="${qid}"]`).forEach((img) => {
        img.src = data.crestUrl;
        img.style.display = '';
      });
    }
    if (data.wikiUrl) {
      root.querySelectorAll(`a[data-wikidata-link="${qid}"]`).forEach((a) => {
        a.href = data.wikiUrl;
        a.style.display = '';
        a.removeAttribute('data-wiki-fallback');
      });
    }
  }

  function hydrateWikiFallbacks(container) {
    if (!container) return;
    const anchors = Array.from(container.querySelectorAll('a[data-wiki-fallback]'));
    const pending = [];

    anchors.forEach((a) => {
      let spec = null;
      try { spec = JSON.parse(a.dataset.wikiFallback); } catch (_) {}
      if (!spec || !Array.isArray(spec.titles) || spec.titles.length === 0) return;
      const cacheKey = `${spec.titles.join('|')}@${spec.requireCoord ? `${spec.lat},${spec.lon}` : 'any'}`;
      if (WIKI_FALLBACK_CACHE.has(cacheKey)) {
        const url = WIKI_FALLBACK_CACHE.get(cacheKey);
        if (url) {
          a.href = url;
          a.style.display = '';
        }
        return;
      }
      pending.push({ a, spec, cacheKey });
    });

    if (pending.length === 0) return;

    const allTitles = [];
    const seenTitle = new Set();
    pending.forEach(({ spec }) => {
      spec.titles.forEach((t) => {
        if (t && !seenTitle.has(t)) {
          seenTitle.add(t);
          allTitles.push(t);
        }
      });
    });

    const batches = [];
    for (let i = 0; i < allTitles.length; i += 45) {
      batches.push(allTitles.slice(i, i + 45));
    }

    const titleToPage = new Map();
    Promise.all(batches.map((batch) =>
      fetch(`https://pl.wikipedia.org/w/api.php?action=query&titles=${encodeURIComponent(batch.join('|'))}&prop=coordinates|pageprops&redirects=1&colimit=max&format=json&origin=*`)
        .then((r) => (r.ok ? r.json() : null))
        .then((json) => {
          const q = json && json.query;
          if (!q) return;
          const normMap = new Map();
          (q.normalized || []).forEach((n) => normMap.set(n.from, n.to));
          const redirMap = new Map();
          (q.redirects || []).forEach((r) => redirMap.set(r.from, r.to));
          const byFinalTitle = new Map();
          Object.values(q.pages || {}).forEach((p) => {
            if (p && p.title) byFinalTitle.set(p.title, p);
          });
          batch.forEach((orig) => {
            let cur = normMap.get(orig) || orig;
            for (let hops = 0; hops < 4 && redirMap.has(cur); hops++) {
              cur = redirMap.get(cur);
            }
            const page = byFinalTitle.get(cur);
            if (page) titleToPage.set(orig, page);
          });
        })
        .catch(() => {})
    )).then(() => {
      pending.forEach(({ a, spec, cacheKey }) => {
        let matchedUrl = '';
        for (const t of spec.titles) {
          const page = titleToPage.get(t);
          if (!page || !page.pageid) continue;
          if (page.pageprops && Object.prototype.hasOwnProperty.call(page.pageprops, 'disambiguation')) continue;
          if (spec.requireCoord && typeof spec.lat === 'number' && typeof spec.lon === 'number') {
            const coord = Array.isArray(page.coordinates) && page.coordinates[0];
            if (!coord || typeof coord.lat !== 'number' || typeof coord.lon !== 'number') continue;
            if (Math.abs(coord.lat - spec.lat) > 0.25 || Math.abs(coord.lon - spec.lon) > 0.35) continue;
          }
          matchedUrl = `https://pl.wikipedia.org/wiki/${encodeURIComponent(page.title.replace(/ /g, '_'))}`;
          break;
        }
        WIKI_FALLBACK_CACHE.set(cacheKey, matchedUrl);
        if (matchedUrl) {
          a.href = matchedUrl;
          a.style.display = '';
        }
      });
    });
  }

  function hydrateWikidataCrests(container) {
    if (!container) return;
    const nodes = Array.from(container.querySelectorAll('[data-wikidata], [data-wikidata-link]'));
    const missing = new Set();
    nodes.forEach((el) => {
      const qid = (el.dataset.wikidata || el.dataset.wikidataLink || '').trim();
      if (!/^Q\d+$/.test(qid)) return;
      if (WIKIDATA_CREST_CACHE.has(qid)) {
        applyCrestAndWiki(qid, WIKIDATA_CREST_CACHE.get(qid), container);
      } else {
        missing.add(qid);
      }
    });

    const list = Array.from(missing);
    const wdPromises = [];
    for (let i = 0; i < list.length; i += 50) {
      const batch = list.slice(i, i + 50);
      wdPromises.push(
        fetch(`https://www.wikidata.org/w/api.php?action=wbgetentities&ids=${encodeURIComponent(batch.join('|'))}&props=claims|sitelinks&format=json&origin=*`)
          .then((r) => (r.ok ? r.json() : null))
          .then((json) => {
            const entities = (json && json.entities) || {};
            batch.forEach((qid) => {
              const ent = entities[qid] || {};
              const claims = ent.claims;
              const pick = (prop) => {
                const arr = claims && claims[prop];
                return arr && arr[0] && arr[0].mainsnak && arr[0].mainsnak.datavalue && arr[0].mainsnak.datavalue.value;
              };
              const file = pick('P94') || pick('P41');
              const crestUrl = file ? `https://commons.wikimedia.org/wiki/Special:FilePath/${encodeURIComponent(file)}?width=48` : '';
              const sl = ent.sitelinks || {};
              let wikiUrl = '';
              if (sl.plwiki && sl.plwiki.title) {
                wikiUrl = `https://pl.wikipedia.org/wiki/${encodeURIComponent(sl.plwiki.title.replace(/ /g, '_'))}`;
              } else if (sl.enwiki && sl.enwiki.title) {
                wikiUrl = `https://en.wikipedia.org/wiki/${encodeURIComponent(sl.enwiki.title.replace(/ /g, '_'))}`;
              }
              const entry = { crestUrl, wikiUrl };
              WIKIDATA_CREST_CACHE.set(qid, entry);
              applyCrestAndWiki(qid, entry, container);
            });
          })
          .catch(() => {})
      );
    }
    Promise.all(wdPromises).then(() => hydrateWikiFallbacks(container));
  }

  function renderRoadBadges(item) {
    const raw = String(item.road_ref || '').trim().replace(/\b([ASE]|DK|DW)\s+(\d+)/gi, '$1$2');
    if (!raw) return '';
    const seen = new Set();
    const codes = [];
    raw.split(/[;,\s]+/).forEach((part) => {
      const code = part.trim().toUpperCase();
      if (!code || seen.has(code)) return;
      seen.add(code);
      codes.push(code);
    });
    const order = (c) => {
      if (/^A\d/.test(c)) return 1;
      if (/^S\d/.test(c)) return 2;
      if (/^DK\d/.test(c) || /^\d{1,2}[A-Z]?$/.test(c)) return 3;
      if (/^DW\d/.test(c) || /^\d{3}[A-Z]?$/.test(c)) return 4;
      if (/^E\d/.test(c)) return 5;
      return 9;
    };
    codes.sort((a, b) => order(a) - order(b));
    return codes.map((code) => {
      let cls = 'discovery-road-badge-other';
      if (/^A\d/.test(code)) cls = 'discovery-road-badge-a';
      else if (/^S\d/.test(code)) cls = 'discovery-road-badge-s';
      else if (/^E\d/.test(code)) cls = 'discovery-road-badge-e';
      else if (/^DK\d/.test(code) || /^\d{1,2}[A-Z]?$/.test(code)) cls = 'discovery-road-badge-dk';
      else if (/^DW\d/.test(code) || /^\d{3}[A-Z]?$/.test(code)) cls = 'discovery-road-badge-dw';
      return `<span class="discovery-road-badge ${cls}">${escapeHtml(code)}</span>`;
    }).join('');
  }

  function buildWikiFallbackSpec(item, isStreet) {
    const name = String(item.name || '').trim();
    const parent = String(item.parent_name || '').trim();
    const c = isValidCentroid(item.centroid) ? item.centroid : null;
    const lat = c ? Number(c.lat.toFixed(4)) : null;
    const lon = c ? Number(c.lon.toFixed(4)) : null;

    if (isStreet) {
      if (item.road_ref) {
        const parts = String(item.road_ref).split(/[;,\s]+/).map((p) => p.trim().toUpperCase()).filter(Boolean);
        const priority = (code) => {
          if (/^A\d+$/.test(code)) return 1;
          if (/^S\d+$/.test(code)) return 2;
          if (/^DK\d+[A-Z]?$/.test(code) || /^\d{1,2}[A-Z]?$/.test(code)) return 3;
          if (/^DW\d+[A-Z]?$/.test(code) || /^\d{3}[A-Z]?$/.test(code)) return 4;
          if (/^E\d+$/.test(code)) return 5;
          return 9;
        };
        parts.sort((a, b) => priority(a) - priority(b));
        const titles = [];
        parts.forEach((code) => {
          if (/^A\d+$/.test(code)) titles.push(`Autostrada ${code} (Polska)`);
          else if (/^S\d+$/.test(code)) titles.push(`Droga ekspresowa ${code}`);
          else if (/^DK(\d+[A-Z]?)$/.test(code)) titles.push(`Droga krajowa nr ${code.slice(2)}`);
          else if (/^\d{1,2}[A-Z]?$/.test(code)) titles.push(`Droga krajowa nr ${code}`);
          else if (/^DW(\d+[A-Z]?)$/.test(code)) titles.push(`Droga wojewódzka nr ${code.slice(2)}`);
          else if (/^\d{3}[A-Z]?$/.test(code)) titles.push(`Droga wojewódzka nr ${code}`);
          else if (/^E\d+$/.test(code)) titles.push(`Trasa europejska ${code}`);
        });
        if (titles.length > 0) return { titles, requireCoord: false, lat, lon };
      }
      if (name && parent && c) {
        const hasPrefix = /^(ul\.|ulica|al\.|aleja|pl\.|plac|rondo|most|trasa|autostrada|obwodnica|estakada|tunel|skwer|bulwar)\b/i.test(name);
        const titles = hasPrefix
          ? [`${name} (${parent})`, name]
          : [`Ulica ${name} (${parent})`, `Ulica ${name}`];
        return { titles, requireCoord: true, lat, lon };
      }
      return null;
    }

    if (!name) return null;
    const voivMatch = String(item.breadcrumbs_text || '').match(/województwo\s+[a-ząćęłńóśźż-]+/i);
    const voiv = voivMatch ? voivMatch[0].toLowerCase() : '';
    const titles = [];
    if (item.level === 'district') {
      if (parent) titles.push(`${name} (${parent})`);
      titles.push(name);
      return { titles, requireCoord: true, lat, lon };
    }
    if (item.level === 'locality') {
      if (voiv) titles.push(`${name} (${voiv})`);
      if (parent) titles.push(`${name} (${parent})`);
      titles.push(name);
      return { titles, requireCoord: true, lat, lon };
    }
    if (item.level === 'commune' || item.level === 'county') {
      titles.push(name);
      return { titles, requireCoord: true, lat, lon };
    }
    titles.push(name);
    return { titles, requireCoord: false, lat, lon };
  }

  function renderResultRow(item) {
    const isStreet = item.level === 'street' || item.street_id !== null;
    const pct = clampPercent(item.coverage_percent || 0);
    const hasBbox = isValidBbox(item.bbox);
    const hasCentroid = isValidCentroid(item.centroid);
    const canMap = isStreet ? (hasBbox || hasCentroid) : hasBbox;

    const subParts = [];
    if (item.breadcrumbs_text) subParts.push(escapeHtml(item.breadcrumbs_text));
    else if (item.parent_name) subParts.push(escapeHtml(item.parent_name));
    if (!isStreet) {
      subParts.push(`Ulice: ${Number(item.visited_streets_count || 0)} / ${Number(item.total_streets_count || 0)}`);
    }

    const visitedBadge = item.is_visited
      ? '<span class="discovery-item-visited-tag">Odwiedzona</span>'
      : '';
    const partialBadge = item.has_full_osm_data === false
      ? '<span class="discovery-badge-partial">Częściowe OSM</span>'
      : '';

    const NEXT_LEVEL_LABEL = {
      world: 'Przejdź do kontynentów',
      continent: 'Przejdź do krajów',
      country: 'Przejdź do województw',
      voivodeship: 'Przejdź do powiatów',
      county: 'Przejdź do gmin',
      commune: 'Przejdź do miejscowości',
      locality: 'Przejdź do dzielnic',
      district: 'Przejdź do ulic'
    };
    const nextActionText = item.child_units_count === 0
      ? 'Przejdź do ulic'
      : (NEXT_LEVEL_LABEL[item.level] || 'Otwórz');
    const openBtnLabel = item.name ? `${nextActionText} w ${escapeHtml(item.name)}` : nextActionText;
    const openBtnHtml = !isStreet && item.unit_id !== null
      ? `<button type="button" class="discovery-btn discovery-btn-primary" data-action="open" data-unit-id="${item.unit_id}" data-level="${escapeHtml(item.level)}" data-child-count="${Number(item.child_units_count || 0)}" data-name="${escapeHtml(item.name)}">${openBtnLabel}</button>`
      : '';
    const streetsBtnHtml = !isStreet && item.unit_id !== null && item.child_units_count !== 0
      ? `<button type="button" class="discovery-btn discovery-btn-accent" data-action="streets" data-unit-id="${item.unit_id}">Ulice</button>`
      : '';

    const mapBtnAttrs = canMap
      ? `data-action="map" data-unit-id="${item.unit_id || ''}" data-street-id="${item.street_id || ''}" data-name="${escapeHtml(item.name || '')}" data-bbox="${hasBbox ? escapeHtml(JSON.stringify(item.bbox)) : ''}" data-centroid="${hasCentroid ? escapeHtml(JSON.stringify(item.centroid)) : ''}"`
      : 'disabled aria-disabled="true" title="Brak zasięgu geometrycznego na mapie"';

    const crestHtml = !isStreet && item.wikidata
      ? `<img class="discovery-unit-crest" data-wikidata="${escapeHtml(item.wikidata)}" alt="" style="display:none;" loading="lazy" onerror="this.style.display='none'">`
      : '';
    const wikiFallbackSpec = buildWikiFallbackSpec(item, isStreet);
    const wikiFallbackAttr = wikiFallbackSpec
      ? ` data-wiki-fallback="${escapeHtml(JSON.stringify(wikiFallbackSpec))}"`
      : '';
    const wikiBtnHtml = (item.wikidata || wikiFallbackSpec)
      ? `<a class="discovery-wiki-btn"${item.wikidata ? ` data-wikidata-link="${escapeHtml(item.wikidata)}"` : ''}${wikiFallbackAttr} target="_blank" rel="noopener noreferrer" title="Wikipedia" style="display:none;">W</a>`
      : '';
    const roadBadgesHtml = isStreet ? renderRoadBadges(item) : '';

    return `
      <div class="discovery-item-row">
        <div class="discovery-item-main">
          <div class="discovery-item-name-row">
            ${crestHtml}
            <span class="discovery-item-name">${escapeHtml(item.name)}</span>
            ${roadBadgesHtml}
            ${visitedBadge}
            ${partialBadge}
          </div>
          <div class="discovery-item-sub">${subParts.join(' &bull; ')}</div>
        </div>
        <div class="discovery-item-metrics">
          <div class="discovery-item-metrics-top">
            <span>${formatDistance(item.covered_length_m)} / ${formatDistance(item.total_length_m)}</span>
            <strong>${formatPercent(pct)}</strong>
          </div>
          <div class="discovery-progress-track">
            <div class="discovery-progress-fill" style="width: ${pct.toFixed(2)}%;"></div>
          </div>
        </div>
        <div class="discovery-item-actions">
          ${wikiBtnHtml}
          ${openBtnHtml}
          ${streetsBtnHtml}
          <button type="button" class="discovery-btn" ${mapBtnAttrs}>Mapa</button>
        </div>
      </div>
    `;
  }

  function renderResultsList(container, state, data) {
    if (!container) return;
    const items = Array.isArray(data && data.items) ? data.items : [];
    if (items.length === 0) {
      const levelMeta = getLevelMeta(state.level);
      const hasParent = Boolean(data && data.parent && data.parent.unit_id);
      const canFallbackStreets = Boolean(
        !state.isGlobalSearch &&
        hasParent &&
        levelMeta.order >= 4 &&
        levelMeta.order <= 8 &&
        (data.fallback_street_available === true || (!state.query && !state.visitedOnly))
      );

      let msg = 'Brak wyników spełniających kryteria.';
      if (!state.isGlobalSearch && !state.query && !state.visitedOnly && levelMeta.order >= 4 && levelMeta.order <= 8) {
        msg = 'Brak podjednostek na tym poziomie w danych OSM.';
      }

      const ctaHtml = canFallbackStreets
        ? `<button type="button" id="btn-discovery-show-streets" class="discovery-btn discovery-btn-accent" data-parent-id="${data.parent.unit_id}">Pokaż ulice</button>`
        : '';

      container.innerHTML = `
        <div class="discovery-empty-box">
          <div>${escapeHtml(msg)}</div>
          ${ctaHtml}
        </div>
      `;
      return;
    }

    container.innerHTML = items.map(renderResultRow).join('');
    hydrateWikidataCrests(container);
  }

  function renderPagination(container, data) {
    if (!container) return;
    const total = Number((data && data.total) || 0);
    const limit = Number((data && data.limit) || 50);
    const offset = Number((data && data.offset) || 0);
    if (total <= 0) {
      container.innerHTML = '';
      return;
    }
    const from = offset + 1;
    const to = Math.min(total, offset + limit);
    const hasPrev = offset > 0;
    const hasNext = offset + limit < total;

    container.innerHTML = `
      <span>Wyświetlono ${from}&ndash;${to} z ${total}</span>
      <div style="display:flex; gap:6px;">
        <button type="button" class="discovery-btn" data-page="prev" ${hasPrev ? '' : 'disabled'}>Poprzednia</button>
        <button type="button" class="discovery-btn" data-page="next" ${hasNext ? '' : 'disabled'}>Następna</button>
      </div>
    `;
  }

  function getEls() {
    const g = (id) => window.document.getElementById(id);
    return {
      modal: g('discovery-stats-modal'), profileSelect: g('discovery-profile-select'),
      btnRefresh: g('btn-discovery-refresh'), btnClose: g('btn-close-discovery'),
      indexingBanner: g('discovery-indexing-banner'), errorBanner: g('discovery-error-banner'),
      levelsBar: g('discovery-levels-bar'), navRow: g('discovery-nav-row'),
      btnBack: g('btn-discovery-back'), breadcrumbs: g('discovery-breadcrumbs'),
      toolbar: g('discovery-toolbar'), searchInput: g('discovery-search-input'),
      chkGlobalSearch: g('chk-discovery-global-search'), sortSelect: g('discovery-sort-select'),
      chkVisitedOnly: g('chk-discovery-visited-only'), summaryCard: g('discovery-summary-card'),
      resultsList: g('discovery-results-list'), pagination: g('discovery-pagination')
    };
  }

  function populateProfileSelect(selectEl, profiles, activeId) {
    if (!selectEl) return;
    const opts = ['<option value="">Wszystkie profile</option>'];
    (Array.isArray(profiles) ? profiles : []).forEach((p) => {
      const sel = p.profile_id === activeId ? ' selected' : '';
      opts.push(`<option value="${escapeHtml(p.profile_id)}"${sel}>${escapeHtml(p.name || 'Profil')}</option>`);
    });
    selectEl.innerHTML = opts.join('');
    selectEl.value = activeId || '';
  }

  window.DiscoveryUI = {
    CANONICAL_LEVELS, getLevelMeta, isValidBbox, isValidCentroid, getEls, populateProfileSelect,
    renderAuthRequired, renderIndexingBanner, renderErrorBanner, renderLevelsBar,
    renderBreadcrumbs, renderSummaryCard, renderResultsList, renderPagination
  };
})(window);
