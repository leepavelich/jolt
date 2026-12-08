import { useSyncExternalStore } from "react";
import { httpApi } from "./api";
import { Store, type AppState, type BoardData, type Storage } from "./store";

const localStore: Storage = {
  get(key) {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  },
  set(key, value) {
    try {
      localStorage.setItem(key, value);
    } catch {
      /* storage unavailable */
    }
  },
};

export const store = new Store(httpApi, localStore);

export function useStore<T>(selector: (s: AppState) => T): T {
  return useSyncExternalStore(store.subscribe, () => selector(store.getState()));
}

const selectActiveBoard = (s: AppState): BoardData | undefined =>
  s.activeBoardId == null ? undefined : s.boardCache.get(s.activeBoardId);

export function useActiveBoard(): BoardData | undefined {
  return useStore(selectActiveBoard);
}

export function useIsPending(key: string): boolean {
  return useStore((s) => (s.pending.get(key) ?? 0) > 0);
}
