/**
 * Koszt paliwa przejazdu z dziennika tankowań profilu (odpowiedź GET /api/refuels, tankowania od najnowszego).
 * Przejazd między dwoma tankowaniami do pełna: zmierzony koszt kilometra z tego odcinka.
 * Pozostałe: średnie spalanie profilu i cena litra z ostatniego tankowania przed przejazdem.
 * Zwraca null, gdy spalania nie da się jeszcze policzyć.
 */
export function tripFuelCost(trip, log) {
  const km = Number(trip?.distance_km) || 0;
  if (!log?.measured || !log.refuels?.length || km <= 0) return null;
  const start = new Date(trip.start_time).getTime();
  const at = (r) => new Date(r.refueled_at).getTime();
  const oldestFirst = [...log.refuels].reverse();

  const closing = oldestFirst.find((r) => r.full_tank && at(r) > start);
  const opened = oldestFirst.some((r) => r.full_tank && at(r) <= start);
  if (opened && closing?.measured) return km * closing.measured.cost_per_km;

  const priced = oldestFirst.filter((r) => r.liters > 0 && r.cost_pln > 0);
  const last = priced.filter((r) => at(r) <= start).pop() || priced[0];
  return last ? (km * log.measured.liters_per_100km / 100) * (last.cost_pln / last.liters) : null;
}
