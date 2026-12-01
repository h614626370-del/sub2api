<template>
  <AppLayout>
    <main class="mx-auto max-w-4xl space-y-5">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2">
          <h1 class="text-2xl font-semibold">{{ t('installers.manage') }}</h1>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.cliInstallers" :user-id="auth.user?.id" />
        </div>
        <RouterLink v-if="ready" to="/install?preview=true" class="btn btn-secondary">{{ t('installers.preview') }}</RouterLink>
      </header>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      <button v-if="!form && error" class="btn btn-secondary" @click="load">{{ t('installers.retry') }}</button>
      <p v-else-if="!form" role="status">{{ t('installers.loading') }}</p>
      <form v-if="form" class="space-y-5" @submit.prevent="save">
        <fieldset :disabled="saving" class="space-y-5">
          <section class="card space-y-4 p-5">
            <label class="block text-sm font-medium">{{ t('installers.base') }}
              <input v-model.trim="form.base_url" class="input mt-1" type="url" :required="form.public_tools.length > 0" placeholder="https://api.example.com" />
            </label>
            <div class="grid gap-4 sm:grid-cols-2">
              <label v-for="(label, client) in installerTools" :key="client" class="text-sm font-medium">{{ t('installers.model', { tool: label }) }}
                <input v-model.trim="form[`${client}_model`]" maxlength="200" class="input mt-1" :placeholder="t('installers.optional')" />
              </label>
            </div>
            <fieldset class="border-t border-gray-200 pt-4 dark:border-dark-700">
              <legend class="text-sm font-medium">{{ t('installers.open') }}</legend>
              <div class="flex flex-wrap gap-5">
                <label v-for="(name, client) in installerTools" :key="client" class="flex items-center gap-2">
                  <input v-model="form.public_tools" type="checkbox" :value="client" />{{ name }}
                </label>
              </div>
              <p class="mt-2 text-sm text-gray-500">{{ t('installers.scope') }}</p>
            </fieldset>
          </section>
          <section class="card space-y-4 p-5">
            <h2 class="font-semibold">{{ t('installers.template') }}</h2>
            <div class="flex flex-wrap items-end gap-3">
              <label class="text-sm">{{ t('installers.tool') }}<select v-model="tool" class="input mt-1"><option v-for="(name, id) in installerTools" :key="id" :value="id">{{ name }}</option></select></label>
              <label class="text-sm">{{ t('installers.platform') }}<select v-model="platform" class="input mt-1"><option v-for="(name, id) in installerPlatforms" :key="id" :value="id">{{ name }}</option></select></label>
              <button type="button" class="btn btn-secondary sm:ml-auto" :disabled="body === defaults[scriptID]" @click="delete form.scripts[scriptID]">{{ t('installers.reset') }}</button>
            </div>
            <textarea v-model="body" :aria-label="t('installers.template')" spellcheck="false" rows="13" class="input w-full font-mono text-xs leading-5" />
            <p class="text-sm text-gray-500">{{ t('installers.variables') }} <code class="break-words">INSTALL_TOOL, INSTALL_BASE_URL, INSTALL_MODEL, INSTALL_API_KEY</code></p>
          </section>
          <button type="submit" class="btn btn-primary">{{ t('installers.save') }}</button>
        </fieldset>
      </form>
    </main>
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { installerPlatforms, installerTools, readInstallerConfig, saveInstallerConfig, type InstallerConfig, type InstallerPlatform, type InstallerTool } from '@/api/installers'
const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const form = ref<InstallerConfig>()
const defaults = ref<Record<string, string>>({})
const tool = ref<InstallerTool>('codex')
const platform = ref<InstallerPlatform>('windows')
const ready = ref(false)
const saving = ref(false)
const error = ref('')
const scriptID = computed(() => `${tool.value}-${platform.value}`)
const body = computed({
  get: () => form.value?.scripts[scriptID.value] ?? defaults.value[scriptID.value] ?? '',
  set: (value: string) => { if (form.value) form.value.scripts[scriptID.value] = value }
})
async function load() {
  error.value = ''
  try {
    const data = await readInstallerConfig()
    form.value = data.config
    defaults.value = data.defaults
    ready.value = !!data.config.base_url
  } catch (e) { error.value = (e as Error).message || t('installers.failed') }
}
async function save() {
  if (!form.value || saving.value) return
  saving.value = true
  error.value = ''
  try {
    form.value = await saveInstallerConfig(form.value)
    ready.value = !!form.value.base_url
    if (app.cachedPublicSettings) app.cachedPublicSettings.installers_enabled = form.value.enabled
    app.showSuccess(t('installers.saved'))
  } catch (e) { error.value = (e as Error).message || t('installers.failed') }
  finally { saving.value = false }
}
onMounted(load)
</script>
