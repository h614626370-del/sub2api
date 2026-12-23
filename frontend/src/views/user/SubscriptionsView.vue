<template>
  <AppLayout>
    <div class="mx-auto w-full max-w-7xl space-y-5">
      <header class="flex justify-end">
        <div class="inline-flex rounded-lg border border-gray-200 bg-white p-1 dark:border-dark-700 dark:bg-dark-800">
          <button
            v-for="mode in viewModes"
            :key="mode.key"
            type="button"
            class="rounded-md px-3 py-1.5 text-sm font-medium transition-colors"
            :class="viewMode === mode.key
              ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
              : 'text-gray-600 hover:bg-gray-50 dark:text-dark-300 dark:hover:bg-dark-700'"
            :aria-pressed="viewMode === mode.key"
            @click="viewMode = mode.key"
          >
            {{ t(`userSubscriptions.${mode.label}`) }}
            <span class="ml-1 text-xs tabular-nums">{{ mode.count }}</span>
          </button>
        </div>
      </header>

      <div v-if="loading" class="space-y-4" role="status" :aria-label="t('common.loading')">
        <div
          v-for="item in 2"
          :key="item"
          class="h-52 animate-pulse rounded-lg border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800"
        >
          <div class="h-5 w-36 rounded bg-gray-100 dark:bg-dark-700"></div>
          <div class="mt-7 h-8 w-24 rounded bg-gray-100 dark:bg-dark-700"></div>
          <div class="mt-5 h-2 rounded bg-gray-100 dark:bg-dark-700"></div>
        </div>
      </div>

      <div v-else-if="loadFailed" class="py-16 text-center" role="alert">
        <Icon name="exclamationCircle" size="xl" class="mx-auto text-gray-400" />
        <p class="mt-3 text-sm text-gray-600 dark:text-dark-300">{{ t('userSubscriptions.failedToLoad') }}</p>
        <button type="button" class="btn btn-secondary mt-4" @click="loadSubscriptions">
          <Icon name="refresh" size="sm" />
          {{ t('common.retry') }}
        </button>
      </div>

      <div v-else-if="visibleGroups.length === 0" class="py-16 text-center">
        <Icon name="creditCard" size="xl" class="mx-auto text-gray-400" />
        <p class="mt-3 text-sm text-gray-600 dark:text-dark-300">
          {{ t(viewMode === 'active' ? 'userSubscriptions.noCurrentSubscriptions' : 'userSubscriptions.noHistorySubscriptions') }}
        </p>
      </div>

      <div v-else class="space-y-5">
        <section
          v-for="group in visibleGroups"
          :key="`${viewMode}-${group.id}`"
          :aria-labelledby="`subscription-group-${group.id}`"
          class="min-w-0 overflow-hidden rounded-lg border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800"
          :data-group-id="group.id"
        >
          <header class="flex items-start justify-between gap-3 px-4 py-4 sm:px-5">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <h2 :id="`subscription-group-${group.id}`" class="subscription-name text-base font-semibold text-gray-900 dark:text-white">
                  {{ group.name }}
                </h2>
                <span :class="['shrink-0 rounded border px-1.5 py-0.5 text-[11px] font-medium', platformBadgeClass(group.platform)]">
                  {{ platformLabel(group.platform) }}
                </span>
                <span
                  v-if="group.current.length === 0 && group.queued.length > 0"
                  class="shrink-0 rounded px-2 py-0.5 text-xs font-medium text-amber-700 dark:text-amber-300"
                  data-group-waiting
                >
                  {{ t('userSubscriptions.waitingActivation') }}
                </span>
              </div>
              <p v-if="group.description" class="subscription-name mt-1 text-xs text-gray-500 dark:text-dark-400">
                {{ group.description }}
              </p>
              <div class="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-dark-400">
                <span>{{ t('payment.planCard.rate') }} ×{{ group.rateMultiplier }}</span>
                <span v-if="group.peakRateLabel" class="text-amber-700 dark:text-amber-300">
                  {{ t('payment.planCard.peakRate') }} {{ group.peakRateLabel }}
                </span>
              </div>
            </div>
            <button
              v-if="viewMode === 'active'"
              type="button"
              class="btn btn-primary shrink-0 gap-1.5 whitespace-nowrap !px-3 !py-2 !text-xs"
              :data-purchase-group="group.id"
              @click="purchasePackage(group.id)"
            >
              <Icon name="plus" size="xs" :stroke-width="2" />
              {{ t('userSubscriptions.addPackage') }}
            </button>
          </header>
          <div class="mx-4 border-t-2 border-gray-300 dark:border-dark-600 sm:mx-5" aria-hidden="true"></div>

          <template v-if="viewMode === 'active'">
            <div class="divide-y divide-gray-100 dark:divide-dark-700">
              <article
                v-for="subscription in group.current"
                :key="subscription.id"
                class="px-4 py-4 sm:px-5"
                :data-current-subscription="subscription.id"
              >
                <div class="grid gap-x-8 gap-y-3 lg:grid-cols-[minmax(0,1fr)_minmax(260px,0.7fr)]">
                  <div class="min-w-0">
                    <div class="flex items-start justify-between gap-3">
                      <div class="min-w-0">
                        <p class="text-xs text-gray-500 dark:text-dark-400">{{ t('userSubscriptions.currentPackage') }}</p>
                        <h3
                          v-if="subscriptionName(subscription) !== group.name"
                          class="subscription-name mt-1 text-sm font-semibold text-gray-900 dark:text-white"
                        >
                          {{ subscriptionName(subscription) }}
                        </h3>
                      </div>
                      <span :class="['shrink-0 rounded px-2 py-0.5 text-xs font-medium', statusBadgeClass(subscription.status)]">
                        {{ t(`userSubscriptions.status.${subscription.status}`) }}
                      </span>
                    </div>
                    <SubscriptionQuotaUsage :subscription="subscription" class="mt-3" />
                  </div>

                  <div class="min-w-0 lg:pt-5">
                    <p v-if="subscription.status === 'suspended'" class="mb-3 flex items-start gap-2 text-xs text-amber-700 dark:text-amber-300">
                      <Icon name="exclamationCircle" size="sm" class="shrink-0" />
                      {{ t('userSubscriptions.suspendedQueueHint') }}
                    </p>
                    <p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
                      <Icon name="calendar" size="sm" class="text-gray-400" />
                      <span class="text-gray-500 dark:text-dark-400">{{ t('userSubscriptions.expires') }}</span>
                      <span :class="expirationClass(subscription.expires_at)">
                        {{ subscription.expires_at ? formatExpiration(subscription.expires_at) : t('userSubscriptions.noExpiration') }}
                      </span>
                    </p>
                    <SubscriptionDetails :subscription="subscription" class="mt-1" />
                  </div>
                </div>
              </article>
            </div>

            <div v-if="group.queued.length > 0">
              <div class="mx-4 border-t-2 border-gray-300 dark:border-dark-600 sm:mx-5" aria-hidden="true"></div>
              <div class="flex items-center justify-between gap-3 px-4 pb-1 pt-3 sm:px-5">
                <h3 class="text-xs font-semibold text-gray-600 dark:text-dark-300">{{ t('userSubscriptions.nextPackages') }}</h3>
                <span class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('userSubscriptions.queuedCount', { count: group.queued.length }) }}
                </span>
              </div>
              <div class="divide-y divide-gray-100 px-4 dark:divide-dark-700 sm:px-5">
                <SubscriptionDetails
                  v-for="(subscription, index) in group.queued"
                  :key="subscription.id"
                  :subscription="subscription"
                  :data-queued-subscription="subscription.id"
                >
                  <template #summary>
                    <span class="grid min-w-0 flex-1 grid-cols-[1.5rem_minmax(0,1fr)] items-start gap-x-3 gap-y-2 md:grid-cols-[1.5rem_minmax(0,1fr)_minmax(220px,0.8fr)] md:items-center">
                      <span
                        class="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded bg-gray-100 text-xs font-medium tabular-nums text-gray-600 dark:bg-dark-700 dark:text-dark-300 md:row-span-2"
                        :aria-label="t('userSubscriptions.queuePosition', { position: index + 1 })"
                      >{{ index + 1 }}</span>
                      <span class="min-w-0">
                        <span class="subscription-name block text-sm font-medium text-gray-800 dark:text-gray-100">
                          {{ subscriptionName(subscription) }}
                        </span>
                        <span
                          v-if="subscription.expires_at || subscription.starts_at || subscription.package_snapshot"
                          class="mt-1 block text-xs font-normal text-gray-500 dark:text-dark-400"
                        >
                          <span v-if="subscription.expires_at" :class="expirationClass(subscription.expires_at)">
                            {{ t('userSubscriptions.expiresOn', { date: formatDateTimeToMinute(subscription.expires_at) }) }}
                          </span>
                          <span v-else-if="subscription.starts_at">{{ t('userSubscriptions.alreadyStarted') }}</span>
                          <span v-else-if="subscription.package_snapshot">
                            {{ t('userSubscriptions.validityAfterActivation', { days: subscription.package_snapshot.validity_days }) }}
                          </span>
                        </span>
                      </span>
                      <SubscriptionQuotaUsage :subscription="subscription" compact class="col-span-2 min-w-0 md:col-span-1" />
                    </span>
                  </template>
                </SubscriptionDetails>
              </div>
            </div>
          </template>

          <div v-else class="divide-y divide-gray-100 px-4 dark:divide-dark-700 sm:px-5">
            <SubscriptionDetails
              v-for="subscription in group.history"
              :key="subscription.id"
              :subscription="subscription"
              :data-history-subscription="subscription.id"
            >
              <template #summary>
                <span class="grid min-w-0 flex-1 gap-x-6 gap-y-2 md:grid-cols-[minmax(0,1fr)_minmax(240px,0.8fr)] md:items-center">
                  <span class="min-w-0">
                    <span class="flex flex-wrap items-center gap-2">
                      <span class="subscription-name text-sm font-medium text-gray-800 dark:text-gray-100">{{ subscriptionName(subscription) }}</span>
                      <span :class="['shrink-0 rounded px-2 py-0.5 text-[11px] font-medium', statusBadgeClass(subscription.status)]">
                        {{ t(`userSubscriptions.status.${subscription.status}`) }}
                      </span>
                    </span>
                    <span v-if="subscription.created_at" class="mt-1 block text-xs font-normal text-gray-500 dark:text-dark-400">
                      {{ formatDateTimeToMinute(subscription.created_at) }}
                    </span>
                  </span>
                  <SubscriptionQuotaUsage :subscription="subscription" compact class="min-w-0" />
                </span>
              </template>
            </SubscriptionDetails>
          </div>
        </section>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import subscriptionsAPI from '@/api/subscriptions'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import SubscriptionDetails from '@/components/user/SubscriptionDetails.vue'
import SubscriptionQuotaUsage from '@/components/user/SubscriptionQuotaUsage.vue'
import { useAppStore } from '@/stores/app'
import type { UserSubscription } from '@/types'
import { formatDateTimeToMinute } from '@/utils/format'
import { formatPeakRateWindow, hasPeakRate, serverTimezoneLabel } from '@/utils/peak-rate'
import { platformBadgeClass, platformLabel } from '@/utils/platformColors'
import { getExpirationDateRelation } from '@/utils/subscriptionQuota'

interface SubscriptionGroupView {
  id: number
  name: string
  platform: string
  description?: string
  rateMultiplier: number
  peakRateLabel?: string
  current: UserSubscription[]
  queued: UserSubscription[]
  history: UserSubscription[]
}

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const subscriptions = ref<UserSubscription[]>([])
const loading = ref(true)
const loadFailed = ref(false)
const viewMode = ref<'active' | 'history'>('active')

const groupedSubscriptions = computed(() => {
  const groups = new Map<number, SubscriptionGroupView>()
  // Current records supply the group's live metadata before historical snapshots.
  const ordered = [...subscriptions.value].sort((a, b) => {
    const aCurrent = ['active', 'suspended'].includes(a.status)
    const bCurrent = ['active', 'suspended'].includes(b.status)
    return Number(bCurrent) - Number(aCurrent) || compareQueue(a, b)
  })
  for (const subscription of ordered) {
    let group = groups.get(subscription.group_id)
    if (!group) {
      group = {
        id: subscription.group_id,
        name: subscription.group?.name || subscription.package_snapshot?.group_name || t('payment.groupFallback', { id: subscription.group_id }),
        platform: subscription.group?.platform || '',
        description: subscription.group?.description || undefined,
        rateMultiplier: subscription.group?.rate_multiplier ?? 1,
        peakRateLabel: hasPeakRate(subscription.group)
          ? formatPeakRateWindow(subscription.group, serverTimezoneLabel(appStore.cachedPublicSettings?.server_utc_offset))
          : undefined,
        current: [],
        queued: [],
        history: []
      }
      groups.set(subscription.group_id, group)
    }
    if (subscription.status === 'active' || subscription.status === 'suspended') {
      group.current.push(subscription)
    } else if (subscription.status === 'queued') {
      group.queued.push(subscription)
    } else {
      group.history.push(subscription)
    }
  }
  for (const group of groups.values()) {
    group.history.sort((a, b) => compareQueue(b, a))
  }
  return Array.from(groups.values()).sort((a, b) =>
    Number(b.current.length > 0) - Number(a.current.length > 0) || a.name.localeCompare(b.name)
  )
})

const activeGroups = computed(() => groupedSubscriptions.value.filter(group => group.current.length || group.queued.length))
const historyGroups = computed(() => groupedSubscriptions.value.filter(group => group.history.length))
const visibleGroups = computed(() => viewMode.value === 'active' ? activeGroups.value : historyGroups.value)
const viewModes = computed(() => [
  {
    key: 'active' as const,
    label: 'activeView',
    count: subscriptions.value.filter(sub => ['active', 'suspended'].includes(sub.status)).length
  },
  { key: 'history' as const, label: 'historyView', count: subscriptions.value.filter(sub => !['active', 'suspended', 'queued'].includes(sub.status)).length }
])

function compareQueue(a: UserSubscription, b: UserSubscription): number {
  return (a.created_at || '').localeCompare(b.created_at || '') || a.id - b.id
}

function subscriptionName(subscription: UserSubscription): string {
  return subscription.package_snapshot?.name || subscription.group?.name || t('payment.groupFallback', { id: subscription.group_id })
}

function statusBadgeClass(status: UserSubscription['status']): string {
  if (status === 'active') return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
  if (['queued', 'suspended', 'refunding'].includes(status)) {
    return 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
  }
  return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
}

function formatExpiration(expiresAt: string): string {
  const expires = new Date(expiresAt)
  const now = new Date()
  const date = formatDateTimeToMinute(expires)
  const relation = getExpirationDateRelation(expires, now)
  if (!relation) return date
  if (relation === 'expired') return `${date} (${t('userSubscriptions.status.expired')})`
  if (relation === 'today') return `${date} (${t('common.today')})`
  if (relation === 'tomorrow') return `${date} (${t('common.tomorrow')})`
  const days = Math.ceil((expires.getTime() - now.getTime()) / 86400000)
  return `${date} (${t('userSubscriptions.daysRemaining', { days })})`
}

function expirationClass(expiresAt?: string | null): string {
  const days = expiresAt ? (new Date(expiresAt).getTime() - Date.now()) / 86400000 : Infinity
  if (days <= 3) return 'text-red-600 dark:text-red-400'
  if (days <= 7) return 'text-amber-700 dark:text-amber-300'
  return 'text-gray-700 dark:text-gray-200'
}

async function purchasePackage(groupId: number) {
  await appStore.fetchPublicSettings(true)
  if (appStore.cachedPublicSettings?.payment_enabled === false) {
    appStore.showInfo(t('purchase.notEnabledDesc'))
    return
  }
  await router.push({ path: '/purchase', query: { tab: 'subscription', group: String(groupId) } })
}

async function loadSubscriptions() {
  loading.value = true
  loadFailed.value = false
  try {
    subscriptions.value = await subscriptionsAPI.getMySubscriptions()
  } catch (error) {
    console.error('Failed to load subscriptions:', error)
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(loadSubscriptions)
</script>

<style scoped>
.subscription-name {
  overflow-wrap: anywhere;
}
</style>
