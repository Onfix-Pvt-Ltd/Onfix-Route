param([string]$Package = ".cache\desktop",[switch]$Legacy,[switch]$Separate,[switch]$Mixed,[ValidateSet("Interactive","Discussion","Project")][string]$Flow="Interactive",[switch]$Attachments)
if($Attachments){$Mixed=$true; . "$PSScriptRoot\attachment-flow.ps1"}
if($Mixed -and ($Legacy -or $Separate)){throw "Choose Mixed by itself"}
if ($Legacy -and $Separate) {throw "Choose only one launch mode"}
$ErrorActionPreference="Stop"
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,System.Drawing
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class WindowCapture {
 [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr w,IntPtr context,uint flags);
 [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr w,uint msg,IntPtr wp,IntPtr lp);
}
'@
$folder = (Resolve-Path -LiteralPath $Package).Path
$env:LLMR_HOME=Join-Path $folder ("ui-test-"+[IO.Path]::GetRandomFileName())
[void](New-Item -ItemType Directory -Path $env:LLMR_HOME)
$env:LOCALAPPDATA = $env:LLMR_HOME
$profileHome=$env:LLMR_HOME
if ($Separate){$profileHome=Join-Path $profileHome "DesktopProfile"}
$runtime=$null
$desktop=$null
$shared=$null
$root=[Windows.Automation.AutomationElement]::RootElement
function Wait-UIElement([scriptblock]$find,[string]$name){
  for ($i=0;$i -lt 70;$i++){
    if($desktop.HasExited){throw "Desktop quit $($desktop.ExitCode) while waiting for $name"}
    $result=& $find
    if ($result){return $result}
    Start-Sleep -Milliseconds 175
  }
  throw "Did not find $name"
}
function Find-Control($parent,$property,$text){
  $where=[Windows.Automation.PropertyCondition]::new($property,$text)
  Wait-UIElement {$parent.FindFirst([Windows.Automation.TreeScope]::Descendants,$where)} $text
}
function Find-Name($parent,$text) {Find-Control $parent ([Windows.Automation.AutomationElement]::NameProperty) $text}
function Find-ID($parent,$text) {Find-Control $parent ([Windows.Automation.AutomationElement]::AutomationIdProperty) $text}
function Invoke-Button($button){
  [void](Wait-UIElement {$button.Current.IsEnabled} "enabled button")
  Write-Output ("UI step "+$button.Current.Name+" "+$button.Current.AutomationId)
  $button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
  Start-Sleep -Milliseconds 320
}
function Save-Window($window,$name){
  $r=$window.Current.BoundingRectangle
  $b=[Drawing.Bitmap]::new([int]$r.Width,[int]$r.Height)
  $g=[Drawing.Graphics]::FromImage($b)
  $dc=$g.GetHdc()
  try{[void][WindowCapture]::PrintWindow([intptr]$window.Current.NativeWindowHandle,$dc,2)}
  finally{$g.ReleaseHdc($dc);$g.Dispose()}
  $b.Save((Join-Path $folder ($name+'.png')),[Drawing.Imaging.ImageFormat]::Png)
  $b.Dispose()
}
try {
  if($Attachments){New-DocumentFixtures;$env:LLMR_TEST_VISION=$Flow}
  $runtime=Start-Process -FilePath node.exe -ArgumentList ('"'+$PSScriptRoot+'\runtime.cjs"') -WindowStyle Hidden -PassThru
  Start-Sleep -Milliseconds 650
  if($runtime.HasExited -or !(Test-Path (Join-Path $env:LLMR_HOME "runtime-ready"))){throw "Test requires a free loopback port 1234"}
  $env:CODEX_HOME=Join-Path $env:LLMR_HOME "codex"
  $env:CLAUDE_CONFIG_DIR=Join-Path $env:LLMR_HOME "claude"
  if($Mixed){
    $fixture=Join-Path $folder "fixture"
    $profileDir=New-Item -ItemType Directory -Path (Join-Path $env:LLMR_HOME "identity")
    $scratch=New-Item -ItemType Directory -Path (Join-Path $env:LLMR_HOME "scratch")
    foreach($name in "HOME","USERPROFILE","APPDATA","LOCALAPPDATA","ProgramFiles","ProgramFiles(x86)","ProgramW6432","ProgramData"){[Environment]::SetEnvironmentVariable($name,$profileDir.FullName)}
    foreach($name in "TMP","TEMP","TMPDIR"){[Environment]::SetEnvironmentVariable($name,$scratch.FullName)}
    foreach($name in "claude.exe","codex.exe"){if(!(Test-Path (Join-Path $fixture $name))){throw "Missing simulated tool"}}
    $env:Path=$fixture
  }
  if($Legacy){
    $si=[Diagnostics.ProcessStartInfo]::new((Join-Path $folder "llmr.exe"),"start -port 0")
    $si.UseShellExecute=$false
    $si.CreateNoWindow=$true
    $si.RedirectStandardOutput=$true
    $shared=[Diagnostics.Process]::Start($si)
    $shared.BeginOutputReadLine()
  }
  function Add-FixtureProject {
    $file=Join-Path $profileHome "control.json"
    for($i=0;$i -lt 30 -and !(Test-Path $file);$i++){Start-Sleep -Milliseconds 180}
    $control=Get-Content -LiteralPath $file -Raw | ConvertFrom-Json
    $origin="http://127.0.0.1:"+$control.port
    [void](Invoke-RestMethod -Uri "$origin/admin/login" -Method Post -ContentType 'application/json' -Body (@{token=$control.token}|ConvertTo-Json) -SessionVariable login)
    $project=New-Item -ItemType Directory -Path (Join-Path $env:LLMR_HOME "sample")
    if($Mixed){Set-Content -LiteralPath (Join-Path $project.FullName "fixture.txt") -Value "Test marker" -Encoding Ascii}
    [void](Invoke-RestMethod -Uri "$origin/admin/projects/open" -Headers @{Origin=$origin} -WebSession $login -Method Post -ContentType 'application/json' -Body (@{path=$project.FullName}|ConvertTo-Json))
  }
  if($Legacy){Add-FixtureProject}
  $launchOptions=@{}
  if ($Separate){$launchOptions.ArgumentList='--separate'}
  $program=if($Attachments){"harness\Attachments.exe"}else{"desktop\LLMR Desktop.exe"}
  $desktop=Start-Process -FilePath (Join-Path $folder $program) -WorkingDirectory $folder -WindowStyle Hidden -PassThru @launchOptions
  [void](Wait-UIElement {$desktop.Refresh(); $desktop.MainWindowHandle -ne 0} "desktop window")
  $main=[Windows.Automation.AutomationElement]::FromHandle($desktop.MainWindowHandle)
  $connection=Find-ID $main "Connection"
  [void](Wait-UIElement {$connection.Current.Name -notmatch "Starting"} "connection")
  Write-Output $connection.Current.Name
  if ($connection.Current.Name -notlike "Local only*"){throw (Find-ID $main "AlertText").Current.Name}
  Save-Window $main "start"
  if(!$Legacy){Add-FixtureProject}
  if($Legacy){
    $choice=Find-ID $main "Project"
    $choice.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern).Expand()
    Start-Sleep -Milliseconds 300
    $item=Find-Control $choice ([Windows.Automation.AutomationElement]::ControlTypeProperty) ([Windows.Automation.ControlType]::ListItem)
    $item.GetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern).Select()
    $choice.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern).Collapse()
  }
  Invoke-Button (Find-ID $main "Add")
  $choose=Find-Name $main "Choose models"
  Invoke-Button (Find-Name $choose "Discover LM Studio")
  $row=Find-Name $choose "atlas-local"
  $list=$choose.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty,[Windows.Automation.ControlType]::CheckBox))
  if ($list.Count -ne 3){throw "Catalog mismatch"}
  foreach($check in $list){$check.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle();if($Mixed){break}}
  Save-Window $choose "choose"
  Invoke-Button (Find-Name $choose "Use models")
  if($Mixed){
    Invoke-Button (Find-ID $main "PairSetup")
    $setup=Find-Name $main "Subscription team"
    $workflow=$setup.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty,[Windows.Automation.ControlType]::ComboBox)) | Where-Object {$_.Current.Name -eq "Workflow"} | Select-Object -First 1
    $expand=$workflow.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern)
    $items=[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty,[Windows.Automation.ControlType]::ListItem)
    $wanted=if($Flow -eq "Discussion"){"Discuss *"}else{"Build & review *"}
    $choice=Wait-UIElement {
      if($expand.Current.ExpandCollapseState -eq 'Collapsed'){$expand.Expand()}
      $workflow.FindAll([Windows.Automation.TreeScope]::Descendants,$items) | Where-Object {$_.Current.Name -like $wanted} | Select-Object -First 1
    } "workflow $wanted"
    $choice.GetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern).Select()
    $expand.Collapse()
    $toggles=@("Turn off Local only for the whole gateway when I save")
    if($Flow -eq "Interactive"){$toggles+="Open interactive native tools in this chat"}else{$toggles+="Pause before sharing each report"}
    if($Flow -ne "Discussion"){$toggles+="Let local specialists list folders and read files"}
    foreach($name in $toggles){
      (Find-Name $setup $name).GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()
    }
    Start-Sleep -Milliseconds 600
    Save-Window $setup "mixed-setup-$Flow"
    Invoke-Button (Find-Name $setup "Use team")
    if($Attachments){Test-ComposerFiles}else{
      (Find-ID $main "Prompt").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue("SmartServe reservation review")
      Invoke-Button (Find-ID $main "Review")
    }
    $review=Find-Name $main "Review team task"
    Save-Window $review "mixed-review-$Flow"
    if($Attachments){Save-Window $review "files-review"}
    if(Test-Path (Join-Path $env:LLMR_HOME "calls.txt")){throw "Task sent before consent"}
    (Find-Name $review "I checked paid usage and trust these tools").GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()
    Invoke-Button (Find-Name $review "Start team")
    $progress=Find-ID $main "ProgressText"
    if($Flow -eq "Interactive"){foreach($turn in 1,2,3){
      [void](Wait-UIElement {$progress.Current.Name -match "Paused|incomplete"} "handoff $turn")
      if($progress.Current.Name -match "incomplete"){throw "Failed turn $turn"}
      if($turn -eq 2){Save-Window $main "mixed-pause"}
      Invoke-Button (Find-ID $main "ContinueTurn")
    }}
    [void](Wait-UIElement {$progress.Current.Name -match "approved|incomplete|^Complete"} "team result")
    if($progress.Current.Name -notmatch "(approved|^Complete).*4 turns"){throw "Missing approved result"}
    $log=@(Get-Content -LiteralPath (Join-Path $env:LLMR_HOME "calls.txt"))
    Write-Output $progress.Current.Name
    if($Flow -eq "Discussion"){
      if($log.Count -ne 1 -or $log[0] -ne "Orchid" -or (Test-Path (Join-Path $env:LLMR_HOME "sample\demo.txt"))){throw "Text-only handoff failed"}
      Save-Window $main "mixed-discuss"
    }else{
    if($log.Count -ne 2 -or $log[1] -ne "Orchid" -or !(Test-Path (Join-Path $env:LLMR_HOME "sample\demo.txt"))){throw "Incomplete handoff or edit"}
    Save-Window $main "phase20"
    Invoke-Button (Find-Name $main "View changes")
    [void](Find-Name $main "demo.txt")
    Write-Output "Mixed team edit found in the project"
    }
  }else{
  Invoke-Button (Find-ID $main "FirstAction")
  Invoke-Button (Find-ID $main "Review")
  $review=Find-Name $main "Review task"
  Save-Window $review "review"
  if(Test-Path (Join-Path $env:LLMR_HOME "calls.txt")){throw "Request before approval"}
  Invoke-Button (Find-Name $review "Start task")
  $progress=Find-ID $main "ProgressText"
  [void](Wait-UIElement {$progress.Current.Name -match "Complete.*4 calls"} "four-call final response")
  $log=Get-Content -LiteralPath (Join-Path $env:LLMR_HOME "calls.txt")
  if($log.Count -ne 4 -or $log[-1] -ne "Verified all three handoffs."){throw "Missing handoff"}
  Write-Output $progress.Current.Name
  Save-Window $main "answer"
  Invoke-Button (Find-ID $main "HelpTab")
  [void](Find-Name $main "Working with multiple agents")
  Invoke-Button (Find-ID $main "WorkTab")
  [void](Find-Name $main "Chat")
  Write-Output "Workspace loaded in native window"
  Invoke-Button (Find-ID $main "TeamTab")
  if(!$Legacy) {
    Invoke-Button (Find-Name $main "Draft for Native agents")
    [void](Find-Name $main "Only the selected Team chat answer is here. Check it before sharing. Shorten to 2,000 characters if needed.")
    Write-Output "Desktop handoff reached the editable native agents draft"
    Invoke-Button (Find-ID $main "TeamTab")
    Invoke-Button (Find-Name $main "Continue in editor")
    Invoke-Button (Find-Name $main "Open team draft")
    $task=Find-ID $main "studio-prompt"
    foreach($member in "atlas-local","birch-local","cedar-local"){[void](Find-Name $main $member)}
    if($task.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).Current.Value -ne $log[-1]){throw "Unexpected editor draft"}
    if((Get-Content -LiteralPath (Join-Path $env:LLMR_HOME "calls.txt")).Count -ne 4){throw "Handoff triggered inference"}
    Write-Output "Project team received the selected answer as a draft without another model call"
    Save-Window $main "handoff"
    Invoke-Button (Find-ID $main "TeamTab")
    $routing=Find-ID $main "Strategy"
    $routing.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern).Expand()
    Start-Sleep -Milliseconds 250
    $routes=$routing.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ControlTypeProperty,[Windows.Automation.ControlType]::ListItem))
    $routes[1].GetCurrentPattern([Windows.Automation.SelectionItemPattern]::Pattern).Select()
    $routing.GetCurrentPattern([Windows.Automation.ExpandCollapsePattern]::Pattern).Collapse()
    $history=Find-ID $main "History"
    if ($history.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Current.ToggleState -ne "Off") {throw "History was shared by default"}
    $history.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()
    function Test-AutoTurn($question,$answer) {
      $field=Find-ID $main "Prompt"
      $field.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue($question)
      Invoke-Button (Find-ID $main "Review")
      $review=Find-Name $main "Review task"
      Invoke-Button (Find-Name $review "Start task")
      [void](Wait-UIElement {$progress.Current.Name -match "Complete.*1 call"} "Auto complete")
      $calls=Get-Content -LiteralPath (Join-Path $env:LLMR_HOME "calls.txt")
      if($calls[-1] -ne $answer){throw "Unexpected Auto context"}
    }
    Test-AutoTurn "SmartServe follow-up" "Confirmed prior answer."
    Invoke-Button (Find-Name $main "+ New")
    Test-AutoTurn "SmartServe new conversation" "Confirmed separate conversation."
    Write-Output "Auto, explicit history and conversation isolation passed"
  }
  }
  $desktop.CloseMainWindow() | Out-Null
  $dialog=Find-Name $main "Close LLMR Desktop?"
  $yes=Find-Name $dialog "Yes"
  if ($yes.Current.ProcessId -ne $desktop.Id -or $yes.Current.AutomationId -ne "6") { throw "Wrong test window" }
  [void][WindowCapture]::PostMessage([intptr]$yes.Current.NativeWindowHandle,0xf5,[intptr]::Zero,[intptr]::Zero)
  if(!$desktop.WaitForExit(10000)){throw "App did not close"}
  if(!$Legacy -and (Test-Path (Join-Path $profileHome "control.json"))){throw "Owned service did not shut down"}
  if($Legacy -and $shared.HasExited){throw "Shared service was stopped"}
  Write-Output "Clean shutdown"
} catch {
  if ($desktop -and !$desktop.HasExited -and $main){
    Save-Window $main "error"
    $errors=$main.FindAll([Windows.Automation.TreeScope]::Descendants,[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::AutomationIdProperty,"AlertText"))
    foreach($errorLabel in $errors){Write-Output $errorLabel.Current.Name}
  }
  throw
} finally {
  foreach($p in $desktop,$runtime,$shared){if($p -and !$p.HasExited){Stop-Process -InputObject $p -Force}}
}
