# SPDX-License-Identifier: Apache-2.0
@{
    RootModule        = 'TaskSdk.psm1'
    ModuleVersion     = '1.0.0'
    GUID              = '3d1f5c2e-6b8a-4f0e-9c71-2a4e8b6d9f13'
    Description       = 'The PowerShell SDK of plugin tasks: inputs, variables, connections and logging commands.'
    PowerShellVersion = '5.1'
    FunctionsToExport = @('Get-TaskInput', 'Get-TaskBoolInput', 'Get-TaskPathInput', 'Get-TaskVariable', 'Set-TaskVariable',
        'Set-TaskSecret', 'Get-TaskConnection', 'Write-TaskIssue', 'Set-TaskResult', 'Find-TaskTool')
    CmdletsToExport   = @()
    VariablesToExport = @()
    AliasesToExport   = @()
}
