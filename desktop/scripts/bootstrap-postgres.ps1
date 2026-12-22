#Requires -Version 5.1
<#
.SYNOPSIS
    Bootstraps local PostgreSQL 17 for Offline Windows installations of CA Compliance App.
.DESCRIPTION
    Creates the ca_app role and ca_compliance database (idempotently), enables pg_trgm,
    generates a local AES-256 vault key if missing, and runs ca-migrate.exe.
#>
param(
    [string]$PgBinDir = "C:\Program Files\PostgreSQL\17\bin",
    [string]$DataDir = "$env:ProgramData\CAComplianceApp\pgdata",
    [string]$DbPassword = "ca_local_change_me",
    [string]$MigrateExe = ".\ca-migrate.exe"
)

$ErrorActionPreference = "Stop"

$psql = Join-Path $PgBinDir "psql.exe"
$initdb = Join-Path $PgBinDir "initdb.exe"
$pgctl = Join-Path $PgBinDir "pg_ctl.exe"

if (-not (Test-Path $psql)) {
    throw "PostgreSQL 17 binaries not found at $PgBinDir. Install PostgreSQL 17 first."
}

if (-not (Test-Path (Join-Path $DataDir "PG_VERSION"))) {
    Write-Host "Initializing local PostgreSQL 17 cluster in $DataDir ..."
    New-Item -ItemType Directory -Force -Path $DataDir | Out-Null
    & $initdb -D $DataDir -U postgres --encoding=UTF8 --locale=C
}

Write-Host "Ensuring local PostgreSQL cluster is running..."
& $pgctl -D $DataDir status 2>$null
if ($LASTEXITCODE -ne 0) {
    & $pgctl -D $DataDir -l (Join-Path $DataDir "postgres.log") start
    Start-Sleep -Seconds 2
}

Write-Host "Creating ca_app role and ca_compliance database (idempotent)..."
& $psql -U postgres -d postgres -c "DO \$\$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ca_app') THEN CREATE ROLE ca_app LOGIN PASSWORD '$DbPassword'; END IF; END \$\$;"
& $psql -U postgres -d postgres -tc "SELECT 1 FROM pg_database WHERE datname = 'ca_compliance'" | Select-String -Quiet "1"
if (-not $?) {
    & $psql -U postgres -d postgres -c "CREATE DATABASE ca_compliance OWNER ca_app;"
}
& $psql -U postgres -d ca_compliance -c "CREATE EXTENSION IF NOT EXISTS pg_trgm;"

$env:DATABASE_URL = "postgres://ca_app:$DbPassword@127.0.0.1:5432/ca_compliance?sslmode=disable"
if (Test-Path $MigrateExe) {
    Write-Host "Running goose + River database migrations..."
    & $MigrateExe
}

Write-Host "Local PostgreSQL 17 bootstrap complete."
