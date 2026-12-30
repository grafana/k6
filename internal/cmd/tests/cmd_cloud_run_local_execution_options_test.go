package tests

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/cmd"
	"go.k6.io/k6/v2/lib"
	"go.k6.io/k6/v2/lib/fsext"
)

const localExecutionOptionsScript = `
export const options = {
  cloud: { name: 'options', projectID: 123456 },
  userAgent: 'from-script',
};
export default function () {};`

// runLocalExecutionAndReadArchive runs k6 cloud run --local-execution against
// the provisioning mock and returns the options of the uploaded archive.
func runLocalExecutionAndReadArchive(t *testing.T, ts *GlobalTestState) lib.Options {
	t.Helper()

	rec := setupLocalExecutionProvMock(t, ts)
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	raw := rec.uploadedArchive()
	require.NotEmpty(t, raw, "the archive must have been uploaded")
	arc, err := lib.ReadArchive(bytes.NewReader(raw))
	require.NoError(t, err)
	return arc.Options
}

func TestCloudRunLocalExecutionArchiveOptions(t *testing.T) {
	t.Parallel()

	t.Run("keeps script options", func(t *testing.T) {
		t.Parallel()

		ts := makeTestState(t, localExecutionOptionsScript, []string{"--local-execution"})
		opts := runLocalExecutionAndReadArchive(t, ts)

		assert.Equal(t, "from-script", opts.UserAgent.String)
	})

	t.Run("includes --tag", func(t *testing.T) {
		t.Parallel()

		ts := makeTestState(t, localExecutionOptionsScript,
			[]string{"--local-execution", "--tag", "TEST=CO-TEST"})
		opts := runLocalExecutionAndReadArchive(t, ts)

		assert.Equal(t, map[string]string{"TEST": "CO-TEST"}, opts.RunTags)
	})

	t.Run("includes --config file options", func(t *testing.T) {
		t.Parallel()

		ts := makeTestState(t, localExecutionOptionsScript, nil)
		configPath := filepath.Join(ts.Cwd, "config.json")
		require.NoError(t, fsext.WriteFile(ts.FS, configPath, []byte(`{"setupTimeout": "45s"}`), 0o644))
		ts.CmdArgs = []string{"k6", "cloud", "run", "--local-execution", "--config", configPath, "test.js"}
		opts := runLocalExecutionAndReadArchive(t, ts)

		assert.Equal(t, 45*time.Second, opts.SetupTimeout.TimeDuration())
	})

	t.Run("includes environment variable options", func(t *testing.T) {
		t.Parallel()

		ts := makeTestState(t, localExecutionOptionsScript, []string{"--local-execution"})
		ts.Env["K6_TEARDOWN_TIMEOUT"] = "50s"
		opts := runLocalExecutionAndReadArchive(t, ts)

		assert.Equal(t, 50*time.Second, opts.TeardownTimeout.TimeDuration())
	})

	t.Run("CLI flags override script options", func(t *testing.T) {
		t.Parallel()

		ts := makeTestState(t, localExecutionOptionsScript,
			[]string{"--local-execution", "--user-agent", "from-cli"})
		opts := runLocalExecutionAndReadArchive(t, ts)

		assert.Equal(t, "from-cli", opts.UserAgent.String)
	})
}
