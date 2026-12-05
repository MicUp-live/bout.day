import { useEffect } from 'preact/hooks';

// Rink tablets dim mid-jam otherwise; the lock is dropped by the browser on hide, so it is re-taken on every show.
export function useWakeLock(active) {
  useEffect(() => {
    if (!active || !('wakeLock' in navigator)) return;
    let lock;
    const take = () => navigator.wakeLock.request('screen').then((l) => (lock = l)).catch(() => {});
    const onVis = () => document.visibilityState === 'visible' && take();
    void take();
    document.addEventListener('visibilitychange', onVis);
    return () => {
      document.removeEventListener('visibilitychange', onVis);
      void lock?.release().catch(() => {});
    };
  }, [active]);
}
