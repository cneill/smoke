package config_test

import (
	"path/filepath"
	"testing"

	"github.com/cneill/smoke/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetLogsDirPath(t *testing.T) {
	homeDir := t.TempDir()
	xdgDir := t.TempDir()

	tests := []struct {
		name      string
		xdgConfig string
		home      string
		want      string
	}{
		{
			name:      "uses_xdg_config_home",
			xdgConfig: xdgDir,
			home:      homeDir,
			want:      filepath.Join(xdgDir, "smoke", "logs"),
		},
		{
			name:      "falls_back_to_home",
			xdgConfig: "",
			home:      homeDir,
			want:      filepath.Join(homeDir, ".config", "smoke", "logs"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", test.xdgConfig)
			t.Setenv("HOME", test.home)

			got, err := config.GetLogsDirPath()
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}
