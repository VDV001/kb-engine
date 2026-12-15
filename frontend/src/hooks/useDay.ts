import { useMemo, useSyncExternalStore } from 'react'

// Activity groups catalogue dates by UTC. Analytics uses local calendar days.
function midnight(utc: boolean, tomorrow = false) {
  const d = new Date()
  const hour = tomorrow ? 24 : 0
  return utc ? d.setUTCHours(hour, 0, 0, 0) : d.setHours(hour, 0, 0, 0)
}

function clock(utc: boolean) {
  return {
    snapshot: () => midnight(utc),
    subscribe(notify: () => void) {
      let timer: ReturnType<typeof setTimeout>
      const schedule = () => {
        clearTimeout(timer)
        timer = setTimeout(refresh, Math.max(1, midnight(utc, true) - Date.now()))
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
    },
  }
}

const clocks = { local: clock(false), utc: clock(true) }

export function useDay(zone: keyof typeof clocks) {
  const { subscribe, snapshot } = clocks[zone]
  const timestamp = useSyncExternalStore(subscribe, snapshot)
  return useMemo(() => new Date(timestamp), [timestamp])
}
