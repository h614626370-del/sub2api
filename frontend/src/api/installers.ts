import apiClient from './client'

export const installerTools = { codex: 'Codex CLI', claude: 'Claude Code' } as const
export const installerPlatforms = { windows: 'Windows', macos: 'macOS', linux: 'Linux' } as const
export type InstallerTool = keyof typeof installerTools
export type InstallerPlatform = keyof typeof installerPlatforms
export interface InstallerConfig {
  public_tools: InstallerTool[]
  enabled: boolean
  base_url: string
  codex_model: string
  claude_model: string
  scripts: Record<string, string>
}
export interface InstallerKey { id: number; name: string; tools: InstallerTool[] }
export async function readInstallerConfig() {
  return (await apiClient.get<{ config: InstallerConfig; defaults: Record<string, string> }>('/admin/installers')).data
}
export async function saveInstallerConfig(config: InstallerConfig) {
  return (await apiClient.put<InstallerConfig>('/admin/installers', config)).data
}
export async function listInstallerOptions(preview = false) {
  const keys: InstallerKey[] = []
  for (let page = 1; ; page++) {
    const { data } = await apiClient.get<{ keys: InstallerKey[]; tools: InstallerTool[]; has_more: boolean }>('/install/options', { params: { page, page_size: 100, ...(preview ? { preview: true } : {}) } })
    keys.push(...data.keys)
    if (!data.has_more) return { keys, tools: data.tools }
  }
}
export async function generateInstaller(tool: InstallerTool, platform: InstallerPlatform, keyId: number, preview = false) {
  return (await apiClient.post<{ script: string }>('/install/generate', { tool, platform, key_id: keyId }, { params: preview ? { preview: true } : undefined })).data.script
}

export async function issueInstallerCommand(tool: InstallerTool, platform: InstallerPlatform, keyId: number, preview = false) {
  return (await apiClient.post<{ ticket: string; expires_in: number }>('/install/command', { tool, platform, key_id: keyId }, { params: preview ? { preview: true } : undefined })).data
}
