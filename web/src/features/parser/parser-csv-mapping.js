import { readJSON, writeJSON } from '../../core/storage.js';
import { showCreateProfileModal } from '../auth/auth-panel.js';
import {
  createUserProfile,
  fetchUserProfiles,
  getActiveProfileId,
  isAuthenticated,
  setActiveProfileId
} from '../auth/session.js';
import {
  DEFAULT_NMEA_FILTERS,
  detectMatchingPreset,
  FILTER_PRESETS,
  NMEA_FILTER_STORAGE_KEY
} from './nmea-filters.js';

export function updateFilterCardStates() {
  const mappings = [
    { toggleId: 'flt-enable-fix-quality', cardId: 'card-flt-fix-quality', inputIds: ['flt-min-fix-quality'] },
    { toggleId: 'flt-enable-satellites', cardId: 'card-flt-satellites', inputIds: ['flt-min-satellites'] },
    { toggleId: 'flt-enable-hdop', cardId: 'card-flt-hdop', inputIds: ['flt-max-hdop'] },
    { toggleId: 'flt-enable-pdop', cardId: 'card-flt-pdop', inputIds: ['flt-max-pdop'] },
    { toggleId: 'flt-enable-max-speed', cardId: 'card-flt-speed', inputIds: ['flt-max-speed'] },
    { toggleId: 'flt-enable-altitude', cardId: 'card-flt-altitude', inputIds: ['flt-min-altitude', 'flt-max-altitude'] },
    { toggleId: 'flt-require-rmc-valid', cardId: 'card-flt-rmc', inputIds: [] }
  ];
  mappings.forEach((m) => {
    const toggle = document.getElementById(m.toggleId);
    const card = document.getElementById(m.cardId);
    const isEnabled = toggle ? toggle.checked : true;
    if (card) { card.classList.toggle('active', isEnabled); card.classList.toggle('disabled', !isEnabled); }
    m.inputIds.forEach((inpId) => { const inp = document.getElementById(inpId); if (inp) inp.disabled = !isEnabled; });
  });
}

export function getNmeaFilterValues() {
  const g = (id) => document.getElementById(id);
  return {
    enable_fix_quality: g('flt-enable-fix-quality')?.checked ?? DEFAULT_NMEA_FILTERS.enable_fix_quality,
    min_fix_quality: g('flt-min-fix-quality') ? parseInt(g('flt-min-fix-quality').value, 10) : DEFAULT_NMEA_FILTERS.min_fix_quality,
    enable_satellites: g('flt-enable-satellites')?.checked ?? DEFAULT_NMEA_FILTERS.enable_satellites,
    min_satellites: g('flt-min-satellites') ? parseInt(g('flt-min-satellites').value, 10) : DEFAULT_NMEA_FILTERS.min_satellites,
    enable_hdop: g('flt-enable-hdop')?.checked ?? DEFAULT_NMEA_FILTERS.enable_hdop,
    max_hdop: g('flt-max-hdop') ? parseFloat(g('flt-max-hdop').value) : DEFAULT_NMEA_FILTERS.max_hdop,
    enable_pdop: g('flt-enable-pdop')?.checked ?? DEFAULT_NMEA_FILTERS.enable_pdop,
    max_pdop: g('flt-max-pdop') ? parseFloat(g('flt-max-pdop').value) : DEFAULT_NMEA_FILTERS.max_pdop,
    enable_altitude: g('flt-enable-altitude')?.checked ?? DEFAULT_NMEA_FILTERS.enable_altitude,
    min_altitude: g('flt-min-altitude') ? parseFloat(g('flt-min-altitude').value) : DEFAULT_NMEA_FILTERS.min_altitude,
    max_altitude: g('flt-max-altitude') ? parseFloat(g('flt-max-altitude').value) : DEFAULT_NMEA_FILTERS.max_altitude,
    enable_max_speed: g('flt-enable-max-speed')?.checked ?? DEFAULT_NMEA_FILTERS.enable_max_speed,
    max_speed_kmh: g('flt-max-speed') ? parseFloat(g('flt-max-speed').value) : DEFAULT_NMEA_FILTERS.max_speed_kmh,
    require_valid_rmc: g('flt-require-rmc-valid')?.checked ?? DEFAULT_NMEA_FILTERS.require_valid_rmc
  };
}

export function applyNmeaFiltersToDom(d) {
  const g = (id) => document.getElementById(id);
  const boolFields = [
    ['flt-enable-fix-quality', 'enable_fix_quality'],
    ['flt-enable-satellites', 'enable_satellites'],
    ['flt-enable-hdop', 'enable_hdop'],
    ['flt-enable-pdop', 'enable_pdop'],
    ['flt-enable-max-speed', 'enable_max_speed'],
    ['flt-enable-altitude', 'enable_altitude'],
    ['flt-require-rmc-valid', 'require_valid_rmc']
  ];
  const valFields = [
    ['flt-min-fix-quality', 'min_fix_quality'],
    ['flt-min-satellites', 'min_satellites'],
    ['flt-max-hdop', 'max_hdop'],
    ['flt-max-pdop', 'max_pdop'],
    ['flt-min-altitude', 'min_altitude'],
    ['flt-max-altitude', 'max_altitude'],
    ['flt-max-speed', 'max_speed_kmh']
  ];
  boolFields.forEach(([id, k]) => { if (g(id) && d[k] !== undefined) g(id).checked = Boolean(d[k]); });
  valFields.forEach(([id, k]) => { if (g(id) && d[k] !== undefined) g(id).value = String(d[k]); });
  updateFilterCardStates();
  const selPreset = g('flt-preset-select');
  if (selPreset) selPreset.value = detectMatchingPreset(d);
}

export function saveNmeaFilters() {
  writeJSON(NMEA_FILTER_STORAGE_KEY, getNmeaFilterValues());
}

export async function loadProfilesIntoParserSelect() {
  const select = document.getElementById('parser-target-profile-select');
  if (!select) return;
  const subNote = document.querySelector('.parser-profile-sub');
  try {
    let profiles = await fetchUserProfiles();
    if (isAuthenticated() && (!profiles || profiles.length === 0)) {
      try {
        const created = await createUserProfile('Główny');
        const createdId = created?.profile?.profile_id || created?.profile_id;
        if (createdId) {
          profiles = await fetchUserProfiles(true);
          if (!getActiveProfileId()) setActiveProfileId(createdId);
        }
      } catch (err) {
        console.warn('Nie udało się utworzyć profilu domyślnego:', err);
      }
    }
    select.innerHTML = '';
    if (!profiles || profiles.length === 0) {
      select.innerHTML = '<option value="">Profil Główny (domyślny)</option>';
      if (subNote) subNote.textContent = 'Trasy zostaną automatycznie przypisane do Twojego profilu domyślnego w bazie danych.';
      return;
    }
    const activeId = getActiveProfileId();
    profiles.forEach((p) => {
      const opt = document.createElement('option');
      opt.value = p.profile_id; opt.textContent = p.name;
      if (p.profile_id === activeId) opt.selected = true;
      select.appendChild(opt);
    });
    if (!select.value && profiles.length > 0) select.value = profiles[0].profile_id;
    if (subNote) subNote.textContent = `Wgrywane trasy zostaną przypisane do profilu: ${select.options[select.selectedIndex]?.text || ''}`;
  } catch {
    select.innerHTML = '<option value="">Profil Główny (domyślny)</option>';
  }
}

export function bindFilterAndProfileControls() {
  applyNmeaFiltersToDom(readJSON(NMEA_FILTER_STORAGE_KEY, DEFAULT_NMEA_FILTERS) || DEFAULT_NMEA_FILTERS);
  const selPreset = document.getElementById('flt-preset-select');
  selPreset?.addEventListener('change', () => {
    if (FILTER_PRESETS[selPreset.value]) { applyNmeaFiltersToDom(FILTER_PRESETS[selPreset.value]); saveNmeaFilters(); }
  });
  ['flt-enable-fix-quality', 'flt-enable-satellites', 'flt-enable-hdop', 'flt-enable-pdop', 'flt-enable-max-speed', 'flt-enable-altitude', 'flt-require-rmc-valid'].forEach((id) => {
    document.getElementById(id)?.addEventListener('change', () => {
      updateFilterCardStates();
      if (selPreset) selPreset.value = detectMatchingPreset(getNmeaFilterValues());
      saveNmeaFilters();
    });
  });
  ['flt-min-fix-quality', 'flt-min-satellites', 'flt-max-hdop', 'flt-max-pdop', 'flt-min-altitude', 'flt-max-altitude', 'flt-max-speed'].forEach((id) => {
    const el = document.getElementById(id);
    if (!el) return;
    const sync = () => { if (selPreset) selPreset.value = detectMatchingPreset(getNmeaFilterValues()); saveNmeaFilters(); };
    el.addEventListener('input', sync); el.addEventListener('change', sync);
  });
  document.getElementById('btn-flt-reset-defaults')?.addEventListener('click', (e) => {
    e.preventDefault(); applyNmeaFiltersToDom(FILTER_PRESETS.recommended); saveNmeaFilters();
  });
  const selTargetProfile = document.getElementById('parser-target-profile-select');
  selTargetProfile?.addEventListener('change', () => {
    const subNote = document.querySelector('.parser-profile-sub');
    if (subNote) subNote.textContent = `Wgrywane trasy zostaną przypisane do profilu: ${selTargetProfile.options[selTargetProfile.selectedIndex]?.text || ''}`;
  });
  document.getElementById('btn-parser-new-profile')?.addEventListener('click', (e) => {
    e.stopPropagation(); e.preventDefault();
    showCreateProfileModal((newP) => {
      loadProfilesIntoParserSelect().then(() => {
        const sel = document.getElementById('parser-target-profile-select');
        if (sel && newP?.profile_id) sel.value = newP.profile_id;
      });
    });
  });
  document.querySelectorAll('.parser-filters-body input[type="number"]').forEach((inp) => {
    inp.addEventListener('wheel', () => { if (document.activeElement === inp) inp.blur(); }, { passive: true });
  });
}
