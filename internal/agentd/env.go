package agentd

// loadEnv is retired. The app never reads a .env file or takes settings from
// the process environment. It remains only until the startup call is removed.
func loadEnv() error { return nil }
