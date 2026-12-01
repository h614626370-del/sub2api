<template>
  <AppLayout>
    <main class="mx-auto max-w-3xl space-y-5">
      <h1 class="text-2xl font-semibold">{{ t(preview ? 'installers.preview' : 'installers.title') }}</h1>
      <p v-if="closed" role="status" class="card p-5">{{ t('installers.closed') }}</p>
      <p v-else-if="loading" role="status">{{ t('installers.loading') }}</p>
      <template v-else>
        <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
        <button v-if="!loaded" class="btn btn-secondary" @click="load">{{ t('installers.retry') }}</button>
        <section v-else class="card space-y-5 p-5 sm:p-6">
          <fieldset :disabled="downloading" class="grid gap-4 sm:grid-cols-2">
            <fieldset class="space-y-2"><legend class="text-sm font-medium">{{ t('installers.tool') }}</legend>
              <label v-for="id in availableTools" :key="id" class="mr-2 inline-flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm dark:border-slate-700"><input v-model="tool" type="radio" name="tool" :value="id" class="accent-primary-600" />{{ installerTools[id] }}</label>
            </fieldset>
            <label class="text-sm font-medium">{{ t('installers.platform') }}<select v-model="platform" class="input mt-1"><option v-for="(name, id) in installerPlatforms" :key="id" :value="id">{{ name }}</option></select></label>
            <label v-if="choices.length" class="text-sm font-medium sm:col-span-2">{{ t('installers.key') }}<select v-model="keyId" class="input mt-1"><option v-for="key in choices" :key="key.id" :value="key.id">{{ key.name }} · #{{ key.id }}</option></select></label>
            <p v-else class="text-sm sm:col-span-2">{{ t('installers.empty') }} <RouterLink class="text-primary-600 underline" to="/keys">{{ t('installers.keys') }}</RouterLink></p>
          </fieldset>
          <p class="text-sm text-gray-500">{{ t('installers.prerequisite') }}</p>
        </section>
        <template v-if="loaded && keyId">
          <section class="overflow-hidden rounded-xl bg-slate-900 text-slate-100">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b border-slate-700 p-4">
              <div><h2 class="font-semibold">{{ t('installers.remote') }}</h2><p class="mt-1 text-sm text-slate-300">{{ t('installers.paste', { terminal }) }}</p></div>
              <button v-if="command" type="button" class="btn btn-primary" @click="copyToClipboard(command, t('installers.copied'))">{{ t('installers.copy') }}</button>
            </div>
            <pre v-if="command" class="whitespace-pre-wrap break-all p-4 font-mono text-sm"><code>{{ command }}</code></pre>
            <p v-else role="status" class="p-4 text-sm">{{ generating ? t('installers.generating') : commandError || t('installers.expired') }}</p>
            <div class="flex flex-wrap items-center justify-between gap-2 border-t border-slate-700 px-4 py-3 text-sm text-slate-300">
              <span>{{ t('installers.ticketHint') }}</span><button type="button" class="underline" :disabled="generating" @click="prepareCommand">{{ t('installers.regenerate') }}</button>
            </div>
          </section>
          <details class="card p-5">
            <summary class="cursor-pointer font-medium">{{ t('installers.local') }}</summary>
            <p class="my-3 text-sm text-gray-500">{{ t('installers.privateFile') }}</p>
            <button type="button" :disabled="downloading" class="btn btn-secondary" @click="download">{{ t('installers.download') }}</button>
            <div v-if="localCommand" class="mt-3 space-y-2 text-sm"><p>{{ t('installers.run') }}</p><code class="break-all">{{ localCommand }}</code>
              <button class="ml-2 underline" @click="copyToClipboard(localCommand, t('installers.copied'))">{{ t('installers.copy') }}</button>
            </div>
          </details>
        </template>
      </template>
    </main>
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { installerCommand } from '@/utils/installerCommand'
import { saveAs } from 'file-saver'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAppStore } from '@/stores/app'
import { useClipboard } from '@/composables/useClipboard'
import { issueInstallerCommand, generateInstaller, installerPlatforms, installerTools, listInstallerOptions, type InstallerKey, type InstallerPlatform, type InstallerTool } from '@/api/installers'
const { t } = useI18n()
const app = useAppStore()
const route = useRoute()
const preview = computed(() => route.query.preview === 'true')
const { copyToClipboard } = useClipboard()
const availableTools = ref<InstallerTool[]>([])
const keys = ref<InstallerKey[]>([])
const tool = ref<InstallerTool>('codex')
const platform = ref<InstallerPlatform>(/Windows/i.test(navigator.userAgent) ? 'windows' : /Macintosh/i.test(navigator.userAgent) ? 'macos' : 'linux')
const choices = computed(() => keys.value.filter(key => key.tools.includes(tool.value)))
const keyId = ref<number>()
const command = ref('')
const error = ref('')
const closed = ref(false)
const localCommand = ref('')
const downloading = ref(false)
const generating = ref(false)
const commandError = ref('')
const terminal = computed(() => platform.value === 'windows' ? 'PowerShell' : t('installers.unixTerminal', { os: installerPlatforms[platform.value] }))
let version = 0
let loadVersion = 0
let timer: ReturnType<typeof setTimeout> | undefined
const loaded = ref(false)
const loading = ref(true)
watch(choices, available => { keyId.value = available[0]?.id })
async function prepareCommand() {
  const current = ++version
  clearTimeout(timer)
  command.value = ''
  commandError.value = ''
  generating.value = !!keyId.value
  if (!keyId.value) return
  try {
    const grant = await issueInstallerCommand(tool.value, platform.value, keyId.value, preview.value)
    if (current !== version) return
    command.value = installerCommand(platform.value, grant.ticket)
    timer = setTimeout(() => { command.value = '' }, grant.expires_in * 1000)
  } catch (e) {
    if (current === version) commandError.value = (e as Error).message || t('installers.failed')
  } finally {
    if (current === version) generating.value = false
  }
}
watch([tool, platform, keyId], () => { localCommand.value = ''; void prepareCommand() })
onBeforeUnmount(() => { ++version; ++loadVersion; clearTimeout(timer) })
function showError(cause: unknown) {
  const e = cause as { status?: number; message?: string }
  closed.value = e.status === 403
  error.value = e.message || t('installers.failed')
}
async function load() {
  const current = ++loadVersion
  loading.value = true
  error.value = ''
  closed.value = false
  loaded.value = false
  keys.value = []
  keyId.value = undefined
  command.value = ''
  localCommand.value = ''
  ++version
  clearTimeout(timer)
  try {
    const options = await listInstallerOptions(preview.value)
    if (current !== loadVersion) return
    availableTools.value = options.tools
    keys.value = options.keys
    tool.value = keys.value[0]?.tools[0] ?? options.tools[0] ?? 'codex'
    loaded.value = true
  } catch (e) { if (current === loadVersion) showError(e) }
  finally { if (current === loadVersion) loading.value = false }
}
async function download() {
  if (!keyId.value || downloading.value) return
  downloading.value = true
  error.value = ''
  localCommand.value = ''
  try {
    const script = await generateInstaller(tool.value, platform.value, keyId.value, preview.value)
    const windows = platform.value === 'windows'
    const filename = `install-${tool.value}-${Date.now()}.${windows ? 'ps1' : 'sh'}`
    saveAs(new Blob([script], { type: 'application/octet-stream' }), filename)
    localCommand.value = windows ? `powershell -NoProfile -ExecutionPolicy Bypass -File .\\${filename}` : `bash ./${filename}`
    app.showSuccess(t('installers.downloaded'))
  } catch (e) { showError(e) }
  finally { downloading.value = false }
}
onMounted(load)
watch(preview, load)
</script>
