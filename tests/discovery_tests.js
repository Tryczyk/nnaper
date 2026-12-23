/**
 * Black-box acceptance and regression tests for 9-level Discovery Statistics (Świat -> Ulica).
 * Invoked from tests/run_tests.js or standalone: node tests/discovery_tests.js
 */
import fs from 'fs';
import http from 'http';
import path from 'path';
import { fileURLToPath } from 'url';

const CANONICAL_LEVELS = [
  { order: 1, level: 'world', label: 'Ziemia' },
  { order: 2, level: 'continent', label: 'Kontynent' },
  { order: 3, level: 'country', label: 'Kraj' },
  { order: 4, level: 'voivodeship', label: 'Województwo' },
  { order: 5, level: 'county', label: 'Powiat' },
  { order: 6, level: 'commune', label: 'Gmina' },
  { order: 7, level: 'locality', label: 'Miejscowość' },
  { order: 8, level: 'district', label: 'Dzielnica' },
  { order: 9, level: 'street', label: 'Ulica' }
];

function assertMetricInvariants(item, countAssert, label) {
  countAssert(typeof item.total_length_m === 'number' && Number.isFinite(item.total_length_m) && item.total_length_m >= 0, `${label}: invalid total_length_m=${item.total_length_m}`);
  countAssert(typeof item.covered_length_m === 'number' && Number.isFinite(item.covered_length_m) && item.covered_length_m >= 0, `${label}: invalid covered_length_m=${item.covered_length_m}`);
  countAssert(item.covered_length_m <= item.total_length_m + 1e-6, `${label}: covered_length_m (${item.covered_length_m}) > total_length_m (${item.total_length_m})`);
  countAssert(typeof item.coverage_percent === 'number' && Number.isFinite(item.coverage_percent) && item.coverage_percent >= 0 && item.coverage_percent <= 100, `${label}: coverage_percent out of [0,100]: ${item.coverage_percent}`);
}

export async function runDiscoveryStaticTests({ rootDir, runSuite, countAssert }) {
  await runSuite('Discovery Static: modularne pliki web/src/features/discovery/* oraz web/src/styles/discovery.css', () => {
    for (const relPath of [
      'web/src/features/discovery/discovery-ui.js',
      'web/src/features/discovery/discovery-manager.js',
      'web/src/styles/discovery.css'
    ]) {
      const full = path.join(rootDir, relPath);
      countAssert(fs.existsSync(full), `Brak pliku ${relPath}`);
      const content = fs.readFileSync(full, 'utf8');
      countAssert(content.length > 100, `Plik ${relPath} jest zbyt krótki/pusty`);
    }
    const uiContent = fs.readFileSync(path.join(rootDir, 'web/src/features/discovery/discovery-ui.js'), 'utf8');
    for (const lvl of CANONICAL_LEVELS) {
      countAssert(uiContent.includes(`'${lvl.level}'`) && uiContent.includes(`'${lvl.label}'`), `Brak poziomu ${lvl.level} (${lvl.label}) w discovery-ui.js`);
    }
    countAssert(!uiContent.includes('onerror='), 'discovery-ui.js nie może zawierać inline onerror=');
  });

  await runSuite('Discovery UI: kontrakty HTML/JS (#discovery-stats-modal, przyciski wejścia, brak ?token=)', () => {
    const html = fs.readFileSync(path.join(rootDir, 'web/index.html'), 'utf8');
    const mainJs = fs.readFileSync(path.join(rootDir, 'web/src/main.js'), 'utf8');
    const mgrJs = fs.readFileSync(path.join(rootDir, 'web/src/features/discovery/discovery-manager.js'), 'utf8');
    for (const id of ['discovery-stats-modal', 'discovery-levels-bar', 'discovery-breadcrumbs', 'discovery-search-input', 'discovery-results-list', 'discovery-indexing-banner']) {
      countAssert(html.includes(`id="${id}"`), `Brak elementu #${id} w web/index.html`);
    }
    countAssert(mainJs.includes('initDiscoveryManager'), 'web/src/main.js musi inicjalizować initDiscoveryManager');
    countAssert(!mgrJs.includes('?token=') && !mgrJs.includes('&token='), 'discovery-manager.js nie może przekazywać ?token= w URL');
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

async function resolveSampleTrackCoords(httpRequest, token) {
  const plan = await httpRequest('POST', '/api/route/plan', {
    points: [[18.6466, 54.3520], [18.6120, 54.3790]],
    avoid_points: [],
    avoid_mode: 'high_cost',
    preferences: {}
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

export async function runDiscoveryLiveTests({ API_BASE, httpRequest, runSuite, countAssert }) {
  let reachable = false;
  try {
    const h = await httpRequest('GET', '/api/health');
    reachable = Boolean(h && h.status === 200);
  } catch {
    reachable = false;
  }
  if (!reachable) {
    if (process.env.NNAPER_REQUIRE_LIVE === '1') {
      await runSuite('Discovery API: połączenie z serwerem', () => countAssert(false, `Serwer API pod ${API_BASE} jest nieosiągalny`));
    } else {
      console.log(`  [SKIP] Live Discovery API suites skipped (API server at ${API_BASE} unreachable)`);
    }
    return;
  }

  let userBToken = '';
  let userBProfileId = '';
  let userCToken = '';
  try {
    await runSuite('Discovery API: izolacja autoryzacji (401 dla niezalogowanych i błędnych tokenów)', async () => {
      for (const [method, urlPath] of [
        ['GET', '/api/discovery/overview'],
        ['GET', '/api/discovery/units?level=world'],
        ['GET', '/api/discovery/search?q=gdansk'],
        ['POST', '/api/discovery/refresh']
      ]) {
        const res = await httpRequest(method, urlPath);
        countAssert(res.status === 401, `${method} ${urlPath} bez auth powinien zwrócić 401, otrzymano ${res.status}`);
        const bad = await httpRequest(method, urlPath, null, { Authorization: 'Bearer invalid_token_xyz_999' });
        countAssert(bad.status === 401, `${method} ${urlPath} z błędnym tokenem powinien zwrócić 401, otrzymano ${bad.status}`);
      }
    });

    await runSuite('Discovery API: świeży użytkownik B ma 0% na wszystkich 9 poziomach', async () => {
      const unameB = `disc_user_b_${Date.now()}`;
      const regB = await httpRequest('POST', '/api/auth/register', { username: unameB, password: 'TestPassword123!', email: `${unameB}@example.com`, terms_accepted: true });
      userBToken = regB.json?.token || '';
      countAssert((regB.status === 200 || regB.status === 201) && Boolean(userBToken), `Rejestracja userB nie powiodła się: ${regB.status} ${regB.text}`);

      const profRes = await httpRequest('GET', '/api/auth/profiles', null, { Authorization: `Bearer ${userBToken}` });
      const profList = Array.isArray(profRes.json) ? profRes.json : profRes.json?.profiles;
      countAssert(profRes.status === 200 && Array.isArray(profList) && profList.length >= 1, 'Brak profilu dla userB');
      userBProfileId = profList[0].profile_id;

      const ov = await waitForOsmIndexed(httpRequest, userBToken);
      countAssert(ov.status === 200 && ov.json, `Błąd GET /api/discovery/overview: ${ov.status} ${ov.text}`);
      const levels = ov.json.levels;
      countAssert(Array.isArray(levels) && levels.length === 9, `Oczekiwano 9 poziomów, otrzymano ${levels?.length || 0}`);
      for (let i = 0; i < 9; i++) {
        const lvl = levels[i];
        const exp = CANONICAL_LEVELS[i];
        countAssert(lvl.level === exp.level && lvl.label === exp.label && lvl.level_order === exp.order, `Niepoprawna definicja poziomu #${i}`);
        countAssert(lvl.covered_length_m === 0 && lvl.coverage_percent === 0 && lvl.visited_units === 0, `Świeży userB musi mieć 0 na poziomie ${lvl.level}`);
      }
    });

    await runSuite('Discovery API: wgranie śladu GPS aktualizuje pokrycie userB i izoluje userC', async () => {
      countAssert(Boolean(userBToken && userBProfileId), 'Wymagany userB');
      const trackCoords = await resolveSampleTrackCoords(httpRequest, userBToken);
      const baseMs = Date.UTC(2026, 5, 1, 10, 0, 0);
      for (let i = 0; i < trackCoords.length; i++) {
        const [lon, lat] = trackCoords[i];
        const ep = await httpRequest(
          'POST',
          '/api/epoch',
          { profile_id: userBProfileId, latitude: lat, longitude: lon, speed_kmh: 45, timestamp: new Date(baseMs + i * 2000).toISOString() },
          { Authorization: `Bearer ${userBToken}` }
        );
        countAssert((ep.status === 200 || ep.status === 201) && ep.json?.success, `Błąd tworzenia epoki #${i}: ${ep.status} ${ep.text}`);
      }

      const ref = await httpRequest('POST', `/api/discovery/refresh?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(ref.status === 200 && ref.json?.status === 'ok', `Błąd POST /api/discovery/refresh: ${ref.status}`);

      const ovB = await httpRequest('GET', `/api/discovery/overview?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userBToken}` });
      countAssert(ovB.status === 200 && Array.isArray(ovB.json?.levels), 'Błąd /api/discovery/overview po wgraniu śladu');
      for (const lvl of ovB.json.levels) {
        assertMetricInvariants(lvl, countAssert, `overview(${lvl.level})`);
      }

      const unameC = `disc_user_c_${Date.now()}`;
      const regC = await httpRequest('POST', '/api/auth/register', { username: unameC, password: 'TestPassword123!', email: `${unameC}@example.com`, terms_accepted: true });
      userCToken = regC.json?.token || '';
      countAssert((regC.status === 200 || regC.status === 201) && Boolean(userCToken), 'Rejestracja userC nie powiodła się');

      const ovC = await httpRequest('GET', '/api/discovery/overview', null, { Authorization: `Bearer ${userCToken}` });
      countAssert(ovC.status === 200 && Array.isArray(ovC.json?.levels), 'Błąd /api/discovery/overview dla userC');
      for (const lvl of ovC.json.levels) {
        countAssert(lvl.covered_length_m === 0 && lvl.coverage_percent === 0 && lvl.visited_units === 0, `Izolacja: userC ma niezerowe pokrycie na ${lvl.level}`);
      }
      const unownedProf = await httpRequest('GET', `/api/discovery/overview?profile_id=${encodeURIComponent(userBProfileId)}`, null, { Authorization: `Bearer ${userCToken}` });
      countAssert(unownedProf.status === 404, `Cudzy profile_id powinien zwrócić 404, otrzymano ${unownedProf.status}`);
    });
  } finally {
    if (userBToken) {
      try { await httpRequest('DELETE', '/api/auth/account', { current_password: 'TestPassword123!' }, { Authorization: `Bearer ${userBToken}` }); } catch {}
    }
    if (userCToken) {
      try { await httpRequest('DELETE', '/api/auth/account', { current_password: 'TestPassword123!' }, { Authorization: `Bearer ${userCToken}` }); } catch {}
    }
  }
}

export async function runDiscoveryTests(ctx) {
  await runDiscoveryStaticTests(ctx);
  await runDiscoveryLiveTests(ctx);
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const API_BASE = process.env.NNAPER_TEST_API || 'http://localhost:8000';
  let passed = 0;
  let failed = 0;
  let assertions = 0;
  const countAssert = (cond, msg) => { assertions++; if (!cond) throw new Error(msg || 'Assertion failed'); };
  const runSuite = async (name, fn) => {
    try { await fn(); console.log(`  [PASS] ${name}`); passed++; }
    catch (err) { console.error(`  [FAIL] ${name}: ${err.message}`); failed++; }
  };
  const httpRequest = (method, urlPath, body = null, headers = {}) => new Promise((resolve, reject) => {
    const url = new URL(urlPath, API_BASE);
    const payload = body ? (typeof body === 'string' ? body : JSON.stringify(body)) : null;
    const reqHeaders = { ...headers };
    if (payload && !reqHeaders['Content-Type']) reqHeaders['Content-Type'] = 'application/json';
    if (payload) reqHeaders['Content-Length'] = Buffer.byteLength(payload);
    const req = http.request({ hostname: url.hostname, port: url.port, path: url.pathname + url.search, method, headers: reqHeaders, timeout: 15000 }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const text = Buffer.concat(chunks).toString('utf8');
        let json = null;
        try { json = JSON.parse(text); } catch {}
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
