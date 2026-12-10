import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, LocalGoAdapter, parseSseChunk } from './localGo'

describe('LocalGoAdapter', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('sends Bearer authorization and serializes overview query parameters', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          from_ms: 100,
          to_ms: 200,
          currency: 'USD',
          currency_rate: 1,
          total_cost_usd: 1.5,
          total_cost_display: 1.5,
          prev_cost_usd: 1.0,
          cost_delta_pct: 50,
          total_tokens: 1000,
          input_tokens: 700,
          output_tokens: 300,
          cache_read_tokens: 0,
          cache_write_tokens: 0,
          reasoning_tokens: 0,
          tokens_delta_pct: 20,
          cache_hit_rate: 0,
          cache_saved_usd: 0,
          exact_ratio: 1,
          has_estimated: false,
          event_count: 2,
          session_count: 1,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    )
    vi.stubGlobal('fetch', fetchMock)

    const adapter = new LocalGoAdapter({ baseUrl: 'http://127.0.0.1:18080/', token: 'secret-tok' })
    const res = await adapter.getOverview({
      from: 100,
      to: 200,
      device: 'all',
      tool: 'antigravity',
      include_est: false,
      currency: 'USD',
    })

    expect(res.total_cost_usd).toBe(1.5)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toContain('http://127.0.0.1:18080/api/v1/overview?')
    expect(url).toContain('tool=antigravity')
    expect(url).toContain('include_est=false')
    expect(url).not.toContain('device=all')
    expect((init.headers as Record<string, string>).Authorization).toBe('Bearer secret-tok')
  })

  it('throws typed ApiError on 401 unauthorized responses', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({ error: { code: 'unauthorized', message: 'invalid bearer token' } }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    )
    vi.stubGlobal('fetch', fetchMock)

    const adapter = new LocalGoAdapter({ baseUrl: 'http://127.0.0.1:18080', token: 'bad' })
    await expect(adapter.getOverview({})).rejects.toMatchObject({
      status: 401,
      code: 'unauthorized',
      message: 'invalid bearer token',
    } satisfies Partial<ApiError>)
  })

  it('parses multi-frame SSE chunks cleanly and preserves incomplete trailing buffer', () => {
    const events: Array<{ event: string; data: Record<string, unknown> }> = []
    const tail = parseSseChunk(
      'event: connected\ndata: {"ok":true}\n\nevent: budget_alert\ndata: {"rule_name":"Daily","level":"warn"}\n\nevent: partial\ndata: {"a":',
      (ev) => events.push(ev),
    )

    expect(events).toEqual([
      { event: 'connected', data: { ok: true } },
      { event: 'budget_alert', data: { rule_name: 'Daily', level: 'warn' } },
    ])
    expect(tail).toBe('event: partial\ndata: {"a":')
  })
})
