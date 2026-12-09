import { useLayoutEffect, useRef, useState } from 'preact/hooks';

export function useResponsiveTablist(enabled) {
  const ref = useRef(null);
  const [visible, setVisible] = useState(false);

  useLayoutEffect(() => {
    const tablist = ref.current;
    if (!tablist) return;
    // Follow the CSS layout, including container queries inside Master Control.
    const sync = () => setVisible(tablist.getClientRects().length > 0);
    const observer = new ResizeObserver(sync);
    observer.observe(tablist);
    sync();
    return () => observer.disconnect();
  }, [enabled]);

  return { ref, visible: enabled && visible };
}
