/**
 * AuthManager - Moduł logowania, rejestracji i profilu użytkownika dla NNAPER
 * Obsługuje:
 * - Formularz logowania i rejestracji w prawym panelu
 * - Wyświetlanie awatara (klasyczny szaro-biały ludek FB w SVG gdy brak profilowego)
 * - Wyświetlanie nazwy konta pod ludkiem
 * - Przesyłanie własnego zdjęcia profilowego po kliknięciu w awatar
 * - Zapis sesji w localStorage i autoryzację z backendem FastAPI
 */

(function (window) {
  'use strict';

  const STORAGE_KEY = 'nnaper_auth_session';
  const PROFILES_STORAGE_KEY = 'nnaper_user_profiles_cache';
  let cachedProfiles = null;

  function getCachedProfiles(userId) {
    if (!userId) {
      const s = getStoredSession();
      userId = s?.user?.user_id;
    }
    const key = userId ? `${PROFILES_STORAGE_KEY}_${userId}` : PROFILES_STORAGE_KEY;
    if (cachedProfiles && cachedProfiles._userId === userId && Array.isArray(cachedProfiles.data)) {
      return cachedProfiles.data;
    }
    try {
      const raw = localStorage.getItem(key);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) {
          cachedProfiles = { _userId: userId, data: parsed };
          return parsed;
        }
      }
    } catch (e) {}
    return null;
  }

  function setCachedProfiles(profiles, userId) {
    if (!userId) {
      const s = getStoredSession();
      userId = s?.user?.user_id;
    }
    const key = userId ? `${PROFILES_STORAGE_KEY}_${userId}` : PROFILES_STORAGE_KEY;
    cachedProfiles = profiles ? { _userId: userId, data: profiles } : null;
    try {
      if (!profiles) {
        localStorage.removeItem(key);
      } else {
        localStorage.setItem(key, JSON.stringify(profiles));
      }
    } catch (e) {}
  }

  function getApiBaseUrl() {
    return (window.NNAPER_CONFIG?.API_BASE_URL || 'http://localhost:8000').replace(/\/$/, '');
  }

  function getStoredSession() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (raw) {
        return JSON.parse(raw);
      }
    } catch (e) {
      console.warn('Błąd odczytu sesji z localStorage:', e);
    }
    return null;
  }

  function saveStoredSession(session) {
    try {
      if (!session) {
        localStorage.removeItem(STORAGE_KEY);
        setCachedProfiles(null);
      } else {
        localStorage.setItem(STORAGE_KEY, JSON.stringify(session));
      }
    } catch (e) {
      console.warn('Błąd zapisu sesji do localStorage:', e);
    }
    window.dispatchEvent(new CustomEvent('nnaper_auth_changed', { detail: session }));
  }

  /**
   * Generuje ikonę SVG klasycznego szaro-białego ludka FB (domyślny awatar bez profilowego)
   */
  function getFacebookDefaultAvatarSvg() {
    return `
      <svg class="fb-default-avatar-svg" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg" preserveAspectRatio="xMidYMid slice" aria-label="Domyślne zdjęcie profilowe">
        <circle cx="50" cy="50" r="50" fill="#cbd5e1" />
        <circle cx="50" cy="38" r="17.5" fill="#ffffff" />
        <path d="M15 97 C15 72 32 63.5 50 63.5 C68 63.5 85 72 85 97 Z" fill="#ffffff" />
      </svg>
    `;
  }

  function getProfileIcon(name) {
    return '';
  }

  /**
   * Kompresuje/skaluje obraz do maksymalnej rozdzielczości 512px przy użyciu Canvas
   */
  function processAndResizeImage(file, maxSize = 512) {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = (e) => {
        const img = new Image();
        img.onload = () => {
          let width = img.width;
          let height = img.height;

          if (width > height) {
            if (width > maxSize) {
              height = Math.round((height * maxSize) / width);
              width = maxSize;
            }
          } else {
            if (height > maxSize) {
              width = Math.round((width * maxSize) / height);
              height = maxSize;
            }
          }

          const canvas = document.createElement('canvas');
          canvas.width = width;
          canvas.height = height;
          const ctx = canvas.getContext('2d');
          ctx.drawImage(img, 0, 0, width, height);

          const dataUrl = canvas.toDataURL('image/jpeg', 0.88);
          resolve(dataUrl);
        };
        img.onerror = () => reject(new Error('Nie udało się załadować grafiki.'));
        img.src = e.target.result;
      };
      reader.onerror = () => reject(new Error('Błąd odczytu pliku.'));
      reader.readAsDataURL(file);
    });
  }

  class AuthManager {
    constructor() {
      this.currentMode = 'login'; // 'login' | 'register'
      this.containerId = 'auth-panel-container';
      this.isSubmitting = false;
    }

    init(containerId = 'auth-panel-container') {
      this.containerId = containerId;
      this.render();
      this.verifySessionWithBackend();

      window.addEventListener('storage', (e) => {
        if (e.key === STORAGE_KEY) {
          this.render();
        }
      });
    }

    logout() {
      saveStoredSession(null);
      setCachedProfiles(null);
      window.setActiveProfileId('');
      try {
        localStorage.removeItem('nnaper_auth_user');
      } catch (e) {}
      this.render();
      location.reload();
    }

    async verifySessionWithBackend() {
      const session = getStoredSession();
      if (!session || !session.token) return;

      try {
        const res = await fetch(`${getApiBaseUrl()}/api/auth/me?token=${encodeURIComponent(session.token)}`);
        if (!res.ok) throw new Error('Błąd API');
        const data = await res.json();
        if (data.authenticated && data.user) {
          const prevUser = session.user || {};
          const nextUser = data.user;
          const userChanged = (
            prevUser.user_id !== nextUser.user_id ||
            prevUser.username !== nextUser.username ||
            prevUser.avatar_url !== nextUser.avatar_url ||
            prevUser.email !== nextUser.email
          );
          session.user = nextUser;
          try {
            localStorage.setItem(STORAGE_KEY, JSON.stringify(session));
          } catch (e) {}
          if (userChanged) {
            this.render();
          }
        } else {
          saveStoredSession(null);
          this.render();
        }
      } catch (err) {
        console.warn('Nie udało się zweryfikować sesji z serwerem:', err);
      }
    }

    render() {
      const container = document.getElementById(this.containerId);
      if (!container) return;

      const session = getStoredSession();
      container.innerHTML = '';

      if (session && session.user) {
        this.renderLoggedInView(container, session.user, session.token);
      } else {
        this.renderLoggedOutView(container);
      }
    }

    renderLoggedInView(container, user, token) {
      const card = document.createElement('div');
      card.className = 'auth-card auth-profile-card';

      // 1. Awatar profilowy (kliknięcie pozwala wybrać nowe zdjęcie)
      const avatarWrapper = document.createElement('div');
      avatarWrapper.className = 'auth-avatar-wrapper';
      avatarWrapper.title = 'Zmień zdjęcie profilowe';
      avatarWrapper.setAttribute('role', 'button');
      avatarWrapper.setAttribute('tabindex', '0');

      const avatarRelativeBox = document.createElement('div');
      avatarRelativeBox.className = 'auth-avatar-relative-box';

      const avatarBox = document.createElement('div');
      avatarBox.className = 'auth-avatar-box';

      if (user.avatar_url) {
        const img = document.createElement('img');
        img.className = 'auth-avatar-img';
        img.src = user.avatar_url;
        img.alt = user.username || 'Profil';
        avatarBox.appendChild(img);
      } else {
        avatarBox.innerHTML = getFacebookDefaultAvatarSvg();
      }

      // Nakładka przy najechaniu
      const overlay = document.createElement('div');
      overlay.className = 'auth-avatar-overlay';
      overlay.innerHTML = '<span class="overlay-text">Zmień</span>';
      avatarBox.appendChild(overlay);

      avatarRelativeBox.appendChild(avatarBox);

      // Czerwony symbol śmietnika w kółeczku w prawym dolnym rogu profilowego
      if (user.avatar_url) {
        const removeAvatarBtn = document.createElement('button');
        removeAvatarBtn.type = 'button';
        removeAvatarBtn.id = 'btn-delete-avatar';
        removeAvatarBtn.className = 'auth-btn-remove-avatar-badge';
        removeAvatarBtn.title = 'Usuń zdjęcie profilowe i przywróć domyślny awatar';
        removeAvatarBtn.innerHTML = `
          <svg viewBox="0 0 24 24" width="11" height="11" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M3 6h18"/>
            <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/>
            <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>
            <line x1="10" y1="11" x2="10" y2="17"/>
            <line x1="14" y1="11" x2="14" y2="17"/>
          </svg>
        `;
        removeAvatarBtn.onclick = async (ev) => {
          ev.stopPropagation();
          ev.preventDefault();
          if (confirm('Czy na pewno chcesz usunąć zdjęcie profilowe i przywrócić domyślny awatar?')) {
            try {
              avatarWrapper.classList.add('loading');
              await window.deleteUserAvatar();
              user.avatar_url = null;
              const s = getStoredSession() || {};
              s.user = user;
              saveStoredSession(s);
              this.render();
            } catch (err) {
              alert('Błąd usuwania zdjęcia: ' + err.message);
            } finally {
              avatarWrapper.classList.remove('loading');
            }
          }
        };
        avatarRelativeBox.appendChild(removeAvatarBtn);
      }

      avatarWrapper.appendChild(avatarRelativeBox);

      // Ukryty input pliku
      const fileInput = document.createElement('input');
      fileInput.type = 'file';
      fileInput.accept = 'image/*';
      fileInput.className = 'auth-file-input';
      fileInput.style.display = 'none';

      const triggerUpload = () => fileInput.click();
      avatarWrapper.onclick = triggerUpload;
      avatarWrapper.onkeydown = (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          triggerUpload();
        }
      };

      fileInput.onchange = async (e) => {
        const file = e.target.files && e.target.files[0];
        if (!file) return;

        if (!file.type.startsWith('image/')) {
          alert('Wybierz poprawny plik graficzny (np. JPG, PNG, WEBP).');
          return;
        }

        try {
          avatarWrapper.classList.add('loading');
          const dataUrl = await processAndResizeImage(file, 512);

          const res = await fetch(`${getApiBaseUrl()}/api/auth/avatar`, {
            method: 'POST',
            headers: {
              'Content-Type': 'application/json',
              'Authorization': `Bearer ${token}`
            },
            body: JSON.stringify({ avatar_url: dataUrl })
          });

          if (!res.ok) {
            const errData = await res.json().catch(() => ({}));
            throw new Error(errData.detail || 'Błąd zapisu zdjęcia profilowego');
          }

          const resData = await res.json();
          user.avatar_url = resData.avatar_url || dataUrl;
          const session = getStoredSession() || {};
          session.user = user;
          saveStoredSession(session);
          this.render();
        } catch (err) {
          console.error('Błąd wgrywania profilowego:', err);
          alert('Nie udało się wgrać zdjęcia: ' + err.message);
        } finally {
          avatarWrapper.classList.remove('loading');
          fileInput.value = '';
        }
      };

      card.appendChild(avatarWrapper);
      card.appendChild(fileInput);

      // 2. Nazwa konta pod ludkiem
      const userDetails = document.createElement('div');
      userDetails.className = 'auth-user-details';

      const usernameEl = document.createElement('div');
      usernameEl.className = 'auth-username-label';
      usernameEl.innerText = user.username || 'Użytkownik';
      usernameEl.title = user.username || '';

      userDetails.appendChild(usernameEl);
      card.appendChild(userDetails);

      // 2.1. Przycisk "Ustawienia konta" zaraz pod profilowym
      const settingsBtn = document.createElement('button');
      settingsBtn.type = 'button';
      settingsBtn.id = 'btn-open-settings';
      settingsBtn.className = 'menu-action-btn';
      settingsBtn.style.cssText = 'width: 100%; margin-top: 6px; padding: 6px 10px; font-size: 11.5px; font-weight: 600; background: rgba(56, 189, 248, 0.12); border: 1px solid rgba(56, 189, 248, 0.3); color: #38bdf8; border-radius: 6px; cursor: pointer; text-align: center;';
      settingsBtn.innerText = 'Ustawienia konta';
      settingsBtn.title = 'Ustawienia konta i interfejsu';
      settingsBtn.onclick = () => {
        if (typeof window.openSettingsModal === 'function') {
          window.openSettingsModal();
        }
      };
      card.appendChild(settingsBtn);

      // 2.2. Przycisk wylogowania zaraz pod "Ustawienia konta"
      const logoutBtn = document.createElement('button');
      logoutBtn.type = 'button';
      logoutBtn.className = 'auth-btn-logout';
      logoutBtn.style.marginTop = '5px';
      logoutBtn.innerText = 'Wyloguj się';
      logoutBtn.title = 'Wyloguj się z konta';
      logoutBtn.onclick = async () => {
        try {
          await fetch(`${getApiBaseUrl()}/api/auth/logout`, {
            method: 'POST',
            headers: { 'Authorization': `Bearer ${token}` }
          });
        } catch (e) { }
        this.logout();
      };
      card.appendChild(logoutBtn);

      // 2.5. Profile aktywności wewnątrz konta
      const profilesContainer = document.createElement('div');
      profilesContainer.className = 'auth-profiles-box';
      card.appendChild(profilesContainer);
      this._profilesContainer = profilesContainer;
      this._profilesToken = token;
      this.populateProfilesUI(profilesContainer, token);

      // 2.6. Statystyki konta (Max prędkość, Przejechane km, Unikalne km, Min/Max Lat/Lon + 4 punkty skrajne N/S/E/W)
      const statsBox = document.createElement('div');
      statsBox.id = 'account-stats-box';
      statsBox.className = 'auth-account-stats-box';
      statsBox.style.cssText = 'width: 100%; margin-top: 8px; padding: 8px 10px; background: rgba(15, 23, 42, 0.75); border: 1px solid rgba(56, 189, 248, 0.22); border-radius: 8px; box-sizing: border-box; font-size: 11.5px; color: #e2e8f0;';
      statsBox.innerHTML = `
        <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:6px; border-bottom:1px solid rgba(255,255,255,0.08); padding-bottom:4px;">
          <span style="font-weight:700; color:#38bdf8; font-size:11px; text-transform:uppercase; letter-spacing:0.04em;">Statystyki konta</span>
        </div>
        <div id="account-stats-content" style="display:flex; flex-direction:column; gap:4px;">
          <div style="display:flex; justify-content:space-between;"><span style="color:#94a3b8;">Średnia prędkość:</span><strong id="stat-avg-speed" style="color:#38bdf8;">-- km/h</strong></div>
          <div style="display:flex; justify-content:space-between;"><span style="color:#94a3b8;">Max prędkość:</span><strong id="stat-max-speed">-- km/h</strong></div>
          <div style="display:flex; justify-content:space-between;"><span style="color:#94a3b8;">Przejechane km:</span><strong id="stat-total-km">-- km</strong></div>
          <div style="display:flex; justify-content:space-between;"><span style="color:#94a3b8;">Unikalne km:</span><strong id="stat-unique-km" style="color:#10b981;">-- km</strong></div>
          <div style="margin-top:4px; padding-top:5px; border-top:1px dashed rgba(255,255,255,0.1); display:flex; flex-direction:column; gap:4px;">
            <label style="display:flex; align-items:center; justify-content:space-between; font-size:10.5px; color:#cbd5e1; cursor:pointer;">
              <span>Skrajne punkty na mapie (N/S/E/W):</span>
              <input type="checkbox" id="chk-show-extreme-points" checked style="accent-color:#38bdf8; cursor:pointer;" />
            </label>
            <div id="extreme-points-Grid" style="display:grid; grid-template-columns:1fr 1fr; gap:4px;">
              <button type="button" data-dir="north" class="extreme-pt-btn" style="padding:3px 5px; font-size:10px; background:rgba(56,189,248,0.12); border:1px solid rgba(56,189,248,0.35); color:#38bdf8; border-radius:4px; cursor:pointer; text-align:left;">N: --</button>
              <button type="button" data-dir="south" class="extreme-pt-btn" style="padding:3px 5px; font-size:10px; background:rgba(244,63,94,0.12); border:1px solid rgba(244,63,94,0.35); color:#fb7185; border-radius:4px; cursor:pointer; text-align:left;">S: --</button>
              <button type="button" data-dir="east" class="extreme-pt-btn" style="padding:3px 5px; font-size:10px; background:rgba(16,185,129,0.12); border:1px solid rgba(16,185,129,0.35); color:#34d399; border-radius:4px; cursor:pointer; text-align:left;">E: --</button>
              <button type="button" data-dir="west" class="extreme-pt-btn" style="padding:3px 5px; font-size:10px; background:rgba(245,158,11,0.12); border:1px solid rgba(245,158,11,0.35); color:#fbbf24; border-radius:4px; cursor:pointer; text-align:left;">W: --</button>
            </div>
          </div>
          <button type="button" id="btn-open-discovery-stats" class="discovery-account-open-btn" title="Otwórz statystyki odkrycia (Ziemia - Ulica)">Statystyki odkrycia</button>
        </div>
      `;
      card.appendChild(statsBox);

      const renderExtremePointsOnMap = (st) => {
        const map = window.mapInstance || window.map;
        if (!map) return;

        if (Array.isArray(window._extremePointMarkers)) {
          window._extremePointMarkers.forEach(m => { try { m.remove(); } catch (e) {} });
        }
        window._extremePointMarkers = [];

        const chk = statsBox.querySelector('#chk-show-extreme-points');
        const show = chk ? chk.checked : true;
        if (!show || !st) return;

        const defs = [
          { key: 'north_point', dir: 'north', code: 'N', title: 'Najbardziej na Północ (N)', color: '#38bdf8' },
          { key: 'south_point', dir: 'south', code: 'S', title: 'Najbardziej na Południe (S)', color: '#f43f5e' },
          { key: 'east_point',  dir: 'east',  code: 'E', title: 'Najbardziej na Wschód (E)',  color: '#10b981' },
          { key: 'west_point',  dir: 'west',  code: 'W', title: 'Najbardziej na Zachód (W)',  color: '#f59e0b' }
        ];

        defs.forEach(d => {
          const pt = st[d.key];
          if (!pt || typeof pt.lat !== 'number' || typeof pt.lon !== 'number') return;

          const el = document.createElement('div');
          el.className = `extreme-point-marker extreme-point-${d.dir}`;
          el.style.cssText = 'display:flex; flex-direction:column; align-items:center; pointer-events:auto; cursor:pointer; z-index:2;';
          el.title = `${d.title}: ${pt.lat.toFixed(5)}°, ${pt.lon.toFixed(5)}°`;
          el.innerHTML = `
            <div style="min-width:14px; text-align:center; padding:1px 5px; border-radius:999px; background:rgba(15,23,42,0.94); border:1.5px solid ${d.color}; color:${d.color}; font-size:10px; font-weight:800; white-space:nowrap; box-shadow:0 2px 8px rgba(0,0,0,0.65); margin-bottom:2px;">
              ${d.code}
            </div>
            <div style="width:12px; height:12px; border-radius:50%; background:${d.color}; border:2px solid #ffffff; box-shadow:0 0 10px ${d.color};"></div>
          `;
          el.onclick = (ev) => {
            ev.stopPropagation();
            map.flyTo({ center: [pt.lon, pt.lat], zoom: Math.max(map.getZoom(), 14), duration: 750 });
          };

          if (window.maplibregl && window.maplibregl.Marker) {
            const marker = new window.maplibregl.Marker({ element: el, anchor: 'bottom' })
              .setLngLat([pt.lon, pt.lat])
              .addTo(map);
            window._extremePointMarkers.push(marker);
          }
        });
      };

      let lastStatsData = null;
      let statsAbortCtrl = null;
      let statsRequestSeq = 0;

      const loadStats = async (force = false) => {
        const reqSeq = ++statsRequestSeq;
        if (statsAbortCtrl) {
          try { statsAbortCtrl.abort(); } catch (e) {}
        }
        statsAbortCtrl = new AbortController();
        try {
          const profId = (typeof window.getActiveProfileId === 'function') ? window.getActiveProfileId() : '';
          const url = `${getApiBaseUrl()}/api/stats?token=${encodeURIComponent(token)}${profId ? '&profile_id=' + encodeURIComponent(profId) : ''}${force ? '&force=true' : ''}`;
          const res = await fetch(url, { signal: statsAbortCtrl.signal });
          if (!res.ok || reqSeq !== statsRequestSeq) return;
          const st = await res.json();
          if (reqSeq !== statsRequestSeq) return;
          lastStatsData = st;
          const elAvgSpd = statsBox.querySelector('#stat-avg-speed');
          const elMaxSpd = statsBox.querySelector('#stat-max-speed');
          const elTotKm = statsBox.querySelector('#stat-total-km');
          const elUniqKm = statsBox.querySelector('#stat-unique-km');
          const elLat = statsBox.querySelector('#stat-lat-range');
          const elLon = statsBox.querySelector('#stat-lon-range');
          if (elAvgSpd) elAvgSpd.innerText = `${Number(st.avg_speed_kmh || 0).toFixed(1)} km/h`;
          if (elMaxSpd) elMaxSpd.innerText = `${Number(st.max_speed_kmh || 0).toFixed(1)} km/h`;
          if (elTotKm) elTotKm.innerText = `${Number(st.total_km || 0).toFixed(2)} km`;
          if (elUniqKm) elUniqKm.innerText = `${Number(st.unique_km || 0).toFixed(2)} km`;
          if (elLat) {
            elLat.innerText = (st.min_lat !== null && st.max_lat !== null && st.min_lat !== undefined)
              ? `${Number(st.min_lat).toFixed(4)}° / ${Number(st.max_lat).toFixed(4)}°`
              : 'Brak danych';
          }
          if (elLon) {
            elLon.innerText = (st.min_lon !== null && st.max_lon !== null && st.min_lon !== undefined)
              ? `${Number(st.min_lon).toFixed(4)}° / ${Number(st.max_lon).toFixed(4)}°`
              : 'Brak danych';
          }

          const dirMap = {
            north: { pt: st.north_point, label: 'N', val: st.north_point ? `${st.north_point.lat.toFixed(4)}°N` : '--' },
            south: { pt: st.south_point, label: 'S', val: st.south_point ? `${st.south_point.lat.toFixed(4)}°N` : '--' },
            east:  { pt: st.east_point,  label: 'E', val: st.east_point  ? `${st.east_point.lon.toFixed(4)}°E`  : '--' },
            west:  { pt: st.west_point,  label: 'W', val: st.west_point  ? `${st.west_point.lon.toFixed(4)}°E`  : '--' }
          };
          statsBox.querySelectorAll('.extreme-pt-btn').forEach(btn => {
            const dir = btn.getAttribute('data-dir');
            const info = dirMap[dir];
            if (!info) return;
            btn.innerText = `${info.label}: ${info.val}`;
            btn.onclick = () => {
              const map = window.mapInstance || window.map;
              if (map && info.pt && typeof info.pt.lat === 'number' && typeof info.pt.lon === 'number') {
                map.flyTo({ center: [info.pt.lon, info.pt.lat], zoom: 14, duration: 750 });
              }
            };
          });

          renderExtremePointsOnMap(st);
        } catch (e) {}
      };
      window.refreshAccountStats = loadStats;
      setTimeout(loadStats, 80);

      const chkExtreme = statsBox.querySelector('#chk-show-extreme-points');
      if (chkExtreme) {
        chkExtreme.onchange = () => renderExtremePointsOnMap(lastStatsData);
      }

      const refreshBtn = statsBox.querySelector('#btn-refresh-account-stats');
      if (refreshBtn) refreshBtn.onclick = () => loadStats(true);

      container.appendChild(card);
    }

    renderLoggedOutView(container) {
      const card = document.createElement('div');
      card.className = 'auth-card auth-guest-card';

      // 1. Podgląd domyślnego ludka FB na górze panelu logowania
      const previewWrapper = document.createElement('div');
      previewWrapper.className = 'auth-avatar-wrapper preview-only';
      previewWrapper.innerHTML = `
        <div class="auth-avatar-box">
          ${getFacebookDefaultAvatarSvg()}
        </div>
      `;
      card.appendChild(previewWrapper);

      // 2. Przełącznik zakładek (Logowanie / Rejestracja)
      const tabs = document.createElement('div');
      tabs.className = 'auth-tabs';

      const tabLogin = document.createElement('button');
      tabLogin.type = 'button';
      tabLogin.className = 'auth-tab-btn' + (this.currentMode === 'login' ? ' active' : '');
      tabLogin.innerText = 'Logowanie';
      tabLogin.onclick = () => {
        this.currentMode = 'login';
        this.render();
      };

      const tabRegister = document.createElement('button');
      tabRegister.type = 'button';
      tabRegister.className = 'auth-tab-btn' + (this.currentMode === 'register' ? ' active' : '');
      tabRegister.innerText = 'Rejestracja';
      tabRegister.onclick = () => {
        this.currentMode = 'register';
        this.render();
      };

      tabs.appendChild(tabLogin);
      tabs.appendChild(tabRegister);
      card.appendChild(tabs);

      // 3. Formularz
      const form = document.createElement('form');
      form.className = 'auth-form';

      const errorBox = document.createElement('div');
      errorBox.className = 'auth-error-box';
      errorBox.style.display = 'none';

      if (this.currentMode === 'login') {
        form.innerHTML = `
          <div class="auth-field">
            <label for="auth-input-login-user">Nazwa konta lub e-mail</label>
            <input type="text" id="auth-input-login-user" name="username" placeholder="Wpisz nazwę konta" required autocomplete="username" />
          </div>
          <div class="auth-field">
            <label for="auth-input-login-pass">Hasło</label>
            <input type="password" id="auth-input-login-pass" name="password" placeholder="Wpisz hasło" required autocomplete="current-password" />
          </div>
        `;

        form.appendChild(errorBox);

        const submitBtn = document.createElement('button');
        submitBtn.type = 'submit';
        submitBtn.className = 'auth-btn-primary';
        submitBtn.innerText = 'Zaloguj się';
        form.appendChild(submitBtn);

        const switchLink = document.createElement('div');
        switchLink.className = 'auth-switch-link';
        switchLink.innerHTML = 'Nie masz konta? <span>Zarejestruj się</span>';
        switchLink.onclick = () => {
          this.currentMode = 'register';
          this.render();
        };
        form.appendChild(switchLink);

        form.onsubmit = async (e) => {
          e.preventDefault();
          if (this.isSubmitting) return;

          const username = form.username.value.trim();
          const password = form.password.value;

          if (!username || !password) {
            this.showError(errorBox, 'Wypełnij wszystkie pola.');
            return;
          }

          this.setSubmitting(submitBtn, true, 'Logowanie...');
          this.hideError(errorBox);

          try {
            const res = await fetch(`${getApiBaseUrl()}/api/auth/login`, {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ username, password })
            });

            const data = await res.json();
            if (!res.ok) {
              throw new Error(data.detail || 'Błąd logowania');
            }

            saveStoredSession({ token: data.token, user: data.user });
            this.render();
          } catch (err) {
            this.showError(errorBox, err.message);
          } finally {
            this.setSubmitting(submitBtn, false, 'Zaloguj się');
          }
        };

      } else {
        // Rejestracja
        form.innerHTML = `
          <div class="auth-field">
            <label for="auth-input-reg-user">Nazwa konta</label>
            <input type="text" id="auth-input-reg-user" name="username" placeholder="Wpisz nazwę konta" required autocomplete="username" />
          </div>
          <div class="auth-field">
            <label for="auth-input-reg-pass">Hasło</label>
            <input type="password" id="auth-input-reg-pass" name="password" placeholder="Wpisz hasło (min. 4 znaki)" required autocomplete="new-password" />
          </div>
          <div class="auth-field">
            <label for="auth-input-reg-pass2">Powtórz hasło</label>
            <input type="password" id="auth-input-reg-pass2" name="password_repeat" placeholder="Powtórz hasło" required autocomplete="new-password" />
          </div>
        `;

        form.appendChild(errorBox);

        const submitBtn = document.createElement('button');
        submitBtn.type = 'submit';
        submitBtn.className = 'auth-btn-primary';
        submitBtn.innerText = 'Zarejestruj się';
        form.appendChild(submitBtn);

        const switchLink = document.createElement('div');
        switchLink.className = 'auth-switch-link';
        switchLink.innerHTML = 'Masz już konto? <span>Zaloguj się</span>';
        switchLink.onclick = () => {
          this.currentMode = 'login';
          this.render();
        };
        form.appendChild(switchLink);

        form.onsubmit = async (e) => {
          e.preventDefault();
          if (this.isSubmitting) return;

          const username = form.username.value.trim();
          const password = form.password.value;
          const passwordRepeat = form.password_repeat.value;

          if (username.length < 3) {
            this.showError(errorBox, 'Nazwa konta musi mieć min. 3 znaki.');
            return;
          }
          if (password.length < 4) {
            this.showError(errorBox, 'Hasło musi mieć co najmniej 4 znaki.');
            return;
          }
          if (password !== passwordRepeat) {
            this.showError(errorBox, 'Hasła nie są identyczne.');
            return;
          }

          this.setSubmitting(submitBtn, true, 'Rejestrowanie...');
          this.hideError(errorBox);

          try {
            const res = await fetch(`${getApiBaseUrl()}/api/auth/register`, {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ username, password })
            });

            const data = await res.json();
            if (!res.ok) {
              throw new Error(data.detail || 'Błąd rejestracji');
            }

            saveStoredSession({ token: data.token, user: data.user });
            this.render();
          } catch (err) {
            this.showError(errorBox, err.message);
          } finally {
            this.setSubmitting(submitBtn, false, 'Zarejestruj się');
          }
        };
      }

      card.appendChild(form);
      container.appendChild(card);
    }

    showError(box, text) {
      box.innerText = text;
      box.style.display = 'block';
    }

    hideError(box) {
      box.innerText = '';
      box.style.display = 'none';
    }

    setSubmitting(btn, isSubmitting, text) {
      this.isSubmitting = isSubmitting;
      btn.disabled = isSubmitting;
      btn.innerText = text;
    }

    async populateProfilesUI(container, token) {
      const cached = getCachedProfiles();
      if (cached && cached.length > 0) {
        // Natychmiastowy render z lokalnego cache bez czekania i bez migania "Ładowanie profili..."
        this.renderProfilesUI(container, cached, token);
      } else {
        container.innerHTML = '<div class="auth-profiles-loading">Ładowanie profili...</div>';
      }

      try {
        // Timeout 10 sekund – zabezpieczenie przed nieskończonym ładowaniem gdy serwer nie odpowiada
        const fetchWithTimeout = Promise.race([
          window.fetchUserProfiles(true),
          new Promise((_, reject) => setTimeout(() => reject(new Error('Timeout pobierania profili')), 10000))
        ]);
        const fresh = await fetchWithTimeout;
        if (fresh && Array.isArray(fresh)) {
          this.renderProfilesUI(container, fresh, token);
        } else if (!cached || cached.length === 0) {
          // Brak profili – wyrenderuj UI z pustą listą (użytkownik może dodać nowy profil)
          this.renderProfilesUI(container, [], token);
        }
      } catch (err) {
        console.warn('Błąd odświeżania profili z serwera:', err);
        if (!cached || cached.length === 0) {
          // Mimo błędu – wyrenderuj UI z pustą listą zamiast komunikatu o błędzie,
          // aby użytkownik mógł przynajmniej utworzyć nowy profil
          this.renderProfilesUI(container, [], token);
        }
      }
    }

    renderProfilesUI(container, profiles, token) {
      container.innerHTML = '';

      if (!profiles || profiles.length === 0) {
        window.setActiveProfileId('');
        const addBtn = document.createElement('button');
        addBtn.type = 'button';
        addBtn.className = 'auth-btn-add-profile-empty';
        addBtn.innerHTML = `
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" style="margin-right: 6px; vertical-align: middle;">
            <line x1="12" y1="5" x2="12" y2="19"></line>
            <line x1="5" y1="12" x2="19" y2="12"></line>
          </svg>Dodaj profil
        `;
        addBtn.title = 'Utwórz nowy profil (np. Samochodowy, Rowerowy, Lotniczy, Do biegu)';
        addBtn.onclick = () => {
          this.showCreateProfileModal(() => this.populateProfilesUI(container, token));
        };
        container.appendChild(addBtn);
        return;
      }

      const head = document.createElement('div');
      head.className = 'auth-profiles-head';

      const title = document.createElement('span');
      title.className = 'auth-profiles-title';
      title.innerText = 'Aktywny profil:';

      const addBtn = document.createElement('button');
      addBtn.type = 'button';
      addBtn.className = 'auth-btn-add-profile';
      addBtn.innerText = 'Nowy profil';
      addBtn.title = 'Utwórz nowy profil (np. Samochodowy, Rowerowy, Lotniczy, Do biegu)';
      addBtn.onclick = () => {
        this.showCreateProfileModal(() => this.populateProfilesUI(container, token));
      };

      head.appendChild(title);
      head.appendChild(addBtn);
      container.appendChild(head);

      let currentActive = window.getActiveProfileId();
      const selectWrap = document.createElement('div');
      selectWrap.className = 'auth-profiles-select-wrap';

      const select = document.createElement('select');
      select.className = 'auth-profiles-select';

      const allOpt = document.createElement('option');
      allOpt.value = '';
      allOpt.innerText = 'Wszystkie profile (zsumowane)';
      if (!currentActive) allOpt.selected = true;
      select.appendChild(allOpt);

      let activeFound = false;
      profiles.forEach(p => {
        const opt = document.createElement('option');
        opt.value = p.profile_id;
        opt.innerText = `${p.name} (${p.epochs_count || 0} pkt)`;
        if (p.profile_id === currentActive) {
          opt.selected = true;
          activeFound = true;
        }
        select.appendChild(opt);
      });

      if (currentActive && !activeFound) {
        // Jeśli zapisany profil już nie istnieje
        window.setActiveProfileId('');
        allOpt.selected = true;
        currentActive = '';
      }

      selectWrap.style.cssText = 'position: relative; display: flex; align-items: center;';
      select.style.cssText = 'width: 100%; padding-right: 48px;';

      const delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'auth-btn-del-profile';
      delBtn.style.cssText = 'position: absolute; right: 24px; top: 50%; transform: translateY(-50%); display: inline-flex; align-items: center; justify-content: center; padding: 3px; background: transparent; border: none; border-radius: 4px; color: #ef4444; cursor: pointer; z-index: 2;';
      delBtn.innerHTML = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/><line x1="10" y1="11" x2="10" y2="17"/><line x1="14" y1="11" x2="14" y2="17"/></svg>';

      selectWrap.appendChild(select);
      selectWrap.appendChild(delBtn);
      container.appendChild(selectWrap);

      const parserBtn = document.createElement('button');
      parserBtn.type = 'button';
      parserBtn.id = 'btn-open-parser';
      parserBtn.className = 'menu-action-btn btn-trigger-parser';
      parserBtn.title = 'Otwórz panel importu i parsowania plików GPS (GPX, KML, NMEA, FIT, TCX, ZIP)';
      parserBtn.style.cssText = 'width: 100%; margin: 8px 0 0 0; padding: 7px 10px; font-size: 12px; font-weight: 700; background: rgba(56, 189, 248, 0.16); border: 1px solid rgba(56, 189, 248, 0.45); color: #38bdf8; border-radius: 6px; cursor: pointer; display: flex; align-items: center; justify-content: center; gap: 6px; box-shadow: 0 2px 6px rgba(0,0,0,0.3); transition: all 0.2s;';
      parserBtn.innerHTML = `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg><span>Parsowanie plików</span>`;
      parserBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        if (window.ParserManager && typeof window.ParserManager.open === 'function') {
          window.ParserManager.open();
        } else if (typeof window.openParserModal === 'function') {
          window.openParserModal();
        }
      });
      container.appendChild(parserBtn);

      const updateDeleteButton = (activeId) => {
        const activeObj = profiles && profiles.find(p => p.profile_id === activeId);
        if (activeObj) {
          delBtn.style.display = 'inline-flex';
          delBtn.disabled = false;
          delBtn.title = `Usuń profil "${activeObj.name}"`;
          delBtn.onclick = async () => {
            if (confirm(`Czy na pewno chcesz usunąć profil "${activeObj.name}" oraz WSZYSTKIE przypisane do niego trasy?`)) {
              try {
                delBtn.disabled = true;
                await window.deleteUserProfile(activeObj.profile_id);
                try {
                  const user = window.getAuthUser?.();
                  const userKey = user?.user_id || 'guest';
                  const histKey = `nnaper_parsed_files_registry_${userKey}`;
                  const rawHist = localStorage.getItem(histKey);
                  if (rawHist) {
                    const hist = JSON.parse(rawHist);
                    Object.keys(hist).forEach(k => {
                      if (hist[k] && hist[k].profile_id === activeObj.profile_id) {
                        delete hist[k];
                      }
                    });
                    localStorage.setItem(histKey, JSON.stringify(hist));
                  }
                } catch (e) {}
                setCachedProfiles(null);
                const updated = await window.fetchUserProfiles(true);
                const nextId = updated && updated.length > 0 ? updated[0].profile_id : '';
                this.renderProfilesUI(container, updated || [], token);
                window.setActiveProfileId(nextId);
                if (typeof window.loadAvailableDates === 'function') window.loadAvailableDates();
                alert(`Profil "${activeObj.name}" został pomyślnie usunięty.`);
              } catch (err) {
                alert('Błąd usuwania profilu: ' + err.message);
                delBtn.disabled = false;
                delBtn.title = `Usuń profil "${activeObj.name}"`;
                try {
                  setCachedProfiles(null);
                  const fresh = await window.fetchUserProfiles(true);
                  const nextId = fresh && fresh.length > 0 ? fresh[0].profile_id : '';
                  window.setActiveProfileId(nextId);
                  this.renderProfilesUI(container, fresh || [], token);
                  if (typeof window.loadAvailableDates === 'function') window.loadAvailableDates();
                  if (typeof window.refreshAccountStats === 'function') window.refreshAccountStats();
                } catch (e) {}
              }
            }
          };
        } else {
          delBtn.style.display = 'none';
        }
      };

      updateDeleteButton(currentActive);

      select.onchange = (e) => {
        const newId = e.target.value;
        window.setActiveProfileId(newId);
        updateDeleteButton(newId);
      };
    }

    showCreateProfileModal(onCreated) {
      let modal = document.getElementById('nnaper-create-profile-modal');
      if (!modal) {
        modal = document.createElement('div');
        modal.id = 'nnaper-create-profile-modal';
        modal.className = 'export-modal-backdrop';
        modal.style.zIndex = '10005';
        modal.innerHTML = `
          <div class="create-profile-dialog">
            <div class="create-profile-header">
              <div>
                <h4 style="margin: 0; color: #38bdf8;">Nowy profil aktywności</h4>
                <p style="margin: 2px 0 0; font-size: 11px; color: #94a3b8;">Przypisuj ślady do różnych kategorii (samochód, rower, lot, bieg...)</p>
              </div>
              <button type="button" class="create-profile-close-btn" id="btn-close-create-profile">&times;</button>
            </div>
            <div class="create-profile-body">
              <label style="font-size: 11.5px; color: #cbd5e1; display: block; margin-bottom: 6px; font-weight: 600;">Szybki wybór gotowego profilu:</label>
              <div class="profile-presets-grid">
                <button type="button" class="profile-preset-pill" data-name="Samochodowy">Samochodowy</button>
                <button type="button" class="profile-preset-pill" data-name="Lotniczy">Lotniczy</button>
                <button type="button" class="profile-preset-pill" data-name="Rowerowy">Rowerowy</button>
                <button type="button" class="profile-preset-pill" data-name="Do biegu">Do biegu</button>
                <button type="button" class="profile-preset-pill" data-name="Pieszy">Pieszy</button>
                <button type="button" class="profile-preset-pill" data-name="Żeglarski">Żeglarski</button>
              </div>
              <label for="create-profile-name-input" style="font-size: 11.5px; color: #cbd5e1; display: block; margin: 12px 0 6px; font-weight: 600;">Wpisz lub zmodyfikuj nazwę:</label>
              <input type="text" id="create-profile-name-input" placeholder="Wpisz nazwę profilu..." maxlength="64" class="create-profile-input" autocomplete="off" />
              <div id="create-profile-error" class="auth-error-box" style="display: none; margin-top: 8px;"></div>
            </div>
            <div class="create-profile-footer">
              <button type="button" id="btn-cancel-create-profile" class="btn-cancel-create-profile">Anuluj</button>
              <button type="button" id="btn-confirm-create-profile" class="btn-confirm-create-profile">Utwórz profil</button>
            </div>
          </div>
        `;
        document.body.appendChild(modal);
      }

      const input = modal.querySelector('#create-profile-name-input');
      const errBox = modal.querySelector('#create-profile-error');
      const confirmBtn = modal.querySelector('#btn-confirm-create-profile');
      const cancelBtn = modal.querySelector('#btn-cancel-create-profile');
      const closeBtn = modal.querySelector('#btn-close-create-profile');
      const pills = modal.querySelectorAll('.profile-preset-pill');

      input.value = '';
      errBox.style.display = 'none';
      confirmBtn.disabled = false;
      modal.style.display = 'flex';
      setTimeout(() => input.focus(), 50);

      const closeModal = () => {
        modal.style.display = 'none';
      };

      cancelBtn.onclick = closeModal;
      closeBtn.onclick = closeModal;
      modal.onclick = (e) => {
        if (e.target === modal) closeModal();
      };

      pills.forEach(pill => {
        pill.onclick = () => {
          input.value = pill.getAttribute('data-name');
          errBox.style.display = 'none';
          input.focus();
        };
      });

      const handleConfirm = async () => {
        const val = input.value.trim();
        if (!val) {
          errBox.innerText = 'Podaj nazwę profilu.';
          errBox.style.display = 'block';
          return;
        }
        confirmBtn.disabled = true;
        confirmBtn.innerText = 'Tworzenie...';
        try {
          const res = await window.createUserProfile(val);
          const newProfile = res.profile;
          if (newProfile && newProfile.profile_id) {
            window.setActiveProfileId(newProfile.profile_id);
          }
          closeModal();
          if (typeof onCreated === 'function') onCreated(newProfile);
        } catch (err) {
          errBox.innerText = err.message || 'Błąd tworzenia profilu';
          errBox.style.display = 'block';
        } finally {
          confirmBtn.disabled = false;
          confirmBtn.innerText = 'Utwórz profil';
        }
      };

      confirmBtn.onclick = handleConfirm;
      input.onkeydown = (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          handleConfirm();
        } else if (e.key === 'Escape') {
          closeModal();
        }
      };
    }
  }

  window.getAuthToken = function () {
    const s = getStoredSession();
    return s?.token || '';
  };

  window.getAuthUser = function () {
    const s = getStoredSession();
    return s?.user || null;
  };

  window.getActiveProfileId = function () {
    return localStorage.getItem('nnaper_active_profile_id') || '';
  };

  window.setActiveProfileId = function (profileId) {
    if (!profileId) {
      localStorage.removeItem('nnaper_active_profile_id');
    } else {
      localStorage.setItem('nnaper_active_profile_id', profileId);
    }
    window.dispatchEvent(new CustomEvent('nnaper_profile_changed', { detail: { profile_id: profileId || '' } }));
  };

  window.getProfileIcon = getProfileIcon;

  window.fetchUserProfiles = async function (forceRefresh = false) {
    const token = window.getAuthToken?.() || '';
    if (!token) return [];
    if (!forceRefresh) {
      const cached = getCachedProfiles();
      if (cached && cached.length > 0) return cached;
    }
    try {
      const res = await fetch(`${getApiBaseUrl()}/api/auth/profiles?token=${encodeURIComponent(token)}`);
      if (!res.ok) return getCachedProfiles() || [];
      const data = await res.json();
      if (Array.isArray(data)) {
        setCachedProfiles(data);
      }
      return data;
    } catch (e) {
      console.warn('Błąd pobierania profili:', e);
      return getCachedProfiles() || [];
    }
  };

  window.createUserProfile = async function (name) {
    const token = window.getAuthToken?.() || '';
    if (!token) throw new Error('Wymagane logowanie');
    const res = await fetch(`${getApiBaseUrl()}/api/auth/profiles?token=${encodeURIComponent(token)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name })
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new Error(err.detail || 'Błąd tworzenia profilu');
    }
    setCachedProfiles(null);
    return await res.json();
  };

  window.deleteUserProfile = async function (profileId) {
    const token = window.getAuthToken?.() || '';
    if (!token) throw new Error('Wymagane logowanie');
    const res = await fetch(`${getApiBaseUrl()}/api/auth/profiles/${encodeURIComponent(profileId)}?token=${encodeURIComponent(token)}`, {
      method: 'DELETE'
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new Error(err.detail || 'Błąd usuwania profilu');
    }
    setCachedProfiles(null);
    return await res.json();
  };

  window.deleteUserAccount = async function () {
    const token = window.getAuthToken?.() || '';
    if (!token) throw new Error('Wymagane logowanie');
    const res = await fetch(`${getApiBaseUrl()}/api/auth/account?token=${encodeURIComponent(token)}`, {
      method: 'DELETE'
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new Error(err.detail || err.error || 'Błąd usuwania konta');
    }
    setCachedProfiles(null);
    if (window.AuthManager && typeof window.AuthManager.logout === 'function') {
      window.AuthManager.logout();
    }
    return await res.json();
  };

  window.deleteUserAvatar = async function () {
    const token = window.getAuthToken?.() || '';
    if (!token) throw new Error('Wymagane logowanie');
    const res = await fetch(`${getApiBaseUrl()}/api/auth/avatar`, {
      method: 'DELETE',
      headers: { 'Authorization': `Bearer ${token}` }
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new Error(err.detail || 'Błąd usuwania zdjęcia profilowego');
    }
    const session = getStoredSession();
    if (session && session.user) {
      session.user.avatar_url = null;
      saveStoredSession(session);
    }
    return await res.json();
  };

  window.updateSessionUser = function (updatedUser) {
    const s = getStoredSession();
    if (s && updatedUser) {
      s.user = Object.assign({}, s.user, updatedUser);
      saveStoredSession(s);
      if (window.AuthManager) {
        window.AuthManager.render();
      }
    }
  };

  window.addEventListener('nnaper_profile_changed', () => {
    if (typeof window.refreshAccountStats === 'function') {
      window.refreshAccountStats();
    }
  });

  window.addEventListener('nnaper_epochs_deleted', () => {
    setCachedProfiles(null);
    if (window.AuthManager && window.AuthManager._profilesContainer && window.AuthManager._profilesContainer.isConnected) {
      window.AuthManager.populateProfilesUI(window.AuthManager._profilesContainer, window.AuthManager._profilesToken);
    }
    if (typeof window.refreshAccountStats === 'function') {
      window.refreshAccountStats(true);
    }
  });

  window.addEventListener('nnaper_tracks_updated', () => {
    setCachedProfiles(null);
    if (window.AuthManager && window.AuthManager._profilesContainer && window.AuthManager._profilesContainer.isConnected) {
      window.AuthManager.populateProfilesUI(window.AuthManager._profilesContainer, window.AuthManager._profilesToken);
    }
    if (typeof window.refreshAccountStats === 'function') {
      window.refreshAccountStats(true);
    }
  });

  window.AuthManager = new AuthManager();

  // Autostart po załadowaniu drzewa DOM
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', () => {
      window.AuthManager.init();
    });
  } else {
    window.AuthManager.init();
  }

})(window);

