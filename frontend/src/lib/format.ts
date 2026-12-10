const thb = new Intl.NumberFormat('th-TH', { style: 'currency', currency: 'THB', minimumFractionDigits: 2 })

/** 6550 satang -> "฿65.50" */
export function formatMoney(satang: number): string {
  return thb.format(satang / 100)
}

/**
 * Parses a baht amount typed by a person ("65", "65.5", "1,200.75") into
 * integer satang without floating-point rounding. Returns null if invalid.
 */
export function parseBahtToSatang(input: string): number | null {
  const s = input.trim().replaceAll(',', '')
  const m = /^(\d{1,7})(?:\.(\d{0,2}))?$/.exec(s)
  if (!m) return null
  const baht = Number(m[1])
  const satang = Number((m[2] ?? '').padEnd(2, '0'))
  return baht * 100 + satang
}

/** satang -> "65.50" for an editable input. */
export function satangToBahtInput(satang: number): string {
  return `${Math.floor(satang / 100)}.${String(satang % 100).padStart(2, '0')}`
}

/** Elapsed time as "m:ss" (or "h:mm:ss"), never negative. */
export function formatElapsed(fromIso: string, now: number): string {
  const total = Math.max(0, Math.floor((now - Date.parse(fromIso)) / 1000))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const ss = String(s).padStart(2, '0')
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

/** Ticket urgency by age: fresh < 5 min, warm < 10 min, late after. */
export function ageLevel(fromIso: string, now: number): 'fresh' | 'warm' | 'late' {
  const minutes = (now - Date.parse(fromIso)) / 60000
  if (minutes < 5) return 'fresh'
  if (minutes < 10) return 'warm'
  return 'late'
}

const timeFmt = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' })
const dateTimeFmt = new Intl.DateTimeFormat('en-GB', {
  day: '2-digit',
  month: 'short',
  hour: '2-digit',
  minute: '2-digit',
})

export const formatTime = (iso: string) => timeFmt.format(new Date(iso))
export const formatDateTime = (iso: string) => dateTimeFmt.format(new Date(iso))

/** Zero-padded ticket number: 42 -> "#0042" */
export const ticketNo = (n: number) => `#${String(n).padStart(4, '0')}`
