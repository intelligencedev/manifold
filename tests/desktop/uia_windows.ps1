# Drives one process through Windows UI Automation. Arguments arrive as one
# JSON object on stdin so that names and text need no quoting.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
[Console]::InputEncoding = [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms, System.Drawing

$request = [Console]::In.ReadToEnd() | ConvertFrom-Json
$automation = [System.Windows.Automation.AutomationElement]
$scope = [System.Windows.Automation.TreeScope]
$notFound = 3

$roles = @{
    'ControlType.Window' = 'window'; 'ControlType.Button' = 'button'
    'ControlType.Edit' = 'textbox'; 'ControlType.ComboBox' = 'select'
    'ControlType.CheckBox' = 'checkbox'; 'ControlType.Hyperlink' = 'link'
    'ControlType.Text' = 'text'
}

function Get-Role($element) {
    # WebView2 reports headings as text with a heading level.
    $level = $element.GetCurrentPropertyValue($automation::HeadingLevelProperty)
    if ($level -is [int] -and $level -gt 80050) { return 'heading' }
    return $roles[$element.Current.ControlType.ProgrammaticName]
}

function Get-Pattern($element, $pattern) {
    $result = $null
    if ($element.TryGetCurrentPattern($pattern, [ref]$result)) { return $result }
    return $null
}

function Get-Windows {
    $condition = New-Object System.Windows.Automation.PropertyCondition($automation::ProcessIdProperty, [int]$request.pid)
    return @($automation::RootElement.FindAll($scope::Children, $condition))
}

function Get-Elements {
    foreach ($window in Get-Windows) {
        $window
        $window.FindAll($scope::Descendants, [System.Windows.Automation.Condition]::TrueCondition)
    }
}

function Find-Element {
    foreach ($element in Get-Elements) {
        if ($element.Current.IsEnabled -and $element.Current.Name -ceq $request.name -and (Get-Role $element) -ceq $request.role) {
            return $element
        }
    }
    exit $notFound
}

switch ($request.action) {
    'elements' {
        $found = @(foreach ($element in Get-Elements) {
            $role = Get-Role $element
            if (-not $role) { continue }
            $value = ''
            if (-not $element.Current.IsPassword) {
                $pattern = Get-Pattern $element ([System.Windows.Automation.ValuePattern]::Pattern)
                if ($pattern) { $value = $pattern.Current.Value }
            }
            [pscustomobject]@{ role = $role; name = $element.Current.Name; value = $value; enabled = $element.Current.IsEnabled }
        })
        if ($found.Count -eq 0) { exit $notFound }
        ConvertTo-Json -Compress -InputObject $found
    }
    'press' {
        $element = Find-Element
        $invoke = Get-Pattern $element ([System.Windows.Automation.InvokePattern]::Pattern)
        $toggle = Get-Pattern $element ([System.Windows.Automation.TogglePattern]::Pattern)
        $expand = Get-Pattern $element ([System.Windows.Automation.ExpandCollapsePattern]::Pattern)
        if ($invoke) { $invoke.Invoke() }
        elseif ($toggle) { $toggle.Toggle() }
        elseif ($expand) { $expand.Expand() }
        else { throw 'the control cannot be pressed' }
    }
    'write' {
        $element = Find-Element
        $element.SetFocus()
        # SendKeys goes to the focused window, so check it is ours first.
        if ($automation::FocusedElement.Current.Name -cne $request.name) { throw 'the control did not take focus' }
        $text = [regex]::Replace($request.text, '[+^%~(){}\[\]]', '{$0}')
        [System.Windows.Forms.SendKeys]::SendWait('^a{DEL}' + $text)
    }
    'quit' {
        $windows = Get-Windows
        if ($windows.Count -eq 0) { exit $notFound }
        $windows[0].SetFocus()
        if ($automation::FocusedElement.Current.ProcessId -ne [int]$request.pid) { throw 'test window did not take focus' }
        [System.Windows.Forms.SendKeys]::SendWait('^q')
    }
    'screenshot' {
        $windows = Get-Windows
        if ($windows.Count -eq 0) { exit $notFound }
        $windows[0].SetFocus()
        $bounds = $windows[0].Current.BoundingRectangle
        $bitmap = New-Object System.Drawing.Bitmap ([int]$bounds.Width), ([int]$bounds.Height)
        $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
        try {
            $graphics.CopyFromScreen([int]$bounds.X, [int]$bounds.Y, 0, 0, $bitmap.Size)
            $bitmap.Save($request.text, [System.Drawing.Imaging.ImageFormat]::Png)
        } finally {
            $graphics.Dispose(); $bitmap.Dispose()
        }
    }
    default { throw "unknown action $($request.action)" }
}
