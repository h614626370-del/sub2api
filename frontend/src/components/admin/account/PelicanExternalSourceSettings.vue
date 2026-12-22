<template>
  <section class="mt-3 space-y-4" data-testid="pelican-external-source">
    <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('pelicanTests.externalSource.hint') }}</p>
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <template v-else-if="!settings">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <button type="button" class="btn btn-secondary" @click="load">{{ t('common.retry') }}</button>
    </template>
    <form v-else class="space-y-4" @submit.prevent="save">
      <fieldset :disabled="working" class="min-w-0 space-y-4">
        <div class="flex items-center justify-between gap-3">
          <label for="pelican-external-enabled" class="text-sm font-medium text-gray-900 dark:text-white">
            {{ t('pelicanTests.externalSource.enabled') }}
          </label>
          <Toggle id="pelican-external-enabled" v-model="draft.enabled" :aria-label="t('pelicanTests.externalSource.enabled')" />
        </div>
        <label class="block text-sm" for="pelican-external-origin">
          {{ t('pelicanTests.externalSource.origin') }}
          <input id="pelican-external-origin" v-model.trim="draft.origin" type="url" :required="draft.enabled" maxlength="270" placeholder="https://sub2.example.com" class="input mt-1 w-full" />
        </label>
        <label class="block text-sm" for="pelican-external-interval">
          {{ t('pelicanTests.externalSource.syncInterval') }}
          <div class="mt-1 flex items-center gap-2">
            <input id="pelican-external-interval" v-model.number="draft.sync_interval_minutes" type="number" min="1" max="1440" step="1" class="input w-28" />
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('pelicanTests.externalSource.syncIntervalHint') }}</span>
          </div>
        </label>
        <label class="block text-sm" for="pelican-external-key">
          {{ t('pelicanTests.externalSource.apiKey') }}
          <input id="pelican-external-key" v-model.trim="apiKey" type="password" autocomplete="new-password" maxlength="512" :placeholder="keyConfigured ? t('pelicanTests.externalSource.keySaved') : ''" class="input mt-1 w-full" />
        </label>
        <div v-if="keyConfigured && !apiKey" class="flex items-center justify-between gap-3">
          <label class="flex items-center gap-2 text-xs text-gray-600 dark:text-gray-400">
            <input v-model="clearKey" type="checkbox" @change="draft.enabled = clearKey ? false : draft.enabled" />
            {{ t('pelicanTests.externalSource.clearKey') }}
          </label>
        </div>
        <button type="button" class="btn btn-secondary" :disabled="!canTest" data-testid="pelican-external-test" @click="checkConnection">
          {{ t('pelicanTests.externalSource.test') }}
        </button>
        <div v-if="rows.length" class="space-y-3 rounded-xl border border-gray-200 p-3 dark:border-dark-700">
          <div>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('pelicanTests.externalSource.mapping') }}</h4>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ t('pelicanTests.externalSource.mappingHint') }}</p>
          </div>
          <div class="hidden grid-cols-2 gap-1.5 px-0.5 text-xs text-gray-500 sm:grid dark:text-gray-400">
            <span>{{ t('pelicanTests.externalSource.externalGroup') }}</span>
            <span>{{ t('pelicanTests.externalSource.localGroup') }}</span>
          </div>
          <div v-for="row in rows" :key="row.id" class="grid gap-1.5 sm:grid-cols-2 sm:items-center">
            <label :for="`pelican-map-${row.id}`" class="min-w-0 break-words text-sm text-gray-700 dark:text-gray-300">{{ row.name }}</label>
            <select :id="`pelican-map-${row.id}`" :value="mappedTo(row.id)" class="input w-full" @change="mapGroup(row.id, $event)">
              <option :value="0">{{ t('pelicanTests.externalSource.unmapped') }}</option>
              <option v-if="mappedTo(row.id) && !localGroups.some(group => group.id === mappedTo(row.id))" :value="mappedTo(row.id)" disabled>
                {{ t('pelicanTests.externalSource.inactiveGroup', { id: mappedTo(row.id) }) }}
              </option>
              <option v-for="group in localGroups" :key="group.id" :value="group.id">{{ group.name }}</option>
            </select>
          </div>
        </div>
        <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
        <p v-if="status" role="status" class="text-sm text-emerald-700 dark:text-emerald-400">{{ status }}</p>
        <div class="flex justify-end">
          <button type="submit" class="btn btn-primary" :disabled="!canSave" data-testid="pelican-external-save">
            {{ t('pelicanTests.externalSource.save') }}
          </button>
        </div>
      </fieldset>
    </form>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import {
  getExternalSource, saveExternalSource, testExternalSource,
  type PelicanExternalGroup, type PelicanExternalInput, type PelicanExternalSettings,
} from '@/api/admin/pelicanTests'
import Toggle from '@/components/common/Toggle.vue'
import type { AdminGroup } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const settings = ref<PelicanExternalSettings | null>(null)
const draft = reactive<PelicanExternalInput>({ enabled: false, origin: '', sync_interval_minutes: 5, mappings: [] })
const localGroups = ref<AdminGroup[]>([])
const remoteGroups = ref<PelicanExternalGroup[]>([])
const apiKey = ref('')
const clearKey = ref(false)
const loading = ref(false)
const working = ref(false)
const error = ref('')
const status = ref('')

const normalizedOrigin = (raw: string) => raw.replace(/\/api\/v1\/public\/pelican-showcase\/?$/i, '').replace(/\/$/, '').replace(/:443$/, '').toLowerCase()
const matchesSaved = computed(() => normalizedOrigin(draft.origin) === settings.value?.origin)
const keyConfigured = computed(() => !!settings.value?.api_key_configured && matchesSaved.value)
const canTest = computed(() => !working.value && !!draft.origin && (!!apiKey.value || (keyConfigured.value && !clearKey.value)))
const canSave = computed(() => !working.value && (!draft.enabled || (canTest.value && draft.mappings.length > 0)))
const rows = computed(() => [
  ...remoteGroups.value,
  ...draft.mappings.filter(mapping => !remoteGroups.value.some(group => group.id === mapping.external_group_id)).map(mapping => ({
    id: mapping.external_group_id,
    name: mapping.external_group_name || t('pelicanTests.externalSource.remoteGroup', { id: mapping.external_group_id }),
    item_count: 0,
  })),
])

watch(() => draft.origin, (value, previous) => {
  if (normalizedOrigin(value) !== normalizedOrigin(previous)) {
    status.value = ''
    remoteGroups.value = []
    draft.mappings = matchesSaved.value ? [...(settings.value?.mappings ?? [])] : []
  }
}, { flush: 'sync' })

function mappedTo(id: number) {
  return draft.mappings.find(mapping => mapping.external_group_id === id)?.local_group_id ?? 0
}

function mapGroup(id: number, event: Event) {
  const group = Number((event.target as HTMLSelectElement).value)
  const current = draft.mappings.find(mapping => mapping.external_group_id === id)
  const externalName = remoteGroups.value.find(remote => remote.id === id)?.name || current?.external_group_name
  draft.mappings = draft.mappings.filter(mapping => mapping.external_group_id !== id)
  if (group > 0) {
    draft.mappings.push({
      external_group_id: id,
      local_group_id: group,
      ...(externalName ? { external_group_name: externalName } : {}),
    })
  }
}

function setSettings(saved: PelicanExternalSettings) {
  settings.value = saved
  draft.enabled = saved.enabled
  draft.origin = saved.origin
  draft.sync_interval_minutes = saved.sync_interval_minutes || 5
  draft.mappings = [...saved.mappings]
  apiKey.value = ''
  clearKey.value = false
}

function input(): PelicanExternalInput {
  return {
    enabled: draft.enabled,
    origin: draft.origin,
    sync_interval_minutes: draft.sync_interval_minutes,
    mappings: draft.mappings,
    ...(apiKey.value || clearKey.value ? { api_key: apiKey.value } : {}),
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [saved, all] = await Promise.all([getExternalSource(), adminAPI.groups.getAll()])
    setSettings(saved)
    localGroups.value = all.filter(group => group.status === 'active')
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('pelicanTests.externalSource.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function checkConnection() {
  if (!canTest.value) return
  working.value = true
  error.value = ''
  status.value = ''
  try {
    const groups = await testExternalSource(input())
    remoteGroups.value = groups
    const names = new Map(groups.map(group => [group.id, group.name]))
    draft.mappings = draft.mappings.map(mapping => {
      const name = names.get(mapping.external_group_id)
      return name ? { ...mapping, external_group_name: name } : mapping
    })
    status.value = t('pelicanTests.externalSource.tested', { count: remoteGroups.value.length })
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('pelicanTests.externalSource.testFailed'))
  } finally {
    working.value = false
  }
}

async function save() {
  if (!canSave.value) return
  working.value = true
  error.value = ''
  status.value = ''
  try {
    setSettings(await saveExternalSource(input()))
    status.value = t('pelicanTests.externalSource.saved')
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('pelicanTests.externalSource.saveFailed'))
  } finally {
    working.value = false
  }
}

onMounted(load)
</script>
