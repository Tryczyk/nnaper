import { afterEach, describe, expect, it, vi } from 'vitest';
import { absoluteApiUrl, apiFetch, ApiError, getCookie, getCsrfToken } from '../../web/src/core/api.js';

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

  it('throws typed ApiError OFFLINE when fetch fails with network error', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'));
    await expect(apiFetch('/api/dates')).rejects.toMatchObject({
      name: 'ApiError',
      code: 'OFFLINE',
      status: 0
    });
  });

  it('throws typed ApiError TIMEOUT when request exceeds timeoutMs', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((_url, init) => new Promise((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => {
        const err = new Error('The operation was aborted.');
        err.name = 'AbortError';
        reject(err);
      });
    }));

    let captured = null;
    try {
      await apiFetch('/api/dates', { timeoutMs: 25 });
    } catch (err) {
      captured = err;
    }
    expect(captured).toBeInstanceOf(ApiError);
    expect(captured?.code).toBe('TIMEOUT');
    expect(captured?.status).toBe(0);
  });
});
