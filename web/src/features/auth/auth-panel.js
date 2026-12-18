import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { sanitizeAvatarSrc, setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { formatCoord } from '../../core/geo.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import {
  getServerUrlOverride,
  isNativePlatform,
  setServerUrlOverride
} from '../../mobile/native-bridge.js';
import { mountGpsRecorderCard } from '../../mobile/recorder-ui.js';
import {
  clearProfilesCache,
  createUserProfile,
  deleteUserAvatar,
  deleteUserProfile,
  fetchUserProfiles,
  getActiveProfileId,
  getCachedProfiles,
  getCurrentUser,
  isAuthenticated,
  login,
  logout,
  register,
  setActiveProfileId,
  uploadUserAvatar
} from './session.js';

const MIN_PASSWORD_LEN = 8;

function getDefaultAvatarSvg() {
  return `
    <svg class="fb-default-avatar-svg" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg" preserveAspectRatio="xMidYMid slice" aria-label="Domyślne zdjęcie profilowe">
      <circle cx="50" cy="50" r="50" fill="#cbd5e1" />
      <circle cx="50" cy="38" r="17.5" fill="#ffffff" />
      <path d="M15 97 C15 72 32 63.5 50 63.5 C68 63.5 85 72 85 97 Z" fill="#ffffff" />
    </svg>
  `;
}

function processAndResizeImage(file, maxSize = 512) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = (e) => {
      const img = new Image();
      img.onload = () => {
        let { width, height } = img;
        if (width > height) {
          if (width > maxSize) {
            height = Math.round((height * maxSize) / width);
            width = maxSize;
          }
        } else if (height > maxSize) {
          width = Math.round((width * maxSize) / height);
          height = maxSize;
        }
        const canvas = document.createElement('canvas');
        canvas.width = width;
        canvas.height = height;
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0, width, height);
        resolve(canvas.toDataURL('image/jpeg', 0.88));
      };
      img.onerror = () => reject(new Error('Nie udało się załadować grafiki.'));
      img.src = e.target.result;
    };
    reader.onerror = () => reject(new Error('Błąd odczytu pliku.'));
    reader.readAsDataURL(file);
  });
}

let createProfileModalCallback = null;

export function showCreateProfileModal(onCreated) {
  createProfileModalCallback = typeof onCreated === 'function' ? onCreated : null;
  let modal = document.getElementById('nnaper-create-profile-modal');
  if (!modal) {
    modal = document.createElement('div');
    modal.id = 'nnaper-create-profile-modal';
    modal.className = 'export-modal-backdrop create-profile-backdrop';
    modal.setAttribute('aria-hidden', 'true');
    modal.innerHTML = `
      <div class="create-profile-dialog" role="dialog" aria-modal="true" aria-labelledby="create-profile-title">
        <div class="create-profile-header">
          <div>
            <h4 id="create-profile-title" class="create-profile-title">Nowy profil aktywności</h4>
            <p class="create-profile-subtitle">Przypisuj ślady do różnych kategorii (samochód, rower, lot, bieg...)</p>
          </div>
          <button type="button" class="create-profile-close-btn" id="btn-close-create-profile" aria-label="Zamknij">&times;</button>
        </div>
        <div class="create-profile-body">
          <label class="create-profile-label">Szybki wybór gotowego profilu:</label>
          <div class="profile-presets-grid">
            <button type="button" class="profile-preset-pill" data-name="Samochodowy">Samochodowy</button>
            <button type="button" class="profile-preset-pill" data-name="Lotniczy">Lotniczy</button>
            <button type="button" class="profile-preset-pill" data-name="Rowerowy">Rowerowy</button>
            <button type="button" class="profile-preset-pill" data-name="Do biegu">Do biegu</button>
            <button type="button" class="profile-preset-pill" data-name="Pieszy">Pieszy</button>
            <button type="button" class="profile-preset-pill" data-name="Żeglarski">Żeglarski</button>
          </div>
          <label for="create-profile-name-input" class="create-profile-label create-profile-label-spaced">Wpisz lub zmodyfikuj nazwę:</label>
          <input type="text" id="create-profile-name-input" placeholder="Wpisz nazwę profilu..." maxlength="64" class="create-profile-input" autocomplete="off" />
          <div id="create-profile-error" class="auth-error-box" style="display: none;"></div>
        </div>
        <div class="create-profile-footer">
          <button type="button" id="btn-cancel-create-profile" class="btn-cancel-create-profile">Anuluj</button>
          <button type="button" id="btn-confirm-create-profile" class="btn-confirm-create-profile">Utwórz profil</button>
        </div>
      </div>
    `;
    document.body.appendChild(modal);

    const input = modal.querySelector('#create-profile-name-input');
    const errBox = modal.querySelector('#create-profile-error');
    const confirmBtn = modal.querySelector('#btn-confirm-create-profile');
    const cancelBtn = modal.querySelector('#btn-cancel-create-profile');
    const closeBtn = modal.querySelector('#btn-close-create-profile');

    const closeModal = () => setModalOpen(modal, false);

    cancelBtn.addEventListener('click', closeModal);
    closeBtn.addEventListener('click', closeModal);
    modal.addEventListener('click', (e) => {
      if (e.target === modal) closeModal();
    });

    modal.querySelectorAll('.profile-preset-pill').forEach((pill) => {
      pill.addEventListener('click', () => {
        input.value = pill.getAttribute('data-name') || '';
        errBox.style.display = 'none';
        input.focus();
      });
    });

    const handleConfirm = async () => {
      const val = input.value.trim();
      if (!val) {
        errBox.textContent = 'Podaj nazwę profilu.';
        errBox.style.display = 'block';
        return;
      }
      confirmBtn.disabled = true;
      confirmBtn.textContent = 'Tworzenie...';
      try {
        const res = await createUserProfile(val);
        const newProfile = res?.profile || null;
        if (newProfile?.profile_id) {
          setActiveProfileId(newProfile.profile_id);
        }
        closeModal();
        if (typeof createProfileModalCallback === 'function') {
          createProfileModalCallback(newProfile);
        }
      } catch (err) {
        errBox.textContent = err.message || 'Błąd tworzenia profilu';
        errBox.style.display = 'block';
      } finally {
        confirmBtn.disabled = false;
        confirmBtn.textContent = 'Utwórz profil';
      }
    };

    confirmBtn.addEventListener('click', handleConfirm);
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        e.preventDefault();
        handleConfirm();
      } else if (e.key === 'Escape') {
        closeModal();
      }
    });
  }

  const input = modal.querySelector('#create-profile-name-input');
  const errBox = modal.querySelector('#create-profile-error');
  const confirmBtn = modal.querySelector('#btn-confirm-create-profile');
  input.value = '';
  errBox.style.display = 'none';
  confirmBtn.disabled = false;
  setModalOpen(modal, true, input);
}

function buildLegalFooterEl() {
  const footer = document.createElement('div');
  footer.className = 'auth-legal-footer';
  footer.innerHTML = `
    <a href="legal/terms.html" target="_blank" rel="noopener noreferrer">Regulamin</a>
    <a href="legal/privacy.html" target="_blank" rel="noopener noreferrer">Prywatność</a>
    <a href="legal/cookies.html" target="_blank" rel="noopener noreferrer">Cookies</a>
    <a href="legal/attributions.html" target="_blank" rel="noopener noreferrer">Źródła OSM</a>
  `;
  return footer;
}

function buildNativeServerBoxEl() {
  const box = document.createElement('div');
  box.className = 'auth-native-server-box';
  box.innerHTML = `
    <label for="native-server-url-input" class="auth-native-server-label">Adres serwera NNAPER</label>
    <div class="auth-native-server-row">
      <input type="url" id="native-server-url-input" class="settings-dark-input" placeholder="https://nnaper.example.com" autocomplete="url" />
      <button type="button" id="btn-save-native-server-url" class="auth-btn-save-server">Zapisz</button>
    </div>
    <div id="native-server-url-feedback" class="auth-native-server-feedback"></div>
  `;
  const input = box.querySelector('#native-server-url-input');
  const btn = box.querySelector('#btn-save-native-server-url');
  const feedback = box.querySelector('#native-server-url-feedback');
  if (input) input.value = getServerUrlOverride();
  btn?.addEventListener('click', async () => {
    try {
      const saved = await setServerUrlOverride(input?.value || '');
      if (feedback) {
        feedback.textContent = saved ? `Zapisano: ${saved}` : 'Wyczyszczono adres serwera.';
        feedback.classList.remove('is-error');
      }
    } catch (err) {
      if (feedback) {
        feedback.textContent = err.message || 'Nieprawidłowy adres URL.';
        feedback.classList.add('is-error');
      }
    }
  });
  return box;
}

export function initAuthPanel(map, containerId = 'auth-panel-container') {
  let currentMode = 'login';
  let isSubmitting = false;
  let profilesContainer = null;
  let statsBoxEl = null;
  let lastStatsData = null;
  let statsAbortCtrl = null;
  let statsDebounceTimer = null;
  let statsRequestSeq = 0;
  let extremeMarkers = [];

  function clearExtremeMarkers() {
    extremeMarkers.forEach((m) => {
      try { m.remove(); } catch {}
    });
    extremeMarkers = [];
  }

  function renderExtremePointsOnMap(st) {
    clearExtremeMarkers();
    if (!map || !st || !statsBoxEl) return;
    const chk = statsBoxEl.querySelector('#chk-show-extreme-points');
    if (chk && !chk.checked) return;

    const defs = [
      { key: 'north_point', dir: 'north', code: 'N', title: 'Najbardziej na Północ (N)', color: '#38bdf8' },
      { key: 'south_point', dir: 'south', code: 'S', title: 'Najbardziej na Południe (S)', color: '#f43f5e' },
      { key: 'east_point', dir: 'east', code: 'E', title: 'Najbardziej na Wschód (E)', color: '#10b981' },
      { key: 'west_point', dir: 'west', code: 'W', title: 'Najbardziej na Zachód (W)', color: '#f59e0b' }
    ];

    defs.forEach((d) => {
      const pt = st[d.key];
      if (!pt || typeof pt.lat !== 'number' || typeof pt.lon !== 'number') return;

      const el = document.createElement('div');
      el.className = `extreme-point-marker extreme-point-${d.dir}`;
      el.title = `${d.title}: ${formatCoord(pt.lat, true, 5)}, ${formatCoord(pt.lon, false, 5)}`;

      const pill = document.createElement('div');
      pill.className = 'extreme-point-pill';
      pill.style.borderColor = d.color;
      pill.style.color = d.color;
      pill.textContent = d.code;

      const dot = document.createElement('div');
      dot.className = 'extreme-point-dot';
      dot.style.backgroundColor = d.color;
      dot.style.boxShadow = `0 0 10px ${d.color}`;

      el.appendChild(pill);
      el.appendChild(dot);
      el.addEventListener('click', (ev) => {
        ev.stopPropagation();
        map.flyTo({ center: [pt.lon, pt.lat], zoom: Math.max(map.getZoom(), 14), duration: 750 });
      });

      const marker = new maplibregl.Marker({ element: el, anchor: 'bottom' })
        .setLngLat([pt.lon, pt.lat])
        .addTo(map);
      extremeMarkers.push(marker);
    });
  }

  async function loadStats(force = false) {
    if (!statsBoxEl || !statsBoxEl.isConnected || !isAuthenticated()) {
      clearExtremeMarkers();
      return;
    }
    const reqSeq = ++statsRequestSeq;
    if (statsAbortCtrl) {
      try { statsAbortCtrl.abort(); } catch {}
    }
    statsAbortCtrl = new AbortController();
    try {
      const profId = getActiveProfileId();
      const params = new URLSearchParams();
      if (profId) params.set('profile_id', profId);
      if (force) params.set('force', 'true');
      const qs = params.toString();
      const st = await apiJson(`/api/stats${qs ? `?${qs}` : ''}`, {
        method: 'GET',
        signal: statsAbortCtrl.signal,
        cache: 'no-store'
      });
      if (reqSeq !== statsRequestSeq || !statsBoxEl.isConnected) return;
      lastStatsData = st;

      const elAvgSpd = statsBoxEl.querySelector('#stat-avg-speed');
      const elMaxSpd = statsBoxEl.querySelector('#stat-max-speed');
      const elTotKm = statsBoxEl.querySelector('#stat-total-km');
      const elUniqKm = statsBoxEl.querySelector('#stat-unique-km');
      if (elAvgSpd) elAvgSpd.textContent = `${Number(st.avg_speed_kmh || 0).toFixed(1)} km/h`;
      if (elMaxSpd) elMaxSpd.textContent = `${Number(st.max_speed_kmh || 0).toFixed(1)} km/h`;
      if (elTotKm) elTotKm.textContent = `${Number(st.total_km || 0).toFixed(2)} km`;
      if (elUniqKm) elUniqKm.textContent = `${Number(st.unique_km || 0).toFixed(2)} km`;

      const dirMap = {
        north: { pt: st.north_point, label: 'N', val: st.north_point ? formatCoord(st.north_point.lat, true, 4) : '--' },
        south: { pt: st.south_point, label: 'S', val: st.south_point ? formatCoord(st.south_point.lat, true, 4) : '--' },
        east: { pt: st.east_point, label: 'E', val: st.east_point ? formatCoord(st.east_point.lon, false, 4) : '--' },
        west: { pt: st.west_point, label: 'W', val: st.west_point ? formatCoord(st.west_point.lon, false, 4) : '--' }
      };

      statsBoxEl.querySelectorAll('.extreme-pt-btn').forEach((btn) => {
        const dir = btn.getAttribute('data-dir');
        const info = dirMap[dir];
        if (!info) return;
        btn.textContent = `${info.label}: ${info.val}`;
        btn.onclick = () => {
          if (map && info.pt && typeof info.pt.lat === 'number' && typeof info.pt.lon === 'number') {
            map.flyTo({ center: [info.pt.lon, info.pt.lat], zoom: 14, duration: 750 });
          }
        };
      });

      renderExtremePointsOnMap(st);
    } catch (err) {
      if (err.name !== 'AbortError' && err.code !== 'UNAUTHENTICATED') {
        console.warn('Nie udało się pobrać statystyk konta:', err);
      }
    }
  }

  function scheduleStatsLoad(force = false) {
    if (statsDebounceTimer) clearTimeout(statsDebounceTimer);
    statsDebounceTimer = setTimeout(() => loadStats(force), 80);
  }

  async function populateProfilesUI(container) {
    if (!container || !isAuthenticated()) return;
    const cached = getCachedProfiles();
    if (cached && cached.length > 0) {
      renderProfilesUI(container, cached);
    } else {
      container.innerHTML = '<div class="auth-profiles-loading">Ładowanie profili...</div>';
    }

    try {
      const fresh = await Promise.race([
        fetchUserProfiles(true),
        new Promise((_, reject) => setTimeout(() => reject(new Error('Timeout pobierania profili')), 10000))
      ]);
      if (!container.isConnected) return;
      if (Array.isArray(fresh)) {
        renderProfilesUI(container, fresh);
      } else if (!cached || cached.length === 0) {
        renderProfilesUI(container, []);
      }
    } catch (err) {
      console.warn('Błąd odświeżania profili:', err);
      if (container.isConnected && (!cached || cached.length === 0)) {
        renderProfilesUI(container, []);
      }
    }
  }

  function renderProfilesUI(container, profiles) {
    container.innerHTML = '';
    if (!profiles || profiles.length === 0) {
      setActiveProfileId('', { silent: true });
      const addBtn = document.createElement('button');
      addBtn.type = 'button';
      addBtn.className = 'auth-btn-add-profile-empty';
      addBtn.innerHTML = `
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <line x1="12" y1="5" x2="12" y2="19"></line>
          <line x1="5" y1="12" x2="19" y2="12"></line>
        </svg><span>Dodaj profil</span>
      `;
      addBtn.title = 'Utwórz nowy profil (np. Samochodowy, Rowerowy, Lotniczy, Do biegu)';
      addBtn.addEventListener('click', () => {
        showCreateProfileModal(() => populateProfilesUI(container));
      });
      container.appendChild(addBtn);
      return;
    }

    const head = document.createElement('div');
    head.className = 'auth-profiles-head';

    const title = document.createElement('span');
    title.className = 'auth-profiles-title';
    title.textContent = 'Aktywny profil:';

    const addBtn = document.createElement('button');
    addBtn.type = 'button';
    addBtn.className = 'auth-btn-add-profile';
    addBtn.textContent = 'Nowy profil';
    addBtn.title = 'Utwórz nowy profil (np. Samochodowy, Rowerowy, Lotniczy, Do biegu)';
    addBtn.addEventListener('click', () => {
      showCreateProfileModal(() => populateProfilesUI(container));
    });

    head.appendChild(title);
    head.appendChild(addBtn);
    container.appendChild(head);

    let currentActive = getActiveProfileId();
    const selectWrap = document.createElement('div');
    selectWrap.className = 'auth-profiles-select-wrap';

    const select = document.createElement('select');
    select.className = 'auth-profiles-select';
    select.setAttribute('aria-label', 'Aktywny profil');

    const allOpt = document.createElement('option');
    allOpt.value = '';
    allOpt.textContent = 'Wszystkie profile (zsumowane)';
    if (!currentActive) allOpt.selected = true;
    select.appendChild(allOpt);

    let activeFound = false;
    profiles.forEach((p) => {
      const opt = document.createElement('option');
      opt.value = p.profile_id;
      opt.textContent = `${p.name} (${p.epochs_count || 0} pkt)`;
      if (p.profile_id === currentActive) {
        opt.selected = true;
        activeFound = true;
      }
      select.appendChild(opt);
    });

    if (currentActive && !activeFound) {
      setActiveProfileId('', { silent: true });
      allOpt.selected = true;
      currentActive = '';
    }

    const delBtn = document.createElement('button');
    delBtn.type = 'button';
    delBtn.className = 'auth-btn-del-profile';
    delBtn.innerHTML = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/><line x1="10" y1="11" x2="10" y2="17"/><line x1="14" y1="11" x2="14" y2="17"/></svg>';

    selectWrap.appendChild(select);
    selectWrap.appendChild(delBtn);
    container.appendChild(selectWrap);

    const parserBtn = document.createElement('button');
    parserBtn.type = 'button';
    parserBtn.id = 'btn-open-parser';
    parserBtn.className = 'menu-action-btn btn-trigger-parser auth-parser-open-btn';
    parserBtn.title = 'Otwórz panel importu i parsowania plików GPS (NMEA, GPX, CSV)';
    parserBtn.innerHTML = `<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg><span>Parsowanie plików</span>`;
    parserBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      events.emit(EVENTS.PARSER_OPEN);
    });
    container.appendChild(parserBtn);

    const updateDeleteButton = (activeId) => {
      const activeObj = profiles.find((p) => p.profile_id === activeId);
      if (!activeObj) {
        delBtn.style.display = 'none';
        delBtn.onclick = null;
        return;
      }
      delBtn.style.display = 'inline-flex';
      delBtn.disabled = false;
      delBtn.title = `Usuń profil "${activeObj.name}"`;
      delBtn.setAttribute('aria-label', `Usuń profil ${activeObj.name}`);
      delBtn.onclick = async () => {
        if (!window.confirm(`Czy na pewno chcesz usunąć profil "${activeObj.name}" oraz WSZYSTKIE przypisane do niego trasy?`)) {
          return;
        }
        delBtn.disabled = true;
        try {
          await deleteUserProfile(activeObj.profile_id);
          const user = getCurrentUser();
          const histKey = `nnaper_parsed_files_registry_${user?.user_id || 'guest'}`;
          const hist = readJSON(histKey, null);
          if (hist && typeof hist === 'object') {
            Object.keys(hist).forEach((k) => {
              if (hist[k] && hist[k].profile_id === activeObj.profile_id) {
                delete hist[k];
              }
            });
            writeJSON(histKey, hist);
          }
          clearProfilesCache();
          const updated = await fetchUserProfiles(true);
          const nextId = updated.length > 0 ? updated[0].profile_id : '';
          renderProfilesUI(container, updated);
          setActiveProfileId(nextId);
          events.emit(EVENTS.EPOCHS_DELETED, { profile_id: activeObj.profile_id });
          window.alert(`Profil "${activeObj.name}" został pomyślnie usunięty.`);
        } catch (err) {
          window.alert(`Błąd usuwania profilu: ${err.message}`);
          delBtn.disabled = false;
          clearProfilesCache();
          const fresh = await fetchUserProfiles(true);
          renderProfilesUI(container, fresh);
        }
      };
    };

    updateDeleteButton(currentActive);
    select.addEventListener('change', (e) => {
      const newId = e.target.value;
      setActiveProfileId(newId);
      updateDeleteButton(newId);
    });
  }

  function renderLoggedInView(container, user) {
    const card = document.createElement('div');
    card.className = 'auth-card auth-profile-card';

    const avatarWrapper = document.createElement('div');
    avatarWrapper.className = 'auth-avatar-wrapper';
    avatarWrapper.title = 'Zmień zdjęcie profilowe';
    avatarWrapper.setAttribute('role', 'button');
    avatarWrapper.setAttribute('tabindex', '0');

    const avatarRelativeBox = document.createElement('div');
    avatarRelativeBox.className = 'auth-avatar-relative-box';

    const avatarBox = document.createElement('div');
    avatarBox.className = 'auth-avatar-box';

    const safeAvatar = sanitizeAvatarSrc(user.avatar_url);
    if (safeAvatar) {
      const img = document.createElement('img');
      img.className = 'auth-avatar-img';
      img.src = safeAvatar;
      img.alt = user.username || 'Profil';
      avatarBox.appendChild(img);
    } else {
      avatarBox.innerHTML = getDefaultAvatarSvg();
    }

    const overlay = document.createElement('div');
    overlay.className = 'auth-avatar-overlay';
    overlay.innerHTML = '<span class="overlay-text">Zmień</span>';
    avatarBox.appendChild(overlay);
    avatarRelativeBox.appendChild(avatarBox);

    if (safeAvatar) {
      const removeAvatarBtn = document.createElement('button');
      removeAvatarBtn.type = 'button';
      removeAvatarBtn.id = 'btn-delete-avatar';
      removeAvatarBtn.className = 'auth-btn-remove-avatar-badge';
      removeAvatarBtn.title = 'Usuń zdjęcie profilowe i przywróć domyślny awatar';
      removeAvatarBtn.setAttribute('aria-label', 'Usuń zdjęcie profilowe');
      removeAvatarBtn.innerHTML = `
        <svg viewBox="0 0 24 24" width="11" height="11" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/>
          <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/>
          <line x1="10" y1="11" x2="10" y2="17"/><line x1="14" y1="11" x2="14" y2="17"/>
        </svg>
      `;
      removeAvatarBtn.addEventListener('click', async (ev) => {
        ev.stopPropagation();
        ev.preventDefault();
        if (!window.confirm('Czy na pewno chcesz usunąć zdjęcie profilowe i przywrócić domyślny awatar?')) return;
        try {
          avatarWrapper.classList.add('loading');
          await deleteUserAvatar();
        } catch (err) {
          window.alert(`Błąd usuwania zdjęcia: ${err.message}`);
        } finally {
          avatarWrapper.classList.remove('loading');
        }
      });
      avatarRelativeBox.appendChild(removeAvatarBtn);
    }

    avatarWrapper.appendChild(avatarRelativeBox);

    const fileInput = document.createElement('input');
    fileInput.type = 'file';
    fileInput.accept = 'image/*';
    fileInput.className = 'auth-file-input';
    fileInput.hidden = true;

    const triggerUpload = () => fileInput.click();
    avatarWrapper.addEventListener('click', triggerUpload);
    avatarWrapper.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        triggerUpload();
      }
    });

    fileInput.addEventListener('change', async (e) => {
      const file = e.target.files?.[0];
      if (!file) return;
      if (!file.type.startsWith('image/')) {
        window.alert('Wybierz poprawny plik graficzny (np. JPG, PNG, WEBP).');
        return;
      }
      try {
        avatarWrapper.classList.add('loading');
        const dataUrl = await processAndResizeImage(file, 512);
        await uploadUserAvatar(dataUrl);
      } catch (err) {
        window.alert(`Nie udało się wgrać zdjęcia: ${err.message}`);
      } finally {
        avatarWrapper.classList.remove('loading');
        fileInput.value = '';
      }
    });

    card.appendChild(avatarWrapper);
    card.appendChild(fileInput);

    const userDetails = document.createElement('div');
    userDetails.className = 'auth-user-details';
    const usernameEl = document.createElement('div');
    usernameEl.className = 'auth-username-label';
    usernameEl.textContent = user.username || 'Użytkownik';
    usernameEl.title = user.username || '';
    userDetails.appendChild(usernameEl);
    card.appendChild(userDetails);

    const settingsBtn = document.createElement('button');
    settingsBtn.type = 'button';
    settingsBtn.id = 'btn-open-settings';
    settingsBtn.className = 'menu-action-btn auth-settings-open-btn';
    settingsBtn.textContent = 'Ustawienia konta';
    settingsBtn.title = 'Ustawienia konta';
    settingsBtn.addEventListener('click', () => events.emit(EVENTS.SETTINGS_OPEN));
    card.appendChild(settingsBtn);

    const logoutBtn = document.createElement('button');
    logoutBtn.type = 'button';
    logoutBtn.className = 'auth-btn-logout';
    logoutBtn.textContent = 'Wyloguj się';
    logoutBtn.title = 'Wyloguj się z konta';
    logoutBtn.addEventListener('click', async () => {
      logoutBtn.disabled = true;
      await logout();
    });
    card.appendChild(logoutBtn);

    profilesContainer = document.createElement('div');
    profilesContainer.className = 'auth-profiles-box';
    card.appendChild(profilesContainer);
    populateProfilesUI(profilesContainer);

    mountGpsRecorderCard(card);

    statsBoxEl = document.createElement('div');
    statsBoxEl.id = 'account-stats-box';
    statsBoxEl.className = 'auth-account-stats-box';
    statsBoxEl.innerHTML = `
      <div class="auth-stats-header">
        <span class="auth-stats-title">Statystyki konta</span>
      </div>
      <div id="account-stats-content" class="auth-stats-content">
        <div class="auth-stat-row"><span>Średnia prędkość:</span><strong id="stat-avg-speed" class="auth-stat-accent">-- km/h</strong></div>
        <div class="auth-stat-row"><span>Max prędkość:</span><strong id="stat-max-speed">-- km/h</strong></div>
        <div class="auth-stat-row"><span>Przejechane km:</span><strong id="stat-total-km">-- km</strong></div>
        <div class="auth-stat-row"><span>Unikalne km:</span><strong id="stat-unique-km" class="auth-stat-success">-- km</strong></div>
        <div class="auth-extreme-section">
          <label class="auth-extreme-toggle">
            <span>Skrajne punkty na mapie (N/S/E/W):</span>
            <input type="checkbox" id="chk-show-extreme-points" checked />
          </label>
          <div id="extreme-points-grid" class="extreme-points-grid">
            <button type="button" data-dir="north" class="extreme-pt-btn extreme-pt-north">N: --</button>
            <button type="button" data-dir="south" class="extreme-pt-btn extreme-pt-south">S: --</button>
            <button type="button" data-dir="east" class="extreme-pt-btn extreme-pt-east">E: --</button>
            <button type="button" data-dir="west" class="extreme-pt-btn extreme-pt-west">W: --</button>
          </div>
        </div>
        <button type="button" id="btn-open-discovery-stats" class="discovery-account-open-btn" title="Otwórz statystyki odkrycia (Ziemia - Ulica)">Statystyki odkrycia</button>
        <button type="button" id="btn-open-trips-journal" class="discovery-account-open-btn trips-account-open-btn" title="Otwórz listę automatycznie wykrytych przejazdów GPS">Dziennik podróży</button>
      </div>
    `;
    card.appendChild(statsBoxEl);
    card.appendChild(buildLegalFooterEl());

    const chkExtreme = statsBoxEl.querySelector('#chk-show-extreme-points');
    if (chkExtreme) {
      chkExtreme.addEventListener('change', () => renderExtremePointsOnMap(lastStatsData));
    }
    const discoveryBtn = statsBoxEl.querySelector('#btn-open-discovery-stats');
    if (discoveryBtn) {
      discoveryBtn.addEventListener('click', () => events.emit(EVENTS.DISCOVERY_OPEN));
    }
    const tripsBtn = statsBoxEl.querySelector('#btn-open-trips-journal');
    if (tripsBtn) {
      tripsBtn.addEventListener('click', () => events.emit(EVENTS.TRIPS_OPEN));
    }

    container.appendChild(card);
    scheduleStatsLoad(false);
  }

  function showError(box, text) {
    box.textContent = text;
    box.style.display = 'block';
  }

  function hideError(box) {
    box.textContent = '';
    box.style.display = 'none';
  }

  function renderLoggedOutView(container) {
    clearExtremeMarkers();
    statsBoxEl = null;
    profilesContainer = null;

    const card = document.createElement('div');
    card.className = 'auth-card auth-guest-card';

    if (isNativePlatform()) {
      card.appendChild(buildNativeServerBoxEl());
    }

    const previewWrapper = document.createElement('div');
    previewWrapper.className = 'auth-avatar-wrapper preview-only';
    previewWrapper.innerHTML = `<div class="auth-avatar-box">${getDefaultAvatarSvg()}</div>`;
    card.appendChild(previewWrapper);

    const tabs = document.createElement('div');
    tabs.className = 'auth-tabs';

    const tabLogin = document.createElement('button');
    tabLogin.type = 'button';
    tabLogin.className = `auth-tab-btn${currentMode === 'login' ? ' active' : ''}`;
    tabLogin.textContent = 'Logowanie';
    tabLogin.addEventListener('click', () => {
      currentMode = 'login';
      render();
    });

    const tabRegister = document.createElement('button');
    tabRegister.type = 'button';
    tabRegister.className = `auth-tab-btn${currentMode === 'register' ? ' active' : ''}`;
    tabRegister.textContent = 'Rejestracja';
    tabRegister.addEventListener('click', () => {
      currentMode = 'register';
      render();
    });

    tabs.appendChild(tabLogin);
    tabs.appendChild(tabRegister);
    card.appendChild(tabs);

    const form = document.createElement('form');
    form.className = 'auth-form';

    const errorBox = document.createElement('div');
    errorBox.className = 'auth-error-box';
    errorBox.style.display = 'none';

    if (currentMode === 'login') {
      form.innerHTML = `
        <div class="auth-field">
          <label for="auth-input-login-user">Nazwa konta lub e-mail</label>
          <input type="text" id="auth-input-login-user" name="username" placeholder="Wpisz nazwę konta" required autocomplete="username" />
        </div>
        <div class="auth-field">
          <label for="auth-input-login-pass">Hasło</label>
          <input type="password" id="auth-input-login-pass" name="password" placeholder="Wpisz hasło" required autocomplete="current-password" />
        </div>
        <div class="auth-field" id="login-totp-group" style="display: none;">
          <label for="auth-input-login-totp">Kod 2FA (TOTP lub kod zapasowy)</label>
          <input type="text" id="auth-input-login-totp" name="totp_code" placeholder="6 cyfr lub XXXX-XXXX" autocomplete="one-time-code" />
        </div>
      `;
      form.appendChild(errorBox);

      const submitBtn = document.createElement('button');
      submitBtn.type = 'submit';
      submitBtn.className = 'auth-btn-primary';
      submitBtn.textContent = 'Zaloguj się';
      form.appendChild(submitBtn);

      const switchLink = document.createElement('div');
      switchLink.className = 'auth-switch-link';
      switchLink.innerHTML = 'Nie masz konta? <span>Zarejestruj się</span>';
      switchLink.addEventListener('click', () => {
        currentMode = 'register';
        render();
      });
      form.appendChild(switchLink);

      form.addEventListener('submit', async (e) => {
        e.preventDefault();
        if (isSubmitting) return;
        const username = form.username.value.trim();
        const password = form.password.value;
        const totpCode = (form.querySelector('#auth-input-login-totp')?.value || '').trim();
        if (!username || !password) {
          showError(errorBox, 'Wypełnij wszystkie pola.');
          return;
        }
        isSubmitting = true;
        submitBtn.disabled = true;
        submitBtn.textContent = 'Logowanie...';
        hideError(errorBox);
        try {
          await login(username, password, totpCode);
        } catch (err) {
          if (err?.data?.totp_required) {
            const grp = form.querySelector('#login-totp-group');
            const totpInput = form.querySelector('#auth-input-login-totp');
            if (grp) grp.style.display = '';
            totpInput?.focus();
          }
          showError(errorBox, err.message || 'Błąd logowania');
        } finally {
          isSubmitting = false;
          submitBtn.disabled = false;
          submitBtn.textContent = 'Zaloguj się';
        }
      });
    } else {
      form.innerHTML = `
        <div class="auth-field">
          <label for="auth-input-reg-user">Nazwa konta</label>
          <input type="text" id="auth-input-reg-user" name="username" placeholder="Wpisz nazwę konta" required autocomplete="username" />
        </div>
        <div class="auth-field">
          <label for="auth-input-reg-pass">Hasło</label>
          <input type="password" id="auth-input-reg-pass" name="password" placeholder="Wpisz hasło (min. ${MIN_PASSWORD_LEN} znaków)" required minlength="${MIN_PASSWORD_LEN}" autocomplete="new-password" />
        </div>
        <div class="auth-field">
          <label for="auth-input-reg-pass2">Powtórz hasło</label>
          <input type="password" id="auth-input-reg-pass2" name="password_repeat" placeholder="Powtórz hasło" required minlength="${MIN_PASSWORD_LEN}" autocomplete="new-password" />
        </div>
        <label class="auth-terms-label" for="auth-input-reg-terms">
          <input type="checkbox" id="auth-input-reg-terms" name="terms_accepted" required />
          <span>Akceptuję <a href="legal/terms.html" target="_blank" rel="noopener noreferrer">Regulamin</a> i <a href="legal/privacy.html" target="_blank" rel="noopener noreferrer">Politykę Prywatności (RODO)</a>.</span>
        </label>
      `;
      form.appendChild(errorBox);

      const submitBtn = document.createElement('button');
      submitBtn.type = 'submit';
      submitBtn.className = 'auth-btn-primary';
      submitBtn.textContent = 'Zarejestruj się';
      form.appendChild(submitBtn);

      const switchLink = document.createElement('div');
      switchLink.className = 'auth-switch-link';
      switchLink.innerHTML = 'Masz już konto? <span>Zaloguj się</span>';
      switchLink.addEventListener('click', () => {
        currentMode = 'login';
        render();
      });
      form.appendChild(switchLink);

      form.addEventListener('submit', async (e) => {
        e.preventDefault();
        if (isSubmitting) return;
        const username = form.username.value.trim();
        const password = form.password.value;
        const passwordRepeat = form.password_repeat.value;
        if (username.length < 3) {
          showError(errorBox, 'Nazwa konta musi mieć min. 3 znaki.');
          return;
        }
        if (password.length < MIN_PASSWORD_LEN) {
          showError(errorBox, `Hasło musi mieć co najmniej ${MIN_PASSWORD_LEN} znaków.`);
          return;
        }
        if (password !== passwordRepeat) {
          showError(errorBox, 'Hasła nie są identyczne.');
          return;
        }
        const termsAccepted = Boolean(form.querySelector('#auth-input-reg-terms')?.checked);
        if (!termsAccepted) {
          showError(errorBox, 'Wymagana jest akceptacja Regulaminu i Polityki Prywatności.');
          return;
        }
        isSubmitting = true;
        submitBtn.disabled = true;
        submitBtn.textContent = 'Rejestrowanie...';
        hideError(errorBox);
        try {
          await register(username, password, { termsAccepted: true });
        } catch (err) {
          showError(errorBox, err.message || 'Błąd rejestracji');
        } finally {
          isSubmitting = false;
          submitBtn.disabled = false;
          submitBtn.textContent = 'Zarejestruj się';
        }
      });
    }

    card.appendChild(form);
    card.appendChild(buildLegalFooterEl());
    container.appendChild(card);
  }

  function render() {
    const container = document.getElementById(containerId);
    if (!container) return;
    if (statsDebounceTimer) {
      clearTimeout(statsDebounceTimer);
      statsDebounceTimer = null;
    }
    if (statsAbortCtrl) {
      try { statsAbortCtrl.abort(); } catch {}
      statsAbortCtrl = null;
    }
    container.innerHTML = '';
    const user = getCurrentUser();
    if (user) {
      renderLoggedInView(container, user);
    } else {
      renderLoggedOutView(container);
    }
  }

  events.on(EVENTS.AUTH_CHANGED, render);
  events.on(EVENTS.PROFILE_CHANGED, () => scheduleStatsLoad(false));
  events.on(EVENTS.EPOCHS_DELETED, () => {
    clearProfilesCache();
    if (profilesContainer && profilesContainer.isConnected) {
      populateProfilesUI(profilesContainer);
    }
    scheduleStatsLoad(true);
  });
  events.on(EVENTS.TRACKS_UPDATED, () => {
    clearProfilesCache();
    if (profilesContainer && profilesContainer.isConnected) {
      populateProfilesUI(profilesContainer);
    }
    scheduleStatsLoad(true);
  });

  render();
  return { render, refreshStats: () => loadStats(true) };
}
