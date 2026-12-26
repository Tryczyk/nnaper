import { renderInto } from '../../core/react-root.jsx';
import { LiveSearchBar } from './LiveSearchBar.jsx';
import { LiveTransitControls } from './LiveTransitControls.jsx';

function LiveToggleRow({ id, title, subtitle, countId }) {
  return (
    <button id={id} className="live-row-toggle" type="button" aria-pressed="false">
      <span className="live-row-main">
        <span>{title}</span>
        <span className="live-row-sub">{subtitle}</span>
      </span>
      <span className="live-row-right">
        {countId && <span id={countId} className="live-count-pill">0</span>}
        <span className="toggle-switch" />
      </span>
    </button>
  );
}

function LiveCategoryCard({ accent, title, defaultOpen = false, contentId, ariaLive, children }) {
  return (
    <details className="live-cat-card" data-accent={accent} open={defaultOpen}>
      <summary className="live-cat-summary">
        <span className="live-cat-summary-left">
          <span className="live-cat-chevron">&#9654;</span>
          <span>{title}</span>
        </span>
      </summary>
      <div className="live-cat-content" id={contentId} aria-live={ariaLive}>
        {children}
      </div>
    </details>
  );
}

export function LivePanelTab() {
  return (
    <>
      <div className="live-center-header">
        <div className="live-center-title-wrap">
          <span className="live-pulse-dot" aria-hidden="true" />
          <h3 className="live-center-title">Centrum Live</h3>
          <span id="live-center-active-badge" className="live-launcher-badge">0</span>
        </div>
        <div className="live-center-header-actions">
          <button
            type="button"
            id="btn-live-disable-all"
            className="live-center-reset-btn"
            title="Wyłącz wszystkie aktywne warstwy na żywo"
          >
            Wyłącz wszystko
          </button>
          <button
            type="button"
            id="btn-live-center-close"
            className="live-center-close-btn"
            title="Zamknij Centrum Live (Esc)"
            aria-label="Zamknij Centrum Live"
          >
            &times;
          </button>
        </div>
      </div>

      <LiveSearchBar />

      <div className="live-center-body">
        <LiveCategoryCard accent="fuel" title="Ceny paliw — maksymalne (CPN)" defaultOpen contentId="live-fuel-prices" ariaLive="polite">
          <div className="fuel-note">Ładowanie cen…</div>
        </LiveCategoryCard>

        <LiveCategoryCard accent="aviation" title="Lotnictwo (ADS-B & Lotniska)" defaultOpen>
          <LiveToggleRow id="btn-live-aircraft" countId="live-count-aircraft" title="Samoloty na żywo" subtitle="ADS-B + trasy Origin→Cel + ślad OpenSky" />
          <LiveToggleRow id="btn-live-airports" countId="live-count-airports" title="Lotniska i lądowiska" subtitle="OurAirports — ICAO/IATA, elewacja" />
          <div className="live-filter-block">
            <span className="live-filter-label">Kategorie lotnisk</span>
            <div className="live-chip-row" id="live-airport-type-chips">
              <button type="button" className="live-chip active" data-airport-type="large">Duże</button>
              <button type="button" className="live-chip active" data-airport-type="medium">Średnie</button>
              <button type="button" className="live-chip active" data-airport-type="small">Małe</button>
              <button type="button" className="live-chip" data-airport-type="heliport">Heliporty</button>
            </div>
          </div>
          <div className="live-hint-text">Kliknij dowolny samolot na mapie, aby zobaczyć zdjęcie maszyny, trasę Origin → Cel oraz przebyty ślad lotu.</div>
        </LiveCategoryCard>

        <LiveCategoryCard accent="maritime" title="Żegluga Morska (AIS & Porty)" defaultOpen>
          <LiveToggleRow id="btn-live-ships" countId="live-count-ships" title="Statki na żywo (Global AIS)" subtitle="Open Waters MVT + ślad 24h + kurs do portu" />
          <LiveToggleRow id="btn-live-ports" countId="live-count-ports" title="Porty morskie (5410 WPI)" subtitle="NGA World Port Index — głębokości, wielkość" />
          <div className="live-filter-block">
            <span className="live-filter-label">Filtr typu statków</span>
            <div className="live-chip-row" id="live-ship-type-chips">
              <button type="button" className="live-chip active" data-ship-filter="all">Wszystkie</button>
              <button type="button" className="live-chip" data-ship-filter="cargo">Towarowe</button>
              <button type="button" className="live-chip" data-ship-filter="tanker">Tankowce</button>
              <button type="button" className="live-chip" data-ship-filter="passenger">Pasażerskie</button>
              <button type="button" className="live-chip" data-ship-filter="fishing">Rybackie</button>
            </div>
          </div>
        </LiveCategoryCard>

        <LiveCategoryCard accent="transit" title="Transport Publiczny & Kolej PKP" defaultOpen>
          <LiveToggleRow id="btn-live-rail" countId="live-count-rail" title="Kolej PKP & Regionalna (Polska)" subtitle="Intercity, Polregio, SKM, KM, WKD, KŚ (GTFS)" />
          <LiveToggleRow id="btn-live-transit" countId="live-count-transit" title="Autobusy & Tramwaje na żywo (GPS)" subtitle="Gdynia, Gdańsk, Kraków, Poznań, Szczecin, Toruń, Legnica" />
          <LiveToggleRow id="btn-live-virtual" countId="live-count-virtual" title="Wirtualne autobusy (wg rozkładu)" subtitle="Pojazdy bez GPS w ruchu wg rozkładu GTFS (50 sieci PL)" />
          <LiveToggleRow id="btn-live-stops" countId="live-count-stops" title="Przystanki & Dworce PKP" subtitle="Kliknij punkt, aby otworzyć tablicę odjazdów LED" />
          <LiveTransitControls />
        </LiveCategoryCard>

        <LiveCategoryCard accent="weather" title="Pogoda & Środowisko" defaultOpen>
          <LiveToggleRow id="btn-live-radar" title="Radar opadów (RainViewer 2h)" subtitle="Animowana pętla 13 klatek co 10 min" />
          <LiveToggleRow id="btn-live-lightning" title="Burze i wyładowania" subtitle="Satelita Meteosat (EUMETSAT), ostatnie minuty" />
          <LiveToggleRow id="btn-live-wind" title="Wiatr" subtitle="Smugi płynące z wiatrem, prognoza NOAA GFS na teraz" />
          <div className="live-sor-legend" aria-label="Kolory siły wiatru">
            {['do 14 km/h', '14–29', '29–47', '47–72', 'ponad 72'].map((label, i) => (
              <span key={label}><i className="live-legend-dot" style={{ background: `var(--wind-${i})` }} />{label}</span>
            ))}
          </div>
          <LiveToggleRow id="btn-live-weather" countId="live-count-weather" title="Pogoda i ostrzeżenia IMGW-PIB" subtitle="62 stacje synoptyczne + alerty st. 1–3" />
          <LiveToggleRow id="btn-live-aqi" countId="live-count-aqi" title="Jakość powietrza GIOŚ (AQI)" subtitle="Indeks jakości, PM2.5, PM10, NO₂, O₃" />
          <LiveToggleRow id="btn-live-hydro" countId="live-count-hydro" title="Stany rzek (IMGW-PIB)" subtitle="Stan wody względem progów ostrzegawczych i alarmowych" />
          <div className="live-sor-legend" aria-label="Legenda stanów rzek">
            <span><i className="live-legend-dot" style={{ background: '#ef4444' }} />alarmowy</span>
            <span><i className="live-legend-dot" style={{ background: '#f59e0b' }} />ostrzegawczy</span>
            <span><i className="live-legend-dot" style={{ background: '#38bdf8' }} />poniżej progów</span>
            <span><i className="live-legend-dot" style={{ background: '#a5b4fc' }} />bez progów</span>
            <span><i className="live-legend-dot" style={{ background: '#64748b' }} />brak pomiaru</span>
          </div>
        </LiveCategoryCard>

        <LiveCategoryCard accent="space" title="Kosmos — ISS i satelity">
          <LiveToggleRow id="btn-live-satellites" countId="live-count-satellites" title="ISS i jasne satelity na żywo" subtitle="Pozycje z orbit CelesTrak; kliknięcie pokazuje tor lotu" />
          <div className="live-hint-text">Lokalizacja przelotów ISS jest pobierana z GPS przeglądarki lub ze środka aktualnego widoku mapy.</div>
          <div id="live-satellite-passes" />
        </LiveCategoryCard>

        <LiveCategoryCard accent="sor" title="Szpitale — kolejki SOR (TOPSOR)">
          <LiveToggleRow id="btn-live-sor" countId="live-count-sor" title="Kolejki na SOR (pacjent.gov.pl)" subtitle="Czas oczekiwania i liczba pacjentów (odświeżane co 5 min)" />
          <div className="live-sor-legend" aria-label="Legenda czasu oczekiwania SOR">
            <span><i className="live-legend-dot" style={{ background: '#10b981' }} />≤60 min</span>
            <span><i className="live-legend-dot" style={{ background: '#f59e0b' }} />1–2 h</span>
            <span><i className="live-legend-dot" style={{ background: '#f97316' }} />2–4 h</span>
            <span><i className="live-legend-dot" style={{ background: '#ef4444' }} />&gt;4 h</span>
            <span><i className="live-legend-dot" style={{ background: '#64748b' }} />brak danych</span>
          </div>
        </LiveCategoryCard>

        <LiveCategoryCard accent="roads" title="Drogi & Kamery na żywo">
          <LiveToggleRow id="btn-live-cameras" countId="live-count-cameras" title="Kamery drogowe na żywo" subtitle="EismoInfo LT, Digitraffic FI, Vegagerðin IS, OSM" />
          <LiveToggleRow id="btn-live-incidents" countId="live-count-incidents" title="Utrudnienia i zdarzenia drogowe" subtitle="Autobahn.de, Digitraffic, ZTM komunikaty" />
        </LiveCategoryCard>
      </div>
    </>
  );
}

export function mountLivePanelTab(panelEl) {
  if (!panelEl) return;
  renderInto(panelEl, <LivePanelTab />);
}
