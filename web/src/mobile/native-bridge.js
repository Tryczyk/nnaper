import { App } from '@capacitor/app';
import { Capacitor } from '@capacitor/core';
import { Network } from '@capacitor/network';
import { Preferences } from '@capacitor/preferences';
import { StatusBar, Style } from '@capacitor/status-bar';

const SERVER_URL_KEY = 'nnaper_server_url';
const NATIVE_TOKEN_KEY = 'nnaper_native_token';

let cachedServerUrl = '';
let cachedAuthToken = '';
let hydrated = false;

export function isNativePlatform() {
  try {
    return Boolean(Capacitor?.isNativePlatform?.());
  } catch {
    return false;
  }
}

export function getNativePlatform() {
  try {
    const p = Capacitor?.getPlatform?.();
    if (p === 'android' || p === 'ios') return p;
  } catch {
    // Fallback to web
  }
  return 'web';
}

export function getDeviceName() {
  const plat = getNativePlatform();
  if (plat === 'android') return 'NNAPER Android';
  if (plat === 'ios') return 'NNAPER iOS';
  if (typeof navigator !== 'undefined' && navigator.userAgent) {
    return navigator.userAgent.slice(0, 64);
  }
  return 'Web Browser';
}

export function normalizeServerUrl(raw) {
  const trimmed = String(raw || '').trim().replace(/\/+$/, '');
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return '';
    }
    return parsed.origin + (parsed.pathname && parsed.pathname !== '/' ? parsed.pathname.replace(/\/+$/, '') : '');
  } catch {
    return '';
  }
}

export function getServerUrlOverride() {
  if (cachedServerUrl) return cachedServerUrl;
  if (isNativePlatform() && typeof localStorage !== 'undefined') {
    const stored = normalizeServerUrl(localStorage.getItem(SERVER_URL_KEY) || '');
    if (stored) {
      cachedServerUrl = stored;
      return stored;
    }
  }
  return '';
}

export async function setServerUrlOverride(rawUrl) {
  const clean = rawUrl ? normalizeServerUrl(rawUrl) : '';
  if (rawUrl && !clean) {
    throw new Error('Podaj prawidłowy adres URL serwera (http:// lub https://).');
  }
  cachedServerUrl = clean;
  if (typeof localStorage !== 'undefined') {
    if (clean) {
      localStorage.setItem(SERVER_URL_KEY, clean);
    } else {
      localStorage.removeItem(SERVER_URL_KEY);
    }
  }
  if (isNativePlatform()) {
    if (clean) {
      await Preferences.set({ key: SERVER_URL_KEY, value: clean });
    } else {
      await Preferences.remove({ key: SERVER_URL_KEY });
    }
  }
  return clean;
}

export function getNativeAuthToken() {
  if (!isNativePlatform() && !cachedAuthToken) return '';
  return cachedAuthToken || '';
}

export async function setNativeAuthToken(token) {
  const clean = String(token || '').trim();
  cachedAuthToken = clean;
  if (isNativePlatform()) {
    if (clean) {
      await Preferences.set({ key: NATIVE_TOKEN_KEY, value: clean });
    } else {
      await Preferences.remove({ key: NATIVE_TOKEN_KEY });
    }
  }
  return clean;
}

export async function clearNativeAuthToken() {
  cachedAuthToken = '';
  if (isNativePlatform()) {
    await Preferences.remove({ key: NATIVE_TOKEN_KEY });
  }
}

export function resetNativeBridgeForTests() {
  cachedServerUrl = '';
  cachedAuthToken = '';
  hydrated = false;
}

export async function getNetworkOnline() {
  if (isNativePlatform()) {
    try {
      const st = await Network.getStatus();
      return Boolean(st?.connected);
    } catch {
      // Fallback below
    }
  }
  return typeof navigator !== 'undefined' ? navigator.onLine !== false : true;
}

export function onNetworkStatusChange(callback) {
  if (typeof callback !== 'function') return () => {};
  const cleanups = [];

  if (typeof window !== 'undefined') {
    const onOnline = () => callback(true);
    const onOffline = () => callback(false);
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);
    cleanups.push(() => {
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOffline);
    });
  }

  if (isNativePlatform()) {
    let listenerPromise = null;
    try {
      listenerPromise = Network.addListener('networkStatusChange', (st) => {
        callback(Boolean(st?.connected));
      });
    } catch {
      listenerPromise = null;
    }
    if (listenerPromise && typeof listenerPromise.then === 'function') {
      cleanups.push(() => {
        listenerPromise.then((h) => h?.remove?.()).catch(() => {});
      });
    }
  }

  return () => {
    cleanups.forEach((fn) => {
      try { fn(); } catch {}
    });
  };
}

export async function hydrateNativeBridge({ onBackButton } = {}) {
  if (hydrated) return;
  hydrated = true;

  if (!isNativePlatform()) return;

  try {
    const [srv, tok] = await Promise.all([
      Preferences.get({ key: SERVER_URL_KEY }),
      Preferences.get({ key: NATIVE_TOKEN_KEY })
    ]);
    if (srv?.value) {
      cachedServerUrl = normalizeServerUrl(srv.value);
    }
    if (tok?.value) {
      cachedAuthToken = String(tok.value).trim();
    }
  } catch {
    // Ignore storage read failure on boot
  }

  try {
    await StatusBar.setStyle({ style: Style.Dark });
    if (getNativePlatform() === 'android') {
      await StatusBar.setBackgroundColor({ color: '#0f172a' });
    }
  } catch {
    // Ignore StatusBar errors on unsupported runtimes
  }

  if (getNativePlatform() === 'android') {
    try {
      await App.addListener('backButton', ({ canGoBack }) => {
        if (typeof onBackButton === 'function' && onBackButton() === true) {
          return;
        }
        if (canGoBack && typeof window !== 'undefined' && window.history?.length > 1) {
          window.history.back();
          return;
        }
        App.exitApp().catch(() => {});
      });
    } catch {
      // Ignore listener registration errors
    }
  }
}
