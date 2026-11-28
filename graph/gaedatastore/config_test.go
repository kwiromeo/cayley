package gaedatastore

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConfigTimeoutJSON(t *testing.T) {
	var config Config
	require.NoError(t, json.Unmarshal([]byte(`{"timeout":2}`), &config))
	require.Equal(t, 2*time.Second, config.Timeout)

	config.Timeout = 1500 * time.Millisecond
	data, err := json.Marshal(&config)
	require.NoError(t, err)
	var decoded Config
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.Equal(t, config.Timeout, decoded.Timeout)
}
