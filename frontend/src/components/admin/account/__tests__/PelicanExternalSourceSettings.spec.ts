import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PelicanExternalSourceSettings from '../PelicanExternalSourceSettings.vue'

const { load, save, test, getAll } = vi.hoisted(() => ({
  load: vi.fn(), save: vi.fn(), test: vi.fn(), getAll: vi.fn(),
}))
vi.mock('@/api', () => ({ adminAPI: { groups: { getAll } } }))
vi.mock('@/api/admin/pelicanTests', () => ({ getExternalSource: load, saveExternalSource: save, testExternalSource: test }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const saved = { enabled: false, origin: 'https://source.example.com', sync_interval_minutes: 5, api_key_configured: true, mappings: [] }

beforeEach(() => {
  vi.resetAllMocks()
  load.mockResolvedValue(saved)
  test.mockResolvedValue([{ id: 7, name: 'Remote group', item_count: 2 }])
  getAll.mockResolvedValue([{ id: 11, name: 'My group', status: 'active' }, { id: 12, name: 'Disabled group', status: 'inactive' }])
})

describe('external Pelican artwork configuration', () => {
  it('discovers an external group and maps it to an active local group without reading back the key', async () => {
    save.mockResolvedValue({ ...saved, enabled: true, mappings: [{ external_group_id: 7, local_group_id: 11, external_group_name: 'Remote group' }] })
    const wrapper = mount(PelicanExternalSourceSettings)
    await flushPromises()

    const key = wrapper.get<HTMLInputElement>('#pelican-external-key')
    expect(key.element.value).toBe('')
    expect(key.attributes('type')).toBe('password')
    await wrapper.get('[data-testid="pelican-external-test"]').trigger('click')
    await flushPromises()
    expect(test).toHaveBeenCalledWith({ enabled: false, origin: saved.origin, sync_interval_minutes: 5, mappings: [] })
    expect(wrapper.text()).toContain('Remote group')
    expect(wrapper.text()).not.toContain('Disabled group')
    await wrapper.get('#pelican-map-7').setValue('11')
    await wrapper.get('#pelican-external-enabled').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(save).toHaveBeenCalledWith({ enabled: true, origin: saved.origin, sync_interval_minutes: 5, mappings: [{ external_group_id: 7, local_group_id: 11, external_group_name: 'Remote group' }] })
    expect(wrapper.get('[role="status"]').text()).toContain('pelicanTests.externalSource.saved')
    wrapper.unmount()
  })

  it('shows a saved external group name again after reopening the mapping settings', async () => {
    load.mockResolvedValue({
      ...saved,
      mappings: [{ external_group_id: 7, local_group_id: 11, external_group_name: 'Remote group' }],
    })
    const wrapper = mount(PelicanExternalSourceSettings)
    await flushPromises()

    expect(wrapper.text()).toContain('Remote group')
    expect(wrapper.text()).not.toContain('remoteGroup')
    expect((wrapper.get('#pelican-map-7').element as HTMLSelectElement).value).toBe('11')
    wrapper.unmount()
  })

  it('keeps the saved key when the same origin is entered as a full API address', async () => {
    const wrapper = mount(PelicanExternalSourceSettings)
    await flushPromises()
    const address = `${saved.origin}/api/v1/public/pelican-showcase`
    await wrapper.get('#pelican-external-origin').setValue(address)
    expect(wrapper.get<HTMLButtonElement>('[data-testid="pelican-external-test"]').element.disabled).toBe(false)

    await wrapper.get('[data-testid="pelican-external-test"]').trigger('click')
    await flushPromises()
    expect(test).toHaveBeenCalledWith({ enabled: false, origin: address, sync_interval_minutes: 5, mappings: [] })
    wrapper.unmount()
  })

  it('does not use the saved credential when the host changes', async () => {
    const wrapper = mount(PelicanExternalSourceSettings)
    await flushPromises()
    await wrapper.get('#pelican-external-origin').setValue('https://another.example.com')
    expect(wrapper.get<HTMLButtonElement>('[data-testid="pelican-external-test"]').element.disabled).toBe(true)
    await wrapper.get('#pelican-external-key').setValue('new-test-token')
    await wrapper.get('[data-testid="pelican-external-test"]').trigger('click')
    await flushPromises()
    expect(test).toHaveBeenCalledWith({ enabled: false, origin: 'https://another.example.com', sync_interval_minutes: 5, mappings: [], api_key: 'new-test-token' })
    wrapper.unmount()
  })
})
