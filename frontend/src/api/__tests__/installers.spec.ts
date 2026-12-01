import { beforeEach, describe, expect, it, vi } from 'vitest'
import { generateInstaller, issueInstallerCommand, listInstallerOptions } from '../installers'

const client = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../client', () => ({ default: client }))

beforeEach(() => {
  vi.clearAllMocks()
  client.get.mockResolvedValue({ data: { keys: [], tools: ['codex'], has_more: false } })
  client.post.mockResolvedValue({ data: { script: 'script', ticket: 'ticket', expires_in: 600 } })
})

describe('installer preview requests', () => {
  it.each([false, true])('forwards preview=%s consistently for options, downloads and commands', async (preview) => {
    await listInstallerOptions(preview)
    await generateInstaller('codex', 'windows', 4, preview)
    await issueInstallerCommand('codex', 'windows', 4, preview)
    expect(client.get).toHaveBeenCalledWith('/install/options', {
      params: { page: 1, page_size: 100, ...(preview ? { preview: true } : {}) },
    })
    for (const endpoint of ['/install/generate', '/install/command']) {
      expect(client.post).toHaveBeenCalledWith(endpoint,
        { tool: 'codex', platform: 'windows', key_id: 4 },
        { params: preview ? { preview: true } : undefined })
    }
  })
})
