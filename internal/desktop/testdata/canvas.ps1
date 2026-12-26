# A window to draw in, as any drawing program is: it says each line when the button goes up.
param([string]$log)
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
Add-Type 'using System.Runtime.InteropServices; public class D { [DllImport("user32.dll")] public static extern bool SetProcessDPIAware(); }'
[void][D]::SetProcessDPIAware()
$script:out = New-Object IO.StreamWriter($log)
$script:out.AutoFlush = $true
$script:line = $null
$f = New-Object Windows.Forms.Form
$f.Text = 'swoop canvas'; $f.StartPosition = 'Manual'; $f.AutoScaleMode = 'None'; $f.TopMost = $true
$f.Location = New-Object Drawing.Point(60, 40); $f.Size = New-Object Drawing.Size(700, 600)
$f.BackColor = [Drawing.Color]::White
$f.Add_MouseDown({ $script:line = New-Object Collections.ArrayList; [void]$script:line.Add("$($_.X),$($_.Y)") })
$f.Add_MouseMove({ if ($script:line -ne $null) { [void]$script:line.Add("$($_.X),$($_.Y)") } })
$f.Add_MouseUp({ $script:out.WriteLine('line ' + ($script:line -join ' ')); $script:line = $null })
$f.Add_Shown({ $f.Activate(); $p = $f.PointToScreen((New-Object Drawing.Point(0, 0))); $script:out.WriteLine("ready $($p.X) $($p.Y)") })
[Windows.Forms.Application]::Run($f)
