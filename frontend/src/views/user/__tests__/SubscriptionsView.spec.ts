import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SubscriptionsView from '../SubscriptionsView.vue'
import subscriptionsAPI from '@/api/subscriptions'
import type { UserSubscription } from '@/types'

const mocks = vi.hoisted(() => ({
  push: vi.fn(),
  app: {
    cachedPublicSettings: { payment_enabled: false },
    fetchPublicSettings: vi.fn(),
    showInfo: vi.fn(),
    showError: vi.fn(),
  },
}))

vi.mock('vue-router', () => ({ useRouter: () => ({ push: mocks.push }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key} ${JSON.stringify(params)}` : key,
  }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks.app }))
vi.mock('@/api/subscriptions', () => ({
  default: {
    getMySubscriptions: vi.fn(),
  },
}))

beforeEach(() => {
  vi.clearAllMocks()
  mocks.app.cachedPublicSettings = { payment_enabled: false }
  mocks.app.fetchPublicSettings.mockResolvedValue(null)
  vi.mocked(subscriptionsAPI.getMySubscriptions).mockResolvedValue([
    { id: 1, group_id: 7, status: 'active', group: { name: 'Test', platform: 'openai' } },
  ] as UserSubscription[])
})

async function mountSubscriptions(items?: UserSubscription[]) {
  if (items) vi.mocked(subscriptionsAPI.getMySubscriptions).mockResolvedValueOnce(items)
  const wrapper = mount(SubscriptionsView, {
    global: { stubs: { Icon: true } },
  })
  await flushPromises()
  return wrapper
}

describe('subscription renewal navigation', () => {
  async function clickRenew() {
    const wrapper = await mountSubscriptions()
    await wrapper.get('[data-purchase-group="7"]').trigger('click')
    await flushPromises()
    wrapper.unmount()
  }

  it('stays on subscriptions and explains when payment is disabled', async () => {
    await clickRenew()
    expect(mocks.app.fetchPublicSettings).toHaveBeenCalledWith(true)
    expect(mocks.push).not.toHaveBeenCalled()
    expect(mocks.app.showInfo).toHaveBeenCalledWith('purchase.notEnabledDesc')
  })

  it('uses refreshed settings and opens the matching subscription group', async () => {
    mocks.app.fetchPublicSettings.mockImplementation(async () => {
      mocks.app.cachedPublicSettings = { payment_enabled: true }
    })
    await clickRenew()
    expect(mocks.push).toHaveBeenCalledWith({
      path: '/purchase', query: { tab: 'subscription', group: '7' },
    })
    expect(mocks.app.showInfo).not.toHaveBeenCalled()
  })
})

describe('subscription package presentation', () => {
  it('groups packages, orders each queue and preserves snapshotted quota', async () => {
    const snapshot = { name: 'Purchased package', validity_days: 15, total_quota_usd: 100 }
    const wrapper = await mountSubscriptions([
      { id: 4, group_id: 7, status: 'queued', created_at: '2026-12-22T02:00:00Z', package_snapshot: { ...snapshot, name: 'Second' } },
      { id: 1, group_id: 7, status: 'active', created_at: '2026-12-20T02:00:00Z', package_snapshot: snapshot, total_usage_usd: 110 },
      { id: 5, group_id: 8, status: 'queued', created_at: '2026-12-22T03:00:00Z', package_snapshot: { ...snapshot, name: 'Other group', total_quota_usd: null } },
      { id: 2, group_id: 7, status: 'queued', created_at: '2026-12-22T01:00:00Z', package_snapshot: { ...snapshot, name: 'First' } },
      { id: 6, group_id: 7, status: 'refunded', created_at: '2026-12-19T02:00:00Z', package_snapshot: snapshot, total_usage_usd: 24 },
    ] as UserSubscription[])

    expect(wrapper.findAll('section')).toHaveLength(2)
    expect(wrapper.get('button[aria-pressed="true"]').text()).toContain('1')
    const firstGroup = wrapper.get('[data-group-id="7"]')
    expect(firstGroup.get('[data-current-subscription="1"]').text()).toContain('$0.00')
    expect(firstGroup.get('[role="progressbar"]').attributes('aria-valuenow')).toBe('100')
    expect(firstGroup.findAll('[data-queued-subscription]').map(row => row.attributes('data-queued-subscription'))).toEqual(['2', '4'])
    expect(firstGroup.get('[data-queued-subscription="2"] [aria-label]').attributes('aria-label')).toContain('"position":1')
    expect(firstGroup.get('[data-queued-subscription="4"] [aria-label]').attributes('aria-label')).toContain('"position":2')
    const queuedProgress = firstGroup.get('[data-queued-subscription="2"] summary [role="progressbar"]')
    expect(queuedProgress.attributes('aria-valuenow')).toBe('0')
    expect(queuedProgress.attributes('aria-valuetext')).toContain('"used":"$0.00","limit":"$100.00"')
    expect(wrapper.get('[data-group-id="8"] [data-queued-subscription="5"] [aria-label]').attributes('aria-label')).toContain('"position":1')
    expect(wrapper.get('[data-group-id="8"]').text()).toContain('userSubscriptions.unlimited')
    expect(wrapper.get('[data-group-id="8"] [data-group-waiting]').text()).toBe('userSubscriptions.waitingActivation')
    expect(wrapper.get('[data-group-id="8"] summary').find('[role="progressbar"]').exists()).toBe(false)
    expect(wrapper.find('[data-history-subscription]').exists()).toBe(false)

    await wrapper.findAll('button').find(button => button.text().includes('userSubscriptions.historyView'))!.trigger('click')
    expect(wrapper.findAll('section')).toHaveLength(1)
    expect(wrapper.get('[data-history-subscription="6"]').text()).toContain('userSubscriptions.status.refunded')
    expect(wrapper.get('[data-history-subscription="6"] summary [role="progressbar"]').attributes('aria-valuenow')).toBe('24')
    expect(wrapper.find('[data-queued-subscription]').exists()).toBe(false)
    await wrapper.findAll('button').find(button => button.text().includes('userSubscriptions.activeView'))!.trigger('click')
    expect(wrapper.findAll('[data-queued-subscription]')).toHaveLength(3)
    wrapper.unmount()
  })

  it('retains original expiry and usage for a restored queued package', async () => {
    const wrapper = await mountSubscriptions([{
      id: 1, group_id: 7, status: 'queued', created_at: '2026-12-10T02:00:00Z',
      starts_at: '2026-12-12T02:00:00Z', expires_at: '2026-12-27T02:00:00Z',
      total_usage_usd: 37, purchase_order_id: 123,
      package_snapshot: {
        name: 'Restored', group_name: 'Original group', validity_days: 15,
        total_quota_usd: 100, price: 12.5, currency: 'USD',
      },
    }] as UserSubscription[])
    const row = wrapper.get('[data-queued-subscription="1"]')
    expect(row.get('summary').text()).toContain('userSubscriptions.expiresOn')
    expect(row.get('summary').text()).not.toContain('userSubscriptions.validityAfterActivation')
    const progress = row.get('summary [role="progressbar"]')
    expect(progress.attributes('aria-valuenow')).toBe('37')
    expect(progress.attributes('aria-valuetext')).toContain('"used":"$37.00","limit":"$100.00"')
    expect(row.text()).toContain('Original group')
    expect(row.text()).toContain('12.50 USD')
    expect(row.text()).toContain('#123')
    expect(row.attributes('open')).toBeUndefined()
    wrapper.unmount()
  })

  it('shows separate legacy windows and marks a suspended package as blocking the queue', async () => {
    const wrapper = await mountSubscriptions([{
      id: 1, group_id: 7, status: 'suspended', created_at: '2026-12-10T02:00:00Z',
      daily_usage_usd: 4, weekly_usage_usd: 25, monthly_usage_usd: 70,
      group: { name: 'Legacy', platform: 'openai', daily_limit_usd: 10, weekly_limit_usd: 50, monthly_limit_usd: 100 },
    }] as UserSubscription[])
    const current = wrapper.get('[data-current-subscription="1"]')
    expect(current.text()).toContain('userSubscriptions.suspendedQueueHint')
    expect(current.text()).toContain('$6.00')
    expect(current.text()).toContain('$25.00')
    expect(current.text()).toContain('$30.00')
    expect(current.findAll('[role="progressbar"]')).toHaveLength(3)
    expect(current.text()).not.toContain('userSubscriptions.unlimited')
    wrapper.unmount()
  })

  it('shows each legacy limit in history and keeps unlimited package usage visible without a bar', async () => {
    const wrapper = await mountSubscriptions([
      {
        id: 1, group_id: 7, status: 'expired', created_at: '2026-12-10T02:00:00Z',
        daily_usage_usd: 4, weekly_usage_usd: 25, monthly_usage_usd: 70,
        group: { name: 'Legacy', daily_limit_usd: 10, weekly_limit_usd: 50, monthly_limit_usd: 100 },
      },
      {
        id: 2, group_id: 8, status: 'active', created_at: '2026-12-11T02:00:00Z',
        total_usage_usd: 35.5, package_snapshot: { name: 'Unlimited', total_quota_usd: null },
      },
      {
        id: 3, group_id: 8, status: 'revoked', created_at: '2026-12-10T02:00:00Z',
        total_usage_usd: 11, package_snapshot: { name: 'Unlimited history', total_quota_usd: null },
      },
    ] as UserSubscription[])
    expect(wrapper.get('[data-current-subscription="2"]').text()).toContain('userSubscriptions.unlimited')
    expect(wrapper.get('[data-current-subscription="2"]').text()).toContain('$35.50')
    await wrapper.findAll('button').find(button => button.text().includes('userSubscriptions.historyView'))!.trigger('click')
    const legacy = wrapper.get('[data-history-subscription="1"] summary')
    const bars = legacy.findAll('[role="progressbar"]')
    expect(bars.map(bar => bar.attributes('aria-label'))).toEqual([
      'userSubscriptions.daily', 'userSubscriptions.weekly', 'userSubscriptions.monthly'
    ])
    expect(bars.map(bar => bar.attributes('aria-valuenow'))).toEqual(['40', '50', '70'])
    expect(legacy.text()).not.toContain('userSubscriptions.windowNotActive')
    const unlimited = wrapper.get('[data-history-subscription="3"] summary')
    expect(unlimited.text()).toContain('userSubscriptions.unlimited')
    expect(unlimited.text()).toContain('$11.00')
    expect(unlimited.find('[role="progressbar"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows actual historical usage even when the progress bar reaches its maximum', async () => {
    const wrapper = await mountSubscriptions([{
      id: 1, group_id: 7, status: 'exhausted', total_usage_usd: 681.58,
      group: { name: 'GPT', monthly_limit_usd: 200 },
      package_snapshot: { name: 'Exhausted', total_quota_usd: 500 },
    }] as UserSubscription[])
    await wrapper.findAll('button').find(button => button.text().includes('userSubscriptions.historyView'))!.trigger('click')
    const bar = wrapper.get('[data-history-subscription="1"] summary [role="progressbar"]')
    expect(bar.attributes('aria-valuenow')).toBe('100')
    expect(bar.attributes('aria-valuetext')).toContain('"used":"$681.58","limit":"$500.00"')
    wrapper.unmount()
  })

  it('retries a failed load and distinguishes an empty history', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(subscriptionsAPI.getMySubscriptions).mockRejectedValueOnce(new Error('offline'))
    const wrapper = await mountSubscriptions()
    expect(wrapper.get('[role="alert"]').text()).toContain('userSubscriptions.failedToLoad')
    await wrapper.findAll('button').find(button => button.text().includes('common.retry'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.find('[data-current-subscription]').exists()).toBe(true)
    await wrapper.findAll('button').find(button => button.text().includes('userSubscriptions.historyView'))!.trigger('click')
    expect(wrapper.text()).toContain('userSubscriptions.noHistorySubscriptions')
    wrapper.unmount()
    vi.mocked(console.error).mockRestore()
  })
})
