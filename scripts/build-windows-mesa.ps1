# Package the pinned x64 Mesa fallback with an already-built Windows GUI.
param(
    [Parameter(Mandatory)][string]$NativeExe,
    [Parameter(Mandatory)][ValidatePattern('^[A-Za-z0-9][A-Za-z0-9.+-]*$')][string]$Version,
    [string]$SevenZip = '7z'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$mesaVersion = '26.3.1'
$mesaUrl = "https://github.com/pal1000/mesa-dist-win/releases/download/$mesaVersion/mesa3d-$mesaVersion-release-msvc.7z"
$mesaHash = '64e84cf13d67dd354640bf443ed0445e6a83afd06a5729f0750b3744d633b3f1'
$mesaSource = "https://archive.mesa3d.org/mesa-$mesaVersion.tar.xz"
$mesaSourceHash = '4e4e438eac7b840a9383988cbb7c08dad8041da544b9319fc26d319fa7348961'
$name = 'goclip-windows-amd64-mesa'
$dlls = @('opengl32.dll', 'libgallium_wgl.dll')
$repo = Split-Path $PSScriptRoot -Parent
$NativeExe = (Resolve-Path -LiteralPath $NativeExe).Path
$dist = Split-Path $NativeExe -Parent
$payload = Join-Path $repo 'cmd/goclip-mesa/payload'

function Get-VerifiedFile($Url, $Path, $Hash) {
    Invoke-WebRequest -Uri $Url -OutFile $Path
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Hash) {
        throw "SHA-256 mismatch for $Url"
    }
}

$scratch = (New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) "goclip-mesa-$([guid]::NewGuid())")).FullName
$payloadCreated = $false
$originalGoOS, $originalGoArch, $originalCgo = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $repo
try {
    New-Item -ItemType Directory -Path $payload | Out-Null
    $payloadCreated = $true
    $notices = (New-Item -ItemType Directory -Path (Join-Path $payload 'third-party-notices')).FullName

    $archive = Join-Path $scratch 'mesa.7z'
    Get-VerifiedFile $mesaUrl $archive $mesaHash
    $dllPaths = $dlls | ForEach-Object { "x64/$_" }
    & $SevenZip x $archive "-o$scratch" -y @dllPaths
    Copy-Item -LiteralPath $NativeExe -Destination (Join-Path $payload 'goclip-windows-amd64.exe')
    foreach ($dll in $dlls) {
        Copy-Item -LiteralPath (Join-Path $scratch "x64/$dll") -Destination $payload
    }

    $sourceArchive = Join-Path $scratch 'mesa-source.tar.xz'
    $sourceDir = "mesa-$mesaVersion"
    Get-VerifiedFile $mesaSource $sourceArchive $mesaSourceHash
    & tar -xf $sourceArchive -C $scratch "$sourceDir/licenses" "$sourceDir/docs/license.rst"
    Copy-Item -LiteralPath (Join-Path $scratch "$sourceDir/licenses") -Destination (Join-Path $notices 'Mesa-licenses') -Recurse
    Copy-Item -LiteralPath (Join-Path $scratch "$sourceDir/docs/license.rst") -Destination (Join-Path $notices 'Mesa-license.rst')
    Get-VerifiedFile "https://raw.githubusercontent.com/pal1000/mesa-dist-win/$mesaVersion/LICENSE" `
        (Join-Path $notices 'mesa-dist-win.txt') '9cd0121dc070f0ac65c1fc266bee74bdbbc22cea4210ae72ae0c1f076448d4cc'
    Get-VerifiedFile 'https://raw.githubusercontent.com/llvm/llvm-project/5b10d2d74929eae78912771222c9855af97496f4/llvm/LICENSE.TXT' `
        (Join-Path $notices 'LLVM.txt') '8d85c1057d742e597985c7d4e6320b015a9139385cff4cbae06ffc0ebe89afee'
    Get-VerifiedFile 'https://raw.githubusercontent.com/KhronosGroup/SPIRV-Tools/v2026.4/LICENSE' `
        (Join-Path $notices 'SPIRV-Tools.txt') 'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30'
    Get-VerifiedFile 'https://raw.githubusercontent.com/KhronosGroup/SPIRV-Headers/496543121ce6419f23d6fa5d7194ba66c36212d2/LICENSE' `
        (Join-Path $notices 'SPIRV-Headers.txt') 'ea43b1de38a6f90c488800d66dec1ed671e68cda530266bc96951fb5b6307613'
    Get-VerifiedFile 'https://raw.githubusercontent.com/madler/zlib/v1.3.2/LICENSE' `
        (Join-Path $notices 'zlib.txt') 'e32ff4e00d9d94930537635291da39e7e612703334bf6fde8c7f1686fe8a45a2'
    Get-VerifiedFile 'https://raw.githubusercontent.com/facebook/zstd/v1.5.7/LICENSE' `
        (Join-Path $notices 'zstd.txt') '7055266497633c9025b777c78eb7235af13922117480ed5c674677adc381c9d8'
    Get-VerifiedFile 'https://raw.githubusercontent.com/microsoft/DirectX-Headers/v1.620.2/LICENSE' `
        (Join-Path $notices 'DirectX-Headers.txt') '903df5512f7d02609fed0c780a9b704f5a3eeb6e4d84ebe42a29845c81899a3c'
    @"
goclip $Version - Windows Mesa fallback
Mesa binaries: $mesaUrl
Archive SHA-256: $mesaHash
Mesa source: $mesaSource
Distribution build information: https://github.com/pal1000/mesa-dist-win/blob/$mesaVersion/buildinfo/msvc.txt
LLVM source: https://github.com/llvm/llvm-project/tree/5b10d2d74929eae78912771222c9855af97496f4
"@ | Set-Content -LiteralPath (Join-Path $notices 'sources.txt') -Encoding utf8

    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -mod=readonly -tags mesa -trimpath "-ldflags=-H=windowsgui -s -w -X main.version=$Version" `
        -o (Join-Path $dist "$name.exe") ./cmd/goclip-mesa

    Compress-Archive -LiteralPath $notices -DestinationPath (Join-Path $dist "$name-notices.zip") -Force
    $components = @(
        @{
            type = 'library'
            name = 'Mesa'
            version = $mesaVersion
            'bom-ref' = 'mesa'
            externalReferences = @(
                @{ type = 'distribution'; url = $mesaUrl; hashes = @(@{ alg = 'SHA-256'; content = $mesaHash }) }
                @{ type = 'vcs'; url = 'https://gitlab.freedesktop.org/mesa/mesa' }
            )
        }
        @{ type = 'library'; name = 'LLVM'; version = '23.1.6'; 'bom-ref' = 'llvm' }
    )
    $components += foreach ($dll in $dlls) {
        @{
            type = 'file'
            name = $dll
            hashes = @(@{
                alg = 'SHA-256'
                content = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $payload $dll)).Hash.ToLowerInvariant()
            })
        }
    }
    @{
        bomFormat = 'CycloneDX'
        specVersion = '1.6'
        version = 1
        metadata = @{ component = @{ type = 'application'; name = $name; version = $Version; 'bom-ref' = $name } }
        components = $components
        dependencies = @(
            @{ ref = $name; dependsOn = @('mesa') }
            @{ ref = 'mesa'; dependsOn = @('llvm') }
        )
    } | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath (Join-Path $dist "$name.cdx.json") -Encoding utf8
}
finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $originalGoOS, $originalGoArch, $originalCgo
    Pop-Location
    if ($payloadCreated) {
        Remove-Item -LiteralPath $payload -Recurse -Force
    }
    Remove-Item -LiteralPath $scratch -Recurse -Force
}
