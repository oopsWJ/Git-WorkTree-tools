$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object Text.UTF8Encoding $false
try {
    # 脚本代码固定，调用上下文和业务参数从标准输入读取，绝不对字符串求值。
    $reader = New-Object IO.StreamReader([Console]::OpenStandardInput(), [Text.Encoding]::UTF8)
    $request = $reader.ReadToEnd() | ConvertFrom-Json
    $scriptPath = $request.path
    $declared = $ExecutionContext.InvokeCommand.GetCommand($scriptPath, [System.Management.Automation.CommandTypes]::ExternalScript).Parameters
    $bound = @{}
    foreach ($field in $request.context.PSObject.Properties) {
        Set-Variable -Name $field.Name -Value $field.Value -Scope Local
        if ($declared.ContainsKey($field.Name)) { $bound[$field.Name] = $field.Value }
    }
    foreach ($field in $request.params.PSObject.Properties) {
        if (-not $declared.ContainsKey($field.Name)) { throw "脚本未声明参数 -$($field.Name)" }
        $bound[$field.Name] = $field.Value
    }
    $global:LASTEXITCODE = 0
    & $scriptPath @bound
    $succeeded = $?
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    if (-not $succeeded) { exit 1 }
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
