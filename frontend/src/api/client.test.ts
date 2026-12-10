import { describe, expect, it } from 'vitest'

import { ApiError, parseResponse } from './client'

const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } })

describe('parseResponse', () => {
  it('returns the body on success', async () => {
    const r = await parseResponse<{ data: number }>(json(201, { data: 7 }))
    expect(r.body.data).toBe(7)
    expect(r.status).toBe(201)
  })

  it('maps the API error envelope to ApiError', async () => {
    const res = json(409, {
      error: { code: 'INSUFFICIENT_INVENTORY', message: 'Not enough inventory available.', details: { available: '1' }, request_id: 'abc123' },
    })
    const err = await parseResponse(res).catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 409, code: 'INSUFFICIENT_INVENTORY', requestId: 'abc123', details: { available: '1' } })
  })

  it('handles non-JSON error bodies (e.g. a proxy error page)', async () => {
    const res = new Response('<html>Bad Gateway</html>', { status: 502, headers: { 'X-Request-Id': 'r1' } })
    const err = await parseResponse(res).catch((e) => e)
    expect(err).toMatchObject({ status: 502, code: 'HTTP_502', requestId: 'r1' })
  })
})
