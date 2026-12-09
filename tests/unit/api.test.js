import { afterEach, describe, expect, it, vi } from 'vitest';
import { absoluteApiUrl, apiFetch, getCookie, getCsrfToken } from '../../web/src/core/api.js';

describe('core/api', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.cookie = 'nnaper_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/';
  });

  it('reads CSRF cookie cleanly', () => {
    document.cookie = 'nnaper_csrf=test_csrf_token_123; path=/';
    expect(getCookie('nnaper_csrf')).toBe('test_csrf_token_123');
    expect(getCsrfToken()).toBe('test_csrf_token_123');
  });

  it('attaches X-CSRF-Token on mutating requests and never sends ?token=', async () => {
    document.cookie = 'nnaper_csrf=abc987; path=/';
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ ok: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    );

    await apiFetch('/api/profiles', { method: 'POST', json: { name: 'Rower' } });

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const [url, init] = fetchSpy.mock.calls[0];
    expect(url).toBe('/api/profiles');
    expect(url).not.toContain('token=');
    expect(init.credentials).toBe('same-origin');
    expect(init.headers.get('X-CSRF-Token')).toBe('abc987');
    expect(init.headers.get('Content-Type')).toBe('application/json');
  });

  it('does not attach X-CSRF-Token on GET requests', async () => {
    document.cookie = 'nnaper_csrf=abc987; path=/';
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ ok: true }), { status: 200 })
    );

    await apiFetch('/api/dates');

    const [, init] = fetchSpy.mock.calls[0];
    expect(init.headers.get('X-CSRF-Token')).toBeNull();
  });

  it('resolves absolute http(s) URLs for MapLibre blob worker tile sources', () => {
    const url = absoluteApiUrl('/api/infrastructure/{z}/{x}/{y}.pbf');
    expect(url).toMatch(/^https?:\/\/.+\/api\/infrastructure\/\{z\}\/\{x\}\/\{y\}\.pbf$/);
  });
});
