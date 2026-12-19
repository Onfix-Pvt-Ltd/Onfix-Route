param([string]$Package, [switch]$Restore, [switch]$Shortcuts)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if (!$Package) { $Package = Join-Path $root 'bin' }
$destination = Join-Path ([IO.Path]::GetFullPath($Package)) 'desktop'
$env:DOTNET_CLI_HOME = Join-Path $root '.cache\desktop'
$env:DOTNET_CLI_TELEMETRY_OPTOUT = '1'
$env:DOTNET_NOLOGO = '1'
$env:NUGET_PACKAGES = Join-Path $root '.cache\nuget'
$env:GOCACHE = Join-Path $root '.cache\go-build'
Push-Location -LiteralPath $root
try {
  $project = Join-Path $PSScriptRoot 'LLMR.Desktop.csproj'
  if ($Restore -or !(Test-Path -LiteralPath (Join-Path $PSScriptRoot 'obj\project.assets.json'))) {
    dotnet restore $project --source 'https://api.nuget.org/v3/index.json'
    if ($LASTEXITCODE) { throw "Could not restore the Microsoft WebView2 SDK." }
  }
  dotnet publish $project -c Release --no-restore -o $destination
  if ($LASTEXITCODE) { throw "Desktop build failed." }
  go build -trimpath -o (Join-Path $destination 'llmr.exe') ./cmd/llmr
  if ($LASTEXITCODE) { throw "Gateway build failed." }
  $packageFolder = Join-Path $env:NUGET_PACKAGES 'microsoft.web.webview2\1.0.4370.26'
  foreach ($name in 'LICENSE.txt','NOTICE.txt') {
    Copy-Item -LiteralPath (Join-Path $packageFolder $name) -Destination (Join-Path $destination "WebView2-$name")
  }
  Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'PdfPig-LICENSE.txt') -Destination $destination
  if ($Shortcuts) { & "$PSScriptRoot\shortcuts.ps1" -Folder $destination }
} finally { Pop-Location }
