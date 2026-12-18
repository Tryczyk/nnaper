/**
 * Live E2E test suite for Navigation Steps, Discovery Segment Export,
 * Mobile Telemetry Ingest Idempotency, Sessions Management and RODO Account Export.
 */
import crypto from 'crypto';

export async function runNavigationMobileLiveTests({
  httpRequest,
  runSuite,
  countAssert,
  testToken,
  testProfileId,
  testUsername,
  testPassword
}) {
  const authHeaders = { Authorization: `Bearer ${testToken}` };

  await runSuite('API: POST /api/route/plan zwraca kroki turn-by-turn (steps + coord_index)', async () => {
    const res = await httpRequest('POST', '/api/route/plan', {
      points: [
        [18.6466, 54.352],
        [18.5601, 54.4419]
      ],
      profile_id: testProfileId
    }, authHeaders);
    countAssert(res.status === 200 && res.json?.status === 'ok', `Oczekiwano 200/ok z /api/route/plan, otrzymano ${res.status} ${res.text}`);
    const coords = res.json?.coordinates || [];
    const steps = res.json?.steps || [];
    countAssert(coords.length >= 2, 'Trasa musi mieć co najmniej 2 współrzędne');
    countAssert(Array.isArray(steps) && steps.length >= 2, `Oczekiwano >= 2 kroków turn-by-turn, otrzymano ${steps.length}`);
    for (let i = 0; i < steps.length; i++) {
      const st = steps[i];
      countAssert(typeof st.instruction === 'string' && st.instruction.length > 0, `Krok ${i} ma pustą instrukcję`);
      countAssert(Number.isInteger(st.coord_index) && st.coord_index >= 0 && st.coord_index < coords.length, `Krok ${i} ma nieprawidłowy coord_index=${st.coord_index}`);
    }
    countAssert(steps[steps.length - 1].maneuver === 'arrive', `Ostatni krok powinien mieć maneuver=arrive, otrzymano ${steps[steps.length - 1].maneuver}`);
  });

  await runSuite('API: GET /api/discovery/export-segments (csv/json/geojson + izolacja auth)', async () => {
    const unauth = await httpRequest('GET', '/api/discovery/export-segments?format=csv');
    countAssert(unauth.status === 401, `Brak autoryzacji powinien zwrócić 401, otrzymano ${unauth.status}`);

    const csvRes = await httpRequest('GET', `/api/discovery/export-segments?format=csv&profile_id=${encodeURIComponent(testProfileId)}`, null, authHeaders);
    countAssert(csvRes.status === 200, `Eksport CSV zwrócił ${csvRes.status}: ${csvRes.text}`);
    countAssert(csvRes.text.includes('edge_id') || csvRes.text.length > 0, 'Nieprawidłowa odpowiedź CSV');

    const jsonRes = await httpRequest('GET', `/api/discovery/export-segments?format=json&profile_id=${encodeURIComponent(testProfileId)}`, null, authHeaders);
    countAssert(jsonRes.status === 200 && jsonRes.json !== null, `Eksport JSON zwrócił ${jsonRes.status}`);

    const geoRes = await httpRequest('GET', `/api/discovery/export-segments?format=geojson&profile_id=${encodeURIComponent(testProfileId)}`, null, authHeaders);
    countAssert(geoRes.status === 200 && geoRes.json?.type === 'FeatureCollection' && Array.isArray(geoRes.json?.features), `Eksport GeoJSON zwrócił ${geoRes.status}`);
  });

  await runSuite('API: POST /api/v1/telemetry/ingest (idempotencja client_batch_id)', async () => {
    const batchId = crypto.randomUUID();
    const payload = {
      client_batch_id: batchId,
      profile_id: testProfileId,
      points: [
        { timestamp: '2026-06-16T08:00:00Z', lat: 54.353, lon: 18.647, speed_kmh: 36.0 },
        { timestamp: '2026-06-16T08:00:05Z', lat: 54.3535, lon: 18.6475, speed_kmh: 38.0 }
      ]
    };

    const first = await httpRequest('POST', '/api/v1/telemetry/ingest', payload, authHeaders);
    countAssert((first.status === 200 || first.status === 201) && first.json?.duplicate === false && first.json?.inserted === 2, `Pierwszy ingest nie powiódł się: ${first.status} ${first.text}`);

    const second = await httpRequest('POST', '/api/v1/telemetry/ingest', payload, authHeaders);
    countAssert(second.status === 200 && second.json?.duplicate === true && second.json?.inserted === 0, `Duplikat batcha powinien zwrócić duplicate=true, inserted=0: ${second.status} ${second.text}`);
  });

  await runSuite('API: GET/DELETE /api/auth/sessions oraz RODO /api/auth/account/export', async () => {
    const secondLogin = await httpRequest('POST', '/api/auth/login', {
      username: testUsername,
      password: testPassword,
      platform: 'android',
      device_name: 'E2E Second Device'
    });
    countAssert(secondLogin.status === 200 && Boolean(secondLogin.json?.token), 'Drugie logowanie testowe nie powiodło się');

    const listRes = await httpRequest('GET', '/api/auth/sessions', null, authHeaders);
    const sessions = listRes.json?.sessions || [];
    countAssert(listRes.status === 200 && Array.isArray(sessions) && sessions.length >= 2, `Oczekiwano >= 2 sesji, otrzymano ${sessions.length}`);

    const otherSession = sessions.find((s) => !s.current);
    countAssert(Boolean(otherSession?.session_id), 'Brak drugiej (niebieżącej) sesji do odwołania');

    const revokeRes = await httpRequest('DELETE', `/api/auth/sessions/${encodeURIComponent(otherSession.session_id)}`, null, authHeaders);
    countAssert(revokeRes.status === 200, `Odwołanie sesji nie powiodło się: ${revokeRes.status} ${revokeRes.text}`);

    const expRes = await httpRequest('GET', '/api/auth/account/export', null, authHeaders);
    countAssert(expRes.status === 200 && expRes.json?.user?.username === testUsername, `Eksport konta RODO nie powiódł się: ${expRes.status}`);
    countAssert(!expRes.text.includes('password_hash') && !expRes.text.includes('$2a$') && !expRes.text.includes('$argon2'), 'Eksport konta RODO nie może zawierać hashy haseł');
  });
}
