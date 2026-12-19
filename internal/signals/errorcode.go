package signals

// ErrorCode is the coarse class of a failure. It is the only description of
// an error that an event, a log line or a metric may carry. Each code maps to
// one fixed action in the app.
type ErrorCode string

const (
	ErrProviderTimeout     ErrorCode = "provider_timeout"
	ErrProviderRateLimited ErrorCode = "provider_rate_limited"
	ErrProviderAuth        ErrorCode = "provider_auth"
	ErrProviderUnavailable ErrorCode = "provider_unavailable"
	ErrProviderRejected    ErrorCode = "provider_rejected"
	ErrModelNotFound       ErrorCode = "model_not_found"
	ErrContextOverflow     ErrorCode = "context_overflow"
	// ErrOutputLimit means a generation stopped at the provider's
	// output-token limit before it was complete.
	ErrOutputLimit        ErrorCode = "output_limit"
	ErrNetworkUnreachable ErrorCode = "network_unreachable"
	ErrSettingsInvalid    ErrorCode = "settings_invalid"
	ErrCredentialMissing  ErrorCode = "credential_missing"
	ErrCredentialStore    ErrorCode = "credential_store_unavailable"
	ErrStorageUnavailable ErrorCode = "storage_unavailable"
	ErrStorageBusy        ErrorCode = "storage_busy"
	ErrStorageCorrupt     ErrorCode = "storage_corrupt"
	ErrMigrationFailed    ErrorCode = "migration_failed"
	ErrDiskFull           ErrorCode = "disk_full"
	ErrLogUnavailable     ErrorCode = "log_unavailable"
	// ErrInterrupted means the process stopped before the work ended.
	ErrInterrupted ErrorCode = "interrupted"
	// ErrInternal is a defect in Manifold.
	ErrInternal ErrorCode = "internal"
	// ErrUnknown is a failure the producer could not classify.
	ErrUnknown ErrorCode = "unknown"
)

// RecoveryAction is a fixed place or action in the app that helps with an
// error. It is never a URL, a command or other free text.
type RecoveryAction string

const (
	RecoverRetry                RecoveryAction = "retry"
	RecoverWaitAndRetry         RecoveryAction = "wait_and_retry"
	RecoverOpenModelSettings    RecoveryAction = "open_model_settings"
	RecoverOpenProviderSettings RecoveryAction = "open_provider_settings"
	RecoverOpenSettings         RecoveryAction = "open_settings"
	RecoverOpenStorageRecovery  RecoveryAction = "open_storage_recovery"
	RecoverFreeDiskSpace        RecoveryAction = "free_disk_space"
	RecoverCheckNetwork         RecoveryAction = "check_network"
	RecoverStartNewChat         RecoveryAction = "start_new_chat"
	RecoverOpenDiagnostics      RecoveryAction = "open_diagnostics"
)

// errorCodes lists every code with its action, in a stable order.
var errorCodes = []struct {
	code   ErrorCode
	action RecoveryAction
}{
	{ErrProviderTimeout, RecoverOpenModelSettings},
	{ErrProviderRateLimited, RecoverWaitAndRetry},
	{ErrProviderAuth, RecoverOpenProviderSettings},
	{ErrProviderUnavailable, RecoverRetry},
	{ErrProviderRejected, RecoverOpenModelSettings},
	{ErrModelNotFound, RecoverOpenModelSettings},
	{ErrContextOverflow, RecoverStartNewChat},
	{ErrOutputLimit, RecoverOpenModelSettings},
	{ErrNetworkUnreachable, RecoverCheckNetwork},
	{ErrSettingsInvalid, RecoverOpenSettings},
	{ErrCredentialMissing, RecoverOpenProviderSettings},
	{ErrCredentialStore, RecoverOpenStorageRecovery},
	{ErrStorageUnavailable, RecoverOpenStorageRecovery},
	{ErrStorageBusy, RecoverRetry},
	{ErrStorageCorrupt, RecoverOpenStorageRecovery},
	{ErrMigrationFailed, RecoverOpenStorageRecovery},
	{ErrDiskFull, RecoverFreeDiskSpace},
	{ErrLogUnavailable, RecoverOpenDiagnostics},
	{ErrInterrupted, RecoverRetry},
	{ErrInternal, RecoverOpenDiagnostics},
	{ErrUnknown, RecoverOpenDiagnostics},
}

// Valid reports whether c is a known error code.
func (c ErrorCode) Valid() bool {
	_, ok := c.lookup()
	return ok
}

// RecoveryAction returns the action the app offers for c, or "" when c is
// empty or unknown.
func (c ErrorCode) RecoveryAction() RecoveryAction {
	action, _ := c.lookup()
	return action
}

func (c ErrorCode) lookup() (RecoveryAction, bool) {
	for _, row := range errorCodes {
		if row.code == c {
			return row.action, true
		}
	}
	return "", false
}

func errorCodeValues() []string {
	out := make([]string, len(errorCodes))
	for i, row := range errorCodes {
		out[i] = string(row.code)
	}
	return out
}
