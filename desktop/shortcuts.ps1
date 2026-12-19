param([string]$Folder)
$ErrorActionPreference = "Stop"
if (!$Folder) { $Folder = Join-Path (Split-Path -Parent $PSScriptRoot) 'bin\desktop' }
$exe = (Resolve-Path -LiteralPath (Join-Path $Folder 'LLMR Desktop.exe')).Path
$shell = New-Object -ComObject WScript.Shell
foreach ($place in 'Desktop','Programs') {
  $path = Join-Path ([Environment]::GetFolderPath($place)) 'LLMR Desktop.lnk'
  $link = $shell.CreateShortcut($path)
  if ((Test-Path -LiteralPath $path) -and $link.TargetPath -ne $exe) { throw 'A shortcut with a different target already exists.' }
  $link.TargetPath = $exe
  $link.Arguments = ''
  $link.WorkingDirectory = (Split-Path -Parent $exe)
  $link.Description = 'Local and hosted teams, projects and coding agents'
  $link.IconLocation = "$exe,0"
  $link.Save()
  if ($shell.CreateShortcut($path).TargetPath -ne $exe) {throw 'Shortcut verification failed.'}
  Write-Output "Verified $path"
}
