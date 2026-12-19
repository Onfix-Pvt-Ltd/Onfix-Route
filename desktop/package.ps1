param(
    [Parameter(Mandatory=$true)][string]$Version,
    [string]$OutputDirectory
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw 'Use a release version such as 0.1.0.' }
if (!$OutputDirectory) { $OutputDirectory = Join-Path $root "bin\release-$Version" }
$out = [IO.Path]::GetFullPath($OutputDirectory)
$staging = Join-Path $root ".cache\publish-$Version"
$source = Join-Path $staging 'desktop'
$zip = Join-Path $out "LLMR-Desktop-$Version-win-x64.zip"
$guide = Join-Path $out 'LLMR-Desktop-Guide.pdf'
if (Test-Path -LiteralPath $out) { throw 'Choose a fresh release output directory.' }

& (Join-Path $PSScriptRoot 'build.ps1') -Package $staging
$cli = Join-Path $source 'llmr.exe'
$cliVersion = & $cli --version
if ($LASTEXITCODE -or $cliVersion -ne "LLMR $Version") { throw 'Gateway version mismatch.' }
foreach ($binary in 'LLMR Desktop.exe','LLMR Desktop.dll') {
    $meta = [Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $source $binary))
    if ($meta.FileVersion -ne "$Version.0") { throw "File version mismatch for $binary." }
}

# Bundle only redistributable application files. WebView profiles, symbols,
# local accounts and test fixtures must stay out of the download.
$files = @(
    'LLMR Desktop.deps.json', 'LLMR Desktop.dll', 'LLMR Desktop.exe',
    'LLMR Desktop.runtimeconfig.json', 'llmr.exe', 'Microsoft.Web.WebView2.Core.dll',
    'Microsoft.Web.WebView2.WinForms.dll', 'Microsoft.Web.WebView2.Wpf.dll',
    'WebView2-LICENSE.txt', 'WebView2-NOTICE.txt', 'WebView2Loader.dll',
    'runtimes\win-x64\native\WebView2Loader.dll', 'UglyToad.PdfPig.Core.dll',
    'UglyToad.PdfPig.dll', 'UglyToad.PdfPig.DocumentLayoutAnalysis.dll',
    'UglyToad.PdfPig.Fonts.dll', 'UglyToad.PdfPig.Package.dll',
    'UglyToad.PdfPig.Tokenization.dll', 'UglyToad.PdfPig.Tokens.dll',
    'PdfPig-LICENSE.txt'
)
Add-Type -AssemblyName System.IO.Compression, System.IO.Compression.FileSystem
[void][IO.Directory]::CreateDirectory($out)
Copy-Item -LiteralPath (Join-Path $root 'docs\LLMR-Desktop-Guide.pdf') -Destination $guide
$inputs = [ordered]@{}
foreach ($name in $files) {
    $inputs['LLMR Desktop/' + $name.Replace('\','/')] = Join-Path $source $name
}
$inputs['LLMR Desktop/LLMR-Desktop-Guide.pdf'] = $guide
$archive = [IO.Compression.ZipFile]::Open($zip, [IO.Compression.ZipArchiveMode]::Create)
try {
    foreach ($item in $inputs.GetEnumerator()) {
        [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $item.Value, $item.Key)
    }
} finally { $archive.Dispose() }
$archive = [IO.Compression.ZipFile]::OpenRead($zip)
try {
    if ($archive.Entries.Count -ne $inputs.Count) { throw 'Unexpected package entries.' }
    foreach ($item in $inputs.GetEnumerator()) {
        $stream = $archive.GetEntry($item.Key).Open()
        try {
            if ((Get-FileHash -InputStream $stream).Hash -ne (Get-FileHash -LiteralPath $item.Value).Hash) {
                throw "Verification failed for $($item.Key)."
            }
        } finally { $stream.Dispose() }
    }
} finally { $archive.Dispose() }
$sums = foreach ($asset in $zip, $guide) {
    (Get-FileHash -LiteralPath $asset -Algorithm SHA256).Hash.ToLowerInvariant() + '  ' + [IO.Path]::GetFileName($asset)
}
[IO.File]::WriteAllText((Join-Path $out 'SHA256SUMS.txt'), ($sums -join [char]10) + [char]10, [Text.Encoding]::ASCII)
Write-Output "Verified $($inputs.Count) files in $zip"
Write-Output $sums
