import { useEffect } from 'preact/hooks';

export function usePenaltyCountSync(ctx) {
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  const totalPenCount = ['home', 'away'].reduce(
    (sum, t) => sum + Object.values(s?.teams?.[t]?.penalty_counts ?? {}).reduce((a, b) => a + b, 0),
    0,
  );
  const loadedPenCount = nso?.penalties?.length ?? 0;
  useEffect(() => {
    if (s && nso && totalPenCount !== loadedPenCount) {
      ctx.refresh?.();
    }
  }, [ctx, !!s, !!nso, totalPenCount, loadedPenCount]);
  return { s, nso };
}
