# A window with a text box and a button in fixed places, which logs what reaches it.
param([string]$log)
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type 'using System.Runtime.InteropServices; public class D { [DllImport("user32.dll")] public static extern bool SetProcessDPIAware(); }'
[void][D]::SetProcessDPIAware()
$out = New-Object IO.StreamWriter($log, $false, (New-Object Text.UTF8Encoding($false)))
$out.AutoFlush = $true
$script:out = $out
function Say($s) { $script:out.WriteLine($s) }
$f = New-Object Windows.Forms.Form
$f.Text = 'swoop target'; $f.StartPosition = 'Manual'; $f.AutoScaleMode = 'None'
$f.Location = New-Object Drawing.Point(100, 80); $f.Size = New-Object Drawing.Size(600, 400)
$f.BackColor = [Drawing.Color]::FromArgb(10, 200, 30)
$t = New-Object Windows.Forms.TextBox
$t.Multiline = $true; $t.AcceptsTab = $true; $t.Location = New-Object Drawing.Point(50, 50); $t.Size = New-Object Drawing.Size(300, 100)
$b = New-Object Windows.Forms.Button
$b.Text = 'Submit'; $b.Location = New-Object Drawing.Point(50, 200); $b.Size = New-Object Drawing.Size(120, 40)
$b.Add_Click({ Say ("submit " + ($t.Text -replace "`r`n", '|')) })
$f.Add_MouseWheel({ Say ("wheel " + $_.Delta) })
$f.Add_MouseDown({ Say ("down " + $_.Button + " " + $_.X + " " + $_.Y) })
$f.Add_FormClosed({ Say 'closed' })
$f.Add_Shown({ $f.Activate(); $p = $f.PointToScreen((New-Object Drawing.Point(0, 0))); Say ("ready " + $p.X + " " + $p.Y) })
$f.Controls.Add($t); $f.Controls.Add($b)
[Windows.Forms.Application]::Run($f)
