import { describe, expect, it } from 'vitest'

import { ageLevel, formatElapsed, parseBahtToSatang, satangToBahtInput, ticketNo } from './format'

describe('parseBahtToSatang', () => {
  it.each([
    ['65', 6500],
    ['65.5', 6550],
    ['65.50', 6550],
    ['0.07', 7],
    ['1,200.75', 120075],
    [' 12 ', 1200],
    // 0.1 + 0.2 style float bugs must not appear
    ['0.29', 29],
    ['1.15', 115],
  ])('%s -> %d satang', (input, want) => {
    expect(parseBahtToSatang(input)).toBe(want)
  })

  it.each(['', 'abc', '-5', '1.234', '1e3', '.5'])('rejects %j', (input) => {
    expect(parseBahtToSatang(input)).toBeNull()
  })

  it('round-trips with satangToBahtInput', () => {
    for (const s of [0, 5, 99, 100, 6550, 120075]) {
      expect(parseBahtToSatang(satangToBahtInput(s))).toBe(s)
    }
  })
})

describe('timers', () => {
  const start = '2026-12-11T10:00:00Z'
  const at = (sec: number) => Date.parse(start) + sec * 1000

  it('formats elapsed time', () => {
    expect(formatElapsed(start, at(0))).toBe('0:00')
    expect(formatElapsed(start, at(65))).toBe('1:05')
    expect(formatElapsed(start, at(3725))).toBe('1:02:05')
    expect(formatElapsed(start, at(-30))).toBe('0:00') // clock skew never shows negative
  })

  it('classifies ticket age', () => {
    expect(ageLevel(start, at(4 * 60))).toBe('fresh')
    expect(ageLevel(start, at(7 * 60))).toBe('warm')
    expect(ageLevel(start, at(11 * 60))).toBe('late')
  })

  it('pads ticket numbers', () => {
    expect(ticketNo(42)).toBe('#0042')
    expect(ticketNo(123456)).toBe('#123456')
  })
})
