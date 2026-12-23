<template>
  <span class="block">
    <span
      v-if="windows.length"
      class="grid"
      :class="compact
        ? 'gap-2'
        : [windows.length === 1 ? 'max-w-3xl' : 'sm:grid-cols-3', 'gap-5']"
    >
      <span v-for="window in windows" :key="window.key" class="min-w-0">
        <template v-if="!compact">
          <span class="block text-xs text-gray-500 dark:text-dark-400">
            {{ t(`userSubscriptions.${window.key === 'total' ? 'remainingQuota' : window.key}`) }}
            <span v-if="window.key !== 'total'" class="ml-1">{{ t('userSubscriptions.remainingQuota') }}</span>
          </span>
          <span class="mt-1 block text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatUsd(Math.max(0, window.limit - window.used)) }}
          </span>
        </template>
        <span
          class="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1 text-xs font-normal text-gray-600 dark:text-dark-300"
          :class="{ 'mt-2': !compact }"
        >
          <template v-if="compact">
            <span>{{ quotaLabel(window) }}</span>
            <span class="tabular-nums">{{ usageText(window) }}</span>
          </template>
          <template v-else>
            <span>{{ t('userSubscriptions.usedQuota', { amount: formatUsd(window.used) }) }}</span>
            <span>{{ t('userSubscriptions.quotaCap', { amount: formatUsd(window.limit) }) }}</span>
          </template>
        </span>
        <span
          class="block h-1.5 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600"
          :class="compact ? 'mt-1' : 'mt-2'"
          role="progressbar"
          :aria-label="quotaLabel(window)"
          :aria-valuenow="window.percent"
          :aria-valuemin="0"
          :aria-valuemax="100"
          :aria-valuetext="usageText(window)"
        >
          <span class="block h-full rounded-full" :class="progressClass(window.percent)" :style="{ width: `${window.percent}%` }"></span>
        </span>
        <span v-if="window.reset" class="mt-1.5 block text-xs text-gray-500 dark:text-dark-400">
          {{ window.reset }}
        </span>
      </span>
    </span>
    <span v-else :class="compact ? 'flex flex-wrap gap-x-3 gap-y-1 text-xs font-normal text-gray-600 dark:text-dark-300' : 'block'">
      <span :class="{ 'block text-2xl font-semibold text-gray-900 dark:text-white': !compact }">
        {{ t('userSubscriptions.unlimited') }}
      </span>
      <span
        v-if="subscription.package_snapshot"
        class="tabular-nums"
        :class="{ 'mt-1 block text-xs text-gray-500 dark:text-dark-400': !compact }"
      >
        {{ t('userSubscriptions.usedQuota', { amount: formatUsd(subscription.total_usage_usd ?? 0) }) }}
      </span>
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserSubscription } from '@/types'
import { getRemainingDurationParts, isOneTimeDailyQuota, type RemainingDurationParts } from '@/utils/subscriptionQuota'

interface QuotaWindow {
  key: 'total' | 'daily' | 'weekly' | 'monthly'
  used: number
  limit: number
  percent: number
  reset?: string
}

const props = defineProps<{ subscription: UserSubscription; compact?: boolean }>()
const { t } = useI18n()

const windows = computed<QuotaWindow[]>(() => {
  const { subscription } = props
  if (subscription.package_snapshot) {
    const limit = subscription.package_snapshot.total_quota_usd
    return limit == null ? [] : [makeWindow('total', subscription.total_usage_usd ?? 0, limit)]
  }

  const result: QuotaWindow[] = []
  for (const [key, hours] of [['daily', 24], ['weekly', 168], ['monthly', 720]] as const) {
    const limit = subscription.group?.[`${key}_limit_usd`]
    if (!limit || limit <= 0) continue
    const reset = props.compact ? undefined : resetLabel(key, hours)
    result.push(makeWindow(key, subscription[`${key}_usage_usd`] ?? 0, limit, reset))
  }
  return result
})

function makeWindow(key: QuotaWindow['key'], used: number, limit: number, reset?: string): QuotaWindow {
  const percent = limit <= 0 ? 100 : Math.min(100, Math.max(0, used / limit * 100))
  return { key, used, limit, percent, reset }
}

function resetLabel(key: Exclude<QuotaWindow['key'], 'total'>, hours: number): string {
  const { subscription } = props
  if (key === 'daily' && isOneTimeDailyQuota(subscription) && subscription.expires_at) {
    const parts = getRemainingDurationParts(subscription.expires_at)
    return parts ? t('userSubscriptions.quotaEndsIn', { time: formatDuration(parts) }) : t('userSubscriptions.status.expired')
  }
  const start = subscription[`${key}_window_start`]
  const parts = start ? getRemainingDurationParts(new Date(new Date(start).getTime() + hours * 3600000)) : null
  return parts ? t('userSubscriptions.resetIn', { time: formatDuration(parts) }) : t('userSubscriptions.windowNotActive')
}

function formatDuration(parts: RemainingDurationParts): string {
  if (parts.days > 0) return `${parts.days}d ${parts.hours}h`
  if (parts.hours > 0) return `${parts.hours}h ${parts.minutes}m`
  return `${parts.minutes}m`
}

function formatUsd(value: number): string {
  return `$${value.toFixed(2)}`
}

function quotaLabel(window: QuotaWindow): string {
  return t(`userSubscriptions.${window.key === 'total' ? 'totalQuota' : window.key}`)
}

function usageText(window: QuotaWindow): string {
  return t('userSubscriptions.usageOf', { used: formatUsd(window.used), limit: formatUsd(window.limit) })
}

function progressClass(percent: number): string {
  if (percent >= 90) return 'bg-red-500'
  if (percent >= 70) return 'bg-amber-500'
  return 'bg-primary-500'
}
</script>
