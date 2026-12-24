const COMPASS = ['północ', 'płn.-wsch.', 'wschód', 'płd.-wsch.', 'południe', 'płd.-zach.', 'zachód', 'płn.-zach.'];
const compassName = (azimuth) => COMPASS[Math.round(azimuth / 45) % 8];

const dayFmt = new Intl.DateTimeFormat('pl-PL', { weekday: 'short', day: 'numeric', month: 'numeric' });
const timeFmt = new Intl.DateTimeFormat('pl-PL', { hour: '2-digit', minute: '2-digit' });

export function PassItem({ pass }) {
  const seen = Boolean(pass.visibleFrom);
  const from = seen ? pass.visibleFrom : pass.start;
  const to = seen ? pass.visibleTo : pass.end;
  return (
    <li className={seen ? 'is-visible' : ''}>
      <strong>{pass.name ? `${pass.name}: ` : ''}{dayFmt.format(from)}, {timeFmt.format(from)}–{timeFmt.format(to)}</strong>
      <span>
        {`${compassName(pass.startAzimuth)} → ${compassName(pass.endAzimuth)}, do ${Math.round(pass.maxElevation)}° nad horyzontem`}
        {seen ? ' · widać gołym okiem (przy czystym niebie)' : ' · niewidoczny (dzień albo cień Ziemi)'}
      </span>
    </li>
  );
}

export function SatellitePasses({ busy, error, place, passes, onLocate }) {
  return (
    <>
      <button type="button" className="sat-pass-btn" disabled={busy} onClick={onLocate}>
        {busy ? 'Obliczanie…' : 'Kiedy przeleci nade mną?'}
      </button>
      {error ? <div className="live-hint-text" role="alert">{error}</div> : null}
      {passes ? (
        <>
          <div className="live-hint-text">{`Stacje kosmiczne, 48 godzin, ${place}`}</div>
          {passes.length ? (
            <ul className="sat-pass-list">{passes.map((p) => <PassItem key={`${p.name}${p.start.getTime()}`} pass={p} />)}</ul>
          ) : <div className="live-hint-text">Brak przelotów wyżej niż 10° nad horyzontem.</div>}
        </>
      ) : null}
    </>
  );
}
