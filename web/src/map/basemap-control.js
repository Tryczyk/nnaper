import { AUTO_MODE } from './basemap-state.js';
import { isVectorMode } from './basemap-theme.js';
import { createSkyPanel } from './sky-panel.js';

const OPTIONS = [
  ['satellite', 'Satelita'],
  ['light', 'Jasna'],
  ['dark', 'Ciemna'],
  [AUTO_MODE, 'Według godziny']
];

const ICON = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <path d="m12 3 9 5-9 5-9-5 9-5Z"/><path d="m3 12.5 9 5 9-5"/><path d="m3 17 9 5 9-5"/>
</svg>`;

const GLOBE_ICON = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.6 2.6 3.9 5.6 3.9 9s-1.3 6.4-3.9 9c-2.6-2.6-3.9-5.6-3.9-9S9.4 5.6 12 3Z"/>
</svg>`;

const SKY_ICON = `<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  <circle cx="8.5" cy="8.5" r="3.5"/><path d="M8.5 1.8v1.4M1.8 8.5h1.4M3.8 3.8l1 1M13.2 3.8l-1 1M3.8 13.2l1-1"/><path d="M10.5 20h7a3.5 3.5 0 0 0 .4-7 5 5 0 0 0-9.4 1.6A2.8 2.8 0 0 0 10.5 20Z"/>
</svg>`;
const SKY_LABEL = { globe: 'Niebo i Ziemia: chmury, wiatr, trzęsienia ziemi, lot za ISS', city: 'Słońce i pogoda w mieście' };

/** Wybór wyglądu mapy, widok globu i miasta 3D oraz okienko nieba. */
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
        <button type="button" id="btn-map-sky" class="map-custom-ctrl-btn basemap-sky" aria-expanded="false" aria-controls="sky-panel">${SKY_ICON}</button>
        <button type="button" id="btn-map-city3d" class="map-custom-ctrl-btn basemap-dim"></button>
      </div>`;
    this._root = root;
    this._menu = root.querySelector('.basemap-menu');
    this._toggle = root.querySelector('#btn-map-basemap');
    this._dim = root.querySelector('#btn-map-city3d');

    this._globe = root.querySelector('#btn-map-globe');

    this._skyButton = root.querySelector('#btn-map-sky');
    this._sky = createSkyPanel(this._basemap);
    root.prepend(this._sky.root);
    this._skyButton.addEventListener('click', () => this._openSky(this._sky.root.hidden));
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
      const list = [...this._menu.querySelectorAll('[data-mode]:not([hidden])')];
      list[(list.indexOf(document.activeElement) + step + list.length) % list.length].focus();
    });
    this._onDocument = (e) => {
      // Okienko nieba zostaje otwarte przy przesuwaniu mapy, żeby od razu widzieć zmiany.
      if (e.type === 'keydown' && e.key === 'Escape' && !this._sky.root.hidden) this._openSky(false);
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
    this._sky?.destroy();
    this._root?.remove();
  }

  _openSky(open) {
    if (open) this._open(false);
    this._sky.setOpen(open);
    this._skyButton.setAttribute('aria-expanded', String(open));
  }

  _open(open) {
    if (open) this._openSky(false);
    this._menu.hidden = !open;
    this._toggle.setAttribute('aria-expanded', String(open));
    if (open) this._menu.querySelector('[aria-checked="true"]')?.focus();
  }

  _sync() {
    const mode = this._basemap.getMode();
    const choice = this._basemap.getChoice();
    const globe = this._basemap.isGlobe();
    this._menu.querySelectorAll('[data-mode]').forEach((btn) => {
      btn.hidden = globe && btn.dataset.mode === AUTO_MODE;
      const on = btn.dataset.mode === choice;
      btn.setAttribute('aria-checked', String(on));
      btn.tabIndex = on ? 0 : -1;
    });
    const part = this._basemap.skyPart();
    this._skyButton.hidden = !part;
    this._skyButton.title = SKY_LABEL[part] || '';
    this._skyButton.setAttribute('aria-label', SKY_LABEL[part] || '');
    if (!part && !this._sky.root.hidden) this._openSky(false);
    else this._sky.sync();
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
