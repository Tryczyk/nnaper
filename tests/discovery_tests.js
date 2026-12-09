/**
 * Black-box acceptance and regression tests for 9-level Discovery Statistics (Świat -> Ulica).
 * Invoked from tests/run_tests.js or standalone: node tests/discovery_tests.js
 */
const fs = require('fs');
const path = require('path');
const http = require('http');
const { execFileSync } = require('child_process');

const CANONICAL_LEVELS = [
  { order: 1, level: 'world', label: 'Świat' },
  { order: 2, level: 'continent', label: 'Kontynent' },
  { order: 3, level: 'country', label: 'Kraj' },
  { order: 4, level: 'voivodeship', label: 'Województwo' },
  { order: 5, level: 'county', label: 'Powiat' },
  { order: 6, level: 'commune', label: 'Gmina' },
  { order: 7, level: 'locality', label: 'Miejscowość' },
  { order: 8, level: 'district', label: 'Dzielnica' },
  { order: 9, level: 'street', label: 'Ulica' }
];
const EMOJI_RE = /\p{Extended_Pictographic}/u;
const ESM_SYNTAX_RE = /^\s*(?:import\s+[^('"]|export\s+(?:default|const|let|var|function|class|\{))/m;

function assertMetricInvariants(item, countAssert, label) {
  countAssert(typeof item.total_length_m === 'number' && Number.isFinite(item.total_length_m) && item.total_length_m >= 0, `${label}: invalid total_length_m=${item.total_length_m}`);
  countAssert(typeof item.covered_length_m === 'number' && Number.isFinite(item.covered_length_m) && item.covered_length_m >= 0, `${label}: invalid covered_length_m=${item.covered_length_m}`);
  countAssert(item.covered_length_m <= item.total_length_m + 1e-6, `${label}: covered_length_m (${item.covered_length_m}) > total_length_m (${item.total_length_m})`);
  countAssert(typeof item.coverage_percent === 'number' && Number.isFinite(item.coverage_percent) && item.coverage_percent >= 0 && item.coverage_percent <= 100, `${label}: coverage_percent out of [0,100]: ${item.coverage_percent}`);
}

async function runDiscoveryStaticTests({ rootDir, runSuite, countAssert }) {
  await runSuite('Discovery Static: składnia JS (node --check), brak import/export w IIFE, brak emoji w web/discovery*', () => {
    for (const relPath of ['web/discovery-ui.js', 'web/discovery-manager.js', 'web/discovery.css']) {
      const full = path.join(rootDir, relPath);
      countAssert(fs.existsSync(full), `Brak pliku ${relPath}`);
      const content = fs.readFileSync(full, 'utf8');
      countAssert(content.length > 100, `Plik ${relPath} jest zbyt krótki/pusty`);
      countAssert(!EMOJI_RE.test(content), `Plik ${relPath} zawiera niedozwolone znaki emoji`);
      if (relPath.endsWith('.js')) {
        execFileSync(process.execPath, ['--check', full], { stdio: 'pipe' });
        countAssert(!ESM_SYNTAX_RE.test(content), `Skrypt IIFE ${relPath} nie może zawierać składni import/export`);
        countAssert(content.includes('(function (window'), `${relPath} powinien używać wzorca IIFE`);
      }
    }
    const uiContent = fs.readFileSync(path.join(rootDir, 'web/discovery-ui.js'), 'utf8');
    for (const lvl of CANONICAL_LEVELS) {
      countAssert(uiContent.includes(`'${lvl.level}'`) && uiContent.includes(`'${lvl.label}'`), `Brak poziomu ${lvl.level} (${lvl.label}) w web/discovery-ui.js`);
    }
  });

  await runSuite('Discovery UI: kontrakty HTML/JS (#discovery-stats-modal, discovery.css, przyciski wejścia, 9-poziomowy stepper)', () => {
    const html = fs.readFileSync(path.join(rootDir, 'web/index.html'), 'utf8');
    const mainJs = fs.readFileSync(path.join(rootDir, 'web/main.js'), 'utf8');
    const authJs = fs.readFileSync(path.join(rootDir, 'web/auth-manager.js'), 'utf8');
    countAssert(html.includes('discovery.css'), 'web/index.html musi dołączać discovery.css');
    for (const id of ['btn-open-discovery-panel', 'discovery-stats-modal', 'discovery-levels-bar', 'discovery-breadcrumbs', 'discovery-search-input', 'discovery-results-list']) {
      countAssert(html.includes(`id="${id}"`), `Brak elementu #${id} w web/index.html`);
    }
    countAssert(mainJs.includes('./discovery-ui.js') && mainJs.includes('./discovery-manager.js'), 'web/main.js musi ładować discovery-ui.js i discovery-manager.js');
    countAssert(authJs.includes('btn-open-discovery-stats'), 'web/auth-manager.js musi udostępniać #btn-open-discovery-stats');

    const mgrJs = fs.readFileSync(path.join(rootDir, 'web/discovery-manager.js'), 'utf8');
    // Regression 2: global search limit (30) must match pagination step in discovery-manager.js
    const pagMatch = mgrJs.match(/if\s*\(els\.pagination\)\s*\{[\s\S]*?\n\s*\}/);
    countAssert(Boolean(pagMatch), 'Brak bloku obsługi paginacji els.pagination w web/discovery-manager.js');
    const pagBlock = pagMatch[0];
    const hardcodes30 = /params\.set\(\s*['"]limit['"]\s*,\s*['"]30['"]\s*\)/.test(mgrJs);
    const usesRawStateLimitOnly = pagBlock.includes('state.limit') && !pagBlock.includes('isGlobalSearch') && !pagBlock.includes('30');
    countAssert(!(hardcodes30 && usesRawStateLimitOnly), 'Paginacja global search w discovery-manager.js nie może krokować po state.limit (50) przy limit=30');

    // Regression 3: #btn-open-discovery-stats must not be double-bound across auth-manager.js and discovery-manager.js
    const authBindsStatsBtn = /querySelector\(\s*['"]#btn-open-discovery-stats['"]\s*\)[\s\S]{0,200}(?:\.onclick|addEventListener)/.test(authJs);
    const mgrBindsStatsBtn = /#btn-open-discovery-stats/.test(mgrJs);
    countAssert(authBindsStatsBtn !== mgrBindsStatsBtn, `#btn-open-discovery-stats musi być podpięty dokładnie w jednym miejscu (auth=${authBindsStatsBtn}, mgr=${mgrBindsStatsBtn})`);
  });
}

async function waitForOsmIndexed(httpRequest, token, maxWaitMs = 20000) {
  const deadline = Date.now() + maxWaitMs;
  let lastRes = null;
  while (Date.now() < deadline) {
    lastRes = await httpRequest('GET', '/api/discovery/overview', null, { Authorization: `Bearer ${token}` });
    if (lastRes.status !== 200 || !lastRes.json?.osm_dataset?.indexing_in_progress) return lastRes;
    await new Promise((r) => setTimeout(r, 1000));
  }
  return lastRes;
}

async function resolvePomorskieTrackCoords(httpRequest, token) {
  const plan = await httpRequest('POST', '/api/route/plan', {
    points: [[18.6466, 54.3520], [18.6120, 54.3790]], avoid_points: [], avoid_mode: 'high_cost', preferences: {}
  });
  if (plan.status === 200 && Array.isArray(plan.json?.coordinates) && plan.json.coordinates.length >= 6) {
    const raw = plan.json.coordinates;
    const step = Math.max(1, Math.floor(raw.length / 15));
    const sampled = [];
    for (let i = 0; i < raw.length; i += step) sampled.push(raw[i]);
    return sampled;
  }
  const sr = await httpRequest('GET', '/api/discovery/search?q=grunwaldzka&level=street', null, { Authorization: `Bearer ${token}` });
  const c = sr.status === 200 && sr.json?.items?.find((it) => it.centroid)?.centroid;
  if (c) return [[c.lon, c.lat], [c.lon + 0.0003, c.lat - 0.0002], [c.lon + 0.0006, c.lat - 0.0004]];
  return [[18.6041, 54.3822], [18.6050, 54.3814], [18.6059, 54.3806], [18.6068, 54.3798], [18.6077, 54.3790]];
}

async function runDiscoveryLiveTests({ API_BASE, httpRequest, runSuite, countAssert }) {
  let reachable = false;
  try {
    const h = await httpRequest('GET', '/api/health');
    reachable = Boolean(h && h.status === 200);
  } catch (_) {}
  if (!reachable) {
    if (process.env.NNAPER_REQUIRE_LIVE === '1') {
      await runSuite('Discovery API: połączenie z serwerem', () => countAssert(false, `Serwer API pod ${API_BASE} jest nieosiągalny`));
    } else {
      console.log(`  [SKIP] Live Discovery API suites skipped (API server at ${API_BASE} unreachable)`);
    }
    return;
  }

  let userBToken = '', userBProfileId = '', userCToken = '';
  try {
    await runSuite('Discovery API: izolacja autoryzacji (401 dla niezalogowanych i błędnych tokenów)', async () => {
      for (const [method, urlPath] of [['GET', '/api/discovery/overview'], ['GET', '/api/discovery/units?level=world'], ['GET', '/api/discovery/search?q=gdansk'], ['POST', '/api/discovery/refresh']]) {
        const res = await httpRequest(method, urlPath);
        countAssert(res.status === 401, `${method} ${urlPath} bez auth powinien zwrócić 401, otrzymano ${res.status}`);
        const bad = await httpRequest(method, urlPath, null, { Authorization: 'Bearer invalid_token_xyz_999' });
        countAssert(bad.status === 401, `${method} ${urlPath} z błędnym tokenem powinien zwrócić 401, otrzymano ${bad.status}`);
      }
    });

    await runSuite('Discovery API: świeży użytkownik B ma 0% na wszystkich 9 poziomach niezależnie od innych kont', async () => {
      const unameB = `disc_user_b_${Date.now()}`;
      const regB = await httpRequest('POST', '/api/auth/register', { username: unameB, password: 'TestPassword123!', email: `${unameB}@example.com` });
      countAssert(regB.status === 200 && regB.json?.token, `Rejestracja userB nie powiodła się: ${regB.status} ${regB.text}`);
      userBToken = regB.json.token;

      const profRes = await httpRequest('GET', '/api/auth/profiles', null, { Authorization: `Bearer ${userBToken}` });
      const profList = Array.isArray(profRes.json) ? profRes.json : profRes.json?.profiles;
      countAssert(profRes.status === 200 && Array.isArray(profList) && profList.length >= 1, 'Brak profilu dla nowego użytkownika B');
      userBProfileId = profList[0].profile_id;

      const ov = await waitForOsmIndexed(httpRequest, userBToken);
      countAssert(ov.status === 200 && ov.json, `Błąd GET /api/discovery/overview: ${ov.status} ${ov.text}`);
      countAssert(ov.json.osm_dataset?.indexed === true && ov.json.osm_dataset.admin_units_count > 0 && ov.json.osm_dataset.edges_count > 0, 'Dataset OSM musi być zaindeksowany');
      const levels = ov.json.levels;
      countAssert(Array.isArray(levels) && levels.length === 9, `Oczekiwano 9 poziomów, otrzymano ${levels?.length || 0}`);
      for (let i = 0; i < 9; i++) {
        const lvl = levels[i], exp = CANONICAL_LEVELS[i];
        countAssert(lvl.level === exp.level && lvl.label === exp.label && lvl.level_order === exp.order, `Niepoprawna definicja poziomu #${i}: ${JSON.stringify(lvl)}`);
        countAssert(lvl.covered_length_m === 0 && lvl.coverage_percent === 0 && lvl.visited_units === 0, `Świeży userB musi mieć 0 na poziomie ${lvl.level}`);
        countAssert(lvl.total_length_m > 0 && lvl.total_units > 0, `Poziom ${lvl.level} musi mieć niezerowe dane OSM`);
      }
    });

    await runSuite('Discovery API: wgranie śladu GPS na drodze w Pomorskiem aktualizuje pokrycie userB i izoluje userC', async () => {
      countAssert(Boolean(userBToken && userBProfileId), 'Wymagany userB z poprzedniego kroku');
      const trackCoords = await resolvePomorskieTrackCoords(httpRequest, userBToken);
      const baseMs = Date.UTC(2026, 5, 1, 10, 0, 0);
      for (let i = 0; i < trackCoords.length; i++) {
        const [lon, lat] = trackCoords[i];
        const ep = await httpRequest('POST', '/api/epoch', {
          profile_id: userBProfileId, latitude: lat, longitude: lon, speed_kmh: 45, timestamp: new Date(baseMs + i * 2000).toISOString()
        }, { Authorization: `Bearer ${userBToken}` });
        countAssert(ep.status === 200 && ep.json?.success, `Błąd tworzenia epoki #${i}: ${ep.status} ${ep.text}`);
      }

      const ref = await httpRequest('POST', `/api/discovery/refresh?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(ref.status === 200 && ref.json?.status === 'ok' && ref.json.refreshed_profiles >= 1, `Błąd POST /api/discovery/refresh: ${ref.status} ${ref.text}`);

      const ovB = await httpRequest('GET', `/api/discovery/overview?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(ovB.status === 200 && Array.isArray(ovB.json?.levels), 'Błąd /api/discovery/overview po wgraniu śladu');
      for (const lvl of ovB.json.levels) {
        assertMetricInvariants(lvl, countAssert, `overview(${lvl.level})`);
        countAssert(lvl.covered_length_m > 0 && lvl.coverage_percent > 0 && lvl.coverage_percent <= 100 && lvl.visited_units > 0,
          `Poziom ${lvl.level} po śladzie musi mieć niezerowe pokrycie: ${JSON.stringify(lvl)}`);
      }
      const worldLvl = ovB.json.levels.find((l) => l.level === 'world');
      countAssert(worldLvl && worldLvl.covered_length_m > 0 && worldLvl.covered_length_m < 1700 && worldLvl.coverage_percent > 0,
        `Krótki ślad (< 1.7 km, < 0.005%) na poziomie world musi dawać coverage_percent > 0: ${JSON.stringify(worldLvl)}`);

      const unameC = `disc_user_c_${Date.now()}`;
      const regC = await httpRequest('POST', '/api/auth/register', { username: unameC, password: 'TestPassword123!', email: `${unameC}@example.com` });
      countAssert(regC.status === 200 && regC.json?.token, 'Rejestracja userC nie powiodła się');
      userCToken = regC.json.token;

      const ovC = await httpRequest('GET', '/api/discovery/overview', null, { Authorization: `Bearer ${userCToken}` });
      countAssert(ovC.status === 200 && Array.isArray(ovC.json?.levels), 'Błąd /api/discovery/overview dla userC');
      for (const lvl of ovC.json.levels) {
        countAssert(lvl.covered_length_m === 0 && lvl.coverage_percent === 0 && lvl.visited_units === 0, `Izolacja: userC ma niezerowe pokrycie na ${lvl.level}`);
      }
      const unownedProf = await httpRequest('GET', `/api/discovery/overview?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userCToken}` });
      countAssert(unownedProf.status === 404, `Cudzy profile_id powinien zwrócić 404, otrzymano ${unownedProf.status}`);
    });

    await runSuite('Discovery API: pełne zejście hierarchiczne przez 9 poziomów (Świat -> Ulica) z niezmiennikami metryk', async () => {
      countAssert(Boolean(userBToken), 'Wymagany userB z wgranym śladem');
      let parentId = null;
      for (let i = 0; i < CANONICAL_LEVELS.length; i++) {
        const exp = CANONICAL_LEVELS[i];
        const qs = new URLSearchParams({ level: exp.level, sort: 'coverage_desc', limit: '50' });
        if (parentId !== null) qs.set('parent_id', String(parentId));
        const res = await httpRequest('GET', `/api/discovery/units?${qs.toString()}`, null, { Authorization: `Bearer ${userBToken}` });
        countAssert(res.status === 200 && res.json, `Błąd GET /api/discovery/units (${exp.level}): ${res.status} ${res.text}`);
        const d = res.json;
        countAssert(d.level === exp.level && Array.isArray(d.breadcrumbs) && d.breadcrumbs.length === i, `Błędny level/breadcrumbs na ${exp.level}`);
        countAssert(d.summary && d.summary.visited_units > 0, `Summary na ${exp.level} powinno mieć visited_units > 0`);
        assertMetricInvariants(d.summary, countAssert, `summary(${exp.level})`);
        countAssert(Array.isArray(d.items) && d.items.length > 0, `Poziom ${exp.level} powinien mieć niepustą listę items`);
        for (const item of d.items) {
          assertMetricInvariants(item, countAssert, `${exp.level}:${item.name}`);
          countAssert(typeof item.is_visited === 'boolean' && item.is_visited === (item.covered_length_m > 0), `Niespójne is_visited na ${exp.level}:${item.name}`);
          if (exp.level === 'street') countAssert(item.street_id !== null && item.unit_id === null, 'Street musi mieć street_id!=null i unit_id===null');
          else countAssert(item.unit_id !== null && item.street_id === null, `${exp.level} musi mieć unit_id!=null i street_id===null`);
        }
        if (i < CANONICAL_LEVELS.length - 1) {
          const next = d.items.find((it) => it.is_visited && it.child_units_count > 0) || d.items.find((it) => it.is_visited) || d.items[0];
          countAssert(next && next.unit_id !== null, `Brak parent_id do zejścia z ${exp.level}`);
          parentId = next.unit_id;
        }
      }
    });

    await runSuite('Discovery API: poprawna obsługa miejscowości bez dzielnic (empty_reason, fallback_street_available, ulice)', async () => {
      countAssert(Boolean(userBToken), 'Wymagany userB');
      let targetLoc = null;
      for (const town of ['Kartuzy', 'Tczew', 'Sopot']) {
        const sr = await httpRequest('GET', `/api/discovery/search?q=${encodeURIComponent(town)}&level=locality`, null, { Authorization: `Bearer ${userBToken}` });
        targetLoc = sr.status === 200 && sr.json?.items?.find((it) => it.unit_id !== null && it.child_units_count === 0 && it.total_streets_count > 0);
        if (targetLoc) break;
      }
      if (!targetLoc) {
        const locs = await httpRequest('GET', '/api/discovery/units?level=locality&sort=length_desc&limit=100', null, { Authorization: `Bearer ${userBToken}` });
        targetLoc = locs.status === 200 && locs.json?.items?.find((it) => it.unit_id !== null && it.child_units_count === 0 && it.total_streets_count > 0);
      }
      countAssert(Boolean(targetLoc?.unit_id), 'Nie znaleziono miejscowości bez dzielnic z ulicami');

      const distRes = await httpRequest('GET', `/api/discovery/units?level=district&parent_id=${targetLoc.unit_id}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(distRes.status === 200 && Array.isArray(distRes.json?.items) && distRes.json.items.length === 0 && distRes.json.total === 0, 'Miejscowość bez dzielnic musi zwrócić items: []');
      countAssert(distRes.json.fallback_street_available === true && distRes.json.summary?.coverage_percent === 0, 'Brak fallback_street_available=true lub coverage_percent=0');

      const stRes = await httpRequest('GET', `/api/discovery/units?level=street&parent_id=${targetLoc.unit_id}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(stRes.status === 200 && Array.isArray(stRes.json?.items) && stRes.json.items.length > 0 && stRes.json.total > 0, 'Ulice pod miejscowością bez dzielnic muszą być dostępne');
      for (const st of stRes.json.items.slice(0, 10)) assertMetricInvariants(st, countAssert, `fallback-street:${st.name}`);
    });

    await runSuite('Discovery API: wyszukiwanie (polskie znaki i ASCII) oraz obsługa błędnych parametrów (400/404)', async () => {
      countAssert(Boolean(userBToken), 'Wymagany userB');
      const authH = { Authorization: `Bearer ${userBToken}` };

      const qAscii = await httpRequest('GET', '/api/discovery/search?q=gdansk', null, authH);
      countAssert(qAscii.status === 200 && qAscii.json?.items?.some((it) => it.name.toLowerCase().includes('gdańsk')), 'q=gdansk musi znaleźć Gdańsk');

      const qPl = await httpRequest('GET', `/api/discovery/search?q=${encodeURIComponent('Gdańsk')}`, null, authH);
      countAssert(qPl.status === 200 && qPl.json?.items?.length > 0, 'q=Gdańsk musi zwrócić wyniki');

      const qStr = await httpRequest('GET', '/api/discovery/search?q=grunwaldzka', null, authH);
      countAssert(qStr.status === 200 && qStr.json?.items?.some((it) => it.name.toLowerCase().includes('grunwaldzka')), 'q=grunwaldzka musi znaleźć ul. Grunwaldzką');

      const pg0 = await httpRequest('GET', '/api/discovery/search?q=ul&limit=30&offset=0', null, authH);
      const pg1 = await httpRequest('GET', '/api/discovery/search?q=ul&limit=30&offset=30', null, authH);
      countAssert(pg0.status === 200 && pg1.status === 200, `Paginacja /search powinna zwrócić 200 (otrzymano ${pg0.status}, ${pg1.status})`);
      countAssert(pg0.json?.total > 30 && pg0.json?.items?.length === 30 && pg1.json?.items?.length > 0,
        `Paginacja /search dla q=ul powinna mieć total>30 i niepuste dwie strony (total=${pg0.json?.total}, p0=${pg0.json?.items?.length}, p1=${pg1.json?.items?.length})`);
      const p0Keys = new Set(pg0.json.items.map((it) => `${it.level}:${it.id}`));
      const overlap = pg1.json.items.filter((it) => p0Keys.has(`${it.level}:${it.id}`));
      countAssert(overlap.length === 0, `Strony /search (offset=0 vs 30) nie mogą się nakładać (overlap=${overlap.length})`);

      const qEmpty = await httpRequest('GET', '/api/discovery/search?q=', null, authH);
      countAssert(qEmpty.status === 200 && Array.isArray(qEmpty.json?.items) && qEmpty.json.items.length === 0 && qEmpty.json.total === 0, 'Puste q musi zwrócić pustą listę');

      countAssert((await httpRequest('GET', '/api/discovery/units?level=galaxy', null, authH)).status === 400, 'Nieprawidłowy level w /units musi zwrócić 400');
      countAssert((await httpRequest('GET', '/api/discovery/search?q=gdansk&level=galaxy', null, authH)).status === 400, 'Nieprawidłowy level w /search musi zwrócić 400');
      countAssert((await httpRequest('GET', '/api/discovery/units?level=county&parent_id=not_a_number', null, authH)).status === 400, 'Nieliczbowy parent_id musi zwrócić 400');
      countAssert((await httpRequest('GET', '/api/discovery/units?level=county&parent_id=9999999999', null, authH)).status === 404, 'Nieistniejący parent_id musi zwrócić 404');
      countAssert((await httpRequest('GET', '/api/discovery/overview?profile_id=00000000-0000-0000-0000-000000000000', null, authH)).status === 404, 'Nieistniejący profile_id musi zwrócić 404');
      const badProf = await httpRequest('GET', '/api/discovery/overview?profile_id=invalid-uuid', null, authH);
      countAssert(badProf.status === 400 || badProf.status === 404, `Błędny format profile_id musi zwrócić 400/404, otrzymano ${badProf.status}`);

      const voivId = (await httpRequest('GET', '/api/discovery/units?level=voivodeship', null, authH)).json?.items?.[0]?.unit_id;
      if (voivId) {
        countAssert((await httpRequest('GET', `/api/discovery/units?level=world&parent_id=${voivId}`, null, authH)).status === 400, 'Zejście w górę hierarchii musi zwrócić 400');
      }
    });
  } finally {
    if (userBToken) try { await httpRequest('DELETE', '/api/auth/account', null, { Authorization: `Bearer ${userBToken}` }); } catch (_) {}
    if (userCToken) try { await httpRequest('DELETE', '/api/auth/account', null, { Authorization: `Bearer ${userCToken}` }); } catch (_) {}
  }
}

async function runDiscoveryTests(ctx) {
  await runDiscoveryStaticTests(ctx);
  await runDiscoveryLiveTests(ctx);
}

module.exports = { runDiscoveryStaticTests, runDiscoveryLiveTests, runDiscoveryTests };

if (require.main === module) {
  const rootDir = path.resolve(__dirname, '..');
  const API_BASE = process.env.NNAPER_TEST_API || 'http://localhost:8000';
  let passed = 0, failed = 0, assertions = 0;
  const countAssert = (cond, msg) => { assertions++; if (!cond) throw new Error(msg || 'Assertion failed'); };
  const runSuite = async (name, fn) => {
    try { await fn(); console.log(`  [PASS] ${name}`); passed++; }
    catch (err) { console.error(`  [FAIL] ${name}: ${err.message}`); failed++; }
  };
  const httpRequest = (method, urlPath, body = null, headers = {}) => new Promise((resolve, reject) => {
    const url = new URL(urlPath, API_BASE);
    const payload = body ? (typeof body === 'string' ? body : JSON.stringify(body)) : null;
    const reqHeaders = Object.assign({}, headers);
    if (payload && !reqHeaders['Content-Type']) reqHeaders['Content-Type'] = 'application/json';
    if (payload) reqHeaders['Content-Length'] = Buffer.byteLength(payload);
    const req = http.request({
      hostname: url.hostname, port: url.port, path: url.pathname + url.search,
      method, headers: reqHeaders, timeout: 15000
    }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const text = Buffer.concat(chunks).toString('utf8');
        let json = null;
        try { json = JSON.parse(text); } catch (_) {}
        resolve({ status: res.statusCode, headers: res.headers, text, json });
      });
    });
    req.on('error', reject);
    req.on('timeout', () => req.destroy(new Error(`Timeout na ${method} ${urlPath}`)));
    if (payload) req.write(payload);
    req.end();
  });
  (async () => {
    console.log('=== Discovery Statistics Black-Box Acceptance Tests ===\n');
    await runDiscoveryTests({ rootDir, API_BASE, httpRequest, runSuite, countAssert });
    console.log(`\n=== Discovery Summary: ${passed} passed, ${failed} failed | Assertions: ${assertions} ===`);
    if (failed > 0) process.exit(1);
  })();
}
