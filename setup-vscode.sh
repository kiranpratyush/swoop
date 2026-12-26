#!/bin/bash
# Packs the bridge extension and installs it into VS Code. Undo: code --uninstall-extension local.swoop-bridge
set -euo pipefail
cd "$(dirname "$0")/vscode"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
python3 -I - "$tmp/swoop-bridge.vsix" <<'PY'
import json, sys, zipfile
p = json.load(open("package.json"))
manifest = f'''<?xml version="1.0" encoding="utf-8"?>
<PackageManifest Version="2.0.0" xmlns="http://schemas.microsoft.com/developer/vsx-schema/2011">
<Metadata><Identity Language="en-US" Id="{p["name"]}" Version="{p["version"]}" Publisher="{p["publisher"]}"/>
<DisplayName>{p["displayName"]}</DisplayName><Description>{p["description"]}</Description>
<Properties><Property Id="Microsoft.VisualStudio.Code.Engine" Value="{p["engines"]["vscode"]}"/></Properties></Metadata>
<Installation><InstallationTarget Id="Microsoft.VisualStudio.Code"/></Installation><Dependencies/>
<Assets><Asset Type="Microsoft.VisualStudio.Code.Manifest" Path="extension/package.json" Addressable="true"/></Assets></PackageManifest>'''
types = '''<?xml version="1.0" encoding="utf-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension=".json" ContentType="application/json"/><Default Extension=".js" ContentType="application/javascript"/>
<Default Extension=".vsixmanifest" ContentType="text/xml"/></Types>'''
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as z:
    z.writestr("extension.vsixmanifest", manifest)
    z.writestr("[Content_Types].xml", types)
    for f in ("package.json", "extension.js", "dictate.js"):
        z.write(f, "extension/" + f)
PY
code "$@" --install-extension "$tmp/swoop-bridge.vsix" --force
