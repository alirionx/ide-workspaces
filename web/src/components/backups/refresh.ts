import { onBeforeUnmount } from 'vue';

export const refreshInterval = 3000;

// useRefresh loads again every few seconds while active() holds: the operator's Jobs change the
// state outside of this page. Call schedule after every load.
export function useRefresh(load: () => Promise<void>, active: () => boolean): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  onBeforeUnmount(() => {
    stopped = true;
    clearTimeout(timer);
  });
  return () => {
    clearTimeout(timer);
    if (!stopped && active()) timer = setTimeout(() => void load(), refreshInterval);
  };
}
