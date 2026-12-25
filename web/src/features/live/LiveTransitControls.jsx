const TRANSIT_OPERATORS = [
  ['all', 'Cała Polska (auto)'],
  ['flixbus_pl', 'FlixBus / Autokary PL (GTFS)'],
  ['gdansk', 'Gdańsk (ZTM GPS + GTFS)', '18.6466,54.3520,12'],
  ['gdynia', 'Gdynia / Sopot (ZKM GPS + GTFS)', '18.5305,54.5189,12'],
  ['wejherowo', 'Wejherowo / Reda / Rumia (GTFS)', '18.2356,54.6057,12'],
  ['tczew', 'Tczew (MZK GTFS)', '18.7779,54.0924,13'],
  ['slupsk', 'Słupsk (MZK GTFS)', '17.0285,54.4641,12.5'],
  ['elblag', 'Elbląg (ZKM GTFS)', '19.4045,54.1561,12.5'],
  ['warsaw', 'Warszawa (WTP GTFS)', '21.0122,52.2297,11.5'],
  ['krakow', 'Kraków (ZTP GPS + GTFS)', '19.9450,50.0647,12'],
  ['wroclaw', 'Wrocław (MPK GTFS)', '17.0385,51.1079,12'],
  ['lodz', 'Łódź (MPK + Regionalne GTFS)', '19.4560,51.7592,12'],
  ['poznan', 'Poznań (ZTM GPS + GTFS)', '16.9252,52.4064,12'],
  ['szczecin', 'Szczecin (ZDiTM GPS + GTFS)', '14.5528,53.4285,12'],
  ['gzm', 'Śląsk / GZM (GTFS)', '19.0238,50.2649,11'],
  ['bydgoszcz', 'Bydgoszcz (GTFS)', '18.0084,53.1235,12'],
  ['torun', 'Toruń (MZK GPS + GTFS)', '18.5984,53.0138,12'],
  ['olsztyn', 'Olsztyn (ZDZiT GTFS)', '20.4801,53.7784,12'],
  ['opole', 'Opole (MZK GTFS)', '17.9213,50.6751,12'],
  ['lublin', 'Lublin (ZTM GTFS)', '22.5684,51.2465,12'],
  ['rzeszow', 'Rzeszów (ZTM GTFS)', '21.9991,50.0412,12'],
  ['pks_rzeszow', 'PKS Rzeszów S.A. (GTFS)', '22.0000,50.0000,10'],
  ['pks_kalisz', 'PKS Kalisz (GTFS)', '18.0910,51.7611,10.5'],
  ['bialystok', 'Białystok (BKM GTFS)', '23.1643,53.1325,12'],
  ['kielce', 'Kielce (ZTM GTFS)', '20.6286,50.8661,12'],
  ['radom', 'Radom (MZDiK GTFS)', '21.1471,51.4027,12'],
  ['koszalin', 'Koszalin (MZK GTFS)', '16.1822,54.1943,12.5'],
  ['czestochowa', 'Częstochowa (MPK GTFS)', '19.1203,50.8118,12'],
  ['rybnik', 'Rybnik (KM GTFS)', '18.5463,50.0971,12'],
  ['plock', 'Płock (KM GTFS)', '19.7065,52.5463,12.5'],
  ['tarnow', 'Tarnów (MPK GTFS)', '20.9858,50.0121,12.5'],
  ['legnica', 'Legnica (MPK GPS + GTFS)', '16.1619,51.2070,12.5'],
  ['walbrzych', 'Wałbrzych (GTFS)', '16.2843,50.7714,12'],
  ['gorzow', 'Gorzów Wlkp. (MZK GTFS)', '15.2288,52.7325,12.5'],
  ['wloclawek', 'Włocławek (MPK GTFS)', '19.0677,52.6483,12.5'],
  ['pila', 'Piła (MZK GTFS)', '16.7380,53.1514,12.5'],
  ['konin', 'Konin (MZK GTFS)', '18.2512,52.2230,12.5'],
  ['suwalki', 'Suwałki (PGK GTFS)', '22.9308,54.1115,12.5'],
  ['siedlce', 'Siedlce (MPK GTFS)', '22.2902,52.1676,12.5'],
  ['krosno', 'Krosno (MKS GTFS)', '21.7706,49.6887,12.5'],
  ['przemysl', 'Przemyśl (MZK GTFS)', '22.7678,49.7839,12.5']
];

export function LiveTransitControls() {
  return (
    <div className="live-filter-block">
      <span className="live-filter-label">Filtr miasta / linii &amp; legenda</span>
      <div className="live-filter-row-2col" style={{ marginTop: '2px' }}>
        <select id="live-transit-operator" className="live-select" title="Miasto / operator">
          {TRANSIT_OPERATORS.map(([val, label, fly]) => (
            <option key={val} value={val} data-fly={fly || undefined}>{label}</option>
          ))}
        </select>
        <input
          type="text"
          id="live-transit-line-filter"
          className="live-input"
          placeholder="Filtr linii (np. IC, 210)"
          autoComplete="off"
        />
      </div>
      <div id="live-transit-telemetry" className="live-transit-telemetry">
        <span className="live-src-tag gps">
          <span className="live-legend-dot gps" aria-hidden="true" />
          {'GPS na żywo: '}
          <strong id="live-telemetry-gps">0</strong>
        </span>
        <span className="live-src-tag schedule">
          <span className="live-legend-dot virtual" aria-hidden="true" />
          {'Wirtualne (rozkład): '}
          <strong id="live-telemetry-sched">0</strong>
        </span>
      </div>
      <div id="live-transit-loading-hint" className="live-hint-text" style={{ display: 'none' }} />
    </div>
  );
}
