import { getApiBaseUrl, isCrossOriginApi } from './config.js';
import { events, EVENTS } from './events.js';
import { clearNativeAuthToken, getNativeAuthToken } from '../mobile/native-bridge.js';

const MUTATING_METHODS = new Set(['POST', 'PUT', 'DELETE', 'PATCH']);

export class ApiError extends Error {
  constructor(message, { status = 0, code = '', data = null } = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.data = data;
  }
}

export function getCookie(name) {
  if (typeof document === 'undefined' || !document.cookie) return '';
  const target = `${name}=`;
  const parts = document.cookie.split(';');
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i].trim();
    if (part.startsWith(target)) {
      try {
        return decodeURIComponent(part.slice(target.length));
      } catch {
        return part.slice(target.length);
      }
    }
  }
  return '';
}

export function getCsrfToken() {
  return getCookie('nnaper_csrf');
}

export function apiUrl(path) {
  if (!path) return getApiBaseUrl();
  if (/^https?:\/\//i.test(path)) return path;
  const cleanPath = path.startsWith('/') ? path : `/${path}`;
  return `${getApiBaseUrl()}${cleanPath}`;
}

/**
 * Returns an absolute http(s):// API URL.
 * Required for MapLibre GL tile sources (`tiles: [...]`), because MapLibre fetches
 * tiles from a `blob:` Web Worker where relative `/api/...` paths fail to parse.
 */
export function absoluteApiUrl(path) {
  const relOrAbs = apiUrl(path);
  if (/^https?:\/\//i.test(relOrAbs)) return relOrAbs;
  if (typeof window !== 'undefined' && window.location && window.location.origin && window.location.origin !== 'null') {
    const cleanPath = relOrAbs.startsWith('/') ? relOrAbs : `/${relOrAbs}`;
    return `${window.location.origin}${cleanPath}`;
  }
  return relOrAbs;
}

export function getFetchCredentials() {
  return isCrossOriginApi() ? 'include' : 'same-origin';
}

export async function apiFetch(path, options = {}) {
  const {
    json,
    skipAuthEvent = false,
    timeoutMs = 15000,
    headers: customHeaders = {},
    method: rawMethod = 'GET',
    signal: externalSignal,
    ...rest
  } = options;

  const method = String(rawMethod).toUpperCase();
  const headers = new Headers(customHeaders);

  if (json !== undefined) {
    if (!headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json');
    }
    rest.body = JSON.stringify(json);
  }

  if (MUTATING_METHODS.has(method)) {
    const csrf = getCsrfToken();
    if (csrf && !headers.has('X-CSRF-Token')) {
      headers.set('X-CSRF-Token', csrf);
    }
  }

  const nativeToken = getNativeAuthToken();
  if (nativeToken && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${nativeToken}`);
  }

  let controller = null;
  let timer = null;
  let timedOut = false;
  let onExternalAbort = null;

  if (typeof AbortController !== 'undefined' && (timeoutMs > 0 || externalSignal)) {
    controller = new AbortController();
    if (externalSignal) {
      if (externalSignal.aborted) {
        controller.abort(externalSignal.reason);
      } else {
        onExternalAbort = () => controller.abort(externalSignal.reason);
        externalSignal.addEventListener('abort', onExternalAbort, { once: true });
      }
    }
    if (timeoutMs > 0) {
      timer = setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, timeoutMs);
    }
  }

  let res;
  try {
    res = await fetch(apiUrl(path), {
      ...rest,
      method,
      headers,
      signal: controller ? controller.signal : externalSignal,
      credentials: getFetchCredentials()
    });
  } catch (err) {
    if (timedOut) {
      throw new ApiError('Przekroczono czas oczekiwania na odpowiedź serwera.', {
        status: 0,
        code: 'TIMEOUT'
      });
    }
    if (err?.name === 'AbortError' || externalSignal?.aborted) {
      throw err;
    }
    if ((typeof navigator !== 'undefined' && navigator.onLine === false) || err instanceof TypeError || err?.name === 'TypeError') {
      throw new ApiError('Brak połączenia z siecią (tryb offline).', {
        status: 0,
        code: 'OFFLINE'
      });
    }
    throw new ApiError(err?.message || 'Błąd połączenia z serwerem.', {
      status: 0,
      code: 'OFFLINE'
    });
  } finally {
    if (timer) clearTimeout(timer);
    if (externalSignal && onExternalAbort) {
      externalSignal.removeEventListener('abort', onExternalAbort);
    }
  }

  if (res.status === 401) {
    if (getNativeAuthToken()) {
      clearNativeAuthToken().catch(() => {});
    }
    if (!skipAuthEvent) {
      events.emit(EVENTS.AUTH_UNAUTHORIZED, { path });
    }
    const errBody = await res.json().catch(() => ({}));
    throw new ApiError(errBody.detail || errBody.error || 'Wymagane logowanie', {
      status: 401,
      code: 'UNAUTHENTICATED',
      data: errBody
    });
  }

  return res;
}

/** `onResponse(res)` pozwala odczytać nagłówki odpowiedzi. */
export async function apiJson(path, { onResponse, ...options } = {}) {
  const res = await apiFetch(path, options);
  onResponse?.(res);
  let text;
  try {
    text = await res.text();
  } catch (err) {
    if (err?.name === 'AbortError') throw err;
    throw new ApiError('Serwer przerwał przesyłanie danych. Spróbuj ponownie.', { status: 0, code: 'INTERRUPTED' });
  }
  let data = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { detail: text };
    }
  }
  if (!res.ok) {
    throw new ApiError(data.detail || data.error || `HTTP ${res.status}`, {
      status: res.status,
      code: res.status === 403 ? 'FORBIDDEN' : 'HTTP_ERROR',
      data
    });
  }
  return data;
}
