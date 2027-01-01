package ext

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetAllSecretSources(t *testing.T) {
	sources := map[string]*Extension{
		"external": {Name: "external", Path: "example.org/xk6-source", Type: SecretSourceExtension},
		"builtin":  {Name: "builtin", Path: "go.k6.io/k6/v2/internal/secretsource/file.New", Type: SecretSourceExtension},
		"linked":   {Name: "linked", Path: "go.k6.io/k6/v2", Type: SecretSourceExtension},
	}
	previous := extensions[SecretSourceExtension]
	extensions[SecretSourceExtension] = sources
	t.Cleanup(func() { extensions[SecretSourceExtension] = previous })

	all := GetAll()
	require.Contains(t, all, sources["external"])
	require.NotContains(t, all, sources["builtin"])
	require.NotContains(t, all, sources["linked"])
}
