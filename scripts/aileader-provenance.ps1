#requires -Version 7.0
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateRange(1, 2147483647)][int]$GroupId,
    [ValidateSet('accounts', 'requests')][string]$View = 'requests',
    [ValidateRange(1, 2147483647)][int]$Page = 1,
    [securestring]$Token
)
$ErrorActionPreference = 'Stop'
if (-not $Token) { $Token = Read-Host 'Aileader Bearer token (hidden)' -AsSecureString }
$body = @{ group_id = $GroupId }
if ($View -eq 'requests') { $body.page = $Page }
# No redirects: credentials must only be used on this origin.
Invoke-RestMethod -Method Post -Uri "https://aileader.work/upstream-sync/provenance-$View" `
    -Headers @{ Origin = 'https://aileader.work'; Referer = 'https://aileader.work/monitor' } `
    -Authentication Bearer -Token $Token -ContentType 'application/json' `
    -Body ($body | ConvertTo-Json -Compress) -MaximumRedirection 0 -TimeoutSec 20
