import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { readJSON, readString, removeKey, writeJSON, writeString } from '../../core/storage.js';
import {
  clearNativeAuthToken,
  getDeviceName,
  getNativePlatform,
  isNativePlatform,
  setNativeAuthToken
} from '../../mobile/native-bridge.js';

const ACTIVE_PROFILE_KEY = 'nnaper_active_profile_id';
const PROFILES_CACHE_PREFIX = 'nnaper_user_profiles_cache_';
const AUTH_SYNC_PING_KEY = 'nnaper_auth_sync_ping';

let currentUser = null;
let sessionChecked = false;
let profilesCache = { userId: null, items: null };

function profilesCacheKey(userId) {
  return userId ? `${PROFILES_CACHE_PREFIX}${userId}` : `${PROFILES_CACHE_PREFIX}anon`;
}

function pingOtherTabs() {
  writeString(AUTH_SYNC_PING_KEY, String(Date.now()));
}

export function isAuthenticated() {
  return Boolean(currentUser && currentUser.user_id);
}

export function hasCheckedSession() {
  return sessionChecked;
}

export function getCurrentUser() {
  return currentUser ? { ...currentUser } : null;
}

export function getActiveProfileId() {
  return readString(ACTIVE_PROFILE_KEY, '');
}

export function getActiveProfileName() {
  const id = getActiveProfileId();
  if (!id) return 'Wszystkie profile';
  const list = getCachedProfiles();
  const found = Array.isArray(list) ? list.find((p) => p.profile_id === id) : null;
  return found?.name || 'aktywnego profilu';
}

export function setActiveProfileId(profileId, { silent = false } = {}) {
  const clean = profileId && profileId !== 'undefined' && profileId !== 'null' && profileId !== 'all'
    ? String(profileId)
    : '';
  writeString(ACTIVE_PROFILE_KEY, clean);
  if (!silent) {
    events.emit(EVENTS.PROFILE_CHANGED, { profile_id: clean });
  }
}

export function getCachedProfiles(userId = currentUser?.user_id) {
  if (!userId) return null;
  if (profilesCache.userId === userId && Array.isArray(profilesCache.items)) {
    return profilesCache.items;
  }
  const stored = readJSON(profilesCacheKey(userId), null);
  if (Array.isArray(stored)) {
    profilesCache = { userId, items: stored };
    return stored;
  }
  return null;
}

export function setCachedProfiles(profiles, userId = currentUser?.user_id) {
  if (!userId) {
    profilesCache = { userId: null, items: null };
    return;
  }
  if (!profiles) {
    profilesCache = { userId: null, items: null };
    removeKey(profilesCacheKey(userId));
    return;
  }
  profilesCache = { userId, items: profiles };
  writeJSON(profilesCacheKey(userId), profiles);
}

export function clearProfilesCache() {
  const uid = currentUser?.user_id;
  if (uid) removeKey(profilesCacheKey(uid));
  profilesCache = { userId: null, items: null };
}

function setCurrentUserInternal(user, { notifyTabs = false } = {}) {
  const prevId = currentUser?.user_id || null;
  const nextId = user?.user_id || null;
  currentUser = user ? { ...user } : null;
  if (!currentUser || prevId !== nextId) {
    profilesCache = { userId: null, items: null };
  }
  if (!currentUser) {
    writeString(ACTIVE_PROFILE_KEY, '');
  }
  if (notifyTabs) pingOtherTabs();
  events.emit(EVENTS.AUTH_CHANGED, { user: getCurrentUser(), authenticated: isAuthenticated() });
}

export function updateCurrentUser(patch) {
  if (!currentUser || !patch) return;
  currentUser = { ...currentUser, ...patch };
  events.emit(EVENTS.AUTH_CHANGED, { user: getCurrentUser(), authenticated: true });
}

export async function verifySession() {
  try {
    const data = await apiJson('/api/auth/me', { method: 'GET', cache: 'no-store', skipAuthEvent: true });
    sessionChecked = true;
    if (data && data.authenticated && data.user) {
      const prev = currentUser;
      const next = data.user;
      const changed =
        !prev ||
        prev.user_id !== next.user_id ||
        prev.username !== next.username ||
        prev.avatar_url !== next.avatar_url ||
        prev.email !== next.email ||
        prev.role !== next.role ||
        Boolean(prev.totp_enabled) !== Boolean(next.totp_enabled);
      currentUser = { ...next };
      if (changed) {
        events.emit(EVENTS.AUTH_CHANGED, { user: getCurrentUser(), authenticated: true });
      }
      return getCurrentUser();
    }
    if (currentUser !== null) {
      setCurrentUserInternal(null);
    } else {
      events.emit(EVENTS.AUTH_CHANGED, { user: null, authenticated: false });
    }
    return null;
  } catch (err) {
    sessionChecked = true;
    if (err?.status === 401) {
      if (currentUser !== null) {
        setCurrentUserInternal(null);
      } else {
        events.emit(EVENTS.AUTH_CHANGED, { user: null, authenticated: false });
      }
      return null;
    }
    console.warn('Nie udało się zweryfikować sesji z serwerem:', err);
    return getCurrentUser();
  }
}

export async function login(username, password, totpCode = '') {
  const payload = {
    username,
    password,
    platform: getNativePlatform(),
    device_name: getDeviceName()
  };
  const cleanTotp = String(totpCode || '').trim();
  if (cleanTotp) {
    payload.totp_code = cleanTotp;
  }
  const data = await apiJson('/api/auth/login', {
    method: 'POST',
    json: payload,
    skipAuthEvent: true
  });
  if (isNativePlatform() && data?.token) {
    await setNativeAuthToken(data.token);
  }
  sessionChecked = true;
  setCurrentUserInternal(data.user, { notifyTabs: true });
  return data.user;
}

export async function register(username, password, opts = {}) {
  const data = await apiJson('/api/auth/register', {
    method: 'POST',
    json: {
      username,
      password,
      terms_accepted: Boolean(opts?.termsAccepted),
      terms_version: opts?.termsVersion || '2026-12-18',
      platform: getNativePlatform(),
      device_name: getDeviceName()
    },
    skipAuthEvent: true
  });
  if (isNativePlatform() && data?.token) {
    await setNativeAuthToken(data.token);
  }
  sessionChecked = true;
  setCurrentUserInternal(data.user, { notifyTabs: true });
  return data.user;
}

export async function logout() {
  try {
    await apiJson('/api/auth/logout', { method: 'POST', skipAuthEvent: true });
  } catch {
    // Clear local state regardless of network failure
  }
  await clearNativeAuthToken().catch(() => {});
  clearProfilesCache();
  setActiveProfileId('', { silent: true });
  setCurrentUserInternal(null, { notifyTabs: true });
}

export async function fetchUserProfiles(forceRefresh = false) {
  if (!isAuthenticated()) return [];
  const uid = currentUser.user_id;
  if (!forceRefresh) {
    const cached = getCachedProfiles(uid);
    if (cached && cached.length > 0) return cached;
  }
  try {
    const data = await apiJson('/api/auth/profiles', { method: 'GET', cache: 'no-store' });
    if (Array.isArray(data)) {
      setCachedProfiles(data, uid);
      return data;
    }
    return getCachedProfiles(uid) || [];
  } catch (err) {
    console.warn('Błąd pobierania profili:', err);
    return getCachedProfiles(uid) || [];
  }
}

export async function createUserProfile(name) {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson('/api/auth/profiles', {
    method: 'POST',
    json: { name }
  });
  clearProfilesCache();
  return data;
}

export async function deleteUserProfile(profileId) {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson(`/api/auth/profiles/${encodeURIComponent(profileId)}`, {
    method: 'DELETE'
  });
  clearProfilesCache();
  return data;
}

export async function uploadUserAvatar(avatarDataUrl) {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson('/api/auth/avatar', {
    method: 'POST',
    json: { avatar_url: avatarDataUrl }
  });
  updateCurrentUser({ avatar_url: data.avatar_url || avatarDataUrl });
  return data;
}

export async function deleteUserAvatar() {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson('/api/auth/avatar', { method: 'DELETE' });
  updateCurrentUser({ avatar_url: null });
  return data;
}

export async function updateAccountSettings(payload) {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson('/api/auth/settings', {
    method: 'PUT',
    json: payload
  });
  if (data && data.user) {
    updateCurrentUser(data.user);
  }
  return data;
}

export async function deleteUserAccount(currentPassword, code = '') {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  const data = await apiJson('/api/auth/account', {
    method: 'DELETE',
    json: { current_password: currentPassword, code }
  });
  await clearNativeAuthToken().catch(() => {});
  clearProfilesCache();
  setActiveProfileId('', { silent: true });
  setCurrentUserInternal(null, { notifyTabs: true });
  return data;
}

export async function fetchActiveSessions() {
  if (!isAuthenticated()) return [];
  const data = await apiJson('/api/auth/sessions', { method: 'GET', cache: 'no-store' });
  return Array.isArray(data?.sessions) ? data.sessions : [];
}

export async function revokeSession(sessionId) {
  if (!isAuthenticated()) throw new Error('Wymagane logowanie');
  return apiJson(`/api/auth/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' });
}

events.on(EVENTS.AUTH_UNAUTHORIZED, () => {
  if (isAuthenticated()) {
    clearProfilesCache();
    setCurrentUserInternal(null);
  }
});

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key === AUTH_SYNC_PING_KEY) {
      verifySession();
    } else if (e.key === ACTIVE_PROFILE_KEY) {
      events.emit(EVENTS.PROFILE_CHANGED, { profile_id: getActiveProfileId() });
    }
  });
}
