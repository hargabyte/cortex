# Run against a disposable indexed copy of cmd/ and internal/ at 82c21ef.
# Only reads the fixture. The original implementation of scan lived in cmd.
param(
    [Parameter(Mandatory)][string] $Binary,
    [Parameter(Mandatory)][string] $Project
)

$ErrorActionPreference = 'Stop'
$Binary = (Resolve-Path -LiteralPath $Binary).Path
$cases = @(
    ,@('fix session recovery', 'internal/cmd/session.go')
    ,@('fix scan metadata', 'internal/store/db.go')
    ,@('improve full text search', 'internal/store/fts.go')
    ,@('refactor ParseLanguageFlag', 'internal/cmd/scan.go')
    ,@('fix git branch detection', 'internal/cmd/scan.go')
    ,@('fix broken dependencies', 'internal/diff/inlinedrift.go')
    ,@('update scan overview', 'internal/cmd/scan.go')
    ,@('improve call graph extraction', 'internal/extract/callgraph.go')
    ,@('find related tests', 'internal/context/target.go')
    ,@('fix token budget', 'internal/context/smart.go')
    ,@('change automatic excludes', 'internal/exclude/autoexclude.go')
    ,@('fix project root', 'internal/config/config.go')
    ,@('change tool schema', 'internal/mcp/server.go')
    ,@('improve hybrid scoring', 'internal/context/smart.go')
    ,@('fix semantic search', 'internal/cmd/find.go')
    ,@('update coverage import', 'internal/cmd/coverage.go')
    ,@('refactor LoadConfig', 'internal/config/config.go')
    ,@('fix dependency storage', 'internal/store/deps.go')
    ,@('change GenerateEntityID', 'internal/extract/entity.go')
    ,@('fix change detection', 'internal/diff/scan.go')
)
Push-Location -LiteralPath $Project
try {
    $results = foreach ($case in $cases) {
        $task, $expected = $case
        $clock = [Diagnostics.Stopwatch]::StartNew()
        $json = & $Binary $task --budget=1200 --format=json
        $clock.Stop()
        if ($LASTEXITCODE) {throw "Failed to query $task"}
        $response = $json | ConvertFrom-Json
        $top = @($response.matches | Select-Object -First 3 | ForEach-Object {
            if ($_.location) { $_.location.Split(':')[0] }
        })
        [pscustomobject]@{
            Task = $task
            Expected = $expected
            TopThree = $top -contains $expected
            First = $top | Select-Object -First 1
            Bytes = [Text.Encoding]::UTF8.GetByteCount($json) + 1
            Milliseconds = $clock.ElapsedMilliseconds
            Freshness = $response.freshness
        }
    }
    $results
} finally {
    Pop-Location
}
