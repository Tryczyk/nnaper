import { sanitizeAvatarSrc } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { mountGpsRecorderCard } from '../../mobile/recorder-ui.js';
import {
  clearProfilesCache,
  deleteUserAvatar,
  getCurrentUser,
  logout,
  uploadUserAvatar
} from './session.js';
import { populateProfilesUI, showCreateProfileModal } from './auth-profiles-ui.js';
import { createAuthStatsController } from './auth-stats-ui.js';
import { buildLegalFooterEl, renderAuthGuestCard } from './auth-forms-ui.js';

export { showCreateProfileModal };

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

export function initAuthPanel(map, containerId = 'auth-panel-container') {
  let currentMode = 'login';
  let profilesContainer = null;
  const statsCtrl = createAuthStatsController(map);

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

    const userDetails = document.createElement('div');
    userDetails.className = 'auth-user-details';
    const usernameEl = document.createElement('div');
    usernameEl.className = 'auth-username-label';
    usernameEl.textContent = user.username || 'Użytkownik';
    usernameEl.title = user.username || '';
    userDetails.appendChild(usernameEl);

    const settingsBtn = document.createElement('button');
    settingsBtn.type = 'button';
    settingsBtn.id = 'btn-open-settings';
    settingsBtn.className = 'menu-action-btn auth-settings-open-btn';
    settingsBtn.textContent = 'Ustawienia konta';
    settingsBtn.title = 'Ustawienia konta';
    settingsBtn.addEventListener('click', () => events.emit(EVENTS.SETTINGS_OPEN));

    const logoutBtn = document.createElement('button');
    logoutBtn.type = 'button';
    logoutBtn.className = 'auth-btn-logout';
    logoutBtn.textContent = 'Wyloguj się';
    logoutBtn.title = 'Wyloguj się z konta';
    logoutBtn.addEventListener('click', async () => {
      logoutBtn.disabled = true;
      await logout();
    });

    profilesContainer = document.createElement('div');
    profilesContainer.className = 'auth-profiles-box';
    populateProfilesUI(profilesContainer);

    card.append(avatarWrapper, fileInput, userDetails, settingsBtn, logoutBtn, profilesContainer);
    mountGpsRecorderCard(card);
    card.append(statsCtrl.createStatsBoxEl(), buildLegalFooterEl());
    container.appendChild(card);
    statsCtrl.scheduleStatsLoad(false);
  }

  function render() {
    const container = document.getElementById(containerId);
    if (!container) return;
    statsCtrl.abortPendingStats();
    container.innerHTML = '';
    const user = getCurrentUser();
    if (user) {
      renderLoggedInView(container, user);
    } else {
      statsCtrl.resetStatsView();
      profilesContainer = null;
      renderAuthGuestCard(container, {
        currentMode,
        setMode: (m) => {
          currentMode = m;
          render();
        },
        getDefaultAvatarSvg
      });
    }
  }

  events.on(EVENTS.AUTH_CHANGED, render);
  events.on(EVENTS.PROFILE_CHANGED, () => statsCtrl.scheduleStatsLoad(false));
  const onTracksOrEpochsChanged = () => {
    clearProfilesCache();
    if (profilesContainer && profilesContainer.isConnected) {
      populateProfilesUI(profilesContainer);
    }
    statsCtrl.scheduleStatsLoad(true);
  };
  events.on(EVENTS.EPOCHS_DELETED, onTracksOrEpochsChanged);
  events.on(EVENTS.TRACKS_UPDATED, onTracksOrEpochsChanged);

  render();
  return { render, refreshStats: () => statsCtrl.loadStats(true) };
}
