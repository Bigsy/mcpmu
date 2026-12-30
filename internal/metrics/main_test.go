package metrics

import (
	"os"
	"testing"

	"github.com/Bigsy/mcpmu/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithIsolatedState(m)) }
