export function escapeHtml(value) {
  return String(value == null ? '' : value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function sanitizeHttpUrl(rawUrl) {
  if (!rawUrl || typeof rawUrl !== 'string') return '';
  const trimmed = rawUrl.trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.href;
    }
  } catch {
    // Reject relative or invalid URLs for external links
  }
  return '';
}

const SAFE_DATA_IMAGE_RE = /^data:image\/(?:png|jpeg|jpg|webp|gif);base64,[A-Za-z0-9+/=\s]+$/i;

export function sanitizeAvatarSrc(rawSrc) {
  if (!rawSrc || typeof rawSrc !== 'string') return '';
  const trimmed = rawSrc.trim();
  if (!trimmed) return '';
  if (SAFE_DATA_IMAGE_RE.test(trimmed)) return trimmed;
  if (trimmed.startsWith('/assets/')) return trimmed;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.href;
    }
  } catch {
    return '';
  }
  return '';
}

export function copyTextToClipboard(text) {
  if (typeof navigator !== 'undefined' && navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text);
  }
  return new Promise((resolve, reject) => {
    try {
      const textArea = document.createElement('textarea');
      textArea.value = text;
      textArea.className = 'sr-only-clipboard';
      textArea.setAttribute('readonly', '');
      document.body.appendChild(textArea);
      textArea.focus();
      textArea.select();
      const ok = document.execCommand('copy');
      document.body.removeChild(textArea);
      if (ok) resolve();
      else reject(new Error('Nie udało się skopiować tekstu'));
    } catch (err) {
      reject(err);
    }
  });
}

let toastTimer = null;

export function showToast(message, durationMs = 3000) {
  if (typeof document === 'undefined' || !message) return;
  let el = document.getElementById('nnaper-toast');
  if (!el) {
    el = document.createElement('div');
    el.id = 'nnaper-toast';
    el.className = 'nnaper-toast';
    el.setAttribute('role', 'status');
    el.setAttribute('aria-live', 'polite');
    document.body.appendChild(el);
  }
  el.textContent = String(message);
  el.classList.add('visible');
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    el.classList.remove('visible');
  }, durationMs);
}

export function setModalOpen(backdropEl, isOpen, focusTarget = null) {
  if (!backdropEl) return;
  if (isOpen) {
    backdropEl.dataset.prevFocusId = document.activeElement?.id || '';
    backdropEl.style.display = 'flex';
    backdropEl.setAttribute('aria-hidden', 'false');
    if (focusTarget && typeof focusTarget.focus === 'function') {
      setTimeout(() => focusTarget.focus(), 30);
    }
  } else {
    if (document.activeElement && backdropEl.contains(document.activeElement) && typeof document.activeElement.blur === 'function') {
      document.activeElement.blur();
    }
    backdropEl.setAttribute('aria-hidden', 'true');
    backdropEl.style.display = 'none';
    const prevId = backdropEl.dataset.prevFocusId;
    if (prevId) {
      const prevEl = document.getElementById(prevId);
      if (prevEl && typeof prevEl.focus === 'function') {
        try { prevEl.focus(); } catch {}
      }
    }
  }
}

export function downloadBlob(blob, filename) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  setTimeout(() => {
    a.remove();
    URL.revokeObjectURL(url);
  }, 2000);
}
