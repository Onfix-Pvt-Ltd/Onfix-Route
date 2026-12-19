function New-DocumentFixtures {
    Add-Type -AssemblyName System.IO.Compression,System.IO.Compression.FileSystem
    $base=Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) 'runs'
    $env:LLMR_FIXTURE=Join-Path $base ('team-files-'+[IO.Path]::GetRandomFileName())
    $docs=$env:LLMR_FIXTURE
    [void](New-Item -ItemType Directory -Path (Join-Path $docs 'Design') -Force)
    Set-Content -LiteralPath (Join-Path $docs 'Design\notes.md') -Value 'Folder marker' -Encoding Ascii
    Set-Content -LiteralPath (Join-Path $docs 'Design\.env') -Value 'do-not-send' -Encoding Ascii
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot '..\..\docs\screenshots\desktop-start.png') -Destination (Join-Path $docs 'screen.png')
    $zip=[IO.Compression.ZipFile]::Open((Join-Path $docs 'brief.docx'),[IO.Compression.ZipArchiveMode]::Create)
    $stream=[IO.StreamWriter]::new($zip.CreateEntry('word/document.xml').Open())
    $stream.Write('<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Word marker</w:t></w:r></w:p></w:body></w:document>')
    $stream.Dispose()
    $zip.Dispose()
    $pdf="%PDF-1.4`n"
    $content="BT /F1 14 Tf 20 100 Td (PDF marker) Tj ET`n"
    $xref="xref`n0 6`n0000000000 65535 f `n"
    $n=1
    foreach($obj in @('<< /Type /Catalog /Pages 2 0 R >>','<< /Type /Pages /Count 1 /Kids [3 0 R] >>','<< /Type /Page /Parent 2 0 R /MediaBox [0 0 220 220] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>','<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',"<< /Length $($content.Length) >>`nstream`n${content}endstream")){
        $xref+=$pdf.Length.ToString('D10')+" 00000 n `n"
        $pdf+="$n 0 obj`n$obj`nendobj`n"
        $n++
    }
    $pdf+=$xref+"trailer`n<< /Size 6 /Root 1 0 R >>`nstartxref`n"+$pdf.Length+"`n%%EOF`n"
    [IO.File]::WriteAllText((Join-Path $docs 'guide.pdf'),$pdf,[Text.Encoding]::ASCII)
}
function Send-SyntheticPaste($index,$operation) {
    Set-Content -LiteralPath (Join-Path $env:LLMR_HOME "paste-$index.txt") -Value $operation -Encoding Ascii
}
function Test-ComposerFiles {
    Send-SyntheticPaste 1 "screen"
    [void](Find-ID $main "PreviewFile0")
    if($Flow -eq "Discussion"){
        (Find-ID $main "Prompt").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue("Check the screenshot")
        Invoke-Button (Find-ID $main "Review")
        $blocked=Find-ID $main "ReviewSharing"
        if($blocked.Current.IsEnabled){throw "Missing caption sent to a text-only specialist"}
        Invoke-Button (Find-ID $main "BackToAttachments")
        if(Test-Path (Join-Path $env:LLMR_HOME "calls.txt")){throw "Preflight triggered inference"}
        (Find-ID $main "Prompt").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue("")
    }
    Invoke-Button (Find-ID $main "PreviewFile0")
    $preview=Find-Name $main "Attachment preview"
    (Find-ID $preview "ImageDescription").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue("Sample caption")
    Save-Window $preview "files-preview"
    Invoke-Button (Find-ID $preview "SaveDescription")
    Send-SyntheticPaste 2 "paths"
    $paths=Find-ID $main "FilePathAttach"
    Invoke-Button $paths
    [void](Find-ID $main "PreviewFile2")
    Send-SyntheticPaste 3 "folder"
    $folderView=Find-Name $main "Select files"
    $notes=Find-ID $folderView "SelectFile0"
    if($notes.Current.Name -ne "Design/notes.md"){throw "Folder selection exposed a protected file"}
    $notes.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()
    Save-Window $folderView "files-folder"
    Invoke-Button (Find-ID $folderView "AttachSelectedFiles")
    [void](Find-ID $main "PreviewFile3")
    Invoke-Button (Find-ID $main "ProjectMention")
    $result=Find-ID $main "MentionResult0"
    Save-Window $main "files-mention"
    Invoke-Button $result
    [void](Find-ID $main "PreviewFile4")
    if($Flow -eq "Discussion"){
        Invoke-Button (Find-ID $main "RemoveFile4")
        (Find-ID $main "Prompt").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).SetValue("")
        Invoke-Button (Find-ID $main "ProjectMention")
        Invoke-Button (Find-ID $main "MentionResult0")
        [void](Find-ID $main "PreviewFile4")
    }
    $draft=(Find-ID $main "Prompt").GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern)
    if($draft.Current.Value -notmatch 'fixture.txt'){throw "Missing file mention"}
    $extra=if($Flow -eq "Project"){" LocalVision"}else{""}
    $draft.SetValue("SmartServe reservation review VisionSample$extra @fixture.txt")
    Save-Window $main "files-composer"
    Invoke-Button (Find-ID $main "Review")
    $dialog=Find-ID $main "ReviewSharing"
    $localBox=Find-ID $main "ImageRecipient2"
    $selected=$localBox.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Current.ToggleState -eq 'On'
    if($selected -ne ($Flow -eq "Project") -or ($Flow -ne "Project" -and $localBox.Current.IsEnabled)){throw "Wrong local vision capability"}
    Save-Window (Find-Name $main "Image sharing") "files-sharing"
    Invoke-Button $dialog
}
