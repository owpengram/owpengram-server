import { useCallback, useEffect, useState } from "react";

// useUrlParam keeps one piece of page state (the open tab or section) in the
// query string, so a reload, a bookmark or a shared link lands on the same
// tab. It writes with replaceState: switching tabs is not a navigation the
// Back button should step through. The default value is left out of the URL.
export function useUrlParam<T extends string>(name: string, fallback: T, allowed?: readonly T[]): [T, (next: T) => void] {
  const read = useCallback((): T => {
    const raw = new URLSearchParams(window.location.search).get(name);
    if (raw === null) return fallback;
    if (allowed && !allowed.includes(raw as T)) return fallback;
    return raw as T;
  }, [name, fallback, allowed]);

  const [value, setValue] = useState<T>(read);

  useEffect(() => {
    const onPop = () => setValue(read());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, [read]);

  const update = useCallback(
    (next: T) => {
      setValue(next);
      const url = new URL(window.location.href);
      if (next === fallback) url.searchParams.delete(name);
      else url.searchParams.set(name, next);
      window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
    },
    [name, fallback]
  );

  return [value, update];
}
