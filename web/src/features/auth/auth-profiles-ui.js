import { setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import {
  clearProfilesCache,
  createUserProfile,
  deleteUserProfile,
  fetchUserProfiles,
  getActiveProfileId,
  getCachedProfiles,
  getCurrentUser,
  isAuthenticated,
  setActiveProfileId
} from './session.js';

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

export function renderProfilesUI(container, profiles) {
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
    addBtn.addEventListener('click', () => showCreateProfileModal(() => populateProfilesUI(container)));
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
  addBtn.addEventListener('click', () => showCreateProfileModal(() => populateProfilesUI(container)));
  head.append(title, addBtn);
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
  selectWrap.append(select, delBtn);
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
      if (!window.confirm(`Czy na pewno chcesz usunąć profil "${activeObj.name}" oraz WSZYSTKIE przypisane do niego trasy?`)) return;
      delBtn.disabled = true;
      try {
        await deleteUserProfile(activeObj.profile_id);
        const user = getCurrentUser();
        const histKey = `nnaper_parsed_files_registry_${user?.user_id || 'guest'}`;
        const hist = readJSON(histKey, null);
        if (hist && typeof hist === 'object') {
          Object.keys(hist).forEach((k) => {
            if (hist[k] && hist[k].profile_id === activeObj.profile_id) delete hist[k];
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

export async function populateProfilesUI(container) {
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
    if (Array.isArray(fresh)) renderProfilesUI(container, fresh);
    else if (!cached || cached.length === 0) renderProfilesUI(container, []);
  } catch (err) {
    console.warn('Błąd odświeżania profili:', err);
    if (container.isConnected && (!cached || cached.length === 0)) {
      renderProfilesUI(container, []);
    }
  }
}
