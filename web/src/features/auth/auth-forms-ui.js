import {
  getServerUrlOverride,
  isNativePlatform,
  setServerUrlOverride
} from '../../mobile/native-bridge.js';
import { login, register } from './session.js';

const MIN_PASSWORD_LEN = 8;

export function buildLegalFooterEl() {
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

export function buildNativeServerBoxEl() {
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

function showError(box, text) {
  box.textContent = text;
  box.style.display = 'block';
}

function hideError(box) {
  box.textContent = '';
  box.style.display = 'none';
}

export function renderAuthGuestCard(container, { currentMode, setMode, getDefaultAvatarSvg }) {
  let isSubmitting = false;
  const card = document.createElement('div');
  card.className = 'auth-card auth-guest-card';

  if (isNativePlatform()) card.appendChild(buildNativeServerBoxEl());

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
  tabLogin.addEventListener('click', () => setMode('login'));

  const tabRegister = document.createElement('button');
  tabRegister.type = 'button';
  tabRegister.className = `auth-tab-btn${currentMode === 'register' ? ' active' : ''}`;
  tabRegister.textContent = 'Rejestracja';
  tabRegister.addEventListener('click', () => setMode('register'));

  tabs.append(tabLogin, tabRegister);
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
    switchLink.addEventListener('click', () => setMode('register'));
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
    switchLink.addEventListener('click', () => setMode('login'));
    form.appendChild(switchLink);

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      if (isSubmitting) return;
      const username = form.username.value.trim();
      const password = form.password.value;
      const passwordRepeat = form.password_repeat.value;
      if (username.length < 3) return showError(errorBox, 'Nazwa konta musi mieć min. 3 znaki.');
      if (password.length < MIN_PASSWORD_LEN) return showError(errorBox, `Hasło musi mieć co najmniej ${MIN_PASSWORD_LEN} znaków.`);
      if (password !== passwordRepeat) return showError(errorBox, 'Hasła nie są identyczne.');
      if (!form.querySelector('#auth-input-reg-terms')?.checked) {
        return showError(errorBox, 'Wymagana jest akceptacja Regulaminu i Polityki Prywatności.');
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

  card.append(form, buildLegalFooterEl());
  container.appendChild(card);
}
