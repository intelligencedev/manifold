package signals

import "slices"

// Outcome classifies how a unit of work ended. Success rate is
// success / (success + failed + timeout); cancellations are shown apart.
type Outcome string

const (
	OutcomeSuccess   Outcome = "success"
	OutcomeFailed    Outcome = "failed"
	OutcomeTimeout   Outcome = "timeout"
	OutcomeCancelled Outcome = "cancelled"
)

var outcomes = []Outcome{OutcomeSuccess, OutcomeFailed, OutcomeTimeout, OutcomeCancelled}

// Valid reports whether o is one of the four outcomes.
func (o Outcome) Valid() bool { return slices.Contains(outcomes, o) }

// Operation names the kind of root work a correlation belongs to.
type Operation string

const (
	// OperationLaunch is the start of the app, from process start to the first
	// interactive frame. It has no run.
	OperationLaunch Operation = "app.launch"
	// OperationSetup is the verification and activation of provider settings.
	// It has no run.
	OperationSetup Operation = "setup.verify"
	// OperationChat is one accepted chat turn. It is a run.
	OperationChat Operation = "chat"
)

var operations = []Operation{OperationLaunch, OperationSetup, OperationChat}

// Valid reports whether o is a known operation.
func (o Operation) Valid() bool { return slices.Contains(operations, o) }

// IsRun reports whether o is counted as a run. Launch and setup are not.
func (o Operation) IsRun() bool { return o == OperationChat }

// LaunchPhase is one step of the app launch, in the order they happen.
type LaunchPhase string

const (
	PhaseSettings              LaunchPhase = "settings"
	PhaseCredentialStore       LaunchPhase = "credential_store"
	PhaseLocalDatabase         LaunchPhase = "local_database"
	PhaseMigrations            LaunchPhase = "migrations"
	PhaseMinimalUI             LaunchPhase = "minimal_ui"
	PhaseFirstInteractiveFrame LaunchPhase = "first_interactive_frame"
)

var launchPhases = []LaunchPhase{
	PhaseSettings, PhaseCredentialStore, PhaseLocalDatabase, PhaseMigrations,
	PhaseMinimalUI, PhaseFirstInteractiveFrame,
}

// Valid reports whether p is a known launch phase.
func (p LaunchPhase) Valid() bool { return slices.Contains(launchPhases, p) }

// SetupStep is one step of verifying and activating provider settings.
type SetupStep string

const (
	StepConnection      SetupStep = "connection"
	StepModelValidation SetupStep = "model_validation"
	StepCommit          SetupStep = "commit"
	StepActivation      SetupStep = "activation"
)

var setupSteps = []SetupStep{StepConnection, StepModelValidation, StepCommit, StepActivation}

// Valid reports whether s is a known setup step.
func (s SetupStep) Valid() bool { return slices.Contains(setupSteps, s) }

// RunState is what a run that has not ended is doing now.
type RunState string

const (
	// RunQueued means accepted and waiting for a worker.
	RunQueued RunState = "queued"
	// RunExecuting means a worker is running it.
	RunExecuting RunState = "executing"
	// RunWaitingHuman means it waits for an approval or other input.
	RunWaitingHuman RunState = "waiting_human"
)

var runStates = []RunState{RunQueued, RunExecuting, RunWaitingHuman}

// Valid reports whether s is a known run state.
func (s RunState) Valid() bool { return slices.Contains(runStates, s) }

// Waiting reports whether a run in state s counts in the waiting gauge.
func (s RunState) Waiting() bool { return s == RunQueued || s == RunWaitingHuman }

// ResponseMode says how the answer of a run reached the user. First visible
// response is reported per mode, never mixed.
type ResponseMode string

const (
	// ModeStreamed means assistant text arrived as deltas.
	ModeStreamed ResponseMode = "streamed"
	// ModeNonStream means the text arrived whole.
	ModeNonStream ResponseMode = "nonstream"
	// ModeToolOnly means the run produced tool activity and no assistant text.
	ModeToolOnly ResponseMode = "tool_only"
)

var responseModes = []ResponseMode{ModeStreamed, ModeNonStream, ModeToolOnly}

// Valid reports whether m is a known response mode.
func (m ResponseMode) Valid() bool { return slices.Contains(responseModes, m) }

// ProviderFamily is the bounded provider dimension. A provider that is not
// listed is Other; its name never becomes a metric label.
type ProviderFamily string

const (
	ProviderOpenAI    ProviderFamily = "openai"
	ProviderAnthropic ProviderFamily = "anthropic"
	ProviderGoogle    ProviderFamily = "google"
	ProviderLocal     ProviderFamily = "local"
	ProviderOther     ProviderFamily = "other"
)

var providerFamilies = []ProviderFamily{ProviderOpenAI, ProviderAnthropic, ProviderGoogle, ProviderLocal, ProviderOther}

// Valid reports whether p is a known provider family.
func (p ProviderFamily) Valid() bool { return slices.Contains(providerFamilies, p) }

// ModelSlot is the role a model plays in the app. It is the bounded model
// dimension; the configured model name is a record field, not a label.
type ModelSlot string

const (
	// SlotPrimary is the model that answers the user.
	SlotPrimary ModelSlot = "primary"
	// SlotSummary is the model that compacts context.
	SlotSummary ModelSlot = "summary"
	// SlotSpecialist is a model called by a specialist or delegated agent.
	SlotSpecialist ModelSlot = "specialist"
	// SlotMemory is a model called by memory maintenance.
	SlotMemory ModelSlot = "memory"
	// SlotOther is any other model call.
	SlotOther ModelSlot = "other"
)

var modelSlots = []ModelSlot{SlotPrimary, SlotSummary, SlotSpecialist, SlotMemory, SlotOther}

// Valid reports whether s is a known model slot.
func (s ModelSlot) Valid() bool { return slices.Contains(modelSlots, s) }

// Billing says how a provider attempt is paid for. Only metered attempts can
// carry an estimated cost.
type Billing string

const (
	// BillingMetered means the provider charges per token.
	BillingMetered Billing = "metered"
	// BillingSubscription means a flat-rate account; tokens have no price.
	BillingSubscription Billing = "subscription"
	// BillingLocal means the model runs on this machine.
	BillingLocal Billing = "local"
	// BillingUnknown means the producer cannot tell. It is never free.
	BillingUnknown Billing = "unknown"
)

var billings = []Billing{BillingMetered, BillingSubscription, BillingLocal, BillingUnknown}

// Valid reports whether b is a known billing mode.
func (b Billing) Valid() bool { return slices.Contains(billings, b) }

// UsageState says where token counts came from.
type UsageState string

const (
	// UsageMeasured means the provider reported the counts.
	UsageMeasured UsageState = "measured"
	// UsageEstimated means Manifold estimated them. Estimates are never added
	// to measured totals.
	UsageEstimated UsageState = "estimated"
	// UsageUnavailable means there are no counts. It is not zero.
	UsageUnavailable UsageState = "unavailable"
)

var usageStates = []UsageState{UsageMeasured, UsageEstimated, UsageUnavailable}

// Valid reports whether s is a known usage state.
func (s UsageState) Valid() bool { return slices.Contains(usageStates, s) }

func stringsOf[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// ToolClass is a fixed family. Configured names never enter telemetry.
type ToolClass string

const (
	ToolBrowser    ToolClass = "browser"
	ToolFiles      ToolClass = "files"
	ToolTerminal   ToolClass = "terminal"
	ToolRetrieval  ToolClass = "retrieval"
	ToolDelegation ToolClass = "delegation"
	ToolOther      ToolClass = "other"
)

var toolClasses = []ToolClass{ToolBrowser, ToolFiles, ToolTerminal, ToolRetrieval, ToolDelegation, ToolOther}

func (c ToolClass) Valid() bool { return slices.Contains(toolClasses, c) }

// BrowserDriver identifies a supported runtime without identifying a profile.
type BrowserDriver string

const (
	BrowserChrome  BrowserDriver = "chrome"
	BrowserManaged BrowserDriver = "managed"
	BrowserSafari  BrowserDriver = "safari"
)

var browserDrivers = []BrowserDriver{BrowserChrome, BrowserManaged, BrowserSafari}

// Valid reports whether d is a known driver.
func (d BrowserDriver) Valid() bool { return slices.Contains(browserDrivers, d) }

// BrowserAction groups operations independently of site, slot and document.
type BrowserAction string

const (
	BrowserNavigate   BrowserAction = "navigate"
	BrowserRead       BrowserAction = "read"
	BrowserWait       BrowserAction = "wait"
	BrowserCapture    BrowserAction = "capture"
	BrowserEdit       BrowserAction = "edit"
	BrowserCount      BrowserAction = "count"
	BrowserCheck      BrowserAction = "access"
	BrowserReview     BrowserAction = "review"
	BrowserPair       BrowserAction = "pair"
	BrowserGrant      BrowserAction = "grant"
	BrowserStop       BrowserAction = "stop"
	BrowserDisconnect BrowserAction = "disconnect"
)

var browserActions = []BrowserAction{BrowserNavigate, BrowserRead, BrowserWait, BrowserCapture, BrowserEdit, BrowserCount, BrowserCheck, BrowserReview, BrowserPair, BrowserGrant, BrowserStop, BrowserDisconnect}

// Valid reports whether a belongs to the bounded action catalog.
func (a BrowserAction) Valid() bool { return slices.Contains(browserActions, a) }

// TerminalEvent is how a streamed provider response ended.
type TerminalEvent string

const (
	TerminalCompleted  TerminalEvent = "completed"
	TerminalIncomplete TerminalEvent = "incomplete"
	TerminalFailed     TerminalEvent = "failed"
	TerminalError      TerminalEvent = "error"
	// TerminalNone means the stream closed without a terminal event.
	TerminalNone TerminalEvent = "none"
)

var terminalEvents = []TerminalEvent{TerminalCompleted, TerminalIncomplete, TerminalFailed, TerminalError, TerminalNone}

// Valid reports whether t is a known terminal event.
func (t TerminalEvent) Valid() bool { return slices.Contains(terminalEvents, t) }

// StopReason is why a provider response stopped. A reason that is not listed
// is StopOther; provider text never becomes a value.
type StopReason string

const (
	StopCompleted       StopReason = "completed"
	StopMaxOutputTokens StopReason = "max_output_tokens"
	StopContentFilter   StopReason = "content_filter"
	StopCancelled       StopReason = "cancelled"
	StopDeadline        StopReason = "deadline_exceeded"
	StopStreamError     StopReason = "stream_error"
	StopMissingTerminal StopReason = "missing_terminal_event"
	StopProviderFailed  StopReason = "provider_failed"
	StopOther           StopReason = "other"
)

var stopReasons = []StopReason{StopCompleted, StopMaxOutputTokens, StopContentFilter, StopCancelled, StopDeadline, StopStreamError, StopMissingTerminal, StopProviderFailed, StopOther}

// Valid reports whether r is a known stop reason.
func (r StopReason) Valid() bool { return slices.Contains(stopReasons, r) }

// OutputLimitKind is what a generation spent its output allowance on.
type OutputLimitKind string

const (
	LimitReasoning     OutputLimitKind = "reasoning"
	LimitToolArguments OutputLimitKind = "tool_arguments"
	LimitText          OutputLimitKind = "text"
	LimitUnknown       OutputLimitKind = "unknown"
)

var outputLimitKinds = []OutputLimitKind{LimitReasoning, LimitToolArguments, LimitText, LimitUnknown}

// Valid reports whether k is a known kind.
func (k OutputLimitKind) Valid() bool { return slices.Contains(outputLimitKinds, k) }

// RecoveryStrategy is how a provider request was changed after an earlier
// request of the same step reached the output limit.
type RecoveryStrategy string

const (
	StrategyConcise         RecoveryStrategy = "concise"
	StrategyReduceReasoning RecoveryStrategy = "reduce_reasoning"
	StrategySplitToolCalls  RecoveryStrategy = "split_tool_calls"
	StrategyContinueText    RecoveryStrategy = "continue_text"
	StrategyMinimalStep     RecoveryStrategy = "minimal_step"
	StrategyAcceptCompleted RecoveryStrategy = "accept_completed"
)

var recoveryStrategies = []RecoveryStrategy{StrategyConcise, StrategyReduceReasoning, StrategySplitToolCalls, StrategyContinueText, StrategyMinimalStep, StrategyAcceptCompleted}

// Valid reports whether s is a known strategy.
func (s RecoveryStrategy) Valid() bool { return slices.Contains(recoveryStrategies, s) }

// InterruptReason is why a worker stopped executing a run that has not ended.
type InterruptReason string

const (
	// InterruptLeaseExpired means the worker did not renew its claim in time
	// and the run was claimed again.
	InterruptLeaseExpired InterruptReason = "lease_expired"
	// InterruptWorkerStopped means the process that held the claim is gone.
	InterruptWorkerStopped InterruptReason = "worker_stopped"
	// InterruptSystemSleep means the run was paused because the computer
	// is going to sleep.
	InterruptSystemSleep InterruptReason = "system_sleep"
)

var interruptReasons = []InterruptReason{InterruptLeaseExpired, InterruptWorkerStopped, InterruptSystemSleep}

// Valid reports whether r is a known reason.
func (r InterruptReason) Valid() bool { return slices.Contains(interruptReasons, r) }
