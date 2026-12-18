import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiFetch } from '../../web/src/core/api.js';
import { getApiBaseUrl, getPhotonUrl, getTilesBaseUrl } from '../../web/src/core/config.js';
import {
  getNativeAuthToken,
  normalizeServerUrl,
  resetNativeBridgeForTests,
  setNativeAuthToken,
  setServerUrlOverride
} from '../../web/src/mobile/native-bridge.js';

describe('mobile/native-bridge', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    resetNativeBridgeForTests();
    localStorage.clear();
  });

  it('normalizes valid http/https server URLs and rejects invalid protocols', async () => {
    expect(normalizeServerUrl('https://nnaper.example.com///')).toBe('https://nnaper.example.com');
    expect(normalizeServerUrl('http://192.168.1.50:8080/')).toBe('http://192.168.1.50:8080');
    expect(normalizeServerUrl('javascript:alert(1)')).toBe('');
    await expect(setServerUrlOverride('ftp://bad.host')).rejects.toThrow();
  });

  it('routes API, tiles, and geocoder through configured server URL override', async () => {
    await setServerUrlOverride('https://maps.nnaper.app/');
    expect(getApiBaseUrl()).toBe('https://maps.nnaper.app');
    expect(getTilesBaseUrl()).toBe('https://maps.nnaper.app');
    expect(getPhotonUrl()).toBe('https://maps.nnaper.app/api/geocode');
  });

  it('attaches Bearer token on requests and clears token upon 401', async () => {
    await setServerUrlOverride('https://maps.nnaper.app');
    await setNativeAuthToken('tok_mobile_123');
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ detail: 'Expired' }), { status: 401 }));

    await apiFetch('/api/auth/me');
    const [url, init] = fetchSpy.mock.calls[0];
    expect(url).toBe('https://maps.nnaper.app/api/auth/me');
    expect(init.headers.get('Authorization')).toBe('Bearer tok_mobile_123');

    await expect(apiFetch('/api/auth/me', { skipAuthEvent: true })).rejects.toMatchObject({ status: 401 });
    expect(getNativeAuthToken()).toBe('');
  });
});
