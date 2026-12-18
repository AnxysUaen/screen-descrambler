# Diagnostic test card: shows the obfuscated fixture at 1:1 on a white form
# so the detection/overlay pipeline can be exercised on a real desktop.
# The window closes itself after a few seconds.
#
# Run (from the project root):
#   powershell.exe -NoProfile -STA -ExecutionPolicy Bypass -File tools\testcard.ps1
param(
    [int]$Seconds = 15,
    [int]$X = 1150,
    [int]$Y = 600,
    # Show the 120x80 (half-size) thumbnail fixture instead of the 240x160
    # native-size image. Useful for exercising the scaled-image path.
    [switch]$Half
)
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class TestCardDpi {
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
}
"@
[TestCardDpi]::SetProcessDPIAware() | Out-Null

$root = Split-Path -Parent $PSScriptRoot
if ($Half) {
    $imgPath = Join-Path $root 'testdata\encrypted_half.png'
    $picW, $picH = 120, 80
} else {
    $imgPath = Join-Path $root 'testdata\encrypted.png'
    $picW, $picH = 240, 160
}

$form = New-Object System.Windows.Forms.Form
if ($Half) {
    # Keep the plain title so this mode exercises the screen-pixel fallback
    # (the 120x80 fixture simulates a reduced on-screen rendering, not a
    # native source file).
    $form.Text = 'ScreenDescrambler TestCard'
} else {
    # Put the full image path in the title like many image viewers do; the app
    # can then recover and verify the source file instead of decrypting screen
    # pixels.
    $form.Text = "$imgPath - ScreenDescrambler TestCard"
}
$form.StartPosition = 'Manual'
$form.Location = New-Object System.Drawing.Point($X, $Y)
$form.ClientSize = New-Object System.Drawing.Size(400, 300)
$form.BackColor = [System.Drawing.Color]::White
$form.FormBorderStyle = 'FixedSingle'
$form.TopMost = $true

$pic = New-Object System.Windows.Forms.PictureBox
$pic.Image = [System.Drawing.Image]::FromFile($imgPath)
$pic.Location = New-Object System.Drawing.Point(80, 70)
$pic.Size = New-Object System.Drawing.Size($picW, $picH)
$pic.SizeMode = 'Normal'
$pic.BackColor = [System.Drawing.Color]::White
$form.Controls.Add($pic)

$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = $Seconds * 1000
$timer.Add_Tick({ $timer.Stop(); $form.Close() })
$form.Add_Shown({ $timer.Start(); $form.Activate() })
[System.Windows.Forms.Application]::Run($form)
