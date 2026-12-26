const RETRY_MS = 60_000;

/** Dane pobierane dopiero, gdy są potrzebne, i odświeżane co `ttl`; po błędzie następna próba za minutę. */
export function refreshing(ttl, load, label) {
  let next = 0;
  let loading = false;
  return () => {
    if (loading || Date.now() < next) return;
    loading = true;
    load()
      .then(() => { next = Date.now() + ttl; })
      .catch((err) => {
        next = Date.now() + RETRY_MS;
        console.warn(`Mapa: brak danych (${label})`, err?.message || err);
      })
      .finally(() => { loading = false; });
  };
}
