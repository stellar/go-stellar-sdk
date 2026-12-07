package protocol

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTransactionDetailsFeeBumpHashesJSON tests the JSON names of the fee-bump
// hash fields and that they are left out when empty.
func TestTransactionDetailsFeeBumpHashesJSON(t *testing.T) {
	plain, err := json.Marshal(TransactionDetails{TransactionHash: "aa"})
	require.NoError(t, err)
	assert.NotContains(t, string(plain), "feeBumpTxHash")
	assert.NotContains(t, string(plain), "innerTxHash")

	feeBump := TransactionDetails{
		TransactionHash:        "bb",
		FeeBump:                true,
		FeeBumpTransactionHash: "bb",
		InnerTransactionHash:   "cc",
	}
	encoded, err := json.Marshal(feeBump)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"feeBumpTxHash":"bb"`)
	assert.Contains(t, string(encoded), `"innerTxHash":"cc"`)

	var decoded TransactionDetails
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, feeBump, decoded)
}
