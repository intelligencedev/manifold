package agentd

import "manifold/internal/config"

func loadEnv() error {
	return config.LoadEnv()
}
