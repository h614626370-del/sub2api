import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import InstallView from '../InstallView.vue'

const mocks = vi.hoisted(() => ({ options: vi.fn(), issue: vi.fn(), generate: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('file-saver', () => ({ saveAs: vi.fn() }))
vi.mock('@/api/client', () => ({ default: {} }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/api/installers', async (original) => ({
  ...(await original<typeof import('@/api/installers')>()),
  listInstallerOptions: mocks.options,
  issueInstallerCommand: mocks.issue,
  generateInstaller: mocks.generate,
}))

let wrapper: ReturnType<typeof mount> | undefined
beforeEach(() => {
  vi.clearAllMocks()
  mocks.issue.mockResolvedValue({ ticket: 'a'.repeat(64), expires_in: 600 })
  mocks.generate.mockResolvedValue('script')
})
afterEach(() => wrapper?.unmount())

async function open(path = '/install') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/install', component: InstallView }] })
  await router.push(path)
  await router.isReady()
  wrapper = mount(InstallView, { global: { plugins: [router] } })
  await flushPromises()
  return router
}

describe('installer publication choices', () => {
  it.each(['codex', 'claude'])('shows only the published %s client on the user console', async (tool) => {
    mocks.options.mockResolvedValue({ tools: [tool], keys: [{ id: 4, name: 'work', tools: [tool] }] })
    await open()
    expect(mocks.options).toHaveBeenCalledWith(false)
    const choices = wrapper!.findAll('input[name="tool"]')
    expect(choices.map(input => input.attributes('value'))).toEqual([tool])
    expect(mocks.issue).toHaveBeenCalledWith(tool, expect.any(String), 4, false)
    await wrapper!.get('details button').trigger('click')
    await flushPromises()
    expect(mocks.generate).toHaveBeenCalledWith(tool, expect.any(String), 4, false)
  })

  it('uses explicit preview for administrators and reloads public choices when leaving preview', async () => {
    mocks.options.mockImplementation((preview: boolean) => Promise.resolve({
      tools: preview ? ['codex', 'claude'] : ['codex'],
      keys: [{ id: 4, name: 'work', tools: preview ? ['codex', 'claude'] : ['codex'] }],
    }))
    const router = await open('/install?preview=true')
    expect(mocks.options).toHaveBeenLastCalledWith(true)
    expect(wrapper!.findAll('input[name="tool"]')).toHaveLength(2)
    expect(mocks.issue).toHaveBeenLastCalledWith('codex', expect.any(String), 4, true)
    await wrapper!.get('details button').trigger('click')
    await flushPromises()
    expect(mocks.generate).toHaveBeenLastCalledWith('codex', expect.any(String), 4, true)
    await router.push('/install')
    await flushPromises()
    expect(mocks.options).toHaveBeenLastCalledWith(false)
    expect(wrapper!.findAll('input[name="tool"]').map(input => input.attributes('value'))).toEqual(['codex'])
    expect(mocks.issue).toHaveBeenLastCalledWith('codex', expect.any(String), 4, false)
  })

  it('ignores a delayed preview response after returning to the user console', async () => {
    let finishPreview!: () => void
    mocks.options.mockImplementation((preview: boolean) => preview
      ? new Promise(resolve => { finishPreview = () => resolve({ tools: ['codex', 'claude'], keys: [] }) })
      : Promise.resolve({ tools: ['codex'], keys: [{ id: 4, name: 'work', tools: ['codex'] }] }))
    const router = await open('/install?preview=true')
    await router.push('/install')
    await flushPromises()
    finishPreview()
    await flushPromises()
    expect(wrapper!.findAll('input[name="tool"]').map(input => input.attributes('value'))).toEqual(['codex'])
    expect(mocks.issue).toHaveBeenLastCalledWith('codex', expect.any(String), 4, false)
  })
})
