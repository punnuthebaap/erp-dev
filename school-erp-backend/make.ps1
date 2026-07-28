# PowerShell task runner — the Windows equivalent of the Makefile.
# Both drive the same commands; use whichever your shell supports.
#
#   .\make.ps1 help
#   .\make.ps1 keys
#   .\make.ps1 up
#
# If PowerShell refuses to run this, allow local scripts once per user:
#   Set-ExecutionPolicy -Scope CurrentUser RemoteSigned

param([Parameter(Position = 0)][string]$Target = 'help')

$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

function Invoke-Step($Description, [scriptblock]$Body) {
    Write-Host "==> $Description" -ForegroundColor Cyan
    & $Body
    if ($LASTEXITCODE -ne 0) { throw "$Description failed (exit $LASTEXITCODE)" }
}

switch ($Target.ToLower()) {
    'help' {
        Write-Host ""
        Write-Host "  setup             copy .env.example to .env, then generate keys"
        Write-Host "  keys              generate the RS256 keypair into ./secrets"
        Write-Host "  up / down         docker compose lifecycle"
        Write-Host "  logs              tail api + worker logs"
        Write-Host "  migrate-control   apply control-schema migrations"
        Write-Host "  migrate-tenants   apply tenant migrations to every school schema"
        Write-Host "  bootstrap         create the first platform admin (prompts)"
        Write-Host "  run / worker      run the api / asynq worker locally"
        Write-Host "  build / test / fmt / vet / tidy"
        Write-Host ""
    }

    'setup' {
        if (-not (Test-Path .env)) {
            Copy-Item .env.example .env
            Write-Host "created .env from .env.example" -ForegroundColor Green
        } else {
            Write-Host ".env already exists, leaving it alone" -ForegroundColor Yellow
        }
        Invoke-Step "generating JWT keys" { go run ./cmd/keygen }
        Write-Host ""
        Write-Host "next: .\make.ps1 up" -ForegroundColor Green
    }

    'keys'            { Invoke-Step "generating JWT keys" { go run ./cmd/keygen } }
    'up'              { Invoke-Step "docker compose up"   { docker compose up -d --build } }
    'down'            { Invoke-Step "docker compose down" { docker compose down } }
    'logs'            { docker compose logs -f api worker }
    'migrate-control' { Invoke-Step "migrating control schema" { go run ./cmd/migrate -target=control } }
    'migrate-tenants' { Invoke-Step "migrating tenant schemas" { go run ./cmd/migrate -target=tenants } }

    'bootstrap' {
        $email = Read-Host "platform admin email"
        $secure = Read-Host "password (min 12 chars)" -AsSecureString
        $plain = [Runtime.InteropServices.Marshal]::PtrToStringAuto(
            [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure))
        $name = Read-Host "display name"
        if ([string]::IsNullOrWhiteSpace($name)) { $name = 'Platform Admin' }
        go run ./cmd/bootstrap -email $email -password $plain -name $name
    }

    'run'    { go run ./cmd/api }
    'worker' { go run ./cmd/worker }

    'build' {
        Invoke-Step "building binaries" {
            go build -o bin/api.exe ./cmd/api
            go build -o bin/worker.exe ./cmd/worker
            go build -o bin/migrate.exe ./cmd/migrate
            go build -o bin/bootstrap.exe ./cmd/bootstrap
        }
    }

    'test' { go test ./... -count=1 }
    'fmt'  { go fmt ./... }
    'vet'  { go vet ./... }
    'tidy' { go mod tidy }

    default {
        Write-Host "unknown target '$Target'" -ForegroundColor Red
        Write-Host "run: .\make.ps1 help"
        exit 1
    }
}
