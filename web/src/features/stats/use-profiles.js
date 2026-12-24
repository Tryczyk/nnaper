import { useEffect, useState } from 'react';
import { fetchUserProfiles, getCachedProfiles } from '../auth/session.js';

/** Profile konta: od razu z pamięci podręcznej, a gdy jest pusta, z serwera. null = jeszcze nieznane. */
export function useProfiles() {
  const [profiles, setProfiles] = useState(getCachedProfiles);
  useEffect(() => {
    let live = true;
    fetchUserProfiles().then((list) => { if (live) setProfiles(list); });
    return () => { live = false; };
  }, []);
  return profiles;
}
