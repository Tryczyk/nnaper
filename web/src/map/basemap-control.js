import { isVectorMode } from './basemap-theme.js';

const OPTIONS = [
  ['satellite', 'Satelita'],
  ['light', 'Jasna'],
  ['dark', 'Ciemna']
];

const ICON = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <path d="m12 3 9 5-9 5-9-5 9-5Z"/><path d="m3 12.5 9 5 9-5"/><path d="m3 17 9 5 9-5"/>
</svg>`;

const GLOBE_ICON = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.6 2.6 3.9 5.6 3.9 9s-1.3 6.4-3.9 9c-2.6-2.6-3.9-5.6-3.9-9S9.4 5.6 12 3Z"/>
</svg>`;

/** Wybór wyglądu mapy (satelita, plan jasny, plan ciemny) i przełącznik widoku 3D. */
export class BasemapControl {
  constructor(basemap) {
    this._basemap = basemap;
  }

  onAdd() {
    const root = document.createElement('div');
    root.className = 'maplibregl-ctrl basemap-ctrl';
    root.innerHTML = `
      <div class="basemap-menu" id="basemap-menu" role="radiogroup" aria-label="Wygląd mapy" hidden>
        ${OPTIONS.map(([mode, label]) => `<button type="button" role="radio" class="basemap-option" data-mode="${mode}"><span class="basemap-thumb is-${mode}" aria-hidden="true"></span>${label}</button>`).join('')}
      </div>
      <div class="maplibregl-ctrl-group basemap-buttons">
        <button type="button" id="btn-map-basemap" class="map-custom-ctrl-btn" title="Wygląd mapy" aria-label="Wygląd mapy" aria-expanded="false" aria-controls="basemap-menu">${ICON}</button>
        <button type="button" id="btn-map-globe" class="map-custom-ctrl-btn basemap-globe">${GLOBE_ICON}</button>
        <button type="button" id="btn-map-city3d" class="map-custom-ctrl-btn basemap-dim"></button>
      </div>`;
    this._root = root;
    this._menu = root.querySelector('.basemap-menu');
    this._toggle = root.querySelector('#btn-map-basemap');
    this._dim = root.querySelector('#btn-map-city3d');

    this._globe = root.querySelector('#btn-map-globe');

    this._globe.addEventListener('click', () => this._basemap.setGlobe(!this._basemap.isGlobe()));
    this._toggle.addEventListener('click', () => this._open(this._menu.hidden));
    this._dim.addEventListener('click', () => this._basemap.setCity3D(!this._basemap.isCity3D()));
    this._menu.addEventListener('click', (e) => {
      const btn = e.target.closest('[data-mode]');
      if (!btn) return;
      this._basemap.setMode(btn.dataset.mode);
      this._open(false);
      this._toggle.focus();
    });
    this._menu.addEventListener('keydown', (e) => {
      const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
      if (!step) return;
      e.preventDefault();
      const list = [...this._menu.querySelectorAll('[data-mode]')];
      list[(list.indexOf(document.activeElement) + step + list.length) % list.length].focus();
    });
    this._onDocument = (e) => {
      if (this._menu.hidden) return;
      if (e.type === 'keydown' ? e.key === 'Escape' : !root.contains(e.target)) this._open(false);
    };
    document.addEventListener('pointerdown', this._onDocument);
    document.addEventListener('keydown', this._onDocument);
    this._off = this._basemap.onChange(() => this._sync());
    this._sync();
    return root;
  }

  onRemove() {
    document.removeEventListener('pointerdown', this._onDocument);
    document.removeEventListener('keydown', this._onDocument);
    this._root?.remove();
  }

  _open(open) {
    this._menu.hidden = !open;
    this._toggle.setAttribute('aria-expanded', String(open));
    if (open) this._menu.querySelector('[aria-checked="true"]')?.focus();
  }

  _sync() {
    const mode = this._basemap.getMode();
    this._menu.querySelectorAll('[data-mode]').forEach((btn) => {
      const on = btn.dataset.mode === mode;
      btn.setAttribute('aria-checked', String(on));
      btn.tabIndex = on ? 0 : -1;
    });
    const globe = this._basemap.isGlobe();
    const globeLabel = globe ? 'Wyłącz widok globu' : 'Włącz widok globu';
    this._globe.setAttribute('aria-pressed', String(globe));
    this._globe.title = globeLabel;
    this._globe.setAttribute('aria-label', globeLabel);
    const is3D = this._basemap.isCity3D();
    this._dim.hidden = !isVectorMode(mode);
    this._dim.textContent = is3D ? '2D' : '3D';
    const label = is3D ? 'Wyłącz miasto 3D' : 'Włącz miasto 3D';
    this._dim.title = label;
    this._dim.setAttribute('aria-label', label);
  }
}
