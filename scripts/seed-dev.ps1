#Requires -Version 5.1
$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $PSScriptRoot
Push-Location (Join-Path $RootDir "platform-ops\server")
try {
    & go run ./cmd/seed-dev @args
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
