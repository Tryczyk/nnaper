/**
 * Kontrakty statyczne oraz testy integracyjne E2E API platformy NNAPER.
 * Testy jednostkowe modułów JS działają przez Vitest (`npm run test:unit`).
 *
 * Uruchamianie:
 *   npm run test:e2e
 */
import fs from 'fs';
import http from 'http';
import path from 'path';
import { fileURLToPath } from 'url';
import { runDiscoveryLiveTests, runDiscoveryStaticTests } from './discovery_tests.js';
import { runNavigationMobileLiveTests } from './navigation_mobile_tests.js';

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const API_BASE = process.env.NNAPER_TEST_API || 'http://localhost:8000';

let suitesPassed = 0;
let suitesFailed = 0;
let totalAssertions = 0;

function countAssert(cond, msg) {
  totalAssertions++;
  if (!cond) {
    throw new Error(msg || 'Assertion failed');
  }
}

async function runSuite(name, fn) {
  try {
    await fn();
    console.log(`  [PASS] ${name}`);
    suitesPassed++;
  } catch (err) {
    console.error(`  [FAIL] ${name}: ${err.message}`);
    suitesFailed++;
  }
}

function httpRequest(method, urlPath, body = null, headers = {}) {
  return new Promise((resolve, reject) => {
    const url = new URL(urlPath, API_BASE);
    const payload = body ? (typeof body === 'string' ? body : JSON.stringify(body)) : null;
    const reqHeaders = { ...headers };
    if (payload && !reqHeaders['Content-Type']) {
      reqHeaders['Content-Type'] = 'application/json';
    }
    if (payload) {
      reqHeaders['Content-Length'] = Buffer.byteLength(payload);
    }
    const req = http.request(
      {
        hostname: url.hostname,
        port: url.port,
        path: url.pathname + url.search,
        method,
        headers: reqHeaders,
        timeout: 15000
      },
      (res) => {
        const chunks = [];
        res.on('data', (c) => chunks.push(c));
        res.on('end', () => {
          const buf = Buffer.concat(chunks);
          const text = buf.toString('utf8');
          let json = null;
          try { json = JSON.parse(text); } catch {}
          resolve({ status: res.statusCode, headers: res.headers, buffer: buf, text, json });
        });
      }
    );
    req.on('error', reject);
    req.on('timeout', () => req.destroy(new Error(`Timeout na ${method} ${urlPath}`)));
    if (payload) req.write(payload);
    req.end();
  });
}

(async () => {
  console.log('=== NNAPER: Kontrakty statyczne oraz testy integracyjne E2E API ===\n');

  // ---------------------------------------------------------------------------
  // CZĘŚĆ 1: KONTRAKTY MODULARNEGO FRONTENDU (web/src/) I BEZPIECZEŃSTWA
  // ---------------------------------------------------------------------------
  await runSuite('Struktura modularna web/src/ i brak starych monolitów oraz usuniętych funkcji', () => {
    const requiredModules = [
      'web/index.html',
      'web/src/main.js',
      'web/src/core/api.js',
      'web/src/core/config.js',
      'web/src/core/dom.js',
      'web/src/core/events.js',
      'web/src/core/geo.js',
      'web/src/map/layers.js',
      'web/src/map/map-init.js',
      'web/src/map/layer-tree.js',
      'web/src/map/style-studio.js',
      'web/src/features/auth/session.js',
      'web/src/features/auth/auth-panel.js',
      'web/src/features/parser/parser-manager.js',
      'web/src/features/playback/playback-manager.js',
      'web/src/features/routing/route-manager.js',
      'web/src/features/export/export-manager.js',
      'web/src/features/export/gif-worker.js',
      'web/src/styles/index.css'
    ];
    for (const rel of requiredModules) {
      countAssert(fs.existsSync(path.join(rootDir, rel)), `Brak modułu ${rel}`);
    }
    const removedLegacy = ['web/app.js', 'web/layer-manager.js', 'web/features-manager.js', 'web/styles.css'];
    for (const rel of removedLegacy) {
      countAssert(!fs.existsSync(path.join(rootDir, rel)), `Stary monolit ${rel} powinien być usunięty`);
    }
  });

  await runSuite('Bezpieczeństwo frontendu: brak unpkg CDN, brak ?token= w URL, brak zapisu tokenu w localStorage', () => {
    const html = fs.readFileSync(path.join(rootDir, 'web/index.html'), 'utf8');
    countAssert(!html.includes('unpkg.com'), 'web/index.html nie może ładować MapLibre/PMTiles z unpkg CDN');
    countAssert(html.includes('./src/main.js'), 'web/index.html musi ładować ./src/main.js');
    countAssert(html.includes('id="location-details-panel"'), 'Brak kontenera #location-details-panel w web/index.html');

    const walkJs = (dir) => {
      const out = [];
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) out.push(...walkJs(full));
        else if (entry.name.endsWith('.js')) out.push(full);
      }
      return out;
    };
    for (const file of walkJs(path.join(rootDir, 'web/src'))) {
      const src = fs.readFileSync(file, 'utf8');
      countAssert(!src.includes('?token=') && !src.includes('&token='), `Plik ${path.relative(rootDir, file)} nie może przekazywać ?token= w URL`);
      countAssert(!src.includes("setItem('nnaper_auth_token'") && !src.includes('setItem("nnaper_auth_token"'), `Plik ${path.relative(rootDir, file)} nie może zapisywać tokenu sesji w localStorage`);
    }
  });

  await runSuite('Warstwy infrastruktury drogowej i znaki SVG w web/src/map/layers.js', () => {
    const layersContent = fs.readFileSync(path.join(rootDir, 'web/src/map/layers.js'), 'utf8');
    for (const lid of [
      'Infrastruktura drogowa/Sygnalizacja drogowa',
      'Infrastruktura drogowa/Progi zwalniające',
      'Infrastruktura drogowa/Przejścia dla pieszych',
      'Infrastruktura drogowa/Fotoradary',
      'Infrastruktura drogowa/Odcinkowe pomiary prędkości',
      'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki',
      'Punkty POI/Miejsca kultu',
      'Punkty POI/Gastronomia',
      'Punkty POI/Opieka zdrowotna',
      'Punkty POI/Sklepy i usługi'
    ]) {
      countAssert(layersContent.includes(lid), `Brak warstwy ${lid}`);
    }
    countAssert(layersContent.includes('registerInfrastructureMapIcons'), 'Brak registerInfrastructureMapIcons');
  });

  await runDiscoveryStaticTests({ rootDir, runSuite, countAssert });

  // ---------------------------------------------------------------------------
  // CZĘŚĆ 2: TESTY INTEGRACYJNE API NA ŻYWO (pomijane, jeśli serwer offline)
  // ---------------------------------------------------------------------------
  let apiReachable = false;
  try {
    const h = await httpRequest('GET', '/api/health');
    apiReachable = Boolean(h && h.status === 200);
  } catch {
    apiReachable = false;
  }

  if (!apiReachable) {
    if (process.env.NNAPER_REQUIRE_LIVE === '1') {
      await runSuite('API: połączenie z serwerem', () => countAssert(false, `Serwer API pod ${API_BASE} jest nieosiągalny`));
    } else {
      console.log(`  [SKIP] Live API integration suites skipped (API server at ${API_BASE} unreachable)`);
    }
  } else {
    let testToken = '';
    let testProfileId = '';
    let testUsername = '';
    const testPassword = 'TestPassword123!';
    try {
      await runSuite('API: /api/health, /api/presets, /api/dates-tree, /api/time-tree', async () => {
        const health = await httpRequest('GET', '/api/health');
        countAssert(health.status === 200 && health.json?.status === 'ok', `Oczekiwano 200 z /api/health, otrzymano ${health.status}`);

        const presets = await httpRequest('GET', '/api/presets');
        countAssert(presets.status === 200 && Array.isArray(presets.json?.presets), 'Błąd /api/presets');

        const dates = await httpRequest('GET', '/api/dates-tree');
        countAssert(dates.status === 200 && dates.json, 'Błąd /api/dates-tree');

        const timeTreeNoDay = await httpRequest('GET', '/api/time-tree');
        countAssert(timeTreeNoDay.status === 400, 'Brak parametru day powinien zwrócić 400');

        const timeTreeBadDay = await httpRequest('GET', '/api/time-tree?day=2025-13-45');
        countAssert(timeTreeBadDay.status === 400, 'Nieprawidłowa data powinna zwrócić 400');

        const timeTree = await httpRequest('GET', '/api/time-tree?day=2025-01-01');
        countAssert(timeTree.status === 200 && timeTree.json, 'Błąd /api/time-tree?day=2025-01-01');
      });

      await runSuite('API: Rejestracja, logowanie, Bearer auth (bez ?token=), profile, epoka i eksport', async () => {
        const uname = `tester_e2e_${Date.now()}`;
        testUsername = uname;
        const reg = await httpRequest('POST', '/api/auth/register', {
          username: uname,
          password: testPassword,
          email: `${uname}@example.com`,
          terms_accepted: true
        });
        testToken = reg.json?.token || '';
        countAssert((reg.status === 200 || reg.status === 201) && Boolean(testToken), `Rejestracja nie powiodła się: ${reg.status} ${reg.text}`);

        const authHeaders = { Authorization: `Bearer ${testToken}` };
        const me = await httpRequest('GET', '/api/auth/me', null, authHeaders);
        countAssert(me.status === 200 && me.json?.user?.username === uname, 'Błąd /api/auth/me z Bearer');

        // Query param ?token= musi być odrzucany (nieautoryzowany)
        const queryTok = await httpRequest('GET', `/api/auth/me?token=${encodeURIComponent(testToken)}`);
        countAssert(queryTok.status === 401, `?token= w query string powinien być odrzucony (401), otrzymano ${queryTok.status}`);

        const profs = await httpRequest('GET', '/api/auth/profiles', null, authHeaders);
        const profList = Array.isArray(profs.json) ? profs.json : profs.json?.profiles;
        countAssert(profs.status === 200 && Array.isArray(profList) && profList.length >= 1, 'Brak profilu domyślnego');
        testProfileId = profList[0].profile_id;

        const ep = await httpRequest('POST', '/api/epoch', {
          profile_id: testProfileId,
          latitude: 54.352,
          longitude: 18.6466,
          speed_kmh: 42.5,
          timestamp: '2026-06-15T12:00:00Z'
        }, authHeaders);
        countAssert((ep.status === 200 || ep.status === 201) && ep.json?.success, `Błąd POST /api/epoch: ${ep.status} ${ep.text}`);

        const exp = await httpRequest('GET', `/api/export-data?scope=day&day=2026-06-15&profile_id=${encodeURIComponent(testProfileId)}`, null, authHeaders);
        const expList = Array.isArray(exp.json) ? exp.json : exp.json?.points;
        countAssert(exp.status === 200 && Array.isArray(expList) && expList.length >= 1, `Błąd /api/export-data: ${exp.status} ${exp.text}`);
      });

      await runDiscoveryLiveTests({ API_BASE, httpRequest, runSuite, countAssert });
      await runNavigationMobileLiveTests({
        API_BASE,
        httpRequest,
        runSuite,
        countAssert,
        testToken,
        testProfileId,
        testUsername,
        testPassword
      });
    } finally {
      if (testToken) {
        try {
          await httpRequest('DELETE', '/api/auth/account', { current_password: 'TestPassword123!' }, { Authorization: `Bearer ${testToken}` });
        } catch {}
      }
    }
  }

  console.log(`\n=== Podsumowanie: ${suitesPassed} zaliczonych, ${suitesFailed} błędnych | Asercji: ${totalAssertions} ===`);
  if (suitesFailed > 0) process.exit(1);
})();
