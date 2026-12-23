<template>
  <details class="subscription-details min-w-0">
    <summary class="flex cursor-pointer list-none items-center justify-between gap-3 py-3 text-xs font-medium text-primary-700 hover:text-primary-800 dark:text-primary-300 dark:hover:text-primary-200">
      <slot name="summary">
        <span>{{ t('userSubscriptions.viewDetails') }}</span>
      </slot>
      <Icon name="chevronDown" size="xs" class="details-chevron shrink-0 text-gray-400" />
    </summary>
    <div class="pb-4 pt-1">
      <p v-if="subscription.package_snapshot?.description" class="mb-3 whitespace-pre-line text-sm text-gray-600 dark:text-dark-300">
        {{ subscription.package_snapshot.description }}
      </p>
      <dl class="grid gap-x-6 gap-y-3 text-xs sm:grid-cols-2 xl:grid-cols-3">
        <div v-for="field in fields" :key="field.label" class="min-w-0">
          <dt class="text-gray-500 dark:text-dark-400">{{ field.label }}</dt>
          <dd class="mt-1 font-medium tabular-nums text-gray-800 dark:text-gray-100">{{ field.value }}</dd>
        </div>
      </dl>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { UserSubscription } from '@/types'
import { formatDateTimeToMinute } from '@/utils/format'

const props = defineProps<{ subscription: UserSubscription }>()
const { t } = useI18n()

const fields = computed(() => {
  const subscription = props.subscription
  const snapshot = subscription.package_snapshot
  const result: { label: string; value: string }[] = []
  if (snapshot) {
    result.push(
      { label: t('userSubscriptions.packageName'), value: snapshot.name },
      { label: t('userSubscriptions.purchasedGroup'), value: snapshot.group_name || subscription.group?.name || '-' },
      {
        label: t('userSubscriptions.totalQuota'),
        value: snapshot.total_quota_usd == null ? t('userSubscriptions.unlimited') : `$${snapshot.total_quota_usd.toFixed(2)}`
      },
      { label: t('userSubscriptions.usage'), value: `$${(subscription.total_usage_usd || 0).toFixed(2)}` },
      { label: t('userSubscriptions.validity'), value: t('userSubscriptions.validityDays', { days: snapshot.validity_days }) }
    )
    if (Number.isFinite(snapshot.price) && snapshot.currency) {
      result.push({ label: t('userSubscriptions.purchasePrice'), value: `${snapshot.price.toFixed(2)} ${snapshot.currency}` })
    }
  } else {
    for (const key of ['daily', 'weekly', 'monthly'] as const) {
      const limit = subscription.group?.[`${key}_limit_usd`]
      if (limit && limit > 0) {
        result.push({
          label: t(`userSubscriptions.${key}`),
          value: `$${(subscription[`${key}_usage_usd`] || 0).toFixed(2)} / $${limit.toFixed(2)}`
        })
      }
    }
  }
  if (subscription.created_at) {
    result.push({ label: t('userSubscriptions.purchasedAt'), value: formatDateTimeToMinute(subscription.created_at) })
  }
  if (subscription.purchase_order_id) {
    result.push({ label: t('payment.orders.orderId'), value: `#${subscription.purchase_order_id}` })
  }
  if (subscription.starts_at) {
    result.push({ label: t('userSubscriptions.startsAt'), value: formatDateTimeToMinute(subscription.starts_at) })
  }
  result.push({
    label: t('userSubscriptions.expires'),
    value: subscription.expires_at
      ? formatDateTimeToMinute(subscription.expires_at)
      : t(subscription.status === 'queued' ? 'userSubscriptions.waitingActivation' : 'userSubscriptions.noExpiration')
  })
  return result
})
</script>

<style scoped>
summary::-webkit-details-marker {
  display: none;
}

.subscription-details > summary {
  border-radius: 4px;
}

.subscription-details > summary:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}

.subscription-details[open] > summary .details-chevron {
  transform: rotate(180deg);
}

.subscription-details dd,
.subscription-details p {
  overflow-wrap: anywhere;
}
</style>
