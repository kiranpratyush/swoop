# Installs swoop for the current user, or updates it, and walks through its setup:
#   irm https://raw.githubusercontent.com/kiranpratyush/swoop/main/install.ps1 | iex
# Remove it by deleting %LOCALAPPDATA%\Programs\swoop and %LOCALAPPDATA%\swoop.
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  $from = 'https://github.com/kiranpratyush/swoop/releases/latest/download'
  if ($env:SWOOP_FROM) { $from = $env:SWOOP_FROM } # another place, for tests
  $file = 'swoop-windows-x86_64.zip'
  $app = Join-Path $env:LOCALAPPDATA 'Programs\swoop'
  if (-not [Environment]::Is64BitOperatingSystem) { throw 'swoop needs 64-bit Windows' }
  $tmp = Join-Path $env:TEMP ('swoop-' + [guid]::NewGuid())
  New-Item -ItemType Directory $tmp | Out-Null
  try {
    Write-Host 'Downloading swoop...'
    Invoke-WebRequest "$from/$file" -OutFile "$tmp\$file" -UseBasicParsing
    Invoke-WebRequest "$from/SHA256SUMS" -OutFile "$tmp\sums" -UseBasicParsing
    $line = Get-Content "$tmp\sums" | Where-Object { $_ -like "*$file" }
    if (-not $line -or (Get-FileHash "$tmp\$file" -Algorithm SHA256).Hash -ne ($line -split '\s+')[0]) { throw 'the download is damaged; please try again' }
    if (Get-Process swoop -ErrorAction SilentlyContinue) { throw 'swoop is running; stop it first' }
    if (Test-Path $app) { Remove-Item $app -Recurse -Force }
    Expand-Archive "$tmp\$file" $app
  } finally { Remove-Item $tmp -Recurse -Force }
  $path = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (($path -split ';') -notcontains $app) {
    [Environment]::SetEnvironmentVariable('Path', ("$path".TrimEnd(';') + ";$app").TrimStart(';'), 'User')
    Write-Host 'Open a new terminal afterwards to start it as swoop.'
  }
  $env:Path = "$app;$env:Path"
  & "$app\swoop.exe" setup
}
