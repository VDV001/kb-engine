import { useMemo, useSyncExternalStore } from 'react'

function midnight() {
  return new Date().setHours(0, 0, 0, 0)
}

function subscribe(notify: () => void) {
  let timer: ReturnType<typeof setTimeout>
  function schedule() {
    clearTimeout(timer)
    // The next local day need not start exactly 24 hours after this one.
    const next = new Date().setHours(24, 0, 0, 0)
    timer = setTimeout(refresh, Math.max(1, next - Date.now()))
  }
  function refresh() {
    notify()
    schedule()
  }
  schedule()
  document.addEventListener('visibilitychange', refresh)
  return () => {
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', refresh)
  }
}

export function useDay() {
  const timestamp = useSyncExternalStore(subscribe, midnight)
  return useMemo(() => new Date(timestamp), [timestamp])
}
