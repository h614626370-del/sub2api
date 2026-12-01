import { buildApiUrl } from '@/api/url'
import type { InstallerPlatform } from '@/api/installers'

export function installerCommand(platform: InstallerPlatform, ticket: string): string {
  if (!/^[a-f0-9]{64}$/.test(ticket)) throw new Error('Invalid installer ticket')
  const url = new URL(buildApiUrl('/install/redeem'), window.location.origin)
  if (!['https:', 'http:'].includes(url.protocol)) throw new Error('Invalid installer URL')
  const endpoint = url.href.replace(/'/g, '%27')
  if (platform === 'windows') {
    return `& { $source = Invoke-RestMethod -Method Post -Uri '${endpoint}' -Headers @{Authorization='Bearer ${ticket}'} -MaximumRedirection 0 -ErrorAction Stop; & ([scriptblock]::Create($source.TrimStart([char]0xFEFF))) }`
  }
  // Keep the terminal attached to Bash, and only start it after a successful fetch.
  return `sh -c 'source=$(curl -fsS -X POST -H "Authorization: Bearer $1" "$2") && exec bash -c "$source"' sh '${ticket}' '${endpoint}'`
}
