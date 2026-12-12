import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import VersionBadge from '../VersionBadge.vue'

const mocks = vi.hoisted(() => ({
  app: {} as Record<string, any>,
  auth: { isAdmin: true },
  update: vi.fn(),
  versions: vi.fn(),
  rollback: vi.fn(),
  restart: vi.fn(),
  getSchedule: vi.fn(),
  saveSchedule: vi.fn()
}))
vi.mock('@/stores', () => ({
  useAppStore: () => mocks.app,
  useAuthStore: () => mocks.auth
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin/system', () => ({
  getVersion: async () => ({ version: mocks.app.currentVersion, restart_required: mocks.app.restartRequired, in_progress: false }),
  performUpdate: mocks.update,
  getRollbackVersions: mocks.versions,
  rollback: mocks.rollback,
  restartService: mocks.restart,
  getAutoUpdate: mocks.getSchedule,
  saveAutoUpdate: mocks.saveSchedule
}))
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copied: false, copyToClipboard: vi.fn() })
}))

describe('VersionBadge dual repositories', () => {
  let wrapper: VueWrapper | undefined
  beforeEach(() => {
    vi.resetAllMocks()
    sessionStorage.clear()
    setActivePinia(createPinia())
    mocks.auth.isAdmin = true
    mocks.app = reactive({
      currentVersion: '2.10.0', latestVersion: '2.10.0.1', hasUpdate: true,
      restartRequired: false,
      buildType: 'release', versionLoaded: true, versionLoading: false, versionWarning: '',
      releaseInfo: { body: 'Custom release', html_url: 'https://github.com/h614626370-del/sub2api/releases/tag/v2.10.0.1' },
      upstreamVersionInfo: {
        latest_version: '2.11.0', has_update: true,
        release_info: { body: 'Upstream release', html_url: 'https://github.com/ranxi2001/sub2api/releases/tag/v2.11.0' }
      },
      upstreamVersionLoading: false, upstreamVersionWarning: '',
      fetchVersion: vi.fn(), fetchUpstreamVersion: vi.fn(), clearVersionCache: vi.fn()
    })
    mocks.versions.mockResolvedValue({
      versions: [{ version: '2.9.11.10', published_at: '2026-10-07T00:00:00Z' }]
    })
    mocks.getSchedule.mockResolvedValue({ enabled: false, time: '04:00', timezone: 'Asia/Shanghai', supported: true })
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    document.body.innerHTML = ''
  })
  async function open() {
    wrapper = mount(VersionBadge, { attachTo: document.body, global: { stubs: { Icon: true } } })
    await wrapper.get('[data-testid="version-trigger"]').trigger('click')
    await flushPromises()
  }
  const element = (id: string) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)!
  async function click(id: string) {
    element(id).click()
    await flushPromises()
  }

  it('shows both repositories, with installation only in the custom section', async () => {
    await open()
    expect(element('version-upstream').textContent).toContain('ranxi2001/sub2api')
    expect(element('version-upstream').textContent).toContain('v2.11.0')
    expect(element('version-custom').textContent).toContain('h614626370-del/sub2api')
    expect(element('version-custom').textContent).toContain('v2.10.0.1')
    expect(element('version-upstream').querySelector('button')).toBeNull()
    expect(element('version-custom').contains(element('install-custom-update'))).toBe(true)
    expect(mocks.app.fetchVersion).toHaveBeenCalledWith(false)
    expect(mocks.app.fetchUpstreamVersion).toHaveBeenCalledWith(false)
    await click('refresh-versions')
    expect(mocks.app.fetchVersion).toHaveBeenCalledWith(true)
    expect(mocks.app.fetchUpstreamVersion).toHaveBeenCalledWith(true)
  })

  it('does not check or expose updates to non-admin users', () => {
    mocks.auth.isAdmin = false
    wrapper = mount(VersionBadge, { props: { version: '2.10.0' } })
    expect(wrapper.text()).toBe('v2.10.0')
    expect(wrapper.find('button').exists()).toBe(false)
    expect(mocks.app.fetchVersion).not.toHaveBeenCalled()
    expect(mocks.app.fetchUpstreamVersion).not.toHaveBeenCalled()
    expect(mocks.getSchedule).not.toHaveBeenCalled()
  })

  it('saves the daily time and opt-in together, and can turn it off', async () => {
    mocks.saveSchedule.mockImplementation(async schedule => ({
      ...schedule, timezone: 'Asia/Shanghai', supported: true
    }))
    await open()
    const form = element('auto-update') as HTMLFormElement
    const toggle = form.querySelector<HTMLButtonElement>('[role="switch"]')!
    const time = element('auto-update-time') as HTMLInputElement
    expect(toggle.getAttribute('aria-checked')).toBe('false')
    expect(time.value).toBe('04:00')
    expect(form.textContent).toContain('Asia/Shanghai')
    toggle.click()
    time.value = '03:15'
    time.dispatchEvent(new Event('input'))
    await flushPromises()
    expect(mocks.saveSchedule).not.toHaveBeenCalled()
    await click('save-auto-update')
    expect(mocks.saveSchedule).toHaveBeenNthCalledWith(1, { enabled: true, time: '03:15' })
    expect(form.querySelector('[role="status"]')?.textContent).toContain('version.autoUpdateSaved')
    toggle.click()
    await flushPromises()
    await click('save-auto-update')
    expect(mocks.saveSchedule).toHaveBeenNthCalledWith(2, { enabled: false, time: '03:15' })
  })

  it('keeps the unsaved time on error and allows retry', async () => {
    mocks.saveSchedule.mockRejectedValueOnce(new Error('Update already running'))
    await open()
    const time = element('auto-update-time') as HTMLInputElement
    time.value = '02:00'
    time.dispatchEvent(new Event('input'))
    await flushPromises()
    await click('save-auto-update')
    expect(element('auto-update').querySelector('[role="alert"]')?.textContent).toContain('Update already running')
    expect(time.value).toBe('02:00')
    expect((element('save-auto-update') as HTMLButtonElement).disabled).toBe(false)
  })

  it('does not allow enabling automatic updates on an unsupported runtime', async () => {
    mocks.getSchedule.mockResolvedValue({ enabled: false, time: '04:00', timezone: 'Asia/Shanghai', supported: false })
    await open()
    expect(element('auto-update').querySelector<HTMLButtonElement>('[role="switch"]')?.disabled).toBe(true)
    expect(element('auto-update-time')).toBeNull()
  })

  it('upstream failure leaves custom installation available; custom warning blocks it', async () => {
    mocks.app.upstreamVersionWarning = 'upstream offline'
    await open()
    expect(element('version-upstream').textContent).toContain('upstream offline')
    expect((element('install-custom-update') as HTMLButtonElement).disabled).toBe(false)
    mocks.app.versionWarning = 'custom offline'
    await flushPromises()
    expect((element('install-custom-update') as HTMLButtonElement).disabled).toBe(true)
    await click('install-custom-update')
    expect(mocks.update).not.toHaveBeenCalled()
  })

  it('source builds cannot install or roll back binaries', async () => {
    mocks.app.buildType = 'source'
    await open()
    expect(element('install-custom-update')).toBeNull()
    await click('rollback-toggle')
    expect(mocks.versions).not.toHaveBeenCalled()
    expect(element('confirm-rollback')).toBeNull()
  })

  it('shows current versions without an installation action when both are up to date', async () => {
    mocks.app.hasUpdate = false
    mocks.app.upstreamVersionInfo.has_update = false
    await open()
    expect(element('install-custom-update')).toBeNull()
    expect(element('version-upstream').textContent).toContain('version.upToDate')
    expect(element('version-custom').textContent).toContain('version.upToDate')
  })

  it('installs custom updates and retains the required restart across refreshes', async () => {
    mocks.update.mockResolvedValue({ need_restart: true })
    await open()
    await click('install-custom-update')
    expect(mocks.update).toHaveBeenCalledTimes(1)
    expect(mocks.app.restartRequired).toBe(true)
    expect(element('restart-service')).not.toBeNull()
    expect(mocks.app.clearVersionCache).toHaveBeenCalled()
    await click('refresh-versions')
    expect(element('restart-service')).not.toBeNull()
    expect(mocks.restart).not.toHaveBeenCalled()
  })

  it('restores the restart action after the update panel is reopened', async () => {
    mocks.update.mockResolvedValue({ need_restart: true })
    await open()
    await click('install-custom-update')
    expect(element('restart-service')).not.toBeNull()

    document.querySelector<HTMLButtonElement>('[aria-label="common.close"]')!.click()
    await flushPromises()
    wrapper?.unmount()
    wrapper = undefined
    await open()

    expect(element('restart-service')).not.toBeNull()
    expect(element('install-custom-update')).toBeNull()
  })

  it('shows the restart action when an update is rejected because restart is pending', async () => {
    mocks.update.mockRejectedValue({
      response: {
        status: 409,
        data: {
          reason: 'SYSTEM_RESTART_REQUIRED',
          message: 'restart the service before another update or rollback'
        }
      }
    })
    await open()

    await click('install-custom-update')

    expect(mocks.app.restartRequired).toBe(true)
    expect(element('restart-service')).not.toBeNull()
    expect(element('install-custom-update')).toBeNull()
    expect(element('version-custom').querySelector('[role="alert"]')).toBeNull()
  })

  it('does not request restart when the backend reports already up to date', async () => {
    mocks.update.mockResolvedValue({ already_up_to_date: true, need_restart: false })
    await open()
    await click('install-custom-update')
    expect(element('restart-service')).toBeNull()
    expect(element('version-custom').textContent).toContain('version.upToDate')
  })

  it('surfaces install failure and permits retry', async () => {
    mocks.update.mockRejectedValue({ status: 500, code: 500, message: 'download unavailable' })
    await open()
    await click('install-custom-update')
    expect(element('version-custom').textContent).toContain('download unavailable')
    element('version-custom').querySelector<HTMLButtonElement>('button')!.click()
    await flushPromises()
    expect((element('install-custom-update') as HTMLButtonElement).disabled).toBe(false)
  })

  it('keeps four-part rollback versions and commands bound to the custom repository', async () => {
    mocks.rollback.mockResolvedValue({ need_restart: true })
    await open()
    await click('rollback-toggle')
    document.querySelector<HTMLInputElement>('input[name="rollback-version"]')!.click()
    await flushPromises()
    expect(element('rollback-command').textContent).toContain('SUB2API_GITHUB_REPO=h614626370-del/sub2api')
    expect(element('rollback-command').textContent).toContain('rollback v2.9.11.10')
    document.querySelectorAll<HTMLButtonElement>('[role="tab"]')[1].click()
    await flushPromises()
    expect(element('rollback-command').textContent).toContain('ghcr.io/h614626370-del/sub2api:2.9.11.10')
    await click('confirm-rollback')
    expect(mocks.rollback).toHaveBeenCalledWith('2.9.11.10')
    expect(element('restart-service')).not.toBeNull()
  })

  it('rejects release links outside the corresponding repository and closes on Escape', async () => {
    mocks.app.releaseInfo.html_url = 'https://example.com/releases/tag/v2.10.0.1'
    await open()
    expect(element('version-custom').querySelectorAll('a')).toHaveLength(1)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(element('version-custom')).toBeNull()
    expect(document.activeElement).toBe(element('version-trigger'))
  })
})
